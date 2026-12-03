//! `playback.json` ist die Übergabe vom Agenten an den Player.
//! Geschrieben wird über eine temporäre Datei, damit der Player nie ein halbes Dokument liest.

use std::fs::{self, File, OpenOptions};
use std::io::{self, Write};
use std::path::Path;

use serde::{Deserialize, Serialize};

use crate::frame::Fit;

pub const DEVICE_FILE: &str = "device.json";
pub const PLAYBACK_FILE: &str = "playback.json";

/// Name des Einrichtungswlans, so wie das Display ihn zeigt.
pub const SETUP_NOTICE: &str = "WLAN Screeno";
/// Kurzer WPS-Hinweis. Die Seite sagt dazu die zwei Minuten und die Taste am Router.
pub const WPS_NOTICE: &str = "WPS am Router";

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Playback {
    pub rotation_degrees: i32,
    pub screen: Screen,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum Screen {
    Wait,
    Code { code: String },
    Brand,
    Notice { text: String },
    Loop { items: Vec<Slide> },
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Slide {
    pub path: String,
    #[serde(default)]
    pub duration_seconds: u32,
    #[serde(default)]
    pub fit: Fit,
}

impl Playback {
    pub fn wait(rotation: i32) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Wait,
        }
    }

    pub fn code(rotation: i32, code: String) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Code { code },
        }
    }

    pub fn brand(rotation: i32) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Brand,
        }
    }

    pub fn notice(rotation: i32, text: impl Into<String>) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Notice {
                text: text.into(),
            },
        }
    }

    pub fn slides(rotation: i32, items: Vec<Slide>) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Loop { items },
        }
    }

    pub fn load(path: &Path) -> Result<Option<Self>, String> {
        let bytes = match fs::read(path) {
            Ok(bytes) => bytes,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(e.to_string()),
        };
        if bytes.iter().all(u8::is_ascii_whitespace) {
            return Ok(None);
        }
        serde_json::from_slice(&bytes)
            .map(Some)
            .map_err(|e| e.to_string())
    }

    /// `store` schreibt nur, wenn sich der Inhalt ändert. Der Rückgabewert sagt, ob die Datei neu ist.
    pub fn store(path: &Path, playback: &Playback) -> Result<bool, String> {
        let mut bytes = serde_json::to_vec_pretty(playback).map_err(|e| e.to_string())?;
        bytes.push(b'\n');
        if fs::read(path).ok().as_ref() == Some(&bytes) {
            return Ok(false);
        }
        atomic_write(path, &bytes).map_err(|e| e.to_string())?;
        Ok(true)
    }
}

/// Eine fehlende Dauer ist die Voreinstellung von zehn Sekunden. Länger als die
/// maximale Spotlänge hält ein Bild nicht, damit ein fehlerhafter Wert die Schleife nicht anhält.
pub fn clamp_seconds(seconds: u32) -> u32 {
    match seconds {
        0 => 10,
        n => n.min(30),
    }
}

pub fn atomic_write(path: &Path, bytes: &[u8]) -> io::Result<()> {
    let parent = match path.parent() {
        Some(parent) if !parent.as_os_str().is_empty() => parent,
        _ => Path::new("."),
    };
    fs::create_dir_all(parent)?;
    let tmp = temp_path(path);
    {
        let mut file = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .open(&tmp)?;
        file.write_all(bytes)?;
        file.sync_all()?;
    }
    replace_file(&tmp, path)?;
    let _ = File::open(parent).and_then(|dir| dir.sync_all());
    Ok(())
}

fn temp_path(path: &Path) -> std::path::PathBuf {
    let mut name = path.file_name().unwrap_or_default().to_os_string();
    name.push(".tmp");
    path.with_file_name(name)
}

fn replace_file(from: &Path, to: &Path) -> io::Result<()> {
    match fs::rename(from, to) {
        Ok(()) => Ok(()),
        Err(_) => {
            let _ = fs::remove_file(to);
            fs::rename(from, to)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn store_overwrites_and_load_roundtrips() {
        let dir = std::env::temp_dir().join(format!("screeno-pb-{}", uuid::Uuid::new_v4()));
        fs::create_dir_all(&dir).unwrap();
        let path = dir.join(PLAYBACK_FILE);
        let first = Playback::code(0, "050471".into());
        assert!(Playback::store(&path, &first).unwrap());
        assert!(!Playback::store(&path, &first).unwrap());
        let second = Playback::brand(270);
        assert!(Playback::store(&path, &second).unwrap());
        assert_eq!(Playback::load(&path).unwrap().unwrap(), second);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn clamp_uses_the_default_and_the_maximum() {
        assert_eq!(clamp_seconds(0), 10);
        assert_eq!(clamp_seconds(12), 12);
        assert_eq!(clamp_seconds(31), 30);
    }
}
