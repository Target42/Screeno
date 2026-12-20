//! `playback.json` ist die Übergabe vom Agenten an den Player.
//! Geschrieben wird über eine temporäre Datei, damit der Player nie ein halbes Dokument liest.

use std::fs::{self, File, OpenOptions};
use std::io::{self, Write};
use std::path::Path;
use std::time::SystemTime;

use chrono::{DateTime, Datelike, NaiveDate, TimeZone, Timelike, Utc};
use chrono_tz::Tz;
use serde::{Deserialize, Serialize};

use crate::frame::Fit;
use crate::margin::Margin;

pub const DEVICE_FILE: &str = "device.json";
pub const PLAYBACK_FILE: &str = "playback.json";
/// Der Player schreibt diese Datei, solange er ein Bild ausgibt.
pub const PLAYER_ALIVE: &str = "player.alive";

/// Name des Einrichtungswlans, so wie das Display ihn zeigt.
pub const SETUP_NOTICE: &str = "WLAN Screeno";
/// Kurzer WPS-Hinweis. Die Seite sagt dazu die zwei Minuten und die Taste am Router.
pub const WPS_NOTICE: &str = "WPS am Router";
/// Steht, solange LAN da ist und der Server noch nicht geantwortet hat.
pub const CONNECTING_NOTICE: &str = "Versuche mich zu verbinden";

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Playback {
    pub rotation_degrees: i32,
    pub screen: Screen,
    #[serde(default)]
    pub margin: Margin,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum Screen {
    Wait,
    Code { code: String },
    Brand,
    Notice { text: String },
    Loop { items: Vec<Slide> },
    Plan { plan: Plan },
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Slide {
    pub path: String,
    #[serde(default)]
    pub duration_seconds: u32,
    /// Gesetzte Millisekunden sind die Länge eines Videos und ersetzen die Sekunden.
    #[serde(default)]
    pub duration_ms: u32,
    #[serde(default)]
    pub fit: Fit,
    #[serde(default)]
    pub source_width: u32,
    #[serde(default)]
    pub source_height: u32,
}

/// Aufgelöster Wochenplan. „Wie Vortag“ ist schon eingesetzt.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Plan {
    #[serde(default)]
    pub timezone: String,
    #[serde(default, rename = "loop")]
    pub standard: Vec<Slide>,
    #[serde(default)]
    pub days: Vec<PlanDay>,
    #[serde(default)]
    pub periods: Vec<PlanPeriod>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct PlanDay {
    pub weekday: String,
    #[serde(default, rename = "loop")]
    pub items: Vec<Slide>,
    #[serde(default)]
    pub windows: Vec<PlanWindow>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct PlanWindow {
    #[serde(default)]
    pub id: String,
    pub start: String,
    pub end: String,
    #[serde(default, rename = "loop")]
    pub items: Vec<Slide>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct PlanPeriod {
    #[serde(default)]
    pub id: String,
    pub start: String,
    pub end: String,
    #[serde(default, rename = "loop")]
    pub standard: Vec<Slide>,
    #[serde(default)]
    pub days: Vec<PlanDay>,
}

/// Die Schleife, die zu diesem Zeitpunkt gilt.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Active<'a> {
    pub key: String,
    pub items: &'a [Slide],
}

impl Playback {
    pub fn wait(rotation: i32) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Wait,
            margin: Margin::default(),
        }
    }

    pub fn code(rotation: i32, code: String) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Code { code },
            margin: Margin::default(),
        }
    }

    pub fn brand(rotation: i32) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Brand,
            margin: Margin::default(),
        }
    }

    pub fn notice(rotation: i32, text: impl Into<String>) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Notice { text: text.into() },
            margin: Margin::default(),
        }
    }

    pub fn slides(rotation: i32, items: Vec<Slide>) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Loop { items },
            margin: Margin::default(),
        }
    }

    pub fn plan(rotation: i32, plan: Plan) -> Self {
        Self {
            rotation_degrees: rotation,
            screen: Screen::Plan { plan },
            margin: Margin::default(),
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

/// `active_at` wählt die Schleife nach der Geräteuhr in der Zeitzone des Plans.
/// Ein Zeitraum gilt vollständig. Liegen zwei übereinander, gewinnt der kürzere,
/// bei gleicher Länge der mit dem späteren Anfang.
pub fn active_at(plan: &Plan, now: SystemTime) -> Active<'_> {
    let utc = DateTime::<Utc>::from(now);
    let local = zone(&plan.timezone).from_utc_datetime(&utc.naive_utc());
    let date = local.date_naive();
    let minute = local.hour() * 60 + local.minute();
    let weekday = weekday_name(local.weekday());
    if let Some(period) = pick_period(&plan.periods, date) {
        let key = format!("period:{}", period.id);
        return slides_of(&key, &period.standard, &period.days, weekday, minute);
    }
    slides_of("week", &plan.standard, &plan.days, weekday, minute)
}

fn slides_of<'a>(
    scope: &str,
    standard: &'a [Slide],
    days: &'a [PlanDay],
    weekday: &str,
    minute: u32,
) -> Active<'a> {
    let Some(day) = days.iter().find(|day| day.weekday == weekday) else {
        return Active {
            key: format!("{scope}:standard"),
            items: standard,
        };
    };
    for window in &day.windows {
        let Some(start) = clock(&window.start) else {
            continue;
        };
        let Some(end) = clock(&window.end) else {
            continue;
        };
        if minute >= start && minute < end {
            return Active {
                key: format!("{scope}:{weekday}:{}", window.id),
                items: &window.items,
            };
        }
    }
    Active {
        key: format!("{scope}:{weekday}"),
        items: &day.items,
    }
}

fn pick_period(periods: &[PlanPeriod], date: NaiveDate) -> Option<&PlanPeriod> {
    let mut best: Option<&PlanPeriod> = None;
    for period in periods {
        let (Some(start), Some(end)) = (date_of(&period.start), date_of(&period.end)) else {
            continue;
        };
        if date < start || date > end {
            continue;
        }
        best = Some(match best {
            None => period,
            Some(current) if period_before(period, current, start, end) => period,
            Some(current) => current,
        });
    }
    best
}

fn period_before(
    next: &PlanPeriod,
    current: &PlanPeriod,
    next_start: NaiveDate,
    next_end: NaiveDate,
) -> bool {
    let Some(cur_start) = date_of(&current.start) else {
        return true;
    };
    let Some(cur_end) = date_of(&current.end) else {
        return true;
    };
    let next_len = next_end.signed_duration_since(next_start).num_days();
    let cur_len = cur_end.signed_duration_since(cur_start).num_days();
    if next_len != cur_len {
        return next_len < cur_len;
    }
    if next_start != cur_start {
        return next_start > cur_start;
    }
    next.id < current.id
}

fn zone(name: &str) -> Tz {
    name.parse().unwrap_or(chrono_tz::Europe::Berlin)
}

fn weekday_name(day: chrono::Weekday) -> &'static str {
    match day {
        chrono::Weekday::Mon => "mon",
        chrono::Weekday::Tue => "tue",
        chrono::Weekday::Wed => "wed",
        chrono::Weekday::Thu => "thu",
        chrono::Weekday::Fri => "fri",
        chrono::Weekday::Sat => "sat",
        chrono::Weekday::Sun => "sun",
    }
}

fn clock(value: &str) -> Option<u32> {
    let (hour, minute) = value.split_once(':')?;
    let hour: u32 = hour.parse().ok()?;
    let minute: u32 = minute.parse().ok()?;
    if hour > 24 || minute > 59 || (hour == 24 && minute != 0) {
        return None;
    }
    Some(hour * 60 + minute)
}

fn date_of(value: &str) -> Option<NaiveDate> {
    NaiveDate::parse_from_str(value, "%Y-%m-%d").ok()
}

/// Eine fehlende Dauer ist die Voreinstellung von zehn Sekunden. Länger als die
/// maximale Spotlänge hält ein Bild nicht, damit ein fehlerhafter Wert die Schleife nicht anhält.
pub fn clamp_seconds(seconds: u32) -> u32 {
    match seconds {
        0 => 10,
        n => n.min(30),
    }
}

/// `note_player` merkt den Zeitpunkt, zu dem der Player zuletzt ein Bild ausgegeben hat.
pub fn note_player(data: &Path) {
    let secs = SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    let _ = atomic_write(&data.join(PLAYER_ALIVE), secs.to_string().as_bytes());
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
    fn a_window_and_the_shorter_period_win() {
        let lunch = vec![slide("lunch")];
        let day = vec![slide("day")];
        let plan = Plan {
            timezone: "Europe/Berlin".into(),
            standard: vec![slide("standard")],
            days: vec![PlanDay {
                weekday: "wed".into(),
                items: day,
                windows: vec![PlanWindow {
                    id: "mittag".into(),
                    start: "11:00".into(),
                    end: "13:00".into(),
                    items: lunch,
                }],
            }],
            periods: vec![
                PlanPeriod {
                    id: "advent".into(),
                    start: "2026-12-01".into(),
                    end: "2026-12-24".into(),
                    standard: vec![slide("advent")],
                    days: vec![],
                },
                PlanPeriod {
                    id: "nikolaus".into(),
                    start: "2026-12-06".into(),
                    end: "2026-12-06".into(),
                    standard: vec![slide("nikolaus")],
                    days: vec![],
                },
                PlanPeriod {
                    id: "markt".into(),
                    start: "2026-12-10".into(),
                    end: "2026-12-23".into(),
                    standard: vec![slide("markt")],
                    days: vec![],
                },
            ],
        };
        assert_eq!(
            active_at(&plan, berlin(2026, 11, 25, 12, 30)).key,
            "week:wed:mittag"
        );
        assert_eq!(
            active_at(&plan, berlin(2026, 11, 25, 13, 0)).items[0].path,
            "day"
        );
        assert_eq!(
            active_at(&plan, berlin(2026, 11, 24, 12, 0)).items[0].path,
            "standard"
        );
        assert_eq!(
            active_at(&plan, berlin(2026, 12, 6, 8, 0)).items[0].path,
            "nikolaus"
        );
        assert_eq!(
            active_at(&plan, berlin(2026, 12, 12, 8, 0)).items[0].path,
            "markt"
        );
        assert_eq!(
            active_at(&plan, berlin(2026, 12, 3, 8, 0)).items[0].path,
            "advent"
        );
    }

    fn slide(path: &str) -> Slide {
        Slide {
            path: path.into(),
            duration_seconds: 10,
            duration_ms: 0,
            fit: Fit::Exact,
            source_width: 0,
            source_height: 0,
        }
    }

    fn berlin(year: i32, month: u32, day: u32, hour: u32, minute: u32) -> SystemTime {
        chrono_tz::Europe::Berlin
            .with_ymd_and_hms(year, month, day, hour, minute, 0)
            .unwrap()
            .with_timezone(&chrono::Utc)
            .into()
    }

    #[test]
    fn clamp_uses_the_default_and_the_maximum() {
        assert_eq!(clamp_seconds(0), 10);
        assert_eq!(clamp_seconds(12), 12);
        assert_eq!(clamp_seconds(31), 30);
    }
}
