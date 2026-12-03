//! Agent auf dem Gerät.
//!
//! Beim ersten Start legt er UUID und Geheimnis an, meldet sich beim Server
//! und schreibt die Schleife nach `playback.json`. Kommt keine Antwort, bleibt
//! diese Datei stehen. Der Player spielt damit weiter. Ohne LAN und ohne
//! gespeichertes WLAN öffnet er das Einrichtungswlan und die lokale Seite.

use std::collections::HashSet;
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::thread;
use std::time::{Duration, Instant, SystemTime};

use screeno_device::{
    atomic_write, clamp_seconds, code, media_stem, next_screen, rotation_of, Clock, Fit, Identity,
    Kind, Next, Playback, Screen, Slide, SyncBody, DEVICE_FILE, PAIRING_FRESH, PLAYBACK_FILE,
};

mod portal;
mod wifi;

const MAX_MEDIA_BYTES: u64 = 26 * 1024 * 1024;

pub struct Config {
    pub server: String,
    pub data: PathBuf,
    pub unpaired_every: Duration,
    pub paired_every: Duration,
    pub timeout: Duration,
}

impl Config {
    pub fn from_env() -> Self {
        Self {
			server: env_or("SCREENO_SERVER", "http://127.0.0.1:8090"),
            data: PathBuf::from(env_or("SCREENO_DATA", "data")),
            unpaired_every: Duration::from_secs(20),
            paired_every: Duration::from_secs(30),
            timeout: Duration::from_secs(15),
        }
    }
}

pub struct Agent {
    cfg: Config,
    http: ureq::Agent,
    identity: Identity,
    clock: Clock,
    paired: Option<bool>,
    rotation: i32,
    last_fetch: Option<Instant>,
    last_ok: Option<Instant>,
    last_note: String,
    setup: wifi::Setup,
}

pub fn run() -> Result<(), String> {
    let mut agent = Agent::start(Config::from_env())?;
    loop {
        if let Err(err) = agent.tick() {
            eprintln!("abfrage: {err}");
        }
        thread::sleep(agent.wait());
    }
}

impl Agent {
    pub fn start(cfg: Config) -> Result<Self, String> {
        fs::create_dir_all(&cfg.data).map_err(|e| format!("Datenverzeichnis: {e}"))?;
        let identity = Identity::load_or_create(&cfg.data.join(DEVICE_FILE))?;
        let http = ureq::AgentBuilder::new().timeout(cfg.timeout).build();
        eprintln!("screeno-agent");
        eprintln!("gerät {}", identity.id);
        eprintln!("server {}", cfg.server.trim_end_matches('/'));
        eprintln!("daten {}", display_path(&cfg.data));
        Ok(Self {
            cfg,
            http,
            identity,
            clock: Clock::default(),
            paired: None,
            rotation: 0,
            last_fetch: None,
            last_ok: None,
            last_note: String::new(),
            setup: wifi::Setup::spawn(),
        })
    }

    pub fn tick(&mut self) -> Result<(), String> {
        let hint = self.setup.hint();
        if self.due() {
            self.last_fetch = Some(Instant::now());
            if let Err(err) = self.fetch() {
                self.show_hint(hint)?;
                return Err(err);
            }
            return Ok(());
        }
        if self.show_hint(hint)? {
            return Ok(());
        }
        self.refresh_code()?;
        Ok(())
    }

    fn show_hint(&mut self, hint: Option<String>) -> Result<bool, String> {
        let Some(text) = hint else {
            return Ok(false);
        };
        self.publish(Playback::notice(self.rotation, text), &[])?;
        Ok(true)
    }

    pub fn wait(&self) -> Duration {
        if self.setup.hint().is_some() || self.paired == Some(false) {
            return Duration::from_secs(1);
        }
        let every = self.interval();
        match self.last_fetch {
            Some(at) => every
                .saturating_sub(at.elapsed())
                .max(Duration::from_secs(1)),
            None => Duration::from_secs(1),
        }
    }

    fn due(&self) -> bool {
        match self.last_fetch {
            None => true,
            Some(at) => at.elapsed() >= self.interval(),
        }
    }

    fn interval(&self) -> Duration {
        if self.paired == Some(true) {
            self.cfg.paired_every
        } else {
            self.cfg.unpaired_every
        }
    }

    fn fetch(&mut self) -> Result<(), String> {
        let bytes = match self.request(Method::Get, "/v1/sync", None) {
            Fetch::Body(bytes) => bytes,
            Fetch::Unauthorized => {
                match self.request(Method::Post, "/v1/devices/hello", Some(self.hello_body())) {
                    Fetch::Body(_) => {}
                    Fetch::Unauthorized => {
                        return Err("Geheimnis stimmt nicht. device.json bleibt unverändert".into());
                    }
                    Fetch::Failed(err) => return Err(err),
                }
                match self.request(Method::Get, "/v1/sync", None) {
                    Fetch::Body(bytes) => bytes,
                    Fetch::Unauthorized => {
                        return Err("Geheimnis stimmt nicht. device.json bleibt unverändert".into());
                    }
                    Fetch::Failed(err) => return Err(err),
                }
            }
            Fetch::Failed(err) => return Err(err),
        };
        let sync: SyncBody = serde_json::from_slice(&bytes).map_err(|e| format!("Antwort: {e}"))?;
        self.apply(sync)
    }

    fn apply(&mut self, sync: SyncBody) -> Result<(), String> {
        let local = SystemTime::now();
        if !self.clock.observe(&sync.server_time, local) {
            if !sync.paired {
                return Err("Serverzeit fehlt".into());
            }
            eprintln!("serverzeit unlesbar");
        }
        self.rotation = rotation_of(sync.rotation_degrees);
        self.paired = Some(sync.paired);
        self.last_ok = Some(Instant::now());

        if !sync.paired {
            let now = self.clock.now(local).ok_or("Serverzeit fehlt")?;
            let digits = code(&self.identity.secret, now);
            if !sync.pairing_code.is_empty() && sync.pairing_code != digits {
                eprintln!(
                    "lokaler kopplungscode {digits} weicht vom server ab ({})",
                    sync.pairing_code
                );
            }
            self.publish(Playback::code(self.rotation, digits.clone()), &[])?;
            self.note(format!("kopplungscode {digits}"));
            return Ok(());
        }

        let mut slides = Vec::new();
        for item in &sync.items {
            if media_stem(&item.url).is_none() {
                eprintln!("medium übersprungen: {}", item.url);
                continue;
            }
            match self.ensure_media(&item.url) {
                Ok(path) => slides.push(Slide {
                    path,
                    duration_seconds: clamp_seconds(item.duration_seconds),
                    fit: Fit::parse(&item.fit),
                }),
                Err(err) => eprintln!("medium {}: {err}", item.url),
            }
        }

        let showing_loop = self.showing_loop();
        let playback = match next_screen(true, sync.items.len(), slides.len(), showing_loop) {
            Next::Keep => {
                self.note("bilder fehlen, letzter stand bleibt".into());
                return Ok(());
            }
            Next::Replace(Kind::Code) => return Ok(()),
            Next::Replace(Kind::Brand) => Playback::brand(self.rotation),
            Next::Replace(Kind::Slides) => Playback::slides(self.rotation, slides),
        };
        let keep = media_names(&playback);
        let source = if sync.loop_source.is_empty() {
            String::new()
        } else {
            format!(" ({})", sync.loop_source)
        };
        let note = match &playback.screen {
            Screen::Loop { items } => format!("gekoppelt, {} bilder{source}", items.len()),
            _ => format!("gekoppelt, keine schleife{source}"),
        };
        self.publish(playback, &keep)?;
        self.note(note);
        Ok(())
    }

    fn refresh_code(&mut self) -> Result<(), String> {
        if self.paired != Some(false) {
            return Ok(());
        }
        let Some(last) = self.last_ok else {
            return Ok(());
        };
        if last.elapsed() >= PAIRING_FRESH {
            self.publish(Playback::wait(self.rotation), &[])?;
            self.note("warte auf den server".into());
            return Ok(());
        }
        let Some(now) = self.clock.now(SystemTime::now()) else {
            return Ok(());
        };
        let digits = code(&self.identity.secret, now);
        self.publish(Playback::code(self.rotation, digits.clone()), &[])?;
        self.note(format!("kopplungscode {digits}"));
        Ok(())
    }

    fn publish(&mut self, playback: Playback, keep: &[String]) -> Result<(), String> {
        Playback::store(&self.cfg.data.join(PLAYBACK_FILE), &playback)?;
        cleanup_media(&self.cfg.data, keep);
        Ok(())
    }

    fn showing_loop(&self) -> bool {
        match Playback::load(&self.cfg.data.join(PLAYBACK_FILE)) {
            Ok(Some(playback)) => matches!(playback.screen, Screen::Loop { .. }),
            Ok(None) => false,
            Err(err) => {
                eprintln!("wiedergabe: {err}");
                false
            }
        }
    }

    fn ensure_media(&self, url: &str) -> Result<String, String> {
        let stem = media_stem(url).ok_or("Adresse des Mediums ungültig")?;
        for ext in ["jpg", "png"] {
            let rel = format!("media/{stem}.{ext}");
            let full = self.cfg.data.join(&rel);
            if full.is_file() && fs::metadata(&full).map(|m| m.len()).unwrap_or(0) > 0 {
                return Ok(rel);
            }
        }
        let (bytes, content_type) = self.download(url)?;
        let ext = sniff(&content_type, &bytes)?;
        let rel = format!("media/{stem}.{ext}");
        atomic_write(&self.cfg.data.join(&rel), &bytes).map_err(|e| e.to_string())?;
        eprintln!("geladen {rel}");
        Ok(rel)
    }

    fn download(&self, url: &str) -> Result<(Vec<u8>, String), String> {
        let response = match self.authed(self.http.get(&self.url(url))).call() {
            Ok(response) => response,
            Err(ureq::Error::Status(code, response)) => return Err(status_error(code, response)),
            Err(err) => return Err(err.to_string()),
        };
        let content_type = response.header("Content-Type").unwrap_or("").to_string();
        let mut bytes = Vec::new();
        response
            .into_reader()
            .take(MAX_MEDIA_BYTES + 1)
            .read_to_end(&mut bytes)
            .map_err(|e| e.to_string())?;
        if bytes.len() as u64 > MAX_MEDIA_BYTES {
            return Err("Medium ist zu groß".into());
        }
        if bytes.is_empty() {
            return Err("Medium ist leer".into());
        }
        Ok((bytes, content_type))
    }

    fn request(&self, method: Method, path: &str, body: Option<serde_json::Value>) -> Fetch {
        let url = self.url(path);
        let result = match method {
            Method::Get => self.authed(self.http.get(&url)).call(),
            Method::Post => self
                .http
                .post(&url)
                .set("User-Agent", "screeno-agent")
                .send_json(body.unwrap_or(serde_json::Value::Null)),
        };
        match result {
            Ok(response) => match read_limited(response) {
                Ok(bytes) => Fetch::Body(bytes),
                Err(err) => Fetch::Failed(err),
            },
            Err(ureq::Error::Status(401, response)) => {
                let _ = read_limited(response);
                Fetch::Unauthorized
            }
            Err(ureq::Error::Status(code, response)) => Fetch::Failed(status_error(code, response)),
            Err(err) => Fetch::Failed(err.to_string()),
        }
    }

    fn authed(&self, request: ureq::Request) -> ureq::Request {
        request
            .set("User-Agent", "screeno-agent")
            .set("X-Device-Id", &self.identity.id)
            .set("X-Device-Secret", &self.identity.secret_b32)
    }

    fn hello_body(&self) -> serde_json::Value {
        serde_json::json!({
            "id": self.identity.id,
            "secret": self.identity.secret_b32,
        })
    }

    fn url(&self, path: &str) -> String {
        format!("{}{path}", self.cfg.server.trim_end_matches('/'))
    }

    fn note(&mut self, message: String) {
        if message != self.last_note {
            eprintln!("{message}");
            self.last_note = message;
        }
    }
}

enum Method {
    Get,
    Post,
}

enum Fetch {
    Body(Vec<u8>),
    Unauthorized,
    Failed(String),
}

fn read_limited(response: ureq::Response) -> Result<Vec<u8>, String> {
    let mut bytes = Vec::new();
    response
        .into_reader()
        .take(1_000_000)
        .read_to_end(&mut bytes)
        .map_err(|e| e.to_string())?;
    Ok(bytes)
}

fn status_error(code: u16, response: ureq::Response) -> String {
    match read_limited(response) {
        Ok(bytes) => {
            let text = String::from_utf8_lossy(&bytes);
            let text = text.trim();
            if text.is_empty() {
                format!("status {code}")
            } else {
                format!("status {code}: {text}")
            }
        }
        Err(_) => format!("status {code}"),
    }
}

fn sniff(content_type: &str, bytes: &[u8]) -> Result<&'static str, String> {
    if bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
        return Ok("png");
    }
    if bytes.len() >= 3 && bytes[0] == 0xff && bytes[1] == 0xd8 && bytes[2] == 0xff {
        return Ok("jpg");
    }
    let kind = content_type.to_ascii_lowercase();
    if kind.contains("png") {
        return Ok("png");
    }
    if kind.contains("jpeg") || kind.contains("jpg") {
        return Ok("jpg");
    }
    Err("weder JPEG noch PNG".into())
}

fn media_names(playback: &Playback) -> Vec<String> {
    match &playback.screen {
        Screen::Loop { items } => items.iter().map(|item| item.path.clone()).collect(),
        _ => Vec::new(),
    }
}

fn cleanup_media(data: &Path, keep: &[String]) {
    let dir = data.join("media");
    let names: HashSet<&str> = keep
        .iter()
        .filter_map(|path| path.rsplit('/').next())
        .collect();
    let entries = match fs::read_dir(&dir) {
        Ok(entries) => entries,
        Err(_) => return,
    };
    for entry in entries.flatten() {
        if !entry.path().is_file() {
            continue;
        }
        let name = entry.file_name();
        let name = name.to_string_lossy();
        if !names.contains(name.as_ref()) {
            let _ = fs::remove_file(entry.path());
        }
    }
}

fn display_path(path: &Path) -> String {
    fs::canonicalize(path)
        .unwrap_or_else(|_| path.to_path_buf())
        .display()
        .to_string()
}

fn env_or(key: &str, fallback: &str) -> String {
    match std::env::var(key) {
        Ok(value) if !value.trim().is_empty() => value,
        _ => fallback.to_string(),
    }
}
