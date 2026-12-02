//! Sechsstelliger Kopplungscode, dieselbe Rechnung wie `server/internal/totp`.
//!
//! HMAC-SHA1 über den 8-Byte-Zähler (Unixzeit geteilt durch 30, Big Endian),
//! dynamische Kürzung nach RFC 4226, sechs Dezimalstellen. Das Geheimnis auf der
//! Leitung ist Base32 nach RFC 4648, ohne Pflicht zum Padding.

use std::time::{SystemTime, UNIX_EPOCH};

use hmac::{Hmac, Mac};
use sha1::Sha1;

const STEP: u64 = 30;
const DIGITS: usize = 6;

type HmacSha1 = Hmac<Sha1>;

/// `canonical_secret` normalisiert Base32 und liefert die Rohbytes für HMAC.
/// Akzeptiert werden 16 bis 64 Byte, Groß- und Kleinschreibung, mit oder ohne Padding.
pub fn canonical_secret(input: &str) -> Result<(String, Vec<u8>), String> {
    let trimmed = input.trim().trim_end_matches('=').to_ascii_uppercase();
    if trimmed.is_empty()
        || !trimmed
            .bytes()
            .all(|b| matches!(b, b'A'..=b'Z' | b'2'..=b'7'))
    {
        return Err("Geheimnis ungültig".into());
    }
    let raw = data_encoding::BASE32_NOPAD
        .decode(trimmed.as_bytes())
        .map_err(|_| "Geheimnis ungültig".to_string())?;
    if !(16..=64).contains(&raw.len()) {
        return Err("Geheimnis ungültig".into());
    }
    Ok((data_encoding::BASE32_NOPAD.encode(&raw), raw))
}

/// `code` ist der Code des Zeitfensters, in dem `now` liegt.
pub fn code(secret: &[u8], now: SystemTime) -> String {
    let secs = now
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    hotp(secret, secs / STEP, DIGITS)
}

fn hotp(secret: &[u8], counter: u64, digits: usize) -> String {
    // HMAC-SHA1 nimmt jede Schlüssellänge. Ein Fehler hieße einen anderen Algorithmus.
    let mut mac = HmacSha1::new_from_slice(secret).expect("hmac-sha1");
    mac.update(&counter.to_be_bytes());
    let sum = mac.finalize().into_bytes();
    let off = (sum[sum.len() - 1] & 0x0f) as usize;
    let bin = u32::from_be_bytes([sum[off] & 0x7f, sum[off + 1], sum[off + 2], sum[off + 3]]);
    let mut modulo = 1u32;
    for _ in 0..digits {
        modulo *= 10;
    }
    format!("{value:0width$}", value = bin % modulo, width = digits)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    const SECRET: &[u8] = b"12345678901234567890";

    #[test]
    fn rfc6238_six_digits() {
        let cases = [
            (59, "287082"),
            (1_111_111_109, "081804"),
            (1_111_111_111, "050471"),
            (1_234_567_890, "005924"),
            (2_000_000_000, "279037"),
            (20_000_000_000, "353130"),
        ];
        for (secs, want) in cases {
            let now = UNIX_EPOCH + Duration::from_secs(secs);
            assert_eq!(code(SECRET, now), want, "t={secs}");
        }
    }

    #[test]
    fn canonical_secret_accepts_padding_and_case() {
        let (canon, raw) = canonical_secret("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ").unwrap();
        assert_eq!(raw, SECRET);
        let padded = format!("{canon}====");
        let (again, raw_again) = canonical_secret(&padded.to_ascii_lowercase()).unwrap();
        assert_eq!(again, canon);
        assert_eq!(raw_again, SECRET);
        assert!(canonical_secret("kurz").is_err());
        assert!(canonical_secret("!!!!!!!!").is_err());
    }
}
