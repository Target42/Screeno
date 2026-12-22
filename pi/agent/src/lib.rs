//! Agent auf dem Gerät.
//!
//! Beim ersten Start legt er UUID und Geheimnis an, meldet sich beim Server
//! und schreibt die Schleife nach `playback.json`. Liegen die Bilder, fragt er
//! alle fünf Minuten erneut. Kommt keine Antwort, bleibt diese Datei stehen.
//! Der Player spielt damit weiter. Beim Hochfahren bleibt das Logo mindestens
//! 15 Sekunden stehen. Ohne Datei zeigt der Player das Logo.
//! Mit LAN schreibt der Agent danach „Versuche mich zu verbinden“,
//! bis der Server antwortet. Ohne LAN und ohne gespeichertes WLAN öffnet er das
//! Einrichtungswlan und die lokale Seite. Ein angebotenes Update schreibt er auf
//! die andere Systempartition und startet diesen Stand einmal.

use std::collections::{HashMap, HashSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::thread;
use std::time::{Duration, Instant, SystemTime};

use screeno_device::{
    atomic_write, clamp_seconds, code, media_stem, next_screen, rotation_of, Clock, Fit, Identity,
    Kind, Margin, MarginMode, Next, Plan, PlanDay, PlanPeriod, PlanWindow, Playback, Screen,
    ScreenSize, Slide, SyncBody, SyncDay, SyncItem, SyncMargin, SyncPeriod, SyncSchedule,
    just_booted, CONNECTING_NOTICE, DEVICE_FILE, PAIRING_FRESH, PLAYBACK_FILE, SCREEN_FILE,
    SPLASH_HOLD,
};

/// Stand des Images. Der Build schreibt ihn nach `/usr/share/screeno/build.env`.
const BUILD_ENV: &str = "/usr/share/screeno/build.env";

mod logs;
mod portal;
mod software;
mod update;
mod wifi;

use software::Software;

const MAX_MEDIA_BYTES: u64 = 40 * 1024 * 1024;

pub struct Config {
    pub server: String,
    pub data: PathBuf,
    pub unpaired_every: Duration,
    pub paired_every: Duration,
    pub ready_every: Duration,
    pub timeout: Duration,
    /// Wie lange das Startlogo nach dem Hochfahren stehen bleibt. Tests setzen 0.
    pub logo_hold: Duration,
    pub build_env: PathBuf,
    pub boot: PathBuf,
    pub update_key: PathBuf,
    pub cmdline: PathBuf,
    pub slot_a: PathBuf,
    pub slot_b: PathBuf,
    /// `reboot` führt den Neustart aus. Tests merken ihn sich nur.
    pub reboot: bool,
    /// `image_bytes` ist die Größe der Systempartition. 0 nimmt die entpackte Länge.
    pub image_bytes: u64,
    pub openssl: PathBuf,
    /// journalctl auf dem Pi. Tests können eine Datei setzen.
    pub journalctl: PathBuf,
    /// Ist der Pfad gesetzt, liest der Agent das Log aus dieser Datei.
    pub journal_file: PathBuf,
}

impl Config {
    pub fn from_env() -> Self {
        Self {
            server: env_or("SCREENO_SERVER", "http://127.0.0.1:8090"),
            data: PathBuf::from(env_or("SCREENO_DATA", "data")),
            unpaired_every: Duration::from_secs(20),
            paired_every: Duration::from_secs(30),
            ready_every: Duration::from_secs(5 * 60),
            timeout: Duration::from_secs(15),
            logo_hold: if just_booted() {
                SPLASH_HOLD
            } else {
                Duration::ZERO
            },
            build_env: PathBuf::from(env_or("SCREENO_BUILD_ENV", BUILD_ENV)),
            boot: PathBuf::from("/boot/firmware"),
            update_key: PathBuf::from("/usr/share/screeno/update.pub"),
            cmdline: PathBuf::from("/proc/cmdline"),
            slot_a: PathBuf::from("/dev/disk/by-partuuid/5cee0001-02"),
            slot_b: PathBuf::from("/dev/disk/by-partuuid/5cee0001-03"),
            reboot: true,
            image_bytes: update::SYSTEM_BYTES,
            openssl: PathBuf::from(env_or("SCREENO_OPENSSL", "openssl")),
            journalctl: PathBuf::from(env_or("SCREENO_JOURNALCTL", "journalctl")),
            journal_file: PathBuf::from(env_or("SCREENO_JOURNAL", "")),
        }
    }
}

pub struct Agent {
    cfg: Config,
    http: ureq::Agent,
    identity: Identity,
    clock: Clock,
    paired: Option<bool>,
    complete: bool,
    rotation: i32,
    last_fetch: Option<Instant>,
    last_ok: Option<Instant>,
    last_note: String,
    setup: wifi::Setup,
    boot_logo: bool,
    splash: bool,
    resume: Option<Playback>,
    pending: Option<(Playback, Vec<String>)>,
    started: Instant,
    software: Software,
    log_upload: bool,
    log_dirty: bool,
    log_notes: Vec<String>,
    last_log_upload: Option<Instant>,
}

pub fn run() -> Result<(), String> {
    let mut agent = Agent::start(Config::from_env())?;
    loop {
        if let Err(err) = agent.tick() {
            eprintln!("abfrage: {err}");
            agent.remember_error(&format!("abfrage: {err}"));
        }
        thread::sleep(agent.wait());
    }
}

impl Agent {
    pub fn start(cfg: Config) -> Result<Self, String> {
        fs::create_dir_all(&cfg.data).map_err(|e| format!("Datenverzeichnis: {e}"))?;
        let identity = Identity::load_or_create(&cfg.data.join(DEVICE_FILE))?;
        let resume = Playback::load(&cfg.data.join(PLAYBACK_FILE))
            .ok()
            .flatten();
        let boot_logo = resume.is_none();
        let splash = !cfg.logo_hold.is_zero();
        let http = ureq::AgentBuilder::new().timeout(cfg.timeout).build();
        let software = Software::load(&cfg.build_env);
        eprintln!("screeno-agent");
        eprintln!("gerät {}", identity.id);
        eprintln!("server {}", cfg.server.trim_end_matches('/'));
        eprintln!("daten {}", display_path(&cfg.data));
        if let Some(line) = software.line() {
            eprintln!("version {line}");
        }
        let mut agent = Self {
            cfg,
            http,
            identity,
            clock: Clock::default(),
            paired: None,
            complete: false,
            rotation: 0,
            last_fetch: None,
            last_ok: None,
            last_note: String::new(),
            setup: wifi::Setup::spawn(),
            boot_logo,
            splash,
            resume,
            pending: None,
            started: Instant::now(),
            software,
            log_upload: false,
            log_dirty: false,
            log_notes: Vec::new(),
            last_log_upload: None,
        };
        if agent.splash {
            agent.keep_splash()?;
        }
        update::sync_running_boot(&agent.cfg.boot, &agent.cfg.cmdline);
        Ok(agent)
    }

    pub fn tick(&mut self) -> Result<(), String> {
        self.settle_trial();
        if self.holding_splash() {
            self.keep_splash()?;
            if self.due() {
                self.last_fetch = Some(Instant::now());
                if let Err(err) = self.fetch() {
                    self.keep_splash()?;
                    return Err(err);
                }
            }
            self.keep_splash()?;
            return Ok(());
        }
        self.release_splash()?;
        let hint = self.setup.hint();
        if self.due() {
            self.last_fetch = Some(Instant::now());
            if let Err(err) = self.fetch() {
                if !self.show_hint(hint)? {
                    self.show_connecting()?;
                }
                return Err(err);
            }
            return Ok(());
        }
        if self.show_hint(hint)? {
            return Ok(());
        }
        self.show_connecting()?;
        self.refresh_code()?;
        Ok(())
    }

    fn holding_splash(&self) -> bool {
        self.splash && self.started.elapsed() < self.cfg.logo_hold
    }

    fn keep_splash(&mut self) -> Result<(), String> {
        Playback::store(
            &self.cfg.data.join(PLAYBACK_FILE),
            &Playback::brand(self.rotation),
        )?;
        Ok(())
    }

    fn release_splash(&mut self) -> Result<(), String> {
        if !self.splash {
            return Ok(());
        }
        self.splash = false;
        if let Some((playback, keep)) = self.pending.take() {
            return self.publish_now(playback, &keep);
        }
        if let Some(resume) = self.resume.take() {
            let keep = media_names(&resume);
            return self.publish_now(resume, &keep);
        }
        Ok(())
    }

    /// LAN steht, der erste Start hat noch keine Antwort. Die Zeile ersetzt das Logo.
    fn show_connecting(&mut self) -> Result<(), String> {
        if !self.boot_logo || self.paired.is_some() {
            return Ok(());
        }
        let ready = self.setup.ethernet();
        if !ready {
            if self.showing_connecting() {
                match fs::remove_file(self.cfg.data.join(PLAYBACK_FILE)) {
                    Ok(()) => self.note("logo".into()),
                    Err(err) if err.kind() == std::io::ErrorKind::NotFound => {}
                    Err(err) => return Err(err.to_string()),
                }
            }
            return Ok(());
        }
        self.publish(Playback::notice(self.rotation, CONNECTING_NOTICE), &[])?;
        self.note("versuche mich zu verbinden".into());
        Ok(())
    }

    fn showing_connecting(&self) -> bool {
        match Playback::load(&self.cfg.data.join(PLAYBACK_FILE)) {
            Ok(Some(playback)) => match playback.screen {
                Screen::Notice { text } => text == CONNECTING_NOTICE,
                _ => false,
            },
            _ => false,
        }
    }

    fn show_hint(&mut self, hint: Option<String>) -> Result<bool, String> {
        let Some(text) = hint else {
            return Ok(false);
        };
        self.publish(Playback::notice(self.rotation, text), &[])?;
        Ok(true)
    }

    pub fn wait(&self) -> Duration {
        if self.holding_splash()
            || self.setup.hint().is_some()
            || self.paired == Some(false)
            || (self.boot_logo && self.paired.is_none())
        {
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
        if self.paired == Some(true) && self.complete {
            return self.cfg.ready_every;
        }
        if self.paired == Some(true) {
            return self.cfg.paired_every;
        }
        self.cfg.unpaired_every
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
        let update = sync.update.clone();
        let timezone = sync.timezone.clone();
        self.log_upload = sync.paired && sync.log_upload;
        let applied = self.apply(sync);
        if applied.is_ok() {
            self.follow_update(update.as_ref(), &timezone);
        }
        self.offer_log();
        applied
    }

    fn apply(&mut self, sync: SyncBody) -> Result<(), String> {
        let local = SystemTime::now();
        if !self.clock.observe(&sync.server_time, local) {
            if !sync.paired {
                return Err("Serverzeit fehlt".into());
            }
            eprintln!("serverzeit unlesbar");
            self.remember_error("serverzeit unlesbar");
        }
        self.rotation = rotation_of(sync.rotation_degrees);
        self.paired = Some(sync.paired);
        self.last_ok = Some(Instant::now());

        if !sync.paired {
            self.complete = false;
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

        if let Some(schedule) = sync.schedule {
            return self.apply_schedule(
                &sync.timezone,
                &sync.loop_source,
                schedule,
                sync.margin.as_ref(),
            );
        }

        let mut slides = Vec::new();
        let mut wanted = 0usize;
        let mut stored = 0usize;
        for item in &sync.items {
            if media_stem(&item.url).is_none() {
                eprintln!("medium übersprungen: {}", item.url);
                self.remember_error(&format!("medium übersprungen: {}", item.url));
                continue;
            }
            wanted += 1;
            match self.ensure_media(&item.url) {
                Ok(path) => {
                    stored += 1;
                    slides.push(slide_from(item, path));
                }
                Err(err) => {
                    eprintln!("medium {}: {err}", item.url);
                    self.remember_error(&format!("medium {}: {err}", item.url));
                }
            }
        }
        self.complete = stored == wanted;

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
        let mut playback = playback;
        playback.margin = margin_from(sync.margin.as_ref());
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

    fn apply_schedule(
        &mut self,
        timezone: &str,
        loop_source: &str,
        schedule: SyncSchedule,
        margin: Option<&SyncMargin>,
    ) -> Result<(), String> {
        let mut paths = HashMap::new();
        let mut wanted = 0usize;
        let mut stored = 0usize;
        for item in schedule_items(&schedule) {
            if media_stem(&item.url).is_none() {
                eprintln!("medium übersprungen: {}", item.url);
                self.remember_error(&format!("medium übersprungen: {}", item.url));
                continue;
            }
            wanted += 1;
            if paths.contains_key(&item.url) {
                stored += 1;
                continue;
            }
            match self.ensure_media(&item.url) {
                Ok(path) => {
                    stored += 1;
                    paths.insert(item.url.clone(), path);
                }
                Err(err) => {
                    eprintln!("medium {}: {err}", item.url);
                    self.remember_error(&format!("medium {}: {err}", item.url));
                }
            }
        }
        self.complete = stored == wanted;
        let showing_loop = self.showing_loop();
        let plan = plan_from(timezone, &schedule, &paths);
        let playback = match next_screen(true, wanted, stored, showing_loop) {
            Next::Keep => {
                self.note("bilder fehlen, letzter stand bleibt".into());
                return Ok(());
            }
            Next::Replace(Kind::Code) => return Ok(()),
            Next::Replace(Kind::Brand) => Playback::brand(self.rotation),
            Next::Replace(Kind::Slides) => Playback::plan(self.rotation, plan),
        };
        let mut playback = playback;
        playback.margin = margin_from(margin);
        let keep = media_names(&playback);
        let source = if loop_source.is_empty() {
            String::new()
        } else {
            format!(" ({})", loop_source)
        };
        let note = match &playback.screen {
            Screen::Plan { plan } => {
                format!("gekoppelt, plan{source}, {} bilder", count_slides(plan))
            }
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
        if self.holding_splash() {
            self.pending = Some((playback, keep.to_vec()));
            self.keep_splash()?;
            cleanup_media(&self.cfg.data, keep);
            return Ok(());
        }
        self.publish_now(playback, keep)
    }

    fn publish_now(&mut self, playback: Playback, keep: &[String]) -> Result<(), String> {
        Playback::store(&self.cfg.data.join(PLAYBACK_FILE), &playback)?;
        cleanup_media(&self.cfg.data, keep);
        Ok(())
    }

    fn showing_loop(&mut self) -> bool {
        match Playback::load(&self.cfg.data.join(PLAYBACK_FILE)) {
            Ok(Some(playback)) => {
                matches!(playback.screen, Screen::Loop { .. } | Screen::Plan { .. })
            }
            Ok(None) => false,
            Err(err) => {
                eprintln!("wiedergabe: {err}");
                self.remember_error(&format!("wiedergabe: {err}"));
                false
            }
        }
    }

    fn ensure_media(&self, url: &str) -> Result<String, String> {
        let stem = media_stem(url).ok_or("Adresse des Mediums ungültig")?;
        for ext in ["jpg", "png", "mp4"] {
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
                .authed(self.http.post(&url))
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

    fn mark(&self, request: ureq::Request) -> ureq::Request {
        let mut request = request.set("User-Agent", "screeno-agent");
        if !self.software.release.is_empty() {
            request = request.set("X-Screeno-Version", &self.software.release);
        }
        if !self.software.board.is_empty() {
            request = request.set("X-Screeno-Board", &self.software.board);
        }
        if !self.software.built.is_empty() {
            request = request.set("X-Screeno-Built", &self.software.built);
        }
        let (images, videos) = media_counts(&self.cfg.data.join("media"));
        request = request
            .set("X-Screeno-Images", &images.to_string())
            .set("X-Screeno-Videos", &videos.to_string());
        if let Some((free, total)) = disk_bytes(&self.cfg.data) {
            request = request
                .set("X-Screeno-Free", &free.to_string())
                .set("X-Screeno-Total", &total.to_string());
        }
        request
    }

    fn authed(&self, request: ureq::Request) -> ureq::Request {
        let request = self
            .mark(request)
            .set("X-Device-Id", &self.identity.id)
            .set("X-Device-Secret", &self.identity.secret_b32);
        let Some(size) = self.screen() else {
            return request;
        };
        request
            .set("X-Screen-Width", &size.width.to_string())
            .set("X-Screen-Height", &size.height.to_string())
    }

    fn hello_body(&self) -> serde_json::Value {
        let mut body = serde_json::json!({
            "id": self.identity.id,
            "secret": self.identity.secret_b32,
        });
        if let Some(size) = self.screen() {
            body["width"] = serde_json::json!(size.width);
            body["height"] = serde_json::json!(size.height);
        }
        if !self.software.release.is_empty() {
            body["version"] = serde_json::json!(self.software.release);
        }
        if !self.software.board.is_empty() {
            body["board"] = serde_json::json!(self.software.board);
        }
        if !self.software.built.is_empty() {
            body["built"] = serde_json::json!(self.software.built);
        }
        body
    }

    fn screen(&self) -> Option<ScreenSize> {
        ScreenSize::load(&self.cfg.data.join(SCREEN_FILE))
            .ok()
            .flatten()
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
    if bytes.len() >= 12 && &bytes[4..8] == b"ftyp" {
        return Ok("mp4");
    }
    let kind = content_type.to_ascii_lowercase();
    if kind.contains("png") {
        return Ok("png");
    }
    if kind.contains("jpeg") || kind.contains("jpg") {
        return Ok("jpg");
    }
    if kind.contains("mp4") {
        return Ok("mp4");
    }
    Err("weder Bild noch Video".into())
}

fn media_names(playback: &Playback) -> Vec<String> {
    match &playback.screen {
        Screen::Loop { items } => items.iter().map(|item| item.path.clone()).collect(),
        Screen::Plan { plan } => plan_paths(plan),
        _ => Vec::new(),
    }
}

fn plan_paths(plan: &Plan) -> Vec<String> {
    let mut out = Vec::new();
    push_slides(&mut out, &plan.standard);
    push_days(&mut out, &plan.days);
    for period in &plan.periods {
        push_slides(&mut out, &period.standard);
        push_days(&mut out, &period.days);
    }
    out
}

fn push_days(out: &mut Vec<String>, days: &[PlanDay]) {
    for day in days {
        push_slides(out, &day.items);
        for window in &day.windows {
            push_slides(out, &window.items);
        }
    }
}

fn push_slides(out: &mut Vec<String>, items: &[Slide]) {
    out.extend(items.iter().map(|item| item.path.clone()));
}

fn count_slides(plan: &Plan) -> usize {
    plan_paths(plan).len()
}

fn schedule_items(schedule: &SyncSchedule) -> Vec<&SyncItem> {
    let mut out = Vec::new();
    out.extend(schedule.standard.iter());
    push_sync_days(&mut out, &schedule.days);
    for period in &schedule.periods {
        out.extend(period.standard.iter());
        push_sync_days(&mut out, &period.days);
    }
    out
}

fn push_sync_days<'a>(out: &mut Vec<&'a SyncItem>, days: &'a [SyncDay]) {
    for day in days {
        out.extend(day.items.iter());
        for window in &day.windows {
            out.extend(window.items.iter());
        }
    }
}

fn plan_from(timezone: &str, schedule: &SyncSchedule, paths: &HashMap<String, String>) -> Plan {
    Plan {
        timezone: timezone.to_string(),
        standard: slides_of(&schedule.standard, paths),
        days: schedule
            .days
            .iter()
            .map(|day| day_from(day, paths))
            .collect(),
        periods: schedule
            .periods
            .iter()
            .map(|period| period_from(period, paths))
            .collect(),
    }
}

fn period_from(period: &SyncPeriod, paths: &HashMap<String, String>) -> PlanPeriod {
    PlanPeriod {
        id: period.id.clone(),
        start: period.start.clone(),
        end: period.end.clone(),
        standard: slides_of(&period.standard, paths),
        days: period.days.iter().map(|day| day_from(day, paths)).collect(),
    }
}

fn day_from(day: &SyncDay, paths: &HashMap<String, String>) -> PlanDay {
    PlanDay {
        weekday: day.weekday.clone(),
        items: slides_of(&day.items, paths),
        windows: day
            .windows
            .iter()
            .map(|window| PlanWindow {
                id: window.id.clone(),
                start: window.start.clone(),
                end: window.end.clone(),
                items: slides_of(&window.items, paths),
            })
            .collect(),
    }
}

fn slide_from(item: &SyncItem, path: String) -> Slide {
    Slide {
        path,
        duration_seconds: clamp_seconds(item.duration_seconds),
        duration_ms: item.duration_ms.min(30_000),
        fit: Fit::parse(&item.fit),
        source_width: item.source_width,
        source_height: item.source_height,
    }
}

fn margin_from(margin: Option<&SyncMargin>) -> Margin {
    let Some(margin) = margin else {
        return Margin::default();
    };
    let mode = match margin.mode.as_str() {
        "text" => MarginMode::Text,
        "qr" => MarginMode::Qr,
        _ => MarginMode::Off,
    };
    Margin {
        mode,
        text: margin.text.clone(),
        url: margin.url.clone(),
        color: margin.color.clone(),
    }
}

fn slides_of(items: &[SyncItem], paths: &HashMap<String, String>) -> Vec<Slide> {
    items
        .iter()
        .filter_map(|item| {
            paths
                .get(&item.url)
                .map(|path| slide_from(item, path.clone()))
        })
        .collect()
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

/// Zählt Bild- und Videodateien im Medienordner. Unterordner zählen nicht mit.
fn media_counts(dir: &Path) -> (u64, u64) {
    let mut images = 0;
    let mut videos = 0;
    let entries = match fs::read_dir(dir) {
        Ok(entries) => entries,
        Err(_) => return (0, 0),
    };
    for entry in entries.flatten() {
        if !entry.path().is_file() {
            continue;
        }
        let name = entry.file_name();
        let name = name.to_string_lossy();
        match media_kind(&name) {
            Some(true) => images += 1,
            Some(false) => videos += 1,
            None => {}
        }
    }
    (images, videos)
}

fn media_kind(name: &str) -> Option<bool> {
    let ext = name.rsplit('.').next()?.to_ascii_lowercase();
    match ext.as_str() {
        "jpg" | "jpeg" | "png" => Some(true),
        "mp4" => Some(false),
        _ => None,
    }
}

/// Freier und gesamter Platz des Dateisystems, auf dem `path` liegt.
fn disk_bytes(path: &Path) -> Option<(u64, u64)> {
    let path = path.to_str()?;
    let output = Command::new("df")
        .args(["-B1", "--output=size,avail", path])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let text = String::from_utf8_lossy(&output.stdout);
    let mut nums = text
        .split_whitespace()
        .filter_map(|word| word.parse::<u64>().ok());
    let total = nums.next()?;
    let free = nums.next()?;
    Some((free, total))
}

#[cfg(test)]
mod card_tests {
    use super::{disk_bytes, media_counts};
    use std::fs;
    use std::path::Path;

    #[test]
    fn media_counts_split_images_and_videos() {
        let dir = std::env::temp_dir().join(format!("screeno-media-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("nested")).unwrap();
        for name in ["a.JPG", "b.jpeg", "c.png", "skip.txt", "clip.MP4"] {
            fs::write(dir.join(name), b"x").unwrap();
        }
        fs::write(dir.join("nested").join("hidden.png"), b"x").unwrap();
        assert_eq!(media_counts(&dir), (3, 1));
        assert_eq!(media_counts(&dir.join("missing")), (0, 0));
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn disk_bytes_reports_a_filesystem_when_df_exists() {
        let Some((free, total)) = disk_bytes(Path::new(".")) else {
            return;
        };
        assert!(total > 0);
        assert!(free <= total);
    }
}
