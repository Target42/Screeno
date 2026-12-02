//! Die Platine hat keine Echtzeituhr. Der Abstand zur Serverzeit kommt aus
//! `server_time` der letzten Abfrage. Den Kopplungscode rechnet der Pi damit lokal.

use std::time::{Duration, SystemTime, UNIX_EPOCH};

#[derive(Debug, Clone, Default)]
pub struct Clock {
    offset_ms: i64,
    set: bool,
}

impl Clock {
    /// `observe` merkt sich den Abstand zwischen der lokalen Uhr und der Serverzeit.
    pub fn observe(&mut self, server_time: &str, local: SystemTime) -> bool {
        let Some(server) = parse_rfc3339(server_time) else {
            return false;
        };
        self.offset_ms = unix_ms(server).wrapping_sub(unix_ms(local));
        self.set = true;
        true
    }

    /// `now` ist die geschätzte Serverzeit. Ohne eine gelesene Serverzeit gibt es keine.
    pub fn now(&self, local: SystemTime) -> Option<SystemTime> {
        if !self.set {
            return None;
        }
        let ms = unix_ms(local).saturating_add(self.offset_ms);
        if ms < 0 {
            return None;
        }
        Some(UNIX_EPOCH + Duration::from_millis(ms as u64))
    }
}

fn unix_ms(time: SystemTime) -> i64 {
    match time.duration_since(UNIX_EPOCH) {
        Ok(d) => d.as_millis() as i64,
        Err(e) => -(e.duration().as_millis() as i64),
    }
}

/// `parse_rfc3339` liest die UTC-Zeit, die der Server als `server_time` schickt.
pub fn parse_rfc3339(input: &str) -> Option<SystemTime> {
    let (date, rest) = input.trim().split_once('T')?;
    let mut date_parts = date.split('-');
    let year: i32 = date_parts.next()?.parse().ok()?;
    let month: i32 = date_parts.next()?.parse().ok()?;
    let day: i32 = date_parts.next()?.parse().ok()?;
    if date_parts.next().is_some() || !(1..=12).contains(&month) || !(1..=31).contains(&day) {
        return None;
    }
    let (time, zone) = split_zone(rest)?;
    let mut time_parts = time.split(':');
    let hour: i32 = time_parts.next()?.parse().ok()?;
    let minute: i32 = time_parts.next()?.parse().ok()?;
    let sec_part = time_parts.next()?;
    if time_parts.next().is_some() {
        return None;
    }
    let (sec_str, fraction) = sec_part.split_once('.').unwrap_or((sec_part, ""));
    if !fraction.is_empty() && !fraction.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    let sec: i32 = sec_str.parse().ok()?;
    if !(0..=23).contains(&hour) || !(0..=59).contains(&minute) || !(0..=59).contains(&sec) {
        return None;
    }
    let days = days_from_civil(year, month, day);
    let unix = days * 86_400 + i64::from(hour) * 3600 + i64::from(minute) * 60 + i64::from(sec);
    let unix = unix.checked_sub(zone)?;
    if unix < 0 {
        return None;
    }
    Some(UNIX_EPOCH + Duration::from_secs(unix as u64))
}

fn split_zone(rest: &str) -> Option<(&str, i64)> {
    if let Some(time) = rest.strip_suffix('Z') {
        return Some((time, 0));
    }
    let idx = rest.find(['+', '-'])?;
    let (time, off) = rest.split_at(idx);
    let sign = if off.starts_with('+') { 1 } else { -1 };
    let (hh, mm) = off[1..].split_once(':')?;
    let hh: i64 = hh.parse().ok()?;
    let mm: i64 = mm.parse().ok()?;
    if hh > 23 || mm > 59 {
        return None;
    }
    Some((time, sign * (hh * 3600 + mm * 60)))
}

/// Tage seit 1970-01-01, Algorithmus von Howard Hinnant.
fn days_from_civil(mut year: i32, month: i32, day: i32) -> i64 {
    year -= i32::from(month <= 2);
    let era = if year >= 0 { year } else { year - 399 } / 400;
    let yoe = (year - era * 400) as u64;
    let doy = (153 * (month + if month > 2 { -3 } else { 9 }) + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy as u64;
    i64::from(era) * 146_097 + doe as i64 - 719_468
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::code;

    #[test]
    fn parses_the_server_format_and_a_numeric_offset() {
        let utc = parse_rfc3339("2005-03-18T01:58:31Z").unwrap();
        let offset = parse_rfc3339("2005-03-18T02:58:31+01:00").unwrap();
        let epoch = UNIX_EPOCH + Duration::from_secs(1_111_111_111);
        assert_eq!(utc, epoch);
        assert_eq!(offset, epoch);
        assert_eq!(
            parse_rfc3339("1970-01-01T00:00:59Z").unwrap(),
            UNIX_EPOCH + Duration::from_secs(59)
        );
        assert!(parse_rfc3339("gestern").is_none());
    }

    #[test]
    fn code_follows_the_server_clock_not_the_local_one() {
        let secret = b"12345678901234567890";
        let local = UNIX_EPOCH + Duration::from_secs(1_700_000_000);
        let mut clock = Clock::default();
        assert!(clock.observe("2005-03-18T01:58:31Z", local));
        assert_eq!(code(secret, clock.now(local).unwrap()), "050471");
        assert!(Clock::default().now(local).is_none());
    }
}
