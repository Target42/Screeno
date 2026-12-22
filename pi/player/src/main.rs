//! Player auf dem Gerät.
//!
//! Er liest `playback.json` und zeigt Bilder und stumme Videos. Auf dem Pi schreibt er
//! in den Framebuffer, in der Größe, die der Bildschirm anbietet. Auf einem
//! Entwicklungsrechner öffnet er ein Fenster.

mod alive;
mod fb;
mod film;
#[cfg(target_os = "linux")]
mod plane;
mod show;
#[cfg(feature = "window")]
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
        "window" => present_window(data, false),
        "fullscreen" => present_window(data, true),
        "fb" | "framebuffer" => fb::run(data),
        "auto" => auto(data),
        other => Err(format!(
            "unbekannte ausgabe {other}. Möglich sind auto, window, fullscreen und fb"
        )),
    }
}

fn present_window(data: &std::path::Path, fullscreen: bool) -> Result<(), String> {
    #[cfg(feature = "window")]
    {
        return window::run(data, fullscreen);
    }
    #[cfg(not(feature = "window"))]
    {
        let _ = (data, fullscreen);
        Err("Fenster gibt es nur auf dem Entwicklungsrechner".into())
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
    present_window(data, false)
}

fn env_or(key: &str, fallback: &str) -> String {
    match std::env::var(key) {
        Ok(value) if !value.trim().is_empty() => value,
        _ => fallback.to_string(),
    }
}
