//! Player auf dem Gerät.
//!
//! Er liest `playback.json` und zeigt die Bilder stumm. Auf dem Pi schreibt er
//! in den Framebuffer, den der HDMI-Ausgang schon auf 1920×1080 stellt. Auf einem
//! Entwicklungsrechner öffnet er ein Fenster.

mod fb;
mod show;
mod window;

use std::path::PathBuf;

fn main() {
    let data = PathBuf::from(env_or("SCREENO_DATA", "data"));
    let present = env_or("SCREENO_PRESENT", "auto");
    eprintln!("screeno-player");
    eprintln!("daten {}", data.display());
    if let Err(err) = run(&data, &present) {
        eprintln!("screeno-player: {err}");
        std::process::exit(1);
    }
}

fn run(data: &std::path::Path, present: &str) -> Result<(), String> {
    match present {
        "window" => window::run(data, false),
        "fullscreen" => window::run(data, true),
        "fb" | "framebuffer" => fb::run(data),
        "auto" => auto(data),
        other => Err(format!(
            "unbekannte ausgabe {other}. Möglich sind auto, window, fullscreen und fb"
        )),
    }
}

fn auto(data: &std::path::Path) -> Result<(), String> {
    #[cfg(target_os = "linux")]
    if std::path::Path::new("/dev/fb0").exists() {
        match fb::run(data) {
            Ok(()) => return Ok(()),
            Err(err) => eprintln!("framebuffer: {err}"),
        }
    }
    window::run(data, false)
}

fn env_or(key: &str, fallback: &str) -> String {
    match std::env::var(key) {
        Ok(value) if !value.trim().is_empty() => value,
        _ => fallback.to_string(),
    }
}
