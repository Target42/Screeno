//! Log-Upload bei Fehlern.
//!
//! Ist der Schalter in der Abfrage an, prüft der Agent das Journal. Stehen dort
//! neue Fehler, schickt er einen Ausschnitt der letzten Stunden an den Server.
//! Ohne Journal, etwa in Tests, gilt eine Datei oder die eigenen Fehlzeilen.

use std::fs;
use std::path::Path;
use std::process::Command;
use std::time::{Duration, Instant};

use crate::Agent;

const LOG_FILE: &str = "log-sent.txt";
const MAX_LOG_BYTES: usize = 256 * 1024;
const UPLOAD_GAP: Duration = Duration::from_secs(60);

impl Agent {
    pub(crate) fn mark_log(&mut self) {
        self.log_dirty = true;
    }

    pub(crate) fn offer_log(&mut self) {
        if !self.log_upload {
            return;
        }
        if let Err(err) = self.upload_log_if_needed() {
            eprintln!("log: {err}");
        }
    }

    fn upload_log_if_needed(&mut self) -> Result<(), String> {
        if let Some(at) = self.last_log_upload {
            if at.elapsed() < UPLOAD_GAP {
                return Ok(());
            }
        }
        let text = collect_log(&self.cfg.journal_file, &self.cfg.journalctl, &self.log_notes);
        if text.trim().is_empty() {
            return Ok(());
        }
        let problems = problem_lines(&text);
        if problems.is_empty() && !self.log_dirty {
            return Ok(());
        }
        let print = fingerprint(&problems, self.log_dirty, &text);
        let sent = fs::read_to_string(self.cfg.data.join(LOG_FILE)).unwrap_or_default();
        if sent.trim() == print {
            self.log_dirty = false;
            return Ok(());
        }
        let reason = problems
            .first()
            .cloned()
            .unwrap_or_else(|| "Fehler auf dem Gerät".into());
        let body = clip_tail(&text, MAX_LOG_BYTES);
        match self.request(
            crate::Method::Post,
            "/v1/logs",
            Some(serde_json::json!({ "reason": reason, "text": body })),
        ) {
            crate::Fetch::Body(_) => {
                let _ = fs::write(self.cfg.data.join(LOG_FILE), print);
                self.last_log_upload = Some(Instant::now());
                self.log_dirty = false;
                self.note("log hochgeladen".into());
                Ok(())
            }
            crate::Fetch::Unauthorized => Err("Anmeldung fehlgeschlagen".into()),
            crate::Fetch::Failed(err) => Err(err),
        }
    }

    pub(crate) fn remember_error(&mut self, message: &str) {
        self.mark_log();
        self.log_notes.push(message.to_string());
        if self.log_notes.len() > 40 {
            self.log_notes.remove(0);
        }
    }
}

fn collect_log(journal_file: &Path, journalctl: &Path, notes: &[String]) -> String {
    if !journal_file.as_os_str().is_empty() {
        if let Ok(text) = fs::read_to_string(journal_file) {
            return clip_tail(&text, MAX_LOG_BYTES);
        }
    }
    if let Some(text) = read_journal(journalctl) {
        return text;
    }
    notes.join("\n")
}

fn read_journal(journalctl: &Path) -> Option<String> {
    let output = Command::new(journalctl)
        .args([
            "--no-pager",
            "-o",
            "short-iso",
            "--since",
            "2 hours ago",
        ])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let text = String::from_utf8_lossy(&output.stdout).into_owned();
    if text.trim().is_empty() {
        None
    } else {
        Some(clip_tail(&text, MAX_LOG_BYTES))
    }
}

fn problem_lines(text: &str) -> Vec<String> {
    text.lines()
        .filter(|line| looks_like_problem(line))
        .map(|line| clip_reason(line.trim()))
        .filter(|line| !line.is_empty())
        .collect()
}

fn looks_like_problem(line: &str) -> bool {
    let lower = line.to_ascii_lowercase();
    const MARKS: &[&str] = &[
        "abfrage:",
        "update:",
        "wiedergabe:",
        "lässt sich nicht",
        "laesst sich nicht",
        "fehlt",
        "bricht ab",
        "unpassend",
        "übersprungen",
        "uebersprungen",
        "failed",
        "failure",
        "error",
        "panic",
        "watchdog",
        "fehler",
    ];
    MARKS.iter().any(|mark| lower.contains(mark))
}

fn fingerprint(problems: &[String], dirty: bool, text: &str) -> String {
    if !problems.is_empty() {
        return problems.join("\n");
    }
    if dirty {
        return format!("dirty\n{}", clip_tail(text, 400));
    }
    String::new()
}

fn clip_reason(line: &str) -> String {
    let line = strip_stamp(line);
    let mut out: String = line.chars().take(200).collect();
    if line.chars().count() > 200 {
        out.push('…');
    }
    out
}

fn strip_stamp(line: &str) -> &str {
    let trimmed = line.trim();
    if let Some((_, rest)) = trimmed.split_once(' ') {
        if trimmed.len() >= 20 && trimmed.as_bytes().get(4) == Some(&b'-') {
            return rest.trim();
        }
    }
    trimmed
}

fn clip_tail(text: &str, max: usize) -> String {
    if text.len() <= max {
        return text.to_string();
    }
    let mut start = text.len() - max;
    while start < text.len() && !text.is_char_boundary(start) {
        start += 1;
    }
    if let Some(pos) = text[start..].find('\n') {
        start += pos + 1;
    }
    text[start..].to_string()
}

#[cfg(test)]
mod tests {
    use super::{clip_tail, looks_like_problem, problem_lines};

    #[test]
    fn finds_player_and_agent_errors() {
        assert!(looks_like_problem("bild media/a.png fehlt"));
        assert!(looks_like_problem("abfrage: status 500"));
        assert!(looks_like_problem("update: Signatur ungültig"));
        assert!(!looks_like_problem("geladen media/a.png"));
        assert!(!looks_like_problem("gekoppelt, 3 bilder"));
    }

    #[test]
    fn problem_lines_keep_the_reason() {
        let lines = problem_lines(
            "2026-12-22T10:00:00+01:00 pi screeno-player[1]: bild fehlt\ninfo only\n",
        );
        assert_eq!(lines, vec!["pi screeno-player[1]: bild fehlt"]);
    }

    #[test]
    fn clip_tail_keeps_the_end() {
        let text = "eins\nzwei\ndrei\n";
        let clipped = clip_tail(text, 10);
        assert!(clipped.ends_with("drei\n"), "{clipped}");
        assert!(!clipped.contains("eins"), "{clipped}");
    }
}
