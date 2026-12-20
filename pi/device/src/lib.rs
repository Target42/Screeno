//! Lokaler Stand eines Screeno-Geräts.
//!
//! Der Agent legt die Identität an, holt die Schleife und schreibt `playback.json`.
//! Der Player liest diese Datei und baut daraus das Bild. Die Bildgröße kommt vom
//! angeschlossenen Bildschirm. Gedreht wird das Bild, nicht das Menü des Bildschirms.

mod clock;
mod font;
mod frame;
mod identity;
mod margin;
mod playback;
mod screen;
mod sync;
mod totp;

pub use clock::{parse_rfc3339, Clock};
pub use frame::{
    compose_brand, compose_image, compose_spot, compose_text, decode_image, dest_rect,
    overlay_video, Fit, Rgba, FRAME_H, FRAME_W,
};
pub use identity::Identity;
pub use margin::{content_on_screen, letterbox, paint_margin, Margin, MarginMode, Rect};
pub use playback::{
    active_at, atomic_write, clamp_seconds, note_player, Active, Plan, PlanDay, PlanPeriod,
    PlanWindow, Playback, Screen, Slide, CONNECTING_NOTICE, DEVICE_FILE, PLAYBACK_FILE,
    PLAYER_ALIVE, SETUP_NOTICE, WPS_NOTICE,
};
pub use screen::{ScreenSize, SCREEN_FILE};
pub use sync::{
    media_stem, next_screen, rotation_of, Kind, Next, SyncBody, SyncDay, SyncItem, SyncMargin,
    SyncPeriod, SyncSchedule, SyncUpdate, SyncWindow,
};
pub use totp::{canonical_secret, code};

/// So lange nach der letzten erfolgreichen Abfrage bleibt ein Kopplungscode gültig.
/// Das ist die Wartezeit des Servers: das aktuelle Zeitfenster und je ein Nachbarfenster.
pub const PAIRING_FRESH: std::time::Duration = std::time::Duration::from_secs(90);
