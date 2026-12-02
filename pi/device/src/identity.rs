//! UUID und Geheimnis entstehen beim ersten Start und bleiben auf der Datenpartition.
//! Eine beschädigte Datei wird nicht durch eine neue Identität ersetzt.

use std::fs;
use std::path::Path;

use serde::{Deserialize, Serialize};

use crate::totp::canonical_secret;

pub struct Identity {
    pub id: String,
    pub secret_b32: String,
    pub secret: Vec<u8>,
}

#[derive(Serialize, Deserialize)]
struct FileBody {
    id: String,
    secret: String,
}

impl Identity {
    pub fn new(id: &str, secret: &[u8]) -> Result<Self, String> {
        let id = normalize_id(id)?;
        if !(16..=64).contains(&secret.len()) {
            return Err("Geheimnis ungültig".into());
        }
        let secret_b32 = data_encoding::BASE32_NOPAD.encode(secret);
        Ok(Self {
            id,
            secret_b32,
            secret: secret.to_vec(),
        })
    }

    pub fn load_or_create(path: &Path) -> Result<Self, String> {
        if path.exists() {
            return Self::load(path);
        }
        let created = Self::generate()?;
        created.save(path)?;
        Ok(created)
    }

    pub fn save(&self, path: &Path) -> Result<(), String> {
        let body = FileBody {
            id: self.id.clone(),
            secret: self.secret_b32.clone(),
        };
        let mut bytes = serde_json::to_vec_pretty(&body).map_err(|e| e.to_string())?;
        bytes.push(b'\n');
        crate::atomic_write(path, &bytes).map_err(|e| e.to_string())?;
        restrict(path);
        Ok(())
    }

    fn load(path: &Path) -> Result<Self, String> {
        let bytes = fs::read(path).map_err(|e| format!("Gerätedatei: {e}"))?;
        let body: FileBody =
            serde_json::from_slice(&bytes).map_err(|e| format!("Gerätedatei: {e}"))?;
        let id = normalize_id(&body.id)?;
        let (secret_b32, secret) = canonical_secret(&body.secret)?;
        Ok(Self {
            id,
            secret_b32,
            secret,
        })
    }

    fn generate() -> Result<Self, String> {
        let id = uuid::Uuid::new_v4().to_string();
        let mut secret = [0u8; 32];
        getrandom::getrandom(&mut secret).map_err(|e| e.to_string())?;
        Self::new(&id, &secret)
    }
}

fn normalize_id(id: &str) -> Result<String, String> {
    let id = id.trim().to_ascii_lowercase();
    let parts: Vec<&str> = id.split('-').collect();
    let lens = [8, 4, 4, 4, 12];
    if parts.len() != 5 {
        return Err("Geräte-ID ist keine UUID".into());
    }
    for (part, len) in parts.iter().zip(lens) {
        if part.len() != len || !part.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Err("Geräte-ID ist keine UUID".into());
        }
    }
    Ok(id)
}

fn restrict(path: &Path) {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(path, fs::Permissions::from_mode(0o600));
    }
    #[cfg(not(unix))]
    {
        let _ = path;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    struct Temp(std::path::PathBuf);
    impl Drop for Temp {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }

    fn temp() -> Temp {
        let path = std::env::temp_dir().join(format!("screeno-id-{}", uuid::Uuid::new_v4()));
        fs::create_dir_all(&path).unwrap();
        Temp(path)
    }

    #[test]
    fn create_once_and_reload_the_same_identity() {
        let dir = temp();
        let path = dir.0.join("device.json");
        let first = Identity::load_or_create(&path).unwrap();
        let second = Identity::load_or_create(&path).unwrap();
        assert_eq!(first.id, second.id);
        assert_eq!(first.secret, second.secret);
        assert!(path.is_file());
    }

    #[test]
    fn a_broken_file_is_not_replaced() {
        let dir = temp();
        let path = dir.0.join("device.json");
        fs::write(&path, b"{").unwrap();
        assert!(Identity::load_or_create(&path).is_err());
        assert_eq!(fs::read(&path).unwrap(), b"{");
    }

    #[test]
    fn roundtrip_known_secret() {
        let dir = temp();
        let path = dir.0.join("device.json");
        let ident = Identity::new(
            "11111111-1111-4111-8111-111111111111",
            b"12345678901234567890",
        )
        .unwrap();
        ident.save(&path).unwrap();
        let loaded = Identity::load_or_create(&path).unwrap();
        assert_eq!(loaded.secret, b"12345678901234567890");
        assert_eq!(loaded.secret_b32, "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ");
    }
}
