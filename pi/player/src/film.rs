//! Stummes MP4. Der Pi 4 decodiert eine Fassung bis 1920×1080 in der Hardware,
//! hochkant und der Pi 5 laufen über den Prozessor. ffmpeg liefert die Bilder.

use std::io::Read;
use std::path::Path;
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use screeno_device::Rgba;

struct Slot {
    index: u64,
    image: Rgba,
    ended: bool,
    failed: bool,
    hardware: bool,
    error: String,
}

pub struct Film {
    slot: Arc<Mutex<Slot>>,
    stop: Arc<std::sync::atomic::AtomicBool>,
    child: Arc<Mutex<Option<Child>>>,
    thread: Option<JoinHandle<()>>,
    seen: u64,
    born: Instant,
    nudged: bool,
}

pub fn fits_pi4_decoder(width: u32, height: u32) -> bool {
    width > 0 && height > 0 && width <= 1920 && height <= 1080
}

impl Film {
    /// `start` kehrt sofort zurück. Der Decoder läuft im Hintergrund,
    /// damit der Player nicht auf dem letzten Bild stehen bleibt.
    pub fn start(path: &Path, offset_ms: u64) -> Self {
        let slot = Arc::new(Mutex::new(Slot {
            index: 0,
            image: Rgba::black(2, 2),
            ended: false,
            failed: false,
            hardware: false,
            error: String::new(),
        }));
        let stop = Arc::new(std::sync::atomic::AtomicBool::new(false));
        let child = Arc::new(Mutex::new(None));
        let slot_thread = Arc::clone(&slot);
        let stop_thread = Arc::clone(&stop);
        let child_thread = Arc::clone(&child);
        let path = path.to_path_buf();
        let thread = thread::spawn(move || {
            play_file(&path, offset_ms, &slot_thread, &stop_thread, &child_thread);
        });
        Self {
            slot,
            stop,
            child,
            thread: Some(thread),
            seen: 0,
            born: Instant::now(),
            nudged: false,
        }
    }

    pub fn open(path: &Path, offset_ms: u64) -> Result<Self, String> {
        let mut film = Self::start(path, offset_ms);
        if film.wait_frame(Duration::from_secs(5)) {
            film.note_seen();
            return Ok(film);
        }
        Err(film.error())
    }

    /// `nudge` bricht einen hängenden Hardware-Decoder ab und gibt danach auf.
    pub fn nudge(&mut self) {
        let (index, failed, hardware) = match self.slot.lock() {
            Ok(slot) => (slot.index, slot.failed, slot.hardware),
            Err(_) => return,
        };
        if failed || index > 0 {
            return;
        }
        let age = self.born.elapsed();
        if hardware && !self.nudged && age > Duration::from_millis(1500) {
            self.nudged = true;
            stop_child(&self.child);
            return;
        }
        if age > Duration::from_secs(8) {
            fail(&self.slot, "Video lässt sich nicht lesen".into());
            self.stop
                .store(true, std::sync::atomic::Ordering::Relaxed);
            stop_child(&self.child);
        }
    }

    pub fn frame(&self) -> Option<Rgba> {
        let slot = self.slot.lock().ok()?;
        if slot.index == 0 {
            None
        } else {
            Some(slot.image.clone())
        }
    }

    /// Das nächste Bild, wenn der Decoder seit dem letzten Abruf weiter ist.
    pub fn take_new(&mut self) -> Option<Rgba> {
        let slot = self.slot.lock().ok()?;
        if slot.index == 0 || slot.index == self.seen {
            return None;
        }
        self.seen = slot.index;
        Some(slot.image.clone())
    }

    pub fn failed(&self) -> bool {
        self.slot.lock().map(|slot| slot.failed).unwrap_or(true)
    }

    fn error(&self) -> String {
        self.slot
            .lock()
            .map(|slot| {
                if slot.error.is_empty() {
                    "Video lässt sich nicht lesen".into()
                } else {
                    slot.error.clone()
                }
            })
            .unwrap_or_else(|_| "Video lässt sich nicht lesen".into())
    }

    fn note_seen(&mut self) {
        if let Ok(slot) = self.slot.lock() {
            self.seen = slot.index;
        }
    }

    fn wait_frame(&mut self, limit: Duration) -> bool {
        let start = Instant::now();
        while start.elapsed() < limit {
            self.nudge();
            if let Ok(slot) = self.slot.lock() {
                if slot.index > 0 {
                    return true;
                }
                if slot.failed {
                    return false;
                }
            }
            thread::sleep(Duration::from_millis(10));
        }
        false
    }
}

impl Drop for Film {
    fn drop(&mut self) {
        self.stop
            .store(true, std::sync::atomic::Ordering::Relaxed);
        stop_child(&self.child);
        if let Some(thread) = self.thread.take() {
            thread::spawn(move || {
                let _ = thread.join();
            });
        }
    }
}

#[derive(Clone, Copy)]
struct Info {
    width: u32,
    height: u32,
    frame: Duration,
}

fn play_file(
    path: &Path,
    offset_ms: u64,
    slot: &Mutex<Slot>,
    stop: &std::sync::atomic::AtomicBool,
    child_slot: &Mutex<Option<Child>>,
) {
    let info = match probe(path) {
        Ok(info) => info,
        Err(err) => {
            fail(slot, err);
            return;
        }
    };
    let mut hardware = fits_pi4_decoder(info.width, info.height) && h264_hardware();
    loop {
        if stop.load(std::sync::atomic::Ordering::Relaxed) {
            return;
        }
        if let Ok(mut slot) = slot.lock() {
            slot.hardware = hardware;
        }
        let mut child = match command(path, offset_ms, hardware).spawn() {
            Ok(child) => child,
            Err(err) => {
                fail(slot, format!("ffmpeg: {err}"));
                return;
            }
        };
        let Some(mut stdout) = child.stdout.take() else {
            let _ = child.kill();
            thread::spawn(move || {
                let _ = child.wait();
            });
            fail(slot, "ffmpeg liefert keine Bilder".into());
            return;
        };
        if let Ok(mut guard) = child_slot.lock() {
            *guard = Some(child);
        }
        let nbytes = info.width as usize * info.height as usize * 4;
        let mut buf = vec![0u8; nbytes];
        let mut index = 0u64;
        let started = Instant::now();
        loop {
            if stop.load(std::sync::atomic::Ordering::Relaxed) {
                stop_child(child_slot);
                return;
            }
            if read_exact(&mut stdout, &mut buf).is_err() {
                stop_child(child_slot);
                if stop.load(std::sync::atomic::Ordering::Relaxed) {
                    return;
                }
                if index == 0 && hardware {
                    hardware = false;
                    break;
                }
                if index == 0 {
                    fail(slot, "Video lässt sich nicht lesen".into());
                } else if let Ok(mut slot) = slot.lock() {
                    slot.ended = true;
                    slot.hardware = false;
                }
                return;
            }
            sleep_until(started + info.frame.saturating_mul(index as u32), stop);
            if stop.load(std::sync::atomic::Ordering::Relaxed) {
                stop_child(child_slot);
                return;
            }
            let image = rgba(&buf, info.width, info.height);
            index += 1;
            if let Ok(mut slot) = slot.lock() {
                slot.image = image;
                slot.index = index;
                slot.hardware = false;
            }
        }
    }
}

fn command(path: &Path, offset_ms: u64, hardware: bool) -> Command {
    let mut cmd = Command::new("ffmpeg");
    hide_window(&mut cmd);
    cmd.arg("-hide_banner")
        .arg("-loglevel")
        .arg("error")
        .arg("-nostdin");
    if offset_ms > 0 {
        cmd.arg("-ss").arg(format!("{:.3}", offset_ms as f64 / 1000.0));
    }
    if hardware {
        cmd.arg("-c:v").arg("h264_v4l2m2m");
    }
    cmd.arg("-i")
        .arg(path)
        .arg("-an")
        .arg("-f")
        .arg("rawvideo")
        .arg("-pix_fmt")
        .arg("rgba")
        .arg("pipe:1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    cmd
}

fn probe(path: &Path) -> Result<Info, String> {
    let mut cmd = Command::new("ffprobe");
    hide_window(&mut cmd);
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    cmd.args([
        "-v",
        "error",
        "-select_streams",
        "v:0",
        "-show_entries",
        "stream=width,height,avg_frame_rate",
        "-of",
        "json",
    ])
    .arg(path);
    let mut child = cmd.spawn().map_err(|_| "ffmpeg fehlt".to_string())?;
    let started = Instant::now();
    let status = loop {
        if started.elapsed() > Duration::from_secs(5) {
            let _ = child.kill();
            let _ = child.wait();
            return Err("Video lässt sich nicht lesen".into());
        }
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) => thread::sleep(Duration::from_millis(20)),
            Err(_) => return Err("Video lässt sich nicht lesen".into()),
        }
    };
    let mut stdout = Vec::new();
    if let Some(mut pipe) = child.stdout.take() {
        let _ = pipe.read_to_end(&mut stdout);
    }
    let out = std::process::Output {
        status,
        stdout,
        stderr: Vec::new(),
    };
    if !out.status.success() {
        return Err("Video lässt sich nicht lesen".into());
    }
    let body: serde_json::Value =
        serde_json::from_slice(&out.stdout).map_err(|_| "Video lässt sich nicht lesen")?;
    let stream = body
        .get("streams")
        .and_then(|v| v.as_array())
        .and_then(|v| v.first())
        .ok_or("Video lässt sich nicht lesen")?;
    let width = stream.get("width").and_then(|v| v.as_u64()).unwrap_or(0) as u32;
    let height = stream.get("height").and_then(|v| v.as_u64()).unwrap_or(0) as u32;
    if width == 0 || height == 0 || width > 4096 || height > 4096 {
        return Err("Video lässt sich nicht lesen".into());
    }
    let rate = stream
        .get("avg_frame_rate")
        .and_then(|v| v.as_str())
        .unwrap_or("30/1");
    Ok(Info {
        width,
        height,
        frame: frame_interval(rate),
    })
}

fn frame_interval(rate: &str) -> Duration {
    let (num, den) = rate.split_once('/').unwrap_or(("30", "1"));
    let num: f64 = num.parse().unwrap_or(30.0);
    let den: f64 = den.parse().unwrap_or(1.0);
    if num <= 0.0 || den <= 0.0 {
        return Duration::from_millis(33);
    }
    let hz = num / den;
    if !(1.0..=120.0).contains(&hz) {
        return Duration::from_millis(33);
    }
    Duration::from_secs_f64(1.0 / hz)
}

fn h264_hardware() -> bool {
    use std::sync::OnceLock;
    static ONCE: OnceLock<bool> = OnceLock::new();
    *ONCE.get_or_init(|| {
        if !cfg!(target_os = "linux") {
            return false;
        }
        let mut cmd = Command::new("ffmpeg");
        hide_window(&mut cmd);
        let Ok(out) = cmd.args(["-hide_banner", "-decoders"]).output() else {
            return false;
        };
        String::from_utf8_lossy(&out.stdout).contains("h264_v4l2m2m")
    })
}

fn rgba(buf: &[u8], width: u32, height: u32) -> Rgba {
    let mut image = Rgba::black(width, height);
    let n = image.px.len().min(buf.len());
    image.px[..n].copy_from_slice(&buf[..n]);
    for pixel in image.px.chunks_exact_mut(4) {
        pixel[3] = 255;
    }
    image
}

fn read_exact(input: &mut impl Read, buf: &mut [u8]) -> Result<(), ()> {
    let mut filled = 0;
    while filled < buf.len() {
        match input.read(&mut buf[filled..]) {
            Ok(0) => return Err(()),
            Ok(n) => filled += n,
            Err(_) => return Err(()),
        }
    }
    Ok(())
}

fn sleep_until(due: Instant, stop: &std::sync::atomic::AtomicBool) {
    while Instant::now() < due {
        if stop.load(std::sync::atomic::Ordering::Relaxed) {
            return;
        }
        let left = due.saturating_duration_since(Instant::now());
        thread::sleep(left.min(Duration::from_millis(20)));
    }
}

fn stop_child(child_slot: &Mutex<Option<Child>>) {
    let Some(mut child) = child_slot.lock().ok().and_then(|mut guard| guard.take()) else {
        return;
    };
    thread::spawn(move || {
        let _ = child.kill();
        let _ = child.wait();
    });
}

fn fail(slot: &Mutex<Slot>, error: String) {
    if let Ok(mut slot) = slot.lock() {
        slot.failed = true;
        slot.error = error;
    }
}

fn hide_window(cmd: &mut Command) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x08000000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }
    #[cfg(not(windows))]
    let _ = cmd;
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pi4_hardware_is_only_the_landscape_frame() {
        assert!(fits_pi4_decoder(1920, 1080));
        assert!(fits_pi4_decoder(1280, 720));
        assert!(!fits_pi4_decoder(1080, 1920));
        assert!(!fits_pi4_decoder(1920, 1088));
        assert!(!fits_pi4_decoder(0, 1080));
    }

    #[test]
    fn frame_interval_follows_the_rate() {
        assert_eq!(frame_interval("30/1"), Duration::from_secs_f64(1.0 / 30.0));
        assert_eq!(frame_interval("0/1"), Duration::from_millis(33));
        assert_eq!(frame_interval("nope"), Duration::from_secs_f64(1.0 / 30.0));
    }

    #[test]
    fn plays_a_red_frame() {
        if Command::new("ffmpeg").arg("-version").output().is_err() {
            return;
        }
        let dir = std::env::temp_dir().join(format!("screeno-film-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("red.mp4");
        let status = Command::new("ffmpeg")
            .args([
                "-y",
                "-hide_banner",
                "-loglevel",
                "error",
                "-f",
                "lavfi",
                "-i",
                "color=c=red:s=64x64:d=0.3",
                "-c:v",
                "libx264",
                "-pix_fmt",
                "yuv420p",
                "-an",
            ])
            .arg(&path)
            .status()
            .unwrap();
        assert!(status.success());
        let film = Film::open(&path, 0).unwrap();
        let frame = film.frame().expect("frame");
        assert_eq!(frame.width, 64);
        assert!(frame.pixel(32, 32)[0] > 180);
        assert!(frame.pixel(32, 32)[1] < 40);
        drop(film);
        let _ = std::fs::remove_dir_all(&dir);
    }
}
