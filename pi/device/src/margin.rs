//! Einblendung in den freien Balken. Der Spot bleibt in der Mitte, Text und QR
//! stehen nur im schwarzen Rand, und nur wenn der Streifen groß genug ist.

use std::sync::OnceLock;

use fontdue::{Font, FontSettings};
use qrcode::{Color, QrCode};
use serde::{Deserialize, Serialize};

use crate::frame::{dest_rect, Fit, Rgba};

const FONT_BYTES: &[u8] = include_bytes!("../fonts/NotoSans-Regular.ttf");
const WHITE: [u8; 4] = [255, 255, 255, 255];
const BLACK: [u8; 4] = [0, 0, 0, 255];
/// Schmaler als das bleibt der Rand schwarz, sonst wird Schrift und Code gequetscht.
const MIN_BAR: u32 = 96;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum MarginMode {
    #[default]
    Off,
    Text,
    Qr,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Margin {
    #[serde(default)]
    pub mode: MarginMode,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub color: String,
}

impl Margin {
    pub fn active(&self) -> bool {
        match self.mode {
            MarginMode::Off => false,
            MarginMode::Text => !self.text.trim().is_empty(),
            MarginMode::Qr => !self.text.trim().is_empty() && !self.url.trim().is_empty(),
        }
    }

    pub fn background(&self) -> [u8; 4] {
        parse_color(&self.color).unwrap_or(BLACK)
    }

    pub fn ink(&self) -> [u8; 4] {
        let bg = self.background();
        let y = (u32::from(bg[0]) * 299 + u32::from(bg[1]) * 587 + u32::from(bg[2]) * 114) / 1000;
        if y >= 140 {
            BLACK
        } else {
            WHITE
        }
    }

    pub fn pad_rgb(&self) -> [u8; 3] {
        let bg = self.background();
        [bg[0], bg[1], bg[2]]
    }
}

fn parse_color(raw: &str) -> Option<[u8; 4]> {
    let raw = raw.trim();
    if raw.len() != 7 || !raw.starts_with('#') {
        return None;
    }
    let n = u32::from_str_radix(&raw[1..], 16).ok()?;
    Some([
        ((n >> 16) & 0xff) as u8,
        ((n >> 8) & 0xff) as u8,
        (n & 0xff) as u8,
        255,
    ])
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Rect {
    pub x: u32,
    pub y: u32,
    pub w: u32,
    pub h: u32,
}

/// `letterbox` ist derselbe Sitz wie auf dem Server: vollständig, zentriert.
pub fn letterbox(src_w: u32, src_h: u32, dst_w: u32, dst_h: u32) -> Rect {
    if src_w == 0 || src_h == 0 || dst_w == 0 || dst_h == 0 {
        return Rect {
            x: 0,
            y: 0,
            w: dst_w,
            h: dst_h,
        };
    }
    let mut scale = dst_w as f64 / src_w as f64;
    let along = dst_h as f64 / src_h as f64;
    if along < scale {
        scale = along;
    }
    let mut nw = (src_w as f64 * scale).round() as u32;
    let mut nh = (src_h as f64 * scale).round() as u32;
    if nw < 1 {
        nw = 1;
    }
    if nh < 1 {
        nh = 1;
    }
    if nw > dst_w {
        nw = dst_w;
    }
    if nh > dst_h {
        nh = dst_h;
    }
    Rect {
        x: (dst_w - nw) / 2,
        y: (dst_h - nh) / 2,
        w: nw,
        h: nh,
    }
}

/// `content_on_screen` legt den Spot in die Fläche, die der Player zeigt.
pub fn content_on_screen(
    file_w: u32,
    file_h: u32,
    source_w: u32,
    source_h: u32,
    canvas_w: u32,
    canvas_h: u32,
    fit: Fit,
) -> Rect {
    let inner = if source_w > 0 && source_h > 0 {
        letterbox(source_w, source_h, file_w, file_h)
    } else {
        Rect {
            x: 0,
            y: 0,
            w: file_w,
            h: file_h,
        }
    };
    let (dx, dy, dw, dh) = dest_rect(fit, file_w, file_h, canvas_w, canvas_h);
    if file_w == 0 || file_h == 0 || dw == 0 || dh == 0 {
        return Rect {
            x: dx,
            y: dy,
            w: dw,
            h: dh,
        };
    }
    Rect {
        x: dx + inner.x.saturating_mul(dw) / file_w,
        y: dy + inner.y.saturating_mul(dh) / file_h,
        w: (inner.w.saturating_mul(dw) / file_w).max(1),
        h: (inner.h.saturating_mul(dh) / file_h).max(1),
    }
}

/// `paint_margin` setzt Text und QR in die freien Balken der Betrachterfläche.
pub fn paint_margin(viewer: &mut Rgba, content: Rect, margin: &Margin) {
    if !margin.active() || viewer.width == 0 || viewer.height == 0 {
        return;
    }
    let left = content.x;
    let right = viewer
        .width
        .saturating_sub(content.x.saturating_add(content.w));
    let top = content.y;
    let bottom = viewer
        .height
        .saturating_sub(content.y.saturating_add(content.h));
    if left >= MIN_BAR && right >= MIN_BAR {
        paint_bar(
            viewer,
            Rect {
                x: 0,
                y: 0,
                w: left,
                h: viewer.height,
            },
            margin,
            true,
        );
        paint_bar(
            viewer,
            Rect {
                x: viewer.width - right,
                y: 0,
                w: right,
                h: viewer.height,
            },
            margin,
            true,
        );
        return;
    }
    if top >= MIN_BAR && bottom >= MIN_BAR {
        paint_bar(
            viewer,
            Rect {
                x: 0,
                y: 0,
                w: viewer.width,
                h: top,
            },
            margin,
            false,
        );
        paint_bar(
            viewer,
            Rect {
                x: 0,
                y: viewer.height - bottom,
                w: viewer.width,
                h: bottom,
            },
            margin,
            false,
        );
    }
}

fn paint_bar(viewer: &mut Rgba, bar: Rect, margin: &Margin, vertical: bool) {
    let pad = (bar.w.min(bar.h) / 12).max(8);
    if bar.w <= pad * 2 || bar.h <= pad * 2 {
        return;
    }
    let inner = Rect {
        x: bar.x + pad,
        y: bar.y + pad,
        w: bar.w - pad * 2,
        h: bar.h - pad * 2,
    };
    let want_qr = margin.mode == MarginMode::Qr;
    let ink = margin.ink();
    let qr_side = if want_qr { qr_size(inner, vertical) } else { 0 };
    if vertical {
        let text_h = if qr_side > 0 {
            inner.h.saturating_sub(qr_side + pad)
        } else {
            inner.h
        };
        draw_text_block(
            viewer,
            Rect {
                x: inner.x,
                y: inner.y,
                w: inner.w,
                h: text_h,
            },
            margin.text.trim(),
            ink,
        );
        if qr_side > 0 {
            let qx = inner.x + inner.w.saturating_sub(qr_side) / 2;
            let qy = inner.y + inner.h.saturating_sub(qr_side);
            draw_qr(viewer, qx, qy, qr_side, margin.url.trim());
        }
        return;
    }
    let text_w = if qr_side > 0 {
        inner.w.saturating_sub(qr_side + pad)
    } else {
        inner.w
    };
    draw_text_block(
        viewer,
        Rect {
            x: inner.x,
            y: inner.y,
            w: text_w,
            h: inner.h,
        },
        margin.text.trim(),
        ink,
    );
    if qr_side > 0 {
        let qx = inner.x + inner.w.saturating_sub(qr_side);
        let qy = inner.y + inner.h.saturating_sub(qr_side) / 2;
        draw_qr(viewer, qx, qy, qr_side, margin.url.trim());
    }
}

fn qr_size(inner: Rect, vertical: bool) -> u32 {
    let side = if vertical {
        inner.w.min(inner.h / 2)
    } else {
        inner.h.min(inner.w / 2)
    };
    if side < 72 {
        0
    } else {
        side
    }
}

fn draw_qr(viewer: &mut Rgba, x: u32, y: u32, side: u32, url: &str) {
    let Ok(code) = QrCode::new(url.as_bytes()) else {
        return;
    };
    let modules = code.width() as u32;
    if modules == 0 || side < modules + 8 {
        return;
    }
    fill_rect(viewer, x, y, side, side, WHITE);
    let quiet = (side / (modules + 8)).max(1);
    let usable = side.saturating_sub(quiet * 2);
    let scale = (usable / modules).max(1);
    let drawn = scale * modules;
    let ox = x + (side - drawn) / 2;
    let oy = y + (side - drawn) / 2;
    for my in 0..modules {
        for mx in 0..modules {
            if code[(mx as usize, my as usize)] != Color::Dark {
                continue;
            }
            fill_rect(
                viewer,
                ox + mx * scale,
                oy + my * scale,
                scale,
                scale,
                BLACK,
            );
        }
    }
}

fn draw_text_block(viewer: &mut Rgba, area: Rect, text: &str, ink: [u8; 4]) {
    if text.is_empty() || area.w < 8 || area.h < 8 {
        return;
    }
    let font = font();
    let mut size = (area.w / 8).clamp(14, 42) as f32;
    let lines = loop {
        let wrapped = wrap(font, text, size, area.w as f32);
        let line_h = line_height(font, size);
        if wrapped.len() as f32 * line_h <= area.h as f32 || size <= 14.0 {
            break wrapped;
        }
        size -= 1.0;
    };
    let line_h = line_height(font, size);
    let block_h = (lines.len() as f32 * line_h).min(area.h as f32);
    let mut y = area.y as f32 + (area.h as f32 - block_h) / 2.0;
    for line in lines {
        draw_line(viewer, font, &line, size, area.x as f32, y, area.w as f32, ink);
        y += line_h;
        if y > (area.y + area.h) as f32 {
            break;
        }
    }
}

fn wrap(font: &Font, text: &str, size: f32, max_w: f32) -> Vec<String> {
    let mut lines = Vec::new();
    let mut current = String::new();
    for word in text.split_whitespace() {
        let candidate = if current.is_empty() {
            word.to_string()
        } else {
            format!("{current} {word}")
        };
        if text_width(font, &candidate, size) <= max_w || current.is_empty() {
            current = candidate;
        } else {
            lines.push(current);
            current = word.to_string();
        }
    }
    if !current.is_empty() {
        lines.push(current);
    }
    lines
}

fn draw_line(
    viewer: &mut Rgba,
    font: &Font,
    line: &str,
    size: f32,
    x: f32,
    y: f32,
    max_w: f32,
    ink: [u8; 4],
) {
    let width = text_width(font, line, size);
    let mut cursor = x + ((max_w - width) / 2.0).max(0.0);
    let ascent = font
        .horizontal_line_metrics(size)
        .map(|m| m.ascent)
        .unwrap_or(size);
    let baseline = y + ascent;
    for ch in line.chars() {
        let (metrics, bitmap) = font.rasterize(ch, size);
        let gx = cursor + metrics.xmin as f32;
        let gy = baseline - metrics.ymin as f32 - metrics.height as f32;
        blit_glyph(viewer, &bitmap, metrics.width, metrics.height, gx, gy, ink);
        cursor += metrics.advance_width;
    }
}

fn blit_glyph(viewer: &mut Rgba, bitmap: &[u8], w: usize, h: usize, x: f32, y: f32, ink: [u8; 4]) {
    for row in 0..h {
        for col in 0..w {
            let alpha = bitmap[row * w + col];
            if alpha == 0 {
                continue;
            }
            let px = x.round() as i32 + col as i32;
            let py = y.round() as i32 + row as i32;
            if px < 0 || py < 0 {
                continue;
            }
            let px = px as u32;
            let py = py as u32;
            if px >= viewer.width || py >= viewer.height {
                continue;
            }
            let dst = viewer.pixel(px, py);
            viewer.set(px, py, blend(dst, ink, alpha));
        }
    }
}

fn blend(dst: [u8; 4], src: [u8; 4], alpha: u8) -> [u8; 4] {
    let a = alpha as u16;
    let ia = 255 - a;
    [
        ((src[0] as u16 * a + dst[0] as u16 * ia) / 255) as u8,
        ((src[1] as u16 * a + dst[1] as u16 * ia) / 255) as u8,
        ((src[2] as u16 * a + dst[2] as u16 * ia) / 255) as u8,
        255,
    ]
}

fn text_width(font: &Font, text: &str, size: f32) -> f32 {
    text.chars()
        .map(|ch| font.metrics(ch, size).advance_width)
        .sum()
}

fn line_height(font: &Font, size: f32) -> f32 {
    font.horizontal_line_metrics(size)
        .map(|m| m.new_line_size)
        .unwrap_or(size * 1.25)
}

fn fill_rect(viewer: &mut Rgba, x: u32, y: u32, w: u32, h: u32, color: [u8; 4]) {
    for py in y..y.saturating_add(h).min(viewer.height) {
        for px in x..x.saturating_add(w).min(viewer.width) {
            viewer.set(px, py, color);
        }
    }
}

fn font() -> &'static Font {
    static FONT: OnceLock<Font> = OnceLock::new();
    FONT.get_or_init(|| Font::from_bytes(FONT_BYTES, FontSettings::default()).expect("Noto Sans"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn portrait_source_leaves_side_bars() {
        let spot = letterbox(1080, 1920, 1920, 1080);
        assert_eq!(spot.h, 1080);
        assert!(spot.w < 1920);
        assert!(spot.x >= MIN_BAR);
    }

    #[test]
    fn background_defaults_to_black() {
        assert_eq!(Margin::default().background(), [0, 0, 0, 255]);
        let margin = Margin {
            color: "#1f6b4a".into(),
            ..Margin::default()
        };
        assert_eq!(margin.background(), [0x1f, 0x6b, 0x4a, 255]);
        assert_eq!(margin.ink(), [255, 255, 255, 255]);
    }

    #[test]
    fn full_hd_spot_has_no_side_bars() {
        let spot = letterbox(1920, 1080, 1920, 1080);
        assert_eq!((spot.x, spot.y, spot.w, spot.h), (0, 0, 1920, 1080));
    }

    #[test]
    fn text_lands_in_the_bar_and_spares_the_spot() {
        let mut frame = Rgba::black(400, 200);
        for y in 0..200 {
            for x in 120..280 {
                frame.set(x, y, [200, 0, 0, 255]);
            }
        }
        let margin = Margin {
            mode: MarginMode::Text,
            text: "Mittagstisch".into(),
            url: String::new(),
            color: String::new(),
        };
        paint_margin(
            &mut frame,
            Rect {
                x: 120,
                y: 0,
                w: 160,
                h: 200,
            },
            &margin,
        );
        assert_eq!(frame.pixel(200, 100), [200, 0, 0, 255]);
        assert!(
            (0..120).any(|x| (0..200).any(|y| frame.pixel(x, y) != [0, 0, 0, 255])),
            "im linken Balken fehlt der Text"
        );
    }

    #[test]
    fn narrow_bars_stay_empty() {
        let mut frame = Rgba::black(200, 200);
        let margin = Margin {
            mode: MarginMode::Text,
            text: "Hallo".into(),
            url: String::new(),
            color: String::new(),
        };
        paint_margin(
            &mut frame,
            Rect {
                x: 20,
                y: 0,
                w: 160,
                h: 200,
            },
            &margin,
        );
        assert!(frame.px.chunks(4).all(|p| p == [0, 0, 0, 255]));
    }
}
