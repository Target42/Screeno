//! Gemeldete Bildgröße. Der Player schreibt sie, der Agent schickt sie an den Server.
//! Die Ausrichtung hängt nicht an diesen Pixeln.

use std::path::Path;

use serde::{Deserialize, Serialize};

use crate::playback::atomic_write;

pub const SCREEN_FILE: &str = "screen.json";

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct ScreenSize {
    pub width: u32,
    pub height: u32,
}

impl ScreenSize {
    pub fn new(width: u32, height: u32) -> Option<Self> {
        if width == 0 || height == 0 || width > 8192 || height > 8192 {
            return None;
        }
        Some(Self { width, height })
    }

    pub fn load(path: &Path) -> Result<Option<Self>, String> {
        let bytes = match std::fs::read(path) {
            Ok(bytes) => bytes,
            Err(err) if err.kind() == std::io::ErrorKind::NotFound => return Ok(None),
            Err(err) => return Err(err.to_string()),
        };
        if bytes.iter().all(u8::is_ascii_whitespace) {
            return Ok(None);
        }
        let size: Self = serde_json::from_slice(&bytes).map_err(|err| err.to_string())?;
        Ok(Self::new(size.width, size.height))
    }

    pub fn store(path: &Path, size: Self) -> Result<(), String> {
        let Some(size) = Self::new(size.width, size.height) else {
            return Err("Bildgröße liegt außerhalb".into());
        };
        let mut bytes = serde_json::to_vec(&size).map_err(|err| err.to_string())?;
        bytes.push(b'\n');
        atomic_write(path, &bytes).map_err(|err| err.to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_panel_size_roundtrips_and_rejects_empty() {
        let dir = std::env::temp_dir().join(format!("screeno-size-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join(SCREEN_FILE);
        assert!(ScreenSize::load(&path).unwrap().is_none());
        let size = ScreenSize::new(1080, 1920).unwrap();
        ScreenSize::store(&path, size).unwrap();
        assert_eq!(ScreenSize::load(&path).unwrap(), Some(size));
        assert!(ScreenSize::new(0, 1080).is_none());
        assert!(ScreenSize::new(8193, 10).is_none());
        let _ = std::fs::remove_dir_all(dir);
    }
}
