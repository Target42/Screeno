//! Der Agent spricht mit einem kleinen lokalen Server, der die Antworten von
//! `POST /v1/devices/hello` und `GET /v1/sync` nachbildet.

use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, UNIX_EPOCH};

use image::ImageEncoder;

use screeno_agent::{Agent, Config};
use screeno_device::{code, Identity, Playback, Screen, ScreenSize, PLAYBACK_FILE, SCREEN_FILE};

const DEVICE_ID: &str = "11111111-1111-4111-8111-111111111111";
const SECRET: &[u8] = b"12345678901234567890";
const SERVER_TIME: &str = "2005-03-18T01:58:31Z";
const MEDIA_ID: &str = "0123456789abcdef0123456789abcdef";

struct World {
    announced: bool,
    paired: bool,
    hellos: u32,
    syncs: u32,
    medias: u32,
    png: Vec<u8>,
    screen_width: u32,
    screen_height: u32,
    version: String,
    board: String,
    built: String,
    hello_body: String,
    update_version: String,
    update_board: String,
    update_immediate: bool,
    update_package: Vec<u8>,
    update_signature: Vec<u8>,
    update_offer: bool,
    log_upload: bool,
    logs: u32,
    last_log: String,
}

struct Temp {
    path: PathBuf,
}

impl Drop for Temp {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

#[test]
fn pairs_then_downloads_and_keeps_the_loop_offline() {
    let dir = temp_dir();
    let ident = Identity::new(DEVICE_ID, SECRET).unwrap();
    ident.save(&dir.path.join("device.json")).unwrap();
    let expect = code(SECRET, UNIX_EPOCH + Duration::from_secs(1_111_111_111));
    assert_eq!(expect, "050471");

    let world = Arc::new(Mutex::new(World {
        announced: false,
        paired: false,
        hellos: 0,
        syncs: 0,
        medias: 0,
        png: png_bytes([10, 20, 30, 255]),
        screen_width: 0,
        screen_height: 0,
        version: String::new(),
        board: String::new(),
        built: String::new(),
        hello_body: String::new(),
        update_version: String::new(),
        update_board: String::new(),
        update_immediate: false,
        update_package: Vec::new(),
        update_signature: Vec::new(),
        update_offer: false,
        log_upload: false,
        logs: 0,
        last_log: String::new(),
    }));
    let stop = Arc::new(AtomicBool::new(false));
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let server = {
        let world = Arc::clone(&world);
        let stop = Arc::clone(&stop);
        thread::spawn(move || serve(listener, world, stop))
    };

    ScreenSize::store(
        &dir.path.join(SCREEN_FILE),
        ScreenSize::new(1080, 1920).unwrap(),
    )
    .unwrap();
    let mut agent = Agent::start(test_config(&dir.path, port)).unwrap();
    agent.tick().unwrap();
    {
        let seen = world.lock().unwrap();
        assert_eq!(seen.screen_width, 1080);
        assert_eq!(seen.screen_height, 1920);
    }
    let playback = Playback::load(&dir.path.join(PLAYBACK_FILE))
        .unwrap()
        .unwrap();
    match playback.screen {
        Screen::Code { code } => assert_eq!(code, "050471"),
        other => panic!("erwartet den code, bekommen {other:?}"),
    }
    assert_eq!(world.lock().unwrap().hellos, 1);

    world.lock().unwrap().paired = true;
    agent.tick().unwrap();
    let playback = Playback::load(&dir.path.join(PLAYBACK_FILE))
        .unwrap()
        .unwrap();
    assert_eq!(playback.rotation_degrees, 270);
    match &playback.screen {
        Screen::Loop { items } => {
            assert_eq!(items.len(), 1);
            assert_eq!(items[0].duration_seconds, 12);
            assert_eq!(items[0].fit, screeno_device::Fit::Contain);
            assert_eq!(items[0].path, format!("media/{MEDIA_ID}-portrait.png"));
        }
        other => panic!("erwartet die schleife, bekommen {other:?}"),
    }
    let file = std::fs::read(dir.path.join(format!("media/{MEDIA_ID}-portrait.png"))).unwrap();
    assert!(file.starts_with(b"\x89PNG"));
    let image = screeno_device::decode_image(&file).unwrap();
    assert_eq!(image.pixel(0, 0), [10, 20, 30, 255]);

    agent.tick().unwrap();
    assert_eq!(world.lock().unwrap().medias, 1);

    let stored = std::fs::read(dir.path.join(PLAYBACK_FILE)).unwrap();
    stop.store(true, Ordering::SeqCst);
    server.join().unwrap();
    let err = agent.tick().unwrap_err();
    assert!(!err.is_empty());
    assert_eq!(std::fs::read(dir.path.join(PLAYBACK_FILE)).unwrap(), stored);
}

#[test]
fn boot_keeps_the_logo_before_the_pairing_code() {
    let dir = temp_dir();
    Identity::new(DEVICE_ID, SECRET)
        .unwrap()
        .save(&dir.path.join("device.json"))
        .unwrap();
    let world = Arc::new(Mutex::new(World {
        announced: false,
        paired: false,
        hellos: 0,
        syncs: 0,
        medias: 0,
        png: png_bytes([10, 20, 30, 255]),
        screen_width: 0,
        screen_height: 0,
        version: String::new(),
        board: String::new(),
        built: String::new(),
        hello_body: String::new(),
        update_version: String::new(),
        update_board: String::new(),
        update_immediate: false,
        update_package: Vec::new(),
        update_signature: Vec::new(),
        update_offer: false,
        log_upload: false,
        logs: 0,
        last_log: String::new(),
    }));
    let stop = Arc::new(AtomicBool::new(false));
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let server = {
        let world = Arc::clone(&world);
        let stop = Arc::clone(&stop);
        thread::spawn(move || serve(listener, world, stop))
    };

    let mut cfg = test_config(&dir.path, port);
    cfg.logo_hold = Duration::from_secs(1);
    let mut agent = Agent::start(cfg).unwrap();
    let playback = Playback::load(&dir.path.join(PLAYBACK_FILE))
        .unwrap()
        .unwrap();
    match playback.screen {
        Screen::Brand => {}
        other => panic!("start zeigt das logo, bekommen {other:?}"),
    }
    agent.tick().unwrap();
    let playback = Playback::load(&dir.path.join(PLAYBACK_FILE))
        .unwrap()
        .unwrap();
    match playback.screen {
        Screen::Brand => {}
        other => panic!("während der haltezeit bleibt das logo, bekommen {other:?}"),
    }
    thread::sleep(Duration::from_millis(1100));
    agent.tick().unwrap();
    let playback = Playback::load(&dir.path.join(PLAYBACK_FILE))
        .unwrap()
        .unwrap();
    match playback.screen {
        Screen::Code { .. } => {}
        other => panic!("nach der haltezeit kommt der code, bekommen {other:?}"),
    }
    stop.store(true, Ordering::SeqCst);
    server.join().unwrap();
}

#[test]
fn uploads_the_log_when_errors_are_enabled() {
    let dir = temp_dir();
    Identity::new(DEVICE_ID, SECRET)
        .unwrap()
        .save(&dir.path.join("device.json"))
        .unwrap();
    let journal = dir.path.join("journal.txt");
    std::fs::write(&journal, "screeno-player: bild media/a.png fehlt\n").unwrap();

    let world = Arc::new(Mutex::new(World {
        announced: true,
        paired: true,
        hellos: 0,
        syncs: 0,
        medias: 0,
        png: png_bytes([10, 20, 30, 255]),
        screen_width: 0,
        screen_height: 0,
        version: String::new(),
        board: String::new(),
        built: String::new(),
        hello_body: String::new(),
        update_version: String::new(),
        update_board: String::new(),
        update_immediate: false,
        update_package: Vec::new(),
        update_signature: Vec::new(),
        update_offer: false,
        log_upload: false,
        logs: 0,
        last_log: String::new(),
    }));
    let stop = Arc::new(AtomicBool::new(false));
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let server = {
        let world = Arc::clone(&world);
        let stop = Arc::clone(&stop);
        thread::spawn(move || serve(listener, world, stop))
    };

    let mut cfg = test_config(&dir.path, port);
    cfg.journal_file = journal;
    let mut agent = Agent::start(cfg).unwrap();
    agent.tick().unwrap();
    assert_eq!(world.lock().unwrap().logs, 0);

    world.lock().unwrap().log_upload = true;
    agent.tick().unwrap();
    {
        let seen = world.lock().unwrap();
        assert_eq!(seen.logs, 1);
        assert!(seen.last_log.contains("bild media/a.png fehlt"), "{}", seen.last_log);
    }

    agent.tick().unwrap();
    assert_eq!(world.lock().unwrap().logs, 1);

    stop.store(true, Ordering::SeqCst);
    server.join().unwrap();
}

#[test]
fn an_unreachable_server_does_not_replace_playback() {
    let dir = temp_dir();
    Identity::new(DEVICE_ID, SECRET)
        .unwrap()
        .save(&dir.path.join("device.json"))
        .unwrap();
    let playback = Playback::brand(0);
    Playback::store(&dir.path.join(PLAYBACK_FILE), &playback).unwrap();
    let before = std::fs::read(dir.path.join(PLAYBACK_FILE)).unwrap();

    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    drop(listener);

    let mut agent = Agent::start(test_config(&dir.path, port)).unwrap();
    assert!(agent.tick().is_err());
    assert_eq!(std::fs::read(dir.path.join(PLAYBACK_FILE)).unwrap(), before);
}

fn test_config(data: &Path, port: u16) -> Config {
    Config {
        server: format!("http://127.0.0.1:{port}"),
        data: data.to_path_buf(),
        unpaired_every: Duration::ZERO,
        paired_every: Duration::ZERO,
        ready_every: Duration::ZERO,
        timeout: Duration::from_secs(2),
        logo_hold: Duration::ZERO,
        build_env: data.join("build.env"),
        boot: data.join("boot"),
        update_key: data.join("update.pub"),
        cmdline: data.join("cmdline"),
        slot_a: data.join("slot-a"),
        slot_b: data.join("slot-b"),
        reboot: false,
        image_bytes: 0,
        openssl: PathBuf::from("openssl"),
        journalctl: PathBuf::from("journalctl-fehlt"),
        journal_file: PathBuf::new(),
    }
}

fn temp_dir() -> Temp {
    static N: AtomicU64 = AtomicU64::new(0);
    let path = std::env::temp_dir().join(format!(
        "screeno-agent-{}-{}",
        std::process::id(),
        N.fetch_add(1, Ordering::Relaxed)
    ));
    std::fs::create_dir_all(&path).unwrap();
    Temp { path }
}

fn serve(listener: TcpListener, world: Arc<Mutex<World>>, stop: Arc<AtomicBool>) {
    listener.set_nonblocking(true).unwrap();
    while !stop.load(Ordering::SeqCst) {
        match listener.accept() {
            Ok((stream, _)) => {
                let _ = stream.set_nonblocking(false);
                let _ = handle(stream, &world);
            }
            Err(err) if err.kind() == std::io::ErrorKind::WouldBlock => {
                thread::sleep(Duration::from_millis(5));
            }
            Err(_) => break,
        }
    }
}

#[test]
fn reports_release_and_when_it_was_built() {
    let dir = temp_dir();
    Identity::new(DEVICE_ID, SECRET)
        .unwrap()
        .save(&dir.path.join("device.json"))
        .unwrap();
    std::fs::write(
        dir.path.join("build.env"),
        "RELEASE=1.0\nGIT=abcdef123456\nBUILT=2026-12-15T20:15:03+01:00\nBOARD=pi5\n",
    )
    .unwrap();

    let world = Arc::new(Mutex::new(World {
        announced: false,
        paired: false,
        hellos: 0,
        syncs: 0,
        medias: 0,
        png: Vec::new(),
        screen_width: 0,
        screen_height: 0,
        version: String::new(),
        board: String::new(),
        built: String::new(),
        hello_body: String::new(),
        update_version: String::new(),
        update_board: String::new(),
        update_immediate: false,
        update_package: Vec::new(),
        update_signature: Vec::new(),
        update_offer: false,
        log_upload: false,
        logs: 0,
        last_log: String::new(),
    }));
    let stop = Arc::new(AtomicBool::new(false));
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let server = {
        let world = Arc::clone(&world);
        let stop = Arc::clone(&stop);
        thread::spawn(move || serve(listener, world, stop))
    };

    let mut agent = Agent::start(test_config(&dir.path, port)).unwrap();
    agent.tick().unwrap();
    stop.store(true, Ordering::SeqCst);
    server.join().unwrap();

    let seen = world.lock().unwrap();
    assert_eq!(seen.version, "1.0");
    assert_eq!(seen.board, "pi5");
    assert_eq!(seen.built, "2026-12-15T20:15:03+01:00");
    assert!(seen.hello_body.contains(r#""version":"1.0""#));
    assert!(seen.hello_body.contains(r#""board":"pi5""#));
    assert!(seen
        .hello_body
        .contains(r#""built":"2026-12-15T20:15:03+01:00""#));
    assert!(!seen.hello_body.contains("abcdef123456"));
}

#[test]
fn installs_a_signed_update_and_keeps_the_new_slot() {
    let openssl = openssl_bin();

    let dir = temp_dir();
    Identity::new(DEVICE_ID, SECRET)
        .unwrap()
        .save(&dir.path.join("device.json"))
        .unwrap();
    let boot = dir.path.join("boot");
    std::fs::create_dir_all(&boot).unwrap();
    std::fs::write(
        boot.join("cmdline.txt"),
        "root=PARTUUID=5cee0001-02 quiet\n",
    )
    .unwrap();
    std::fs::write(boot.join("config.txt"), "disable_splash=1\n").unwrap();
    std::fs::write(boot.join("screeno.slot"), "A\n").unwrap();
    std::fs::write(
        dir.path.join("cmdline"),
        "root=PARTUUID=5cee0001-02 quiet\n",
    )
    .unwrap();
    std::fs::write(
        dir.path.join("build.env"),
        "RELEASE=1.0\nGIT=abcdef123456\nBUILT=2026-12-15T20:15:03+01:00\nBOARD=pi5\n",
    )
    .unwrap();

    let raw = b"system-image-1.1";
    let package = zstd::bulk::compress(raw, 3).unwrap();
    let signature = sign_package(&openssl, &dir.path, &package);

    let world = Arc::new(Mutex::new(World {
        announced: false,
        paired: true,
        hellos: 0,
        syncs: 0,
        medias: 0,
        png: Vec::new(),
        screen_width: 0,
        screen_height: 0,
        version: String::new(),
        board: String::new(),
        built: String::new(),
        hello_body: String::new(),
        update_version: "1.1".into(),
        update_board: "pi5".into(),
        update_immediate: true,
        update_package: package,
        update_signature: signature,
        update_offer: true,
        log_upload: false,
        logs: 0,
        last_log: String::new(),
    }));
    let stop = Arc::new(AtomicBool::new(false));
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let server = {
        let world = Arc::clone(&world);
        let stop = Arc::clone(&stop);
        thread::spawn(move || serve(listener, world, stop))
    };

    let mut cfg = test_config(&dir.path, port);
    cfg.image_bytes = raw.len() as u64;
    cfg.openssl = openssl;
    let mut agent = Agent::start(cfg).unwrap();
    agent.tick().unwrap();

    assert_eq!(std::fs::read(dir.path.join("slot-b")).unwrap(), raw);
    let cmdline = std::fs::read_to_string(boot.join("cmdline.txt")).unwrap();
    assert!(cmdline.contains("5cee0001-02"), "{cmdline}");
    let try_cmd = std::fs::read_to_string(boot.join("cmdline-try.txt")).unwrap();
    assert!(try_cmd.contains("5cee0001-03"), "{try_cmd}");
    let tryboot = std::fs::read_to_string(boot.join("tryboot.txt")).unwrap();
    assert!(tryboot.contains("cmdline=cmdline-try.txt"), "{tryboot}");
    assert!(tryboot.contains("disable_splash=1"), "{tryboot}");
    assert_eq!(
        std::fs::read_to_string(dir.path.join("reboot.action")).unwrap(),
        "tryboot"
    );
    let state = std::fs::read_to_string(dir.path.join("update.json")).unwrap();
    assert!(state.contains("trying"), "{state}");

    std::fs::write(
        dir.path.join("cmdline"),
        "root=PARTUUID=5cee0001-03 quiet\n",
    )
    .unwrap();
    std::fs::write(
        dir.path.join("build.env"),
        "RELEASE=1.1\nGIT=123456abcdef\nBUILT=2026-12-16T09:00:00+01:00\nBOARD=pi5\n",
    )
    .unwrap();
    screeno_device::note_player(&dir.path);
    agent.tick().unwrap();

    let cmdline = std::fs::read_to_string(boot.join("cmdline.txt")).unwrap();
    assert!(cmdline.contains("5cee0001-03"), "{cmdline}");
    assert_eq!(
        std::fs::read_to_string(boot.join("screeno.slot"))
            .unwrap()
            .trim(),
        "B"
    );
    assert_eq!(
        std::fs::read_to_string(boot.join("screeno.release"))
            .unwrap()
            .trim(),
        "1.1"
    );
    assert!(!dir.path.join("update.json").exists());
    assert!(!std::fs::read(dir.path.join("slot-a"))
        .unwrap_or_default()
        .starts_with(raw));

    stop.store(true, Ordering::SeqCst);
    server.join().unwrap();
}

fn openssl_bin() -> PathBuf {
    if std::process::Command::new("openssl")
        .arg("version")
        .output()
        .map(|out| out.status.success())
        .unwrap_or(false)
    {
        return PathBuf::from("openssl");
    }
    let git = PathBuf::from(r"C:\Program Files\Git\usr\bin\openssl.exe");
    assert!(git.is_file(), "openssl fehlt");
    git
}

fn sign_package(openssl: &Path, dir: &Path, package: &[u8]) -> Vec<u8> {
    let pkg = dir.join("package.zst");
    std::fs::write(&pkg, package).unwrap();
    let key = dir.join("signing.pem");
    let pub_path = dir.join("update.pub");
    let sig = dir.join("package.sig");
    assert!(std::process::Command::new(openssl)
        .args([
            "genpkey",
            "-algorithm",
            "RSA",
            "-pkeyopt",
            "rsa_keygen_bits:2048",
            "-out"
        ])
        .arg(&key)
        .status()
        .unwrap()
        .success());
    assert!(std::process::Command::new(openssl)
        .args(["pkey", "-in"])
        .arg(&key)
        .args(["-pubout", "-out"])
        .arg(&pub_path)
        .status()
        .unwrap()
        .success());
    assert!(std::process::Command::new(openssl)
        .args(["dgst", "-sha256", "-sign"])
        .arg(&key)
        .arg("-out")
        .arg(&sig)
        .arg(&pkg)
        .status()
        .unwrap()
        .success());
    std::fs::read(sig).unwrap()
}

fn handle(mut stream: TcpStream, world: &Mutex<World>) -> std::io::Result<()> {
    stream.set_read_timeout(Some(Duration::from_secs(2)))?;
    let (head, body) = read_http(&mut stream)?;
    let first = head.lines().next().unwrap_or("");
    {
        let mut state = world.lock().unwrap();
        if let Some(version) = header(&head, "X-Screeno-Version") {
            state.version = version.to_string();
        }
        if let Some(board) = header(&head, "X-Screeno-Board") {
            state.board = board.to_string();
        }
        if let Some(built) = header(&head, "X-Screeno-Built") {
            state.built = built.to_string();
        }
        if first.starts_with("POST /v1/devices/hello") {
            state.hello_body = String::from_utf8_lossy(&body).to_string();
        }
    }
    if let (Some(width), Some(height)) = (
        header(&head, "X-Screen-Width"),
        header(&head, "X-Screen-Height"),
    ) {
        if let (Ok(width), Ok(height)) = (width.parse::<u32>(), height.parse::<u32>()) {
            let mut state = world.lock().unwrap();
            state.screen_width = width;
            state.screen_height = height;
        }
    }
    if first.starts_with("POST /v1/devices/hello") {
        world.lock().unwrap().hellos += 1;
        world.lock().unwrap().announced = true;
        return respond(&mut stream, 200, "application/json", &unpaired_json());
    }
    if first.starts_with("GET /v1/sync") {
        if header(&head, "X-Device-Id") != Some(DEVICE_ID) {
            return respond(
                &mut stream,
                401,
                "application/json",
                br#"{"error":"Anmeldung fehlgeschlagen"}"#,
            );
        }
        let mut state = world.lock().unwrap();
        state.syncs += 1;
        if !state.announced {
            return respond(
                &mut stream,
                401,
                "application/json",
                br#"{"error":"Anmeldung fehlgeschlagen"}"#,
            );
        }
        let body = if state.paired {
            paired_json(&state)
        } else {
            unpaired_json()
        };
        drop(state);
        return respond(&mut stream, 200, "application/json", &body);
    }
    if let Some(path) = first.strip_prefix("GET /v1/updates/") {
        if header(&head, "X-Device-Id") != Some(DEVICE_ID) {
            return respond(
                &mut stream,
                401,
                "application/json",
                br#"{"error":"Anmeldung fehlgeschlagen"}"#,
            );
        }
        let path = path.split_whitespace().next().unwrap_or("");
        let mut state = world.lock().unwrap();
        let body = if path.ends_with("/signature") {
            state.update_signature.clone()
        } else {
            let body = state.update_package.clone();
            state.update_offer = false;
            body
        };
        drop(state);
        return respond(&mut stream, 200, "application/octet-stream", &body);
    }
    if first.starts_with("POST /v1/logs") {
        if header(&head, "X-Device-Id") != Some(DEVICE_ID) {
            return respond(
                &mut stream,
                401,
                "application/json",
                br#"{"error":"Anmeldung fehlgeschlagen"}"#,
            );
        }
        let mut state = world.lock().unwrap();
        if !state.log_upload {
            return respond(
                &mut stream,
                403,
                "application/json",
                br#"{"error":"Log-Upload ist aus"}"#,
            );
        }
        state.logs += 1;
        state.last_log = String::from_utf8_lossy(&body).to_string();
        drop(state);
        return respond(&mut stream, 204, "application/json", b"");
    }
    if first.starts_with("GET /v1/media/") {
        if header(&head, "X-Device-Secret").is_none() {
            return respond(
                &mut stream,
                401,
                "application/json",
                br#"{"error":"Anmeldung fehlt"}"#,
            );
        }
        let png = world.lock().unwrap().png.clone();
        world.lock().unwrap().medias += 1;
        return respond(&mut stream, 200, "image/png", &png);
    }
    respond(&mut stream, 404, "application/json", br#"{"error":"nein"}"#)
}

fn unpaired_json() -> Vec<u8> {
    format!(
        r#"{{"paired":false,"server_time":"{SERVER_TIME}","rotation_degrees":0,"pairing_code":"050471"}}"#
    )
    .into_bytes()
}

fn paired_json(state: &World) -> Vec<u8> {
    let log_upload = if state.log_upload { "true" } else { "false" };
    if !state.update_offer && state.update_version.is_empty() {
        return format!(
            r#"{{"paired":true,"server_time":"{SERVER_TIME}","rotation_degrees":270,"loop_source":"standard","log_upload":{log_upload},"loop":[{{"duration_seconds":12,"url":"/v1/media/{MEDIA_ID}/portrait","fit":"contain"}}]}}"#
        )
        .into_bytes();
    }
    if !state.update_offer {
        return format!(
            r#"{{"paired":true,"server_time":"{SERVER_TIME}","timezone":"Europe/Berlin","rotation_degrees":0,"loop_source":"standard","log_upload":{log_upload},"loop":[]}}"#
        )
        .into_bytes();
    }
    let version = &state.update_version;
    let board = &state.update_board;
    let immediate = if state.update_immediate {
        "true"
    } else {
        "false"
    };
    format!(
        r#"{{"paired":true,"server_time":"{SERVER_TIME}","timezone":"Europe/Berlin","rotation_degrees":0,"loop_source":"standard","log_upload":{log_upload},"loop":[],"update":{{"version":"{version}","board":"{board}","url":"/v1/updates/{version}/{board}","signature_url":"/v1/updates/{version}/{board}/signature","immediate":{immediate}}}}}"#
    )
    .into_bytes()
}

fn header<'a>(head: &'a str, name: &str) -> Option<&'a str> {
    for line in head.lines() {
        if let Some((key, value)) = line.split_once(':') {
            if key.eq_ignore_ascii_case(name) {
                return Some(value.trim());
            }
        }
    }
    None
}

fn read_http(stream: &mut TcpStream) -> std::io::Result<(String, Vec<u8>)> {
    let mut buf = Vec::new();
    let mut tmp = [0u8; 1024];
    let header_end = loop {
        let n = stream.read(&mut tmp)?;
        if n == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::UnexpectedEof,
                "ende",
            ));
        }
        buf.extend_from_slice(&tmp[..n]);
        if let Some(pos) = find_header_end(&buf) {
            break pos;
        }
        if buf.len() > 65_536 {
            return Err(std::io::Error::new(std::io::ErrorKind::InvalidData, "kopf"));
        }
    };
    let head = String::from_utf8_lossy(&buf[..header_end]).to_string();
    let mut body = buf[header_end + 4..].to_vec();
    let len = content_length(&head);
    while body.len() < len {
        let n = stream.read(&mut tmp)?;
        if n == 0 {
            break;
        }
        body.extend_from_slice(&tmp[..n]);
    }
    body.truncate(len);
    Ok((head, body))
}

fn find_header_end(buf: &[u8]) -> Option<usize> {
    buf.windows(4).position(|w| w == b"\r\n\r\n")
}

fn content_length(head: &str) -> usize {
    header(head, "Content-Length")
        .and_then(|v| v.parse().ok())
        .unwrap_or(0)
}

fn respond(
    stream: &mut TcpStream,
    status: u16,
    content_type: &str,
    body: &[u8],
) -> std::io::Result<()> {
    let reason = match status {
        200 => "OK",
        401 => "Unauthorized",
        _ => "Error",
    };
    let head = format!(
        "HTTP/1.1 {status} {reason}\r\nContent-Type: {content_type}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
        body.len()
    );
    stream.write_all(head.as_bytes())?;
    stream.write_all(body)?;
    Ok(())
}

fn png_bytes(pixel: [u8; 4]) -> Vec<u8> {
    let image = image::RgbaImage::from_pixel(1, 1, image::Rgba(pixel));
    let mut bytes = Vec::new();
    image::codecs::png::PngEncoder::new(&mut bytes)
        .write_image(image.as_raw(), 1, 1, image::ExtendedColorType::Rgba8)
        .unwrap();
    bytes
}
