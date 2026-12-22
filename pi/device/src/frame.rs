//! Bild für den HDMI-Ausgang. Die Größe kommt vom Bildschirm, die Drehung
//! übernimmt der Player. `contain` zeigt die Fassung vollständig und zentriert,
//! der Rest bleibt schwarz.

use std::sync::OnceLock;

use crate::font;

pub const FRAME_W: u32 = 1920;
pub const FRAME_H: u32 = 1080;

const WHITE: [u8; 4] = [255, 255, 255, 255];
const BLACK: [u8; 4] = [0, 0, 0, 255];
const PAPER: [u8; 4] = [243, 240, 232, 255];

#[derive(Clone, Copy, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Fit {
    Exact,
    Contain,
}

impl Default for Fit {
    fn default() -> Self {
        Fit::Exact
    }
}

impl Fit {
    pub fn parse(value: &str) -> Self {
        if value == "contain" {
            Fit::Contain
        } else {
            Fit::Exact
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Rgba {
    pub width: u32,
    pub height: u32,
    pub px: Vec<u8>,
}

impl Rgba {
    pub fn black(width: u32, height: u32) -> Self {
        let n = (width as usize) * (height as usize) * 4;
        let mut px = vec![0u8; n];
        for pixel in px.chunks_exact_mut(4) {
            pixel[3] = 255;
        }
        Self { width, height, px }
    }

    pub fn solid(width: u32, height: u32, color: [u8; 4]) -> Self {
        let mut image = Self::black(width, height);
        for y in 0..height {
            for x in 0..width {
                image.set(x, y, color);
            }
        }
        image
    }

    pub fn pixel(&self, x: u32, y: u32) -> [u8; 4] {
        let i = ((y * self.width + x) * 4) as usize;
        [self.px[i], self.px[i + 1], self.px[i + 2], self.px[i + 3]]
    }

    pub fn set(&mut self, x: u32, y: u32, color: [u8; 4]) {
        if x >= self.width || y >= self.height {
            return;
        }
        let i = ((y * self.width + x) * 4) as usize;
        self.px[i..i + 4].copy_from_slice(&color);
    }

    /// `sample` nimmt den nächsten Pixel, wenn das Bild auf eine andere Größe geht.
    pub fn sample(&self, x: u32, y: u32, dst_w: u32, dst_h: u32) -> [u8; 4] {
        if self.width == 0 || self.height == 0 || dst_w == 0 || dst_h == 0 {
            return BLACK;
        }
        let sx = ((u64::from(x) * u64::from(self.width)) / u64::from(dst_w)) as u32;
        let sy = ((u64::from(y) * u64::from(self.height)) / u64::from(dst_h)) as u32;
        self.pixel(sx.min(self.width - 1), sy.min(self.height - 1))
    }
}

/// `decode_image` liest ein JPEG oder PNG in die Fassung, die der Player zeichnet.
pub fn decode_image(bytes: &[u8]) -> Result<Rgba, String> {
    let image = image::load_from_memory(bytes).map_err(|e| e.to_string())?;
    let image = image.to_rgba8();
    let (width, height) = image.dimensions();
    if width == 0 || height == 0 {
        return Err("Bild ist leer".into());
    }
    if width > 4096 || height > 4096 {
        return Err("Bild ist zu groß".into());
    }
    Ok(Rgba {
        width,
        height,
        px: image.into_raw(),
    })
}

/// `compose_image` setzt die Fassung in den HDMI-Puffer und dreht sie danach.
pub fn compose_image(fb_w: u32, fb_h: u32, rotation: i32, fit: Fit, image: &Rgba) -> Rgba {
    compose_spot(
        fb_w,
        fb_h,
        rotation,
        fit,
        image,
        0,
        0,
        &crate::margin::Margin::default(),
    )
}

/// `compose_spot` setzt die Fassung, blendet den Rand ein und dreht danach.
pub fn compose_spot(
    fb_w: u32,
    fb_h: u32,
    rotation: i32,
    fit: Fit,
    image: &Rgba,
    source_w: u32,
    source_h: u32,
    margin: &crate::margin::Margin,
) -> Rgba {
    let rotation = normalize(rotation);
    let (vw, vh) = viewer_size(fb_w, fb_h, rotation);
    let mut viewer = Rgba::solid(vw, vh, margin.background());
    blit(&mut viewer, image, fit);
    let content = crate::margin::content_on_screen(
        image.width,
        image.height,
        source_w,
        source_h,
        vw,
        vh,
        fit,
    );
    crate::margin::paint_margin(&mut viewer, content, margin);
    orient(viewer, rotation)
}

/// `overlay_video` legt den Rand auf ein schon gesetztes Videobild.
/// `native` heißt: der Puffer hat die Dateigröße, die Anzeige vergrößert ihn.
pub fn overlay_video(
    frame: &mut Rgba,
    rotation: i32,
    fit: Fit,
    file_w: u32,
    file_h: u32,
    source_w: u32,
    source_h: u32,
    native: bool,
    margin: &crate::margin::Margin,
) {
    if !margin.active() && margin.background() == [0, 0, 0, 255] {
        return;
    }
    let rotation = normalize(rotation);
    if rotation == 0 {
        let (canvas_w, canvas_h) = (frame.width, frame.height);
        let fit = if native { Fit::Exact } else { fit };
        let content = crate::margin::content_on_screen(
            file_w.max(1),
            file_h.max(1),
            source_w,
            source_h,
            canvas_w,
            canvas_h,
            fit,
        );
        fill_outside(frame, content, margin.background());
        crate::margin::paint_margin(frame, content, margin);
        return;
    }
    let mut viewer = unorient(frame.clone(), rotation);
    let content = crate::margin::content_on_screen(
        file_w.max(1),
        file_h.max(1),
        source_w,
        source_h,
        viewer.width,
        viewer.height,
        fit,
    );
    fill_outside(&mut viewer, content, margin.background());
    crate::margin::paint_margin(&mut viewer, content, margin);
    *frame = orient(viewer, rotation);
}

/// `compose_brand` setzt das Screeno-Logo auf den hellen Grund und dreht es in den HDMI-Puffer.
pub fn compose_brand(fb_w: u32, fb_h: u32, rotation: i32) -> Rgba {
    let rotation = normalize(rotation);
    let (vw, vh) = viewer_size(fb_w, fb_h, rotation);
    let mut viewer = Rgba::solid(vw, vh, PAPER);
    blit_logo(&mut viewer, brand_logo());
    orient(viewer, rotation)
}

fn brand_logo() -> &'static Rgba {
    static LOGO: OnceLock<Rgba> = OnceLock::new();
    LOGO.get_or_init(|| {
        decode_image(include_bytes!("../../../brand/logo.png")).expect("Screeno-Logo")
    })
}

/// `compose_text` zeichnet Ziffern, das Wort Screeno oder einen Hinweis aufrecht in den HDMI-Puffer.
pub fn compose_text(fb_w: u32, fb_h: u32, rotation: i32, text: &str) -> Rgba {
    let rotation = normalize(rotation);
    let (vw, vh) = viewer_size(fb_w, fb_h, rotation);
    let mut viewer = Rgba::black(vw, vh);
    draw_text(&mut viewer, text);
    orient(viewer, rotation)
}

fn normalize(rotation: i32) -> i32 {
    match rotation {
        90 => 90,
        180 => 180,
        270 => 270,
        _ => 0,
    }
}

fn viewer_size(fb_w: u32, fb_h: u32, rotation: i32) -> (u32, u32) {
    if rotation == 90 || rotation == 270 {
        (fb_h, fb_w)
    } else {
        (fb_w, fb_h)
    }
}

fn orient(viewer: Rgba, rotation: i32) -> Rgba {
    match rotation {
        90 => rotate90(viewer),
        180 => rotate180(viewer),
        270 => rotate270(viewer),
        _ => viewer,
    }
}

fn unorient(hdmi: Rgba, rotation: i32) -> Rgba {
    match rotation {
        90 => rotate270(hdmi),
        180 => rotate180(hdmi),
        270 => rotate90(hdmi),
        _ => hdmi,
    }
}

/// 180°. Das Panel steht quer und überkopf.
fn rotate180(src: Rgba) -> Rgba {
    let mut dst = Rgba::black(src.width, src.height);
    for y in 0..src.height {
        for x in 0..src.width {
            dst.set(src.width - 1 - x, src.height - 1 - y, src.pixel(x, y));
        }
    }
    dst
}

/// 90° im Uhrzeigersinn. Die linke Kante der Querlage liegt dann unten.
fn rotate90(src: Rgba) -> Rgba {
    let mut dst = Rgba::black(src.height, src.width);
    for y in 0..src.height {
        for x in 0..src.width {
            let dx = src.height - 1 - y;
            let dy = x;
            dst.set(dx, dy, src.pixel(x, y));
        }
    }
    dst
}

/// 270° im Uhrzeigersinn. Die rechte Kante der Querlage liegt dann unten.
fn rotate270(src: Rgba) -> Rgba {
    let mut dst = Rgba::black(src.height, src.width);
    for y in 0..src.height {
        for x in 0..src.width {
            let dx = y;
            let dy = src.width - 1 - x;
            dst.set(dx, dy, src.pixel(x, y));
        }
    }
    dst
}

fn fill_outside(frame: &mut Rgba, content: crate::margin::Rect, color: [u8; 4]) {
    if color == [0, 0, 0, 255] {
        return;
    }
    for y in 0..frame.height {
        for x in 0..frame.width {
            let inside = x >= content.x
                && y >= content.y
                && x < content.x.saturating_add(content.w)
                && y < content.y.saturating_add(content.h);
            if !inside {
                frame.set(x, y, color);
            }
        }
    }
}

fn blit(dst: &mut Rgba, src: &Rgba, fit: Fit) {
    if src.width == 0 || src.height == 0 || dst.width == 0 || dst.height == 0 {
        return;
    }
    let (x, y, w, h) = dest_rect(fit, src.width, src.height, dst.width, dst.height);
    if w == 0 || h == 0 {
        return;
    }
    for dy in 0..h {
        for dx in 0..w {
            let sx = ((u64::from(dx) * u64::from(src.width)) / u64::from(w)) as u32;
            let sy = ((u64::from(dy) * u64::from(src.height)) / u64::from(h)) as u32;
            let color = src.pixel(sx.min(src.width - 1), sy.min(src.height - 1));
            dst.set(x + dx, y + dy, color);
        }
    }
}

fn blit_logo(dst: &mut Rgba, src: &Rgba) {
    if src.width == 0 || src.height == 0 || dst.width == 0 || dst.height == 0 {
        return;
    }
    let (x0, y0, w, h) = dest_rect(Fit::Contain, src.width, src.height, dst.width, dst.height);
    if w == 0 || h == 0 {
        return;
    }
    let Some(src_img) = image::RgbaImage::from_raw(src.width, src.height, src.px.clone()) else {
        return;
    };
    let scaled = image::imageops::resize(&src_img, w, h, image::imageops::FilterType::CatmullRom);
    for dy in 0..h {
        for dx in 0..w {
            dst.set(x0 + dx, y0 + dy, scaled.get_pixel(dx, dy).0);
        }
    }
}

pub fn dest_rect(fit: Fit, sw: u32, sh: u32, dw: u32, dh: u32) -> (u32, u32, u32, u32) {
    if sw == 0 || sh == 0 || dw == 0 || dh == 0 {
        return (0, 0, 0, 0);
    }
    if fit == Fit::Exact {
        return (0, 0, dw, dh);
    }
    // Die kleinere der beiden Achsen bestimmt den Maßstab, damit alles sichtbar bleibt.
    let (w, h) = if u64::from(dw) * u64::from(sh) <= u64::from(dh) * u64::from(sw) {
        let h = ((u64::from(dw) * u64::from(sh)) / u64::from(sw)) as u32;
        (dw, h.max(1))
    } else {
        let w = ((u64::from(dh) * u64::from(sw)) / u64::from(sh)) as u32;
        (w.max(1), dh)
    };
    let w = w.min(dw);
    let h = h.min(dh);
    ((dw - w) / 2, (dh - h) / 2, w, h)
}

fn draw_text(buf: &mut Rgba, text: &str) {
    let glyphs: Vec<[u8; 7]> = text.chars().filter_map(font::rows).collect();
    if glyphs.is_empty() || buf.width == 0 || buf.height == 0 {
        return;
    }
    let scale = text_scale(buf.width, buf.height, glyphs.len() as u32);
    let gap = scale;
    let gw = 5 * scale;
    let gh = 7 * scale;
    let n = glyphs.len() as u32;
    let total = n * gw + (n - 1) * gap;
    let x0 = buf.width.saturating_sub(total) / 2;
    let y0 = buf.height.saturating_sub(gh) / 2;
    for (i, rows) in glyphs.iter().enumerate() {
        let ox = x0 + i as u32 * (gw + gap);
        for (ry, row) in rows.iter().enumerate() {
            for rx in 0..5u32 {
                if row & (1 << (4 - rx)) == 0 {
                    continue;
                }
                let px = ox + rx * scale;
                let py = y0 + ry as u32 * scale;
                for dy in 0..scale {
                    for dx in 0..scale {
                        buf.set(px + dx, py + dy, WHITE);
                    }
                }
            }
        }
    }
}

fn text_scale(width: u32, height: u32, count: u32) -> u32 {
    if count == 0 {
        return 1;
    }
    let by_w = (width * 86 / 100) / (count * 5 + count - 1).max(1);
    let by_h = (height * 60 / 100) / 7;
    by_w.min(by_h).max(1)
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::ImageEncoder;

    #[test]
    fn exact_stretches_and_contain_leaves_black_bars() {
        let red = Rgba::solid(1, 1, [255, 0, 0, 255]);
        let exact = compose_image(4, 4, 0, Fit::Exact, &red);
        assert!(exact.px.chunks(4).all(|p| p == [255, 0, 0, 255]));

        let wide = Rgba::solid(4, 2, [255, 255, 255, 255]);
        let contained = compose_image(4, 4, 0, Fit::Contain, &wide);
        assert_eq!(contained.pixel(0, 0), [0, 0, 0, 255]);
        assert_eq!(contained.pixel(0, 1), [255, 255, 255, 255]);
        assert_eq!(contained.pixel(3, 2), [255, 255, 255, 255]);
        assert_eq!(contained.pixel(0, 3), [0, 0, 0, 255]);
    }

    #[test]
    fn rotation_moves_the_top_left_pixel_onto_the_hdmi_buffer() {
        let mut image = Rgba::black(2, 4);
        image.set(0, 0, [255, 0, 0, 255]);
        let turned = compose_image(4, 2, 90, Fit::Exact, &image);
        assert_eq!(turned.width, 4);
        assert_eq!(turned.height, 2);
        assert_eq!(turned.pixel(3, 0), [255, 0, 0, 255]);
        assert_eq!(turned.pixel(0, 0), [0, 0, 0, 255]);

        let other = compose_image(4, 2, 270, Fit::Exact, &image);
        assert_eq!(other.pixel(0, 1), [255, 0, 0, 255]);
        assert_eq!(other.pixel(3, 0), [0, 0, 0, 255]);

        let mut wide = Rgba::black(4, 2);
        wide.set(0, 0, [255, 0, 0, 255]);
        let upside = compose_image(4, 2, 180, Fit::Exact, &wide);
        assert_eq!((upside.width, upside.height), (4, 2));
        assert_eq!(upside.pixel(3, 1), [255, 0, 0, 255]);
        assert_eq!(upside.pixel(0, 0), [0, 0, 0, 255]);
    }

    #[test]
    fn code_is_white_on_black_and_rotation_changes_the_buffer() {
        let straight = compose_text(32, 16, 0, "12");
        let turned = compose_text(32, 16, 90, "12");
        assert_eq!(straight.pixel(0, 0), [0, 0, 0, 255]);
        assert!(straight.px.chunks(4).any(|p| p == [255, 255, 255, 255]));
        assert_ne!(straight.px, turned.px);
        assert_eq!(compose_text(32, 16, 0, "Screeno").width, 32);
    }

    #[test]
    fn brand_logo_sits_on_paper_and_turns() {
        let frame = compose_brand(320, 180, 0);
        assert_eq!(frame.pixel(0, 0), PAPER);
        assert!(
            frame
                .px
                .chunks(4)
                .any(|p| p[1] > p[0] && p[1] > 60 && p[0] < 80),
            "das grün der bildschirme fehlt"
        );
        let turned = compose_brand(320, 180, 90);
        assert_eq!((turned.width, turned.height), (320, 180));
        assert_ne!(frame.px, turned.px);
    }

    #[test]
    fn decodes_a_png() {
        let image = image::RgbaImage::from_pixel(1, 1, image::Rgba([10, 20, 30, 255]));
        let mut bytes = Vec::new();
        image::codecs::png::PngEncoder::new(&mut bytes)
            .write_image(image.as_raw(), 1, 1, image::ExtendedColorType::Rgba8)
            .unwrap();
        let decoded = decode_image(&bytes).unwrap();
        assert_eq!(decoded.pixel(0, 0), [10, 20, 30, 255]);
    }
}
