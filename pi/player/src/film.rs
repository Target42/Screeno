//! Stummes MP4. Der Pi 4 decodiert eine Fassung bis 1920×1080 in der Hardware,
//! hochkant und der Pi 5 laufen über den Prozessor.
//!
//! ffmpeg dreht und liefert die Bytes des Ziels. Breite 0 lässt die Datei
//! in ihrer Größe, damit die Anzeige des Pi sie selbst vergrößern kann.

use std::io::Read;
use std::path::Path;
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use screeno_device::Fit;

/// Bytes eines Bildes. `Bgr0` ist das 32-Bit-Fenster, `Rgb565` der 16-Bit-Puffer des Pi.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Pixels {
    Bgr0,
    Rgb565,
}

impl Pixels {
    fn ffmpeg(self) -> &'static str {
        match self {
            Pixels::Bgr0 => "bgr0",
            Pixels::Rgb565 => "rgb565le",
        }
    }

    pub fn bytes(self) -> usize {
        match self {
            Pixels::Bgr0 => 4,
            Pixels::Rgb565 => 2,
        }
    }
}

/// Zielbild. Breite 0 lässt die Datei in ihrer eigenen Größe.
#[derive(Clone, Copy)]
pub struct Target {
    pub width: u32,
    pub height: u32,
    pub rotation: i32,
    pub fit: Fit,
    pub pixels: Pixels,
    pub pad: [u8; 3],
}

struct Slot {
    index: u64,
    bytes: Vec<u8>,
    width: u32,
    height: u32,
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

/// `file_size` liest Breite und Höhe der Videodatei.
pub fn file_size(path: &Path) -> Option<(u32, u32)> {
    let info = probe(path).ok()?;
    if info.width == 0 || info.height == 0 {
        None
    } else {
        Some((info.width, info.height))
    }
}

pub fn fits_pi4_decoder(width: u32, height: u32) -> bool {
    width > 0 && height > 0 && width <= 1920 && height <= 1080
}

impl Film {
    /// `start` kehrt sofort zurück. Der Decoder läuft im Hintergrund,
    /// damit der Player nicht auf dem letzten Bild stehen bleibt.
    pub fn start(path: &Path, offset_ms: u64, target: Target) -> Self {
        let slot = Arc::new(Mutex::new(Slot {
            index: 0,
            bytes: Vec::new(),
            width: 0,
            height: 0,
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
            play_file(
                &path,
                offset_ms,
                target,
                &slot_thread,
                &stop_thread,
                &child_thread,
            );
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

    pub fn open(path: &Path, offset_ms: u64, target: Target) -> Result<Self, String> {
        let mut film = Self::start(path, offset_ms, target);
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
            self.stop.store(true, std::sync::atomic::Ordering::Relaxed);
            stop_child(&self.child);
        }
    }

    pub fn frame(&self) -> Option<Vec<u8>> {
        let slot = self.slot.lock().ok()?;
        if slot.index == 0 || slot.bytes.is_empty() {
            None
        } else {
            Some(slot.bytes.clone())
        }
    }

    /// Das nächste Bild, wenn der Decoder seit dem letzten Abruf weiter ist.
    /// Die Bytes sind `bgr0` in der Zielgröße.
    pub fn take_new(&mut self) -> Option<(Vec<u8>, u32, u32)> {
        let mut slot = self.slot.lock().ok()?;
        if slot.index == 0 || slot.index == self.seen || slot.bytes.is_empty() {
            return None;
        }
        self.seen = slot.index;
        let width = slot.width;
        let height = slot.height;
        Some((std::mem::take(&mut slot.bytes), width, height))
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
        self.stop.store(true, std::sync::atomic::Ordering::Relaxed);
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
    target: Target,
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
    // Der Hardware-Decoder ist nur schnell, solange das Bild ohne Skalierung
    // in den Puffer passt. Zusammen mit der Farbumwandlung auf diesem
    // Bildschirm wird er deutlich langsamer als der Prozessor.
    let mut hardware = wants_hardware(&info, target) && h264_hardware();
    loop {
        if stop.load(std::sync::atomic::Ordering::Relaxed) {
            return;
        }
        if let Ok(mut slot) = slot.lock() {
            slot.hardware = hardware;
        }
        let graph = filter_graph(info.width, info.height, target);
        let (out_w, out_h) = output_size(&info, target);
        if let Ok(mut slot) = slot.lock() {
            slot.width = out_w;
            slot.height = out_h;
        }
        let mut child = match command(path, offset_ms, hardware, &graph, target.pixels.ffmpeg())
            .spawn()
        {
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
        let nbytes = out_w as usize * out_h as usize * target.pixels.bytes();
        if nbytes == 0 {
            fail(slot, "Video lässt sich nicht lesen".into());
            return;
        }
        widen_pipe(&stdout, nbytes);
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
            index += 1;
            if let Ok(mut slot) = slot.lock() {
                std::mem::swap(&mut slot.bytes, &mut buf);
                slot.index = index;
                slot.hardware = false;
            }
            if buf.len() != nbytes {
                buf.resize(nbytes, 0);
            }
        }
    }
}

fn command(path: &Path, offset_ms: u64, hardware: bool, graph: &str, pix_fmt: &str) -> Command {
    let mut cmd = Command::new("ffmpeg");
    hide_window(&mut cmd);
    cmd.arg("-hide_banner")
        .arg("-loglevel")
        .arg("error")
        .arg("-nostdin")
        .arg("-threads")
        .arg("0");
    if offset_ms > 0 {
        cmd.arg("-ss")
            .arg(format!("{:.3}", offset_ms as f64 / 1000.0));
    }
    if hardware {
        cmd.arg("-c:v").arg("h264_v4l2m2m");
    }
    cmd.arg("-i")
        .arg(path)
        .arg("-an")
        .arg("-vf")
        .arg(graph)
        .arg("-f")
        .arg("rawvideo")
        .arg("-pix_fmt")
        .arg(pix_fmt)
        .arg("pipe:1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    cmd
}

fn wants_hardware(info: &Info, target: Target) -> bool {
    let native = target.width == 0
        || (target.width == info.width
            && target.height == info.height
            && target.rotation == 0
            && target.fit == Fit::Exact);
    native && target.pixels == Pixels::Bgr0 && fits_pi4_decoder(info.width, info.height)
}

fn output_size(info: &Info, target: Target) -> (u32, u32) {
    if target.width == 0 || target.height == 0 {
        (info.width, info.height)
    } else {
        (target.width.max(1), target.height.max(1))
    }
}

/// Skaliert und dreht in ffmpeg. Das Ergebnis hat die Bildschirmgröße,
/// außer das Ziel lässt die Dateigröße zu.
fn filter_graph(src_w: u32, src_h: u32, target: Target) -> String {
    let pix = target.pixels.ffmpeg();
    if target.width == 0 || target.height == 0 {
        return format!("format={pix}");
    }
    let rotation = match target.rotation {
        90 => 90,
        180 => 180,
        270 => 270,
        _ => 0,
    };
    let (vw, vh) = if rotation == 90 || rotation == 270 {
        (target.height, target.width)
    } else {
        (target.width, target.height)
    };
    let mut parts = Vec::new();
    let same = src_w == vw && src_h == vh && target.fit == Fit::Exact;
    if !same {
        if target.fit == Fit::Contain {
            parts.push(format!(
                "scale={vw}:{vh}:force_original_aspect_ratio=decrease:flags=fast_bilinear"
            ));
            parts.push(format!(
                "pad={vw}:{vh}:(ow-iw)/2:(oh-ih)/2:0x{:02x}{:02x}{:02x}",
                target.pad[0], target.pad[1], target.pad[2]
            ));
        } else {
            parts.push(format!("scale={vw}:{vh}:flags=fast_bilinear"));
        }
        parts.push("setsar=1".into());
    }
    match rotation {
        90 => parts.push("transpose=1".into()),
        180 => {
            parts.push("hflip".into());
            parts.push("vflip".into());
        }
        270 => parts.push("transpose=2".into()),
        _ => {}
    }
    parts.push(format!("format={pix}"));
    parts.join(",")
}

#[cfg(target_os = "linux")]
fn widen_pipe(stdout: &impl std::os::fd::AsRawFd, frame_bytes: usize) {
    // Die Voreinstellung fasst nur einen Bruchteil eines Bildes. Der Decoder
    // blockiert dann, während der Player auf den nächsten Takt wartet.
    let want = (frame_bytes.saturating_mul(2)).clamp(1 << 20, 8 << 20);
    let _ = unsafe { libc::fcntl(stdout.as_raw_fd(), libc::F_SETPIPE_SZ, want as libc::c_int) };
}

#[cfg(not(target_os = "linux"))]
fn widen_pipe(_stdout: &impl Read, _frame_bytes: usize) {}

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
    fn hardware_only_when_the_frame_already_matches_the_screen() {
        let info = Info {
            width: 1920,
            height: 804,
            frame: Duration::from_millis(33),
        };
        let screen = Target {
            width: 3440,
            height: 1440,
            rotation: 0,
            fit: Fit::Exact,
            pixels: Pixels::Rgb565,
            pad: [0, 0, 0],
        };
        assert!(!wants_hardware(&info, screen));
        let same = Target {
            width: 1920,
            height: 1080,
            rotation: 0,
            fit: Fit::Exact,
            pixels: Pixels::Bgr0,
            pad: [0, 0, 0],
        };
        assert!(wants_hardware(
            &Info {
                width: 1920,
                height: 1080,
                ..info
            },
            same
        ));
    }

    #[test]
    fn pi4_hardware_is_only_the_landscape_frame() {
        assert!(fits_pi4_decoder(1920, 1080));
        assert!(fits_pi4_decoder(1280, 720));
        assert!(!fits_pi4_decoder(1080, 1920));
        assert!(!fits_pi4_decoder(1920, 1088));
        assert!(!fits_pi4_decoder(0, 1080));
    }

    #[test]
    fn filter_scales_onto_the_screen_and_turns() {
        let exact = Target {
            width: 1280,
            height: 720,
            rotation: 0,
            fit: Fit::Exact,
            pixels: Pixels::Bgr0,
            pad: [0, 0, 0],
        };
        assert_eq!(
            filter_graph(64, 64, exact),
            "scale=1280:720:flags=fast_bilinear,setsar=1,format=bgr0"
        );
        assert_eq!(filter_graph(1280, 720, exact), "format=bgr0");
        assert_eq!(
            filter_graph(
                64,
                64,
                Target {
                    pixels: Pixels::Rgb565,
                    ..exact
                }
            ),
            "scale=1280:720:flags=fast_bilinear,setsar=1,format=rgb565le"
        );
        let turned = Target {
            width: 1920,
            height: 1080,
            rotation: 90,
            fit: Fit::Contain,
            pixels: Pixels::Bgr0,
            pad: [0, 0, 0],
        };
        assert_eq!(
            filter_graph(64, 64, turned),

            "scale=1080:1920:force_original_aspect_ratio=decrease:flags=fast_bilinear,pad=1080:1920:(ow-iw)/2:(oh-ih)/2:0x000000,setsar=1,transpose=1,format=bgr0"
        );
        assert_eq!(
            filter_graph(1920, 1080, Target { rotation: 270, ..turned }),
            "scale=1080:1920:force_original_aspect_ratio=decrease:flags=fast_bilinear,pad=1080:1920:(ow-iw)/2:(oh-ih)/2:0x000000,setsar=1,transpose=2,format=bgr0"
        );
        assert_eq!(
            filter_graph(1280, 720, Target { rotation: 180, fit: Fit::Exact, ..exact }),
            "hflip,vflip,format=bgr0"
        );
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
        let film = Film::open(
            &path,
            0,
            Target {
                width: 0,
                height: 0,
                rotation: 0,
                fit: Fit::Exact,
                pixels: Pixels::Bgr0,
                pad: [0, 0, 0],
            },
        )
        .unwrap();
        let frame = film.frame().expect("frame");
        assert_eq!(frame.len(), 64 * 64 * 4);
        let pixel = &frame[32 * 64 * 4 + 32 * 4..];
        assert!(pixel[2] > 180, "rot {}", pixel[2]);
        assert!(pixel[0] < 40);
        assert!(pixel[1] < 40);
        drop(film);
        let _ = std::fs::remove_dir_all(&dir);
    }
}
