//! Fenster für den Entwicklungsrechner. Auf dem Pi bleibt dieser Weg aus,
//! solange `/dev/fb0` sich öffnen lässt.

use std::path::Path;
use std::thread;
use std::time::Instant;

use minifb::{Key, Window, WindowOptions};

use crate::show::{pack_xrgb, Show};

pub fn run(data: &Path, fullscreen: bool) -> Result<(), String> {
    let (width, height) = if fullscreen {
        (1920, 1080)
    } else {
        (1280, 720)
    };
    let mut window = Window::new(
        "Screeno",
        width,
        height,
        WindowOptions {
            borderless: fullscreen,
            title: !fullscreen,
            resize: !fullscreen,
            scale: minifb::Scale::X1,
            ..WindowOptions::default()
        },
    )
    .map_err(|err| err.to_string())?;
    if fullscreen {
        eprintln!("ausgabe vollbild");
    } else {
        eprintln!("ausgabe fenster");
    }

    let mut show = Show::new(width as u32, height as u32);
    let mut packed = Vec::new();
    let mut generation = u64::MAX;
    let mut pulse = crate::alive::Pulse::new(data);
    while window.is_open() && !window.is_key_down(Key::Escape) {
        pulse.tick();
        show.update(data, Instant::now());
        if show.generation() != generation {
            if let Some((_, _, raw)) = show.video_bgr0() {
                copy_bgr0(&mut packed, raw, (width * height) as usize);
            } else {
                packed = pack_xrgb(show.frame(), width as u32, height as u32);
            }
            generation = show.generation();
        }
        if window.update_with_buffer(&packed, width, height).is_err() {
            break;
        }
        thread::sleep(show.pace());
    }
    Ok(())
}

/// `bgr0` liegt im Speicher schon als das 0RGB, das das Fenster erwartet.
fn copy_bgr0(packed: &mut Vec<u32>, raw: &[u8], pixels: usize) {
    packed.resize(pixels, 0);
    let bytes = pixels.saturating_mul(4).min(raw.len());
    let dst =
        unsafe { std::slice::from_raw_parts_mut(packed.as_mut_ptr() as *mut u8, packed.len() * 4) };
    dst[..bytes].copy_from_slice(&raw[..bytes]);
    if bytes < dst.len() {
        dst[bytes..].fill(0);
    }
}
