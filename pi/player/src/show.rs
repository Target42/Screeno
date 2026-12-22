//! Was gerade im Ausgang stehen soll. Die Dauer kommt aus der Schleife,
//! die Zeitbasis ist monoton, damit ein Sprung der Uhr keinen Spot überspringt.

use std::collections::HashSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant, SystemTime};

use screeno_device::{
    active_at, compose_brand, compose_spot, compose_text, decode_image, overlay_video, Fit,
    Playback, Rgba, Screen, Slide, PLAYBACK_FILE,
};

use crate::film::{Film, Pixels, Target};

pub struct Show {
    playback: Playback,
    signature: String,
    origin: Instant,
    current: Vec<Slide>,
    hold: Option<Hold>,
    fresh: bool,
    key: String,
    frame: Rgba,
    width: u32,
    height: u32,
    generation: u64,
    broken: HashSet<String>,
    logged: HashSet<String>,
    playing: Option<Playing>,
    video_bgr0: Option<Vec<u8>>,
    video_size: (u32, u32),
    video_fit: Fit,
    video_rotation: i32,
    video_source: (u32, u32),
    video_file: (u32, u32),
    video_native: bool,
    /// Das Video bleibt in Dateigröße. Die Anzeige des Pi vergrößert es.
    scale_on_plane: bool,
    pixels: Pixels,
    splash_until: Option<Instant>,
}

struct Playing {
    film: Film,
    rel: String,
}

#[derive(Clone)]
struct Hold {
    slide: Slide,
    until: Instant,
}

enum Paint {
    Wait,
    Brand {
        rotation: i32,
    },
    Text {
        rotation: i32,
        text: String,
    },
    Image {
        rotation: i32,
        fit: Fit,
        rel: String,
        path: PathBuf,
        modified: Option<SystemTime>,
        source_width: u32,
        source_height: u32,
    },
    Video {
        rotation: i32,
        fit: Fit,
        rel: String,
        path: PathBuf,
        modified: Option<SystemTime>,
        offset: Duration,
        source_width: u32,
        source_height: u32,
    },
}

impl Paint {
    fn key(&self) -> String {
        match self {
            Paint::Wait => "wait".into(),
            Paint::Brand { rotation } => format!("brand:{rotation}"),
            Paint::Text { rotation, text } => format!("text:{rotation}:{text}"),
            Paint::Image {
                rotation,
                fit,
                rel,
                modified,
                source_width,
                source_height,
                ..
            } => format!(
                "image:{rotation}:{fit:?}:{rel}:{modified:?}:{source_width}x{source_height}"
            ),
            Paint::Video {
                rotation,
                fit,
                rel,
                modified,
                source_width,
                source_height,
                ..
            } => format!(
                "video:{rotation}:{fit:?}:{rel}:{modified:?}:{source_width}x{source_height}"
            ),
        }
    }
}

impl Show {
    pub fn new(width: u32, height: u32) -> Self {
        Self::with_pixels(width, height, Pixels::Bgr0)
    }

    pub fn with_pixels(width: u32, height: u32, pixels: Pixels) -> Self {
        let width = width.max(1);
        let height = height.max(1);
        Self {
            playback: Playback::wait(0),
            signature: String::new(),
            origin: Instant::now(),
            current: Vec::new(),
            hold: None,
            fresh: false,
            key: String::new(),
            frame: Rgba::black(width, height),
            width,
            height,
            generation: 0,
            broken: HashSet::new(),
            logged: HashSet::new(),
            playing: None,
            video_bgr0: None,
            video_size: (0, 0),
            video_fit: Fit::Exact,
            video_rotation: 0,
            video_source: (0, 0),
            video_file: (0, 0),
            video_native: false,
            scale_on_plane: false,
            pixels,
            splash_until: None,
        }
    }

    /// Hält das Startlogo, auch wenn schon eine Schleife in `playback.json` liegt.
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub fn hold_splash(&mut self, duration: Duration) {
        if duration.is_zero() {
            self.splash_until = None;
            return;
        }
        self.splash_until = Some(Instant::now() + duration);
    }

    /// Nur auf dem Pi, wenn eine Ebene die Vergrößerung übernimmt.
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub fn use_plane_scale(&mut self) {
        self.scale_on_plane = true;
    }

    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub fn video_fit(&self) -> Fit {
        self.video_fit
    }

    /// Fläche hinter einem Video, das die Anzeige selbst vergrößert.
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub fn backdrop(&self) -> Rgba {
        Rgba::solid(self.width, self.height, self.playback.margin.background())
    }

    pub fn update(&mut self, data: &Path, now: Instant) {
        self.update_at(data, now, SystemTime::now());
    }

    pub fn update_at(&mut self, data: &Path, now: Instant, wall: SystemTime) {
        self.reload(data);
        for _ in 0..32 {
            let paint = self.describe(data, now, wall);
            let key = self.paint_key(&paint, now);
            if key == self.key {
                self.pump();
                return;
            }
            match self.render(&paint) {
                Ok(frame) => {
                    self.frame = frame;
                    self.key = key;
                    self.generation = self.generation.wrapping_add(1);
                    return;
                }
                Err(rel) => {
                    let kind = if is_video(&rel) { "video" } else { "bild" };
                    self.log(&rel, &format!("{kind} {rel} lässt sich nicht lesen"));
                    self.broken.insert(rel);
                    self.playing = None;
                    self.key.clear();
                }
            }
        }
    }

    pub fn pace(&self) -> Duration {
        if self.playing.is_some() {
            Duration::from_millis(20)
        } else {
            Duration::from_millis(100)
        }
    }

    pub fn frame(&self) -> &Rgba {
        &self.frame
    }

    #[cfg(test)]
    fn shown(&self, x: u32, y: u32) -> [u8; 4] {
        if let Some(raw) = &self.video_bgr0 {
            if x < self.width && y < self.height {
                let i = ((y * self.width + x) * 4) as usize;
                if i + 3 < raw.len() {
                    return [raw[i + 2], raw[i + 1], raw[i], 255];
                }
            }
        }
        self.frame.pixel(x, y)
    }

    /// Laufendes Video in der Größe, die der Decoder liefert. Bilder haben keins.
    pub fn video_bgr0(&self) -> Option<(u32, u32, &[u8])> {
        let (width, height) = self.video_size;
        self.video_bgr0
            .as_deref()
            .map(|bytes| (width, height, bytes))
    }

    pub fn generation(&self) -> u64 {
        self.generation
    }

    fn reload(&mut self, data: &Path) {
        match Playback::load(&data.join(PLAYBACK_FILE)) {
            Ok(Some(playback)) if playback != self.playback => {
                self.playback = playback;
                self.fresh = true;
            }
            Ok(None) => {
                let logo = Playback::brand(0);
                if self.playback != logo {
                    self.playback = logo;
                }
            }
            Ok(_) => {}
            Err(err) => self.log("playback", &format!("wiedergabe: {err}")),
        }
    }

    fn describe(&mut self, data: &Path, now: Instant, wall: SystemTime) -> Paint {
        let rotation = self.playback.rotation_degrees;
        let fresh = self.fresh;
        self.fresh = false;
        if self.splash_until.is_some_and(|until| now < until) {
            return logo(rotation);
        }
        match self.playback.screen.clone() {
            Screen::Wait => Paint::Wait,
            Screen::Brand => logo(rotation),
            Screen::Code { code } | Screen::Notice { text: code } => Paint::Text {
                rotation,
                text: code,
            },
            Screen::Loop { items } => self.play(data, rotation, "loop", &items, now, fresh),
            Screen::Plan { plan } => {
                let active = active_at(&plan, wall);
                self.play(data, rotation, &active.key, active.items, now, fresh)
            }
        }
    }

    /// Ein neues Dokument beginnt sofort. Ein Wechsel der Uhrzeit spielt den
    /// laufenden Spot zu Ende und nimmt dann die neue Schleife.
    fn play(
        &mut self,
        data: &Path,
        rotation: i32,
        key: &str,
        items: &[Slide],
        now: Instant,
        fresh: bool,
    ) -> Paint {
        let desired = format!("{key}|{}", loop_signature(rotation, items));
        if fresh {
            self.hold = None;
            self.signature.clear();
            return self.describe_loop(data, rotation, &desired, items, now);
        }
        if let Some(hold) = self.hold.clone() {
            if now < hold.until && !self.broken.contains(&hold.slide.path) {
                return self.paint_slide(data, rotation, &hold.slide, now);
            }
            self.hold = None;
            self.signature.clear();
            return self.describe_loop(data, rotation, &desired, items, now);
        }
        if !self.signature.is_empty() && desired != self.signature {
            if let Some((slide, until)) = self.spot_end(now) {
                self.hold = Some(Hold {
                    slide: slide.clone(),
                    until,
                });
                return self.paint_slide(data, rotation, &slide, now);
            }
            self.signature.clear();
        }
        self.describe_loop(data, rotation, &desired, items, now)
    }

    fn spot_end(&self, now: Instant) -> Option<(Slide, Instant)> {
        if self.current.is_empty() {
            return None;
        }
        let durations: Vec<u64> = self.current.iter().map(hold_ms).collect();
        let total: u64 = durations.iter().sum();
        if total == 0 {
            return None;
        }
        let elapsed = now.saturating_duration_since(self.origin).as_millis() as u64;
        let mut rest = elapsed % total;
        for (index, duration) in durations.iter().enumerate() {
            if rest < *duration {
                if rest == 0 && elapsed > 0 {
                    return None;
                }
                let left = duration - rest;
                return Some((
                    self.current[index].clone(),
                    now + Duration::from_millis(left),
                ));
            }
            rest -= duration;
        }
        None
    }

    fn paint_slide(&mut self, data: &Path, rotation: i32, item: &Slide, now: Instant) -> Paint {
        if self.broken.contains(&item.path) {
            return logo(rotation);
        }
        let Some(path) = media_file(data, &item.path) else {
            self.broken.insert(item.path.clone());
            return logo(rotation);
        };
        if !path.is_file() {
            self.broken.insert(item.path.clone());
            return logo(rotation);
        }
        let modified = fs::metadata(&path).and_then(|m| m.modified()).ok();
        self.media_paint(rotation, item, path, modified, now)
    }

    fn describe_loop(
        &mut self,
        data: &Path,
        rotation: i32,
        signature: &str,
        items: &[Slide],
        now: Instant,
    ) -> Paint {
        if signature != self.signature {
            self.signature = signature.to_string();
            self.origin = now;
            self.current = items.to_vec();
            self.broken.clear();
        }
        if items.is_empty() {
            return logo(rotation);
        }
        let durations: Vec<u64> = items.iter().map(hold_ms).collect();
        let elapsed = now.saturating_duration_since(self.origin);
        let start = index_for(&durations, elapsed);
        for step in 0..items.len() {
            let index = (start + step) % items.len();
            let item = &items[index];
            if self.broken.contains(&item.path) {
                continue;
            }
            let Some(path) = media_file(data, &item.path) else {
                self.log(
                    &item.path,
                    &format!("bild {} liegt außerhalb der medien", item.path),
                );
                self.broken.insert(item.path.clone());
                continue;
            };
            if !path.is_file() {
                self.log(&item.path, &format!("bild {} fehlt", item.path));
                self.broken.insert(item.path.clone());
                continue;
            }
            let modified = fs::metadata(&path).and_then(|m| m.modified()).ok();
            return self.media_paint(rotation, item, path, modified, now);
        }
        logo(rotation)
    }

    fn media_paint(
        &self,
        rotation: i32,
        item: &Slide,
        path: PathBuf,
        modified: Option<SystemTime>,
        now: Instant,
    ) -> Paint {
        if is_video(&item.path) {
            return Paint::Video {
                rotation,
                fit: item.fit,
                rel: item.path.clone(),
                path,
                modified,
                offset: self.slide_offset(now),
                source_width: item.source_width,
                source_height: item.source_height,
            };
        }
        Paint::Image {
            rotation,
            fit: item.fit,
            rel: item.path.clone(),
            path,
            modified,
            source_width: item.source_width,
            source_height: item.source_height,
        }
    }

    fn paint_key(&self, paint: &Paint, now: Instant) -> String {
        match paint {
            Paint::Video {
                rotation,
                fit,
                rel,
                modified,
                ..
            } => format!(
                "video:{rotation}:{fit:?}:{rel}:{modified:?}:{}",
                self.slide_start_ms(now)
            ),
            other => other.key(),
        }
    }

    fn pump(&mut self) {
        let Some(playing) = self.playing.as_mut() else {
            return;
        };
        playing.film.nudge();
        if playing.film.failed() {
            let rel = playing.rel.clone();
            self.log(&rel, &format!("video {rel} bricht ab"));
            self.broken.insert(rel);
            self.playing = None;
            self.video_bgr0 = None;
            self.key.clear();
            return;
        }
        let Some((bytes, width, height)) = playing.film.take_new() else {
            return;
        };
        let expect = (width as usize)
            .saturating_mul(height as usize)
            .saturating_mul(self.pixels.bytes());
        if width == 0 || height == 0 || bytes.len() != expect {
            let rel = playing.rel.clone();
            self.log(&rel, &format!("video {rel} liefert ein unpassendes bild"));
            self.broken.insert(rel);
            self.playing = None;
            self.video_bgr0 = None;
            self.key.clear();
            return;
        }
        self.video_size = (width, height);
        self.video_bgr0 = Some(self.paint_video(bytes, width, height));
        self.generation = self.generation.wrapping_add(1);
    }

    fn paint_video(&self, bytes: Vec<u8>, width: u32, height: u32) -> Vec<u8> {
        if !self.playback.margin.active() && self.playback.margin.background() == [0, 0, 0, 255] {
            return bytes;
        }
        let mut frame = video_to_rgba(self.pixels, width, height, &bytes);
        overlay_video(
            &mut frame,
            self.video_rotation,
            self.video_fit,
            self.video_file.0,
            self.video_file.1,
            self.video_source.0,
            self.video_source.1,
            self.video_native,
            &self.playback.margin,
        );
        rgba_to_video(self.pixels, &frame)
    }

    fn render(&mut self, paint: &Paint) -> Result<Rgba, String> {
        match paint {
            Paint::Wait => {
                self.playing = None;
                self.video_bgr0 = None;
                Ok(Rgba::black(self.width, self.height))
            }
            Paint::Brand { rotation } => {
                self.playing = None;
                self.video_bgr0 = None;
                Ok(compose_brand(self.width, self.height, *rotation))
            }
            Paint::Text { rotation, text } => {
                self.playing = None;
                self.video_bgr0 = None;
                Ok(compose_text(self.width, self.height, *rotation, text))
            }
            Paint::Image {
                rotation,
                fit,
                rel,
                path,
                source_width,
                source_height,
                ..
            } => {
                self.playing = None;
                self.video_bgr0 = None;
                let bytes = fs::read(path).map_err(|_| rel.clone())?;
                let image = decode_image(&bytes).map_err(|_| rel.clone())?;
                Ok(compose_spot(
                    self.width,
                    self.height,
                    *rotation,
                    *fit,
                    &image,
                    *source_width,
                    *source_height,
                    &self.playback.margin,
                ))
            }
            Paint::Video {
                rotation,
                fit,
                rel,
                path,
                offset,
                source_width,
                source_height,
                ..
            } => {
                self.playing = None;
                self.video_bgr0 = None;
                self.video_fit = *fit;
                self.video_rotation = *rotation;
                self.video_source = (*source_width, *source_height);
                self.video_file = crate::film::file_size(path).unwrap_or((0, 0));
                let native = self.scale_on_plane && *rotation == 0;
                self.video_native = native;
                let film = Film::start(
                    path,
                    offset.as_millis() as u64,
                    Target {
                        width: if native { 0 } else { self.width },
                        height: if native { 0 } else { self.height },
                        rotation: *rotation,
                        fit: *fit,
                        pixels: self.pixels,
                        pad: self.playback.margin.pad_rgb(),
                    },
                );
                self.playing = Some(Playing {
                    film,
                    rel: rel.clone(),
                });
                Ok(self.frame.clone())
            }
        }
    }

    fn slide_offset(&self, now: Instant) -> Duration {
        let (_, offset) = self.position(now);
        offset
    }

    fn slide_start_ms(&self, now: Instant) -> u64 {
        let elapsed = now.saturating_duration_since(self.origin).as_millis() as u64;
        elapsed.saturating_sub(self.slide_offset(now).as_millis() as u64)
    }

    fn position(&self, now: Instant) -> (usize, Duration) {
        let durations: Vec<u64> = self.current.iter().map(hold_ms).collect();
        let total: u64 = durations.iter().sum();
        if total == 0 || self.current.is_empty() {
            return (0, Duration::ZERO);
        }
        let elapsed = now.saturating_duration_since(self.origin).as_millis() as u64;
        let mut rest = elapsed % total;
        for (index, duration) in durations.iter().enumerate() {
            if rest < *duration {
                return (index, Duration::from_millis(rest));
            }
            rest -= *duration;
        }
        (0, Duration::ZERO)
    }

    fn log(&mut self, key: &str, message: &str) {
        if self.logged.insert(key.to_string()) {
            eprintln!("{message}");
        }
    }
}

fn video_to_rgba(pixels: Pixels, width: u32, height: u32, raw: &[u8]) -> Rgba {
    let mut frame = Rgba::black(width, height);
    match pixels {
        Pixels::Bgr0 => {
            for y in 0..height {
                for x in 0..width {
                    let i = ((y * width + x) * 4) as usize;
                    if i + 2 >= raw.len() {
                        return frame;
                    }
                    frame.set(x, y, [raw[i + 2], raw[i + 1], raw[i], 255]);
                }
            }
        }
        Pixels::Rgb565 => {
            for y in 0..height {
                for x in 0..width {
                    let i = ((y * width + x) * 2) as usize;
                    if i + 1 >= raw.len() {
                        return frame;
                    }
                    let value = u16::from_le_bytes([raw[i], raw[i + 1]]);
                    let r = ((value >> 11) & 0x1f) as u8;
                    let g = ((value >> 5) & 0x3f) as u8;
                    let b = (value & 0x1f) as u8;
                    frame.set(
                        x,
                        y,
                        [
                            (r << 3) | (r >> 2),
                            (g << 2) | (g >> 4),
                            (b << 3) | (b >> 2),
                            255,
                        ],
                    );
                }
            }
        }
    }
    frame
}

fn rgba_to_video(pixels: Pixels, frame: &Rgba) -> Vec<u8> {
    let mut out = Vec::new();
    match pixels {
        Pixels::Bgr0 => {
            out.resize((frame.width * frame.height * 4) as usize, 0);
            for y in 0..frame.height {
                for x in 0..frame.width {
                    let px = frame.pixel(x, y);
                    let i = ((y * frame.width + x) * 4) as usize;
                    out[i] = px[2];
                    out[i + 1] = px[1];
                    out[i + 2] = px[0];
                    out[i + 3] = 0;
                }
            }
        }
        Pixels::Rgb565 => {
            out.resize((frame.width * frame.height * 2) as usize, 0);
            for y in 0..frame.height {
                for x in 0..frame.width {
                    let px = frame.pixel(x, y);
                    let value = (u16::from(px[0] >> 3) << 11)
                        | (u16::from(px[1] >> 2) << 5)
                        | u16::from(px[2] >> 3);
                    let i = ((y * frame.width + x) * 2) as usize;
                    out[i..i + 2].copy_from_slice(&value.to_le_bytes());
                }
            }
        }
    }
    out
}

fn logo(rotation: i32) -> Paint {
    Paint::Brand { rotation }
}

fn loop_signature(rotation: i32, items: &[Slide]) -> String {
    let mut signature = format!("loop:{rotation}");
    for item in items {
        signature.push('|');
        signature.push_str(&item.path);
        signature.push(':');
        signature.push_str(&item.duration_seconds.to_string());
        signature.push(':');
        signature.push_str(&item.duration_ms.to_string());
        signature.push(':');
        signature.push(match item.fit {
            Fit::Exact => 'e',
            Fit::Contain => 'c',
        });
        signature.push(':');
        signature.push_str(&item.source_width.to_string());
        signature.push('x');
        signature.push_str(&item.source_height.to_string());
    }
    signature
}

fn seconds(duration: u32) -> u32 {
    if duration == 0 {
        10
    } else {
        duration
    }
}

fn hold_ms(item: &Slide) -> u64 {
    if item.duration_ms > 0 {
        return u64::from(item.duration_ms.min(30_000)).max(1);
    }
    u64::from(seconds(item.duration_seconds)) * 1000
}

fn is_video(rel: &str) -> bool {
    rel.rsplit('.')
        .next()
        .is_some_and(|ext| ext.eq_ignore_ascii_case("mp4"))
}

pub(crate) fn index_for(durations_ms: &[u64], elapsed: Duration) -> usize {
    if durations_ms.is_empty() {
        return 0;
    }
    let total: u64 = durations_ms.iter().sum();
    if total == 0 {
        return 0;
    }
    let mut rest = elapsed.as_millis() as u64 % total;
    for (index, duration) in durations_ms.iter().enumerate() {
        if rest < *duration {
            return index;
        }
        rest -= *duration;
    }
    0
}

fn media_file(root: &Path, rel: &str) -> Option<PathBuf> {
    let name = rel.strip_prefix("media/")?;
    if name.is_empty() || name.contains('/') || name.contains('\\') || name.contains("..") {
        return None;
    }
    Some(root.join("media").join(name))
}

pub fn pack_xrgb(frame: &Rgba, dst_w: u32, dst_h: u32) -> Vec<u32> {
    let mut out = vec![0u32; (dst_w as usize).saturating_mul(dst_h as usize)];
    if dst_w == 0 || dst_h == 0 {
        return out;
    }
    for y in 0..dst_h {
        for x in 0..dst_w {
            let pixel = frame.sample(x, y, dst_w, dst_h);
            out[(y * dst_w + x) as usize] =
                (u32::from(pixel[0]) << 16) | (u32::from(pixel[1]) << 8) | u32::from(pixel[2]);
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::ImageEncoder;
    use screeno_device::{Slide, FRAME_H, FRAME_W};

    #[test]
    fn index_follows_the_durations_and_wraps() {
        let durations = [10_000, 5_000];
        assert_eq!(index_for(&durations, Duration::from_secs(0)), 0);
        assert_eq!(index_for(&durations, Duration::from_secs(9)), 0);
        assert_eq!(index_for(&durations, Duration::from_secs(10)), 1);
        assert_eq!(index_for(&durations, Duration::from_secs(14)), 1);
        assert_eq!(index_for(&durations, Duration::from_secs(15)), 0);
        assert_eq!(index_for(&durations, Duration::from_secs(25)), 1);
    }

    #[test]
    fn a_new_loop_starts_at_the_first_image() {
        let dir = std::env::temp_dir().join(format!("screeno-show-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_png(&dir.join("media").join("red.png"), [200, 0, 0, 255]);
        write_png(&dir.join("media").join("blue.png"), [0, 0, 200, 255]);
        write_png(&dir.join("media").join("green.png"), [0, 180, 0, 255]);
        write_png(&dir.join("media").join("yellow.png"), [220, 220, 0, 255]);

        let origin = Instant::now();
        store(
            &dir,
            0,
            vec![slide("media/red.png", 10), slide("media/blue.png", 10)],
        );
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update(&dir, origin);
        assert_eq!(show.frame().pixel(400, 400)[0], 200);

        show.update(&dir, origin + Duration::from_secs(10));
        assert_eq!(show.frame().pixel(400, 400)[2], 200);

        store(
            &dir,
            0,
            vec![slide("media/green.png", 10), slide("media/yellow.png", 10)],
        );
        show.update(&dir, origin + Duration::from_secs(10));
        let pixel = show.frame().pixel(400, 400);
        assert_eq!(
            pixel[1], 180,
            "eine neue schleife beginnt beim ersten bild, pixel {pixel:?}"
        );
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_window_waits_until_the_current_spot_ends() {
        let dir = std::env::temp_dir().join(format!("screeno-hold-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_png(&dir.join("media").join("red.png"), [200, 0, 0, 255]);
        write_png(&dir.join("media").join("green.png"), [0, 180, 0, 255]);
        let plan = screeno_device::Plan {
            timezone: "Europe/Berlin".into(),
            standard: vec![slide("media/red.png", 10)],
            days: vec![screeno_device::PlanDay {
                weekday: "wed".into(),
                items: vec![slide("media/red.png", 10)],
                windows: vec![screeno_device::PlanWindow {
                    id: "mittag".into(),
                    start: "11:00".into(),
                    end: "13:00".into(),
                    items: vec![slide("media/green.png", 10)],
                }],
            }],
            periods: vec![],
        };
        Playback::store(&dir.join(PLAYBACK_FILE), &Playback::plan(0, plan)).unwrap();
        let origin = Instant::now();
        let ten_fifty_nine = std::time::UNIX_EPOCH + Duration::from_secs(1_795_600_740);
        let eleven = std::time::UNIX_EPOCH + Duration::from_secs(1_795_600_860);
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update_at(&dir, origin, ten_fifty_nine);
        assert_eq!(show.frame().pixel(400, 400)[0], 200);

        show.update_at(&dir, origin + Duration::from_secs(2), eleven);
        assert_eq!(
            show.frame().pixel(400, 400)[0],
            200,
            "der laufende spot spielt zu ende"
        );
        show.update_at(&dir, origin + Duration::from_secs(10), eleven);
        assert_eq!(show.frame().pixel(400, 400)[1], 180);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_video_plays_and_the_loop_continues() {
        if std::process::Command::new("ffmpeg")
            .arg("-version")
            .output()
            .is_err()
        {
            return;
        }
        let dir = std::env::temp_dir().join(format!("screeno-video-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_png(&dir.join("media").join("red.png"), [200, 0, 0, 255]);
        write_png(&dir.join("media").join("blue.png"), [0, 0, 200, 255]);
        let video = dir.join("media").join("green.mp4");
        let status = std::process::Command::new("ffmpeg")
            .args([
                "-y",
                "-hide_banner",
                "-loglevel",
                "error",
                "-f",
                "lavfi",
                "-i",
                "color=c=lime:s=64x64:d=0.4",
                "-c:v",
                "libx264",
                "-pix_fmt",
                "yuv420p",
                "-an",
            ])
            .arg(&video)
            .status()
            .unwrap();
        assert!(status.success());
        store(
            &dir,
            0,
            vec![
                slide("media/red.png", 10),
                Slide {
                    path: "media/green.mp4".into(),
                    duration_seconds: 1,
                    duration_ms: 1000,
                    fit: Fit::Exact,
                    source_width: 0,
                    source_height: 0,
                },
                slide("media/blue.png", 10),
            ],
        );
        let origin = Instant::now();
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update(&dir, origin);
        assert_eq!(show.frame().pixel(400, 400)[0], 200);

        let at = origin + Duration::from_secs(10);
        let mut green = false;
        for _ in 0..40 {
            show.update(&dir, at);
            let pixel = show.shown(400, 400);
            if pixel[1] > 180 && pixel[0] < 40 {
                green = true;
                break;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        assert!(green, "das video ersetzt das logo");

        show.update(&dir, at + Duration::from_secs(1));
        assert_eq!(
            show.frame().pixel(400, 400)[2],
            200,
            "nach dem video läuft die schleife weiter"
        );
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_missing_video_does_not_stop_the_loop() {
        let dir = std::env::temp_dir().join(format!("screeno-miss-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_png(&dir.join("media").join("red.png"), [200, 0, 0, 255]);
        write_png(&dir.join("media").join("blue.png"), [0, 0, 200, 255]);
        store(
            &dir,
            0,
            vec![
                slide("media/red.png", 10),
                slide("media/gone.mp4", 10),
                slide("media/blue.png", 10),
            ],
        );
        let origin = Instant::now();
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update(&dir, origin);
        show.update(&dir, origin + Duration::from_secs(10));
        let pixel = show.frame().pixel(400, 400);
        assert_eq!(
            pixel[2], 200,
            "ein fehlendes video wird übersprungen, pixel {pixel:?}"
        );
        assert_eq!(pixel[0], 0);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn splash_keeps_the_logo_over_an_existing_loop() {
        let dir = std::env::temp_dir().join(format!("screeno-splash-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_png(&dir.join("media").join("red.png"), [200, 0, 0, 255]);
        store(&dir, 0, vec![slide("media/red.png", 10)]);
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.hold_splash(Duration::from_secs(15));
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(0, 0), [243, 240, 232, 255]);
        assert_ne!(show.frame().pixel(400, 400)[0], 200);
        show.hold_splash(Duration::ZERO);
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(400, 400)[0], 200);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn the_logo_shows_before_the_agent_publishes() {
        let dir = std::env::temp_dir().join(format!("screeno-logo-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(0, 0), [243, 240, 232, 255]);
        assert!(show
            .frame()
            .px
            .chunks(4)
            .any(|p| p[1] > p[0] && p[1] > 60 && p[0] < 80));
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn margin_text_stays_in_the_side_bars() {
        let dir = std::env::temp_dir().join(format!("screeno-margin-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("media")).unwrap();
        write_sized_png(
            &dir.join("media").join("tall.png"),
            400,
            200,
            [200, 0, 0, 255],
        );
        let mut playback = Playback::slides(
            0,
            vec![Slide {
                path: "media/tall.png".into(),
                duration_seconds: 10,
                duration_ms: 0,
                fit: Fit::Exact,
                source_width: 50,
                source_height: 200,
            }],
        );
        playback.margin = screeno_device::Margin {
            mode: screeno_device::MarginMode::Text,
            text: "Heute".into(),
            url: String::new(),
            color: String::new(),
        };
        Playback::store(&dir.join(PLAYBACK_FILE), &playback).unwrap();
        let mut show = Show::new(400, 200);
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(200, 100), [200, 0, 0, 255]);
        assert!(
            (0..80).any(
                |x| (0..200).any(|y| show.frame().pixel(x, y) != [200, 0, 0, 255]
                    && show.frame().pixel(x, y) != [0, 0, 0, 255])
            ),
            "im linken Balken fehlt der Text"
        );
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn the_pairing_code_is_drawn() {
        let dir = std::env::temp_dir().join(format!("screeno-code-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        Playback::store(
            &dir.join(PLAYBACK_FILE),
            &Playback::code(0, "050471".into()),
        )
        .unwrap();
        let mut show = Show::new(FRAME_W, FRAME_H);
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(0, 0), [0, 0, 0, 255]);
        assert!(show.frame().px.chunks(4).any(|p| p == [255, 255, 255, 255]));
        let _ = fs::remove_dir_all(dir);
    }

    fn slide(path: &str, seconds: u32) -> Slide {
        Slide {
            path: path.into(),
            duration_seconds: seconds,
            duration_ms: 0,
            fit: Fit::Exact,
            source_width: 0,
            source_height: 0,
        }
    }

    fn store(dir: &Path, rotation: i32, items: Vec<Slide>) {
        Playback::store(&dir.join(PLAYBACK_FILE), &Playback::slides(rotation, items)).unwrap();
    }

    fn write_png(path: &Path, pixel: [u8; 4]) {
        write_sized_png(path, 1, 1, pixel);
    }

    fn write_sized_png(path: &Path, width: u32, height: u32, pixel: [u8; 4]) {
        let image = image::RgbaImage::from_pixel(width, height, image::Rgba(pixel));
        let mut bytes = Vec::new();
        image::codecs::png::PngEncoder::new(&mut bytes)
            .write_image(
                image.as_raw(),
                width,
                height,
                image::ExtendedColorType::Rgba8,
            )
            .unwrap();
        fs::write(path, bytes).unwrap();
    }
}
