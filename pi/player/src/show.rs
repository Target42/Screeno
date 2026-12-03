//! Was gerade im Ausgang stehen soll. Die Dauer kommt aus der Schleife,
//! die Zeitbasis ist monoton, damit ein Sprung der Uhr keinen Spot überspringt.

use std::collections::HashSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant, SystemTime};

use screeno_device::{
    compose_image, compose_text, decode_image, Fit, Playback, Rgba, Screen, Slide, FRAME_H,
    FRAME_W, PLAYBACK_FILE,
};

pub struct Show {
    playback: Playback,
    signature: String,
    origin: Instant,
    key: String,
    frame: Rgba,
    generation: u64,
    broken: HashSet<String>,
    logged: HashSet<String>,
}

enum Paint {
    Wait,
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
    },
}

impl Paint {
    fn key(&self) -> String {
        match self {
            Paint::Wait => "wait".into(),
            Paint::Text { rotation, text } => format!("text:{rotation}:{text}"),
            Paint::Image {
                rotation,
                fit,
                rel,
                modified,
                ..
            } => format!("image:{rotation}:{fit:?}:{rel}:{modified:?}"),
        }
    }
}

impl Show {
    pub fn new() -> Self {
        Self {
            playback: Playback::wait(0),
            signature: String::new(),
            origin: Instant::now(),
            key: String::new(),
            frame: Rgba::black(FRAME_W, FRAME_H),
            generation: 0,
            broken: HashSet::new(),
            logged: HashSet::new(),
        }
    }

    pub fn update(&mut self, data: &Path, now: Instant) {
        self.reload(data);
        for _ in 0..32 {
            let paint = self.describe(data, now);
            let key = paint.key();
            if key == self.key {
                return;
            }
            match draw(&paint) {
                Ok(frame) => {
                    self.frame = frame;
                    self.key = key;
                    self.generation = self.generation.wrapping_add(1);
                    return;
                }
                Err(rel) => {
                    self.log(&rel, &format!("bild {rel} lässt sich nicht lesen"));
                    self.broken.insert(rel);
                    self.key.clear();
                }
            }
        }
    }

    pub fn frame(&self) -> &Rgba {
        &self.frame
    }

    pub fn generation(&self) -> u64 {
        self.generation
    }

    fn reload(&mut self, data: &Path) {
        match Playback::load(&data.join(PLAYBACK_FILE)) {
            Ok(Some(playback)) if playback != self.playback => self.playback = playback,
            Ok(_) => {}
            Err(err) => self.log("playback", &format!("wiedergabe: {err}")),
        }
    }

    fn describe(&mut self, data: &Path, now: Instant) -> Paint {
        let rotation = self.playback.rotation_degrees;
        match self.playback.screen.clone() {
            Screen::Wait => Paint::Wait,
            Screen::Brand => wordmark(rotation),
            Screen::Code { code } | Screen::Notice { text: code } => Paint::Text {
                rotation,
                text: code,
            },
            Screen::Loop { items } => self.describe_loop(data, rotation, &items, now),
        }
    }

    fn describe_loop(
        &mut self,
        data: &Path,
        rotation: i32,
        items: &[Slide],
        now: Instant,
    ) -> Paint {
        let signature = loop_signature(rotation, items);
        if signature != self.signature {
            self.signature = signature;
            self.origin = now;
            self.broken.clear();
        }
        if items.is_empty() {
            return wordmark(rotation);
        }
        let durations: Vec<u32> = items
            .iter()
            .map(|item| seconds(item.duration_seconds))
            .collect();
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
            return Paint::Image {
                rotation,
                fit: item.fit,
                rel: item.path.clone(),
                path,
                modified,
            };
        }
        wordmark(rotation)
    }

    fn log(&mut self, key: &str, message: &str) {
        if self.logged.insert(key.to_string()) {
            eprintln!("{message}");
        }
    }
}

fn wordmark(rotation: i32) -> Paint {
    Paint::Text {
        rotation,
        text: "Screeno".into(),
    }
}

fn draw(paint: &Paint) -> Result<Rgba, String> {
    match paint {
        Paint::Wait => Ok(Rgba::black(FRAME_W, FRAME_H)),
        Paint::Text { rotation, text } => Ok(compose_text(FRAME_W, FRAME_H, *rotation, text)),
        Paint::Image {
            rotation,
            fit,
            rel,
            path,
            ..
        } => {
            let bytes = fs::read(path).map_err(|_| rel.clone())?;
            let image = decode_image(&bytes).map_err(|_| rel.clone())?;
            Ok(compose_image(FRAME_W, FRAME_H, *rotation, *fit, &image))
        }
    }
}

fn loop_signature(rotation: i32, items: &[Slide]) -> String {
    let mut signature = format!("loop:{rotation}");
    for item in items {
        signature.push('|');
        signature.push_str(&item.path);
        signature.push(':');
        signature.push_str(&item.duration_seconds.to_string());
        signature.push(':');
        signature.push(match item.fit {
            Fit::Exact => 'e',
            Fit::Contain => 'c',
        });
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

pub(crate) fn index_for(durations: &[u32], elapsed: Duration) -> usize {
    if durations.is_empty() {
        return 0;
    }
    let total: u64 = durations.iter().map(|d| u64::from(seconds(*d))).sum();
    if total == 0 {
        return 0;
    }
    let mut rest = elapsed.as_secs() % total;
    for (index, duration) in durations.iter().enumerate() {
        let duration = u64::from(seconds(*duration));
        if rest < duration {
            return index;
        }
        rest -= duration;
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
    use screeno_device::Slide;

    #[test]
    fn index_follows_the_durations_and_wraps() {
        let durations = [10, 5];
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
        let mut show = Show::new();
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
    fn the_pairing_code_is_drawn() {
        let dir = std::env::temp_dir().join(format!("screeno-code-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        Playback::store(
            &dir.join(PLAYBACK_FILE),
            &Playback::code(0, "050471".into()),
        )
        .unwrap();
        let mut show = Show::new();
        show.update(&dir, Instant::now());
        assert_eq!(show.frame().pixel(0, 0), [0, 0, 0, 255]);
        assert!(show.frame().px.chunks(4).any(|p| p == [255, 255, 255, 255]));
        let _ = fs::remove_dir_all(dir);
    }

    fn slide(path: &str, seconds: u32) -> Slide {
        Slide {
            path: path.into(),
            duration_seconds: seconds,
            fit: Fit::Exact,
        }
    }

    fn store(dir: &Path, rotation: i32, items: Vec<Slide>) {
        Playback::store(&dir.join(PLAYBACK_FILE), &Playback::slides(rotation, items)).unwrap();
    }

    fn write_png(path: &Path, pixel: [u8; 4]) {
        let image = image::RgbaImage::from_pixel(1, 1, image::Rgba(pixel));
        let mut bytes = Vec::new();
        image::codecs::png::PngEncoder::new(&mut bytes)
            .write_image(image.as_raw(), 1, 1, image::ExtendedColorType::Rgba8)
            .unwrap();
        fs::write(path, bytes).unwrap();
    }
}
