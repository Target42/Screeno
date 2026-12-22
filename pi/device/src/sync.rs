//! Die Abfrage `GET /v1/sync`. Der Server hat „Wie Vortag“ schon aufgelöst.
//! Der Pi lädt die genannten Fassungen und entscheidet, was davon auf die Platte darf.
//! Welche Schleife gilt, wählt der Player nach der Geräteuhr.

use serde::Deserialize;

/// `Next` sagt, ob `playback.json` ersetzt wird oder der letzte Stand stehen bleibt.
#[derive(Debug, PartialEq, Eq)]
pub enum Next {
    Replace(Kind),
    Keep,
}

#[derive(Debug, PartialEq, Eq)]
pub enum Kind {
    Code,
    Brand,
    Slides,
}

#[derive(Debug, Deserialize)]
pub struct SyncBody {
    pub paired: bool,
    pub server_time: String,
    #[serde(default)]
    pub rotation_degrees: i32,
    #[serde(default)]
    pub timezone: String,
    #[serde(default)]
    pub pairing_code: String,
    #[serde(default)]
    pub loop_source: String,
    #[serde(default, rename = "loop")]
    pub items: Vec<SyncItem>,
    #[serde(default)]
    pub schedule: Option<SyncSchedule>,
    #[serde(default)]
    pub update: Option<SyncUpdate>,
    #[serde(default)]
    pub margin: Option<SyncMargin>,
    #[serde(default)]
    pub log_upload: bool,
}

/// Angebot aus `GET /v1/sync`. Der Agent lädt Paket und Signatur selbst.
#[derive(Clone, Debug, Deserialize)]
pub struct SyncUpdate {
    #[serde(default)]
    pub version: String,
    #[serde(default)]
    pub board: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub signature_url: String,
    #[serde(default)]
    pub immediate: bool,
}

#[derive(Debug, Deserialize)]
pub struct SyncSchedule {
    #[serde(default, rename = "loop")]
    pub standard: Vec<SyncItem>,
    #[serde(default)]
    pub days: Vec<SyncDay>,
    #[serde(default)]
    pub periods: Vec<SyncPeriod>,
}

#[derive(Debug, Deserialize)]
pub struct SyncDay {
    #[serde(default)]
    pub weekday: String,
    #[serde(default, rename = "loop")]
    pub items: Vec<SyncItem>,
    #[serde(default)]
    pub windows: Vec<SyncWindow>,
}

#[derive(Debug, Deserialize)]
pub struct SyncWindow {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub start: String,
    #[serde(default)]
    pub end: String,
    #[serde(default, rename = "loop")]
    pub items: Vec<SyncItem>,
}

#[derive(Debug, Deserialize)]
pub struct SyncPeriod {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub start: String,
    #[serde(default)]
    pub end: String,
    #[serde(default, rename = "loop")]
    pub standard: Vec<SyncItem>,
    #[serde(default)]
    pub days: Vec<SyncDay>,
}

#[derive(Debug, Deserialize)]
pub struct SyncItem {
    #[serde(default)]
    pub duration_seconds: u32,
    #[serde(default)]
    pub duration_ms: u32,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub fit: String,
    #[serde(default)]
    pub source_width: u32,
    #[serde(default)]
    pub source_height: u32,
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct SyncMargin {
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub color: String,
}

/// `next_screen` lässt eine laufende Schleife stehen, wenn die neue zwar ankommt,
/// aber keines ihrer Bilder da ist. Ein leerer Plan und ein ungepaartes Gerät ersetzen sie.
pub fn next_screen(paired: bool, announced: usize, ready: usize, showing_loop: bool) -> Next {
    if !paired {
        return Next::Replace(Kind::Code);
    }
    if announced == 0 || (ready == 0 && !showing_loop) {
        return Next::Replace(Kind::Brand);
    }
    if ready == 0 {
        return Next::Keep;
    }
    Next::Replace(Kind::Slides)
}

/// `media_stem` akzeptiert nur die Fassungsadresse, die der Server in `url` setzt.
pub fn media_stem(url: &str) -> Option<String> {
    let rest = url.strip_prefix("/v1/media/")?;
    if rest.contains('?') || rest.contains('#') {
        return None;
    }
    let (id, variant) = rest.split_once('/')?;
    if variant != "landscape" && variant != "portrait" {
        return None;
    }
    if id.len() != 32 || !id.bytes().all(|b| b.is_ascii_hexdigit()) {
        return None;
    }
    Some(format!("{}-{variant}", id.to_ascii_lowercase()))
}

pub fn rotation_of(degrees: i32) -> i32 {
    match degrees {
        90 => 90,
        180 => 180,
        270 => 270,
        _ => 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn screen_decision() {
        assert_eq!(next_screen(false, 0, 0, false), Next::Replace(Kind::Code));
        assert_eq!(next_screen(true, 0, 0, true), Next::Replace(Kind::Brand));
        assert_eq!(next_screen(true, 2, 1, false), Next::Replace(Kind::Slides));
        assert_eq!(next_screen(true, 2, 0, true), Next::Keep);
        assert_eq!(next_screen(true, 2, 0, false), Next::Replace(Kind::Brand));
    }

    #[test]
    fn media_address_is_only_the_rendition_path() {
        let id = "0123456789ABCDEF0123456789ABCDEF";
        assert_eq!(
            media_stem(&format!("/v1/media/{id}/landscape")).as_deref(),
            Some("0123456789abcdef0123456789abcdef-landscape")
        );
        assert!(media_stem(&format!("/v1/media/{id}/portrait")).is_some());
        assert!(media_stem("/v1/media/../landscape").is_none());
        assert!(media_stem(
            "https://example.test/v1/media/0123456789abcdef0123456789abcdef/landscape"
        )
        .is_none());
        assert!(media_stem("/v1/media/0123456789abcdef0123456789abcdef/landscape/extra").is_none());
    }

    #[test]
    fn parses_a_sync_payload() {
        let body = r#"{
            "paired": true,
            "server_time": "2026-11-26T12:00:00Z",
            "orientation": "portrait",
            "rotation_degrees": 270,
            "bottom_edge": "right",
            "timezone": "Europe/Berlin",
            "loop_source": "window",
            "window_id": "abc",
            "group_id": "def",
            "loop": [{
                "position": 0,
                "media_id": "0123456789abcdef0123456789abcdef",
                "duration_seconds": 15,
                "landscape_url": "/v1/media/0123456789abcdef0123456789abcdef/landscape",
                "portrait_url": null,
                "url": "/v1/media/0123456789abcdef0123456789abcdef/portrait",
                "fit": "exact"
            }]
        }"#;
        let sync: SyncBody = serde_json::from_str(body).unwrap();
        assert!(sync.paired);
        assert_eq!(sync.rotation_degrees, 270);
        assert_eq!(sync.loop_source, "window");
        assert_eq!(sync.items.len(), 1);
        assert_eq!(sync.items[0].duration_seconds, 15);
        assert_eq!(sync.items[0].fit, "exact");
    }
}
