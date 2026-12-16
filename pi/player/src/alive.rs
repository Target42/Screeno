//! Der Agent liest `player.alive`. Fehlt ein frischer Zeitpunkt, gilt der Player als stehen geblieben.

use std::path::Path;
use std::time::{Duration, Instant};

pub struct Pulse {
    data: std::path::PathBuf,
    next: Instant,
}

impl Pulse {
    pub fn new(data: &Path) -> Self {
        Self {
            data: data.to_path_buf(),
            next: Instant::now(),
        }
    }

    pub fn tick(&mut self) {
        if Instant::now() < self.next {
            return;
        }
        screeno_device::note_player(&self.data);
        self.next = Instant::now() + Duration::from_secs(2);
    }
}
