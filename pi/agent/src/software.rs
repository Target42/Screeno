//! Stand aus `/usr/share/screeno/build.env`.
//!
//! `RELEASE` ist die Nummer, `BUILT` der Zeitpunkt dieses Commits.
//! Die Git-Kennung bleibt die Marke für den Stick und geht nicht an den Server.

use std::fs;
use std::path::Path;

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Software {
    pub release: String,
    pub board: String,
    pub built: String,
}

impl Software {
    pub fn load(path: &Path) -> Self {
        let Ok(text) = fs::read_to_string(path) else {
            return Self::default();
        };
        parse(&text)
    }

    /// `1.0 vom 15.12.2026 20:15`, oder nur die Nummer, wenn der Zeitpunkt fehlt.
    pub fn line(&self) -> Option<String> {
        if self.release.is_empty() {
            return None;
        }
        match clock(&self.built) {
            Some(when) => Some(format!("{} vom {when}", self.release)),
            None => Some(self.release.clone()),
        }
    }
}

fn parse(text: &str) -> Software {
    let mut software = Software::default();
    for line in text.lines() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let Some((key, value)) = line.split_once('=') else {
            continue;
        };
        let value = value.trim();
        match key.trim() {
            "RELEASE" if release_ok(value) => software.release = value.to_string(),
            "BOARD" if value == "pi4" || value == "pi5" => software.board = value.to_string(),
            "BUILT" if built_ok(value) => software.built = value.to_string(),
            _ => {}
        }
    }
    software
}

fn release_ok(value: &str) -> bool {
    if value.is_empty() || value.len() > 14 {
        return false;
    }
    let parts: Vec<&str> = value.split('.').collect();
    if parts.is_empty() || parts.len() > 3 {
        return false;
    }
    parts.iter().all(|part| {
        if part.is_empty() || part.len() > 4 || (part.len() > 1 && part.starts_with('0')) {
            return false;
        }
        part.bytes().all(|c| c.is_ascii_digit())
    })
}

/// `2026-12-15T20:15:03Z` oder `2026-12-15T20:15:03+01:00`.
fn built_ok(value: &str) -> bool {
    let b = value.as_bytes();
    if b.len() != 20 && b.len() != 25 {
        return false;
    }
    if b[4] != b'-' || b[7] != b'-' || b[10] != b'T' || b[13] != b':' || b[16] != b':' {
        return false;
    }
    if !digits(&b[0..4])
        || !digits(&b[5..7])
        || !digits(&b[8..10])
        || !digits(&b[11..13])
        || !digits(&b[14..16])
        || !digits(&b[17..19])
    {
        return false;
    }
    match b.len() {
        20 => b[19] == b'Z',
        25 => {
            (b[19] == b'+' || b[19] == b'-')
                && b[22] == b':'
                && digits(&b[20..22])
                && digits(&b[23..25])
        }
        _ => false,
    }
}

fn digits(bytes: &[u8]) -> bool {
    bytes.iter().all(u8::is_ascii_digit)
}

/// Dieselbe Uhr wie auf dem Stick: die Ziffern aus dem Zeitpunkt, ohne Umrechnung.
fn clock(value: &str) -> Option<String> {
    if !built_ok(value) {
        return None;
    }
    let b = value.as_bytes();
    Some(format!(
        "{}.{}.{} {}:{}",
        std::str::from_utf8(&b[8..10]).ok()?,
        std::str::from_utf8(&b[5..7]).ok()?,
        std::str::from_utf8(&b[0..4]).ok()?,
        std::str::from_utf8(&b[11..13]).ok()?,
        std::str::from_utf8(&b[14..16]).ok()?,
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_release_board_and_time() {
        let software = parse(
            "RELEASE=1.0\nGIT=abcdef123456\nBUILT=2026-12-15T20:15:03+01:00\nBOARD=pi4\n",
        );
        assert_eq!(software.release, "1.0");
        assert_eq!(software.board, "pi4");
        assert_eq!(software.built, "2026-12-15T20:15:03+01:00");
        assert_eq!(software.line().as_deref(), Some("1.0 vom 15.12.2026 20:15"));
    }

    #[test]
    fn ignores_a_git_hash_as_release() {
        let software = parse("RELEASE=abcdef123456\nBOARD=pi9\nBUILT=gestern\n");
        assert_eq!(software, Software::default());
    }
}
