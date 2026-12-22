//! Framebuffer des Pi. Die Auflösung lässt der Bildschirm. Wir ändern den Modus
//! nicht, sondern schreiben die Pixel in den laufenden Puffer und merken uns die Größe.

use std::path::Path;

#[cfg(target_os = "linux")]
pub fn run(data: &Path) -> Result<(), String> {
    linux::run(data)
}

#[cfg(not(target_os = "linux"))]
pub fn run(_data: &Path) -> Result<(), String> {
    Err("Der Framebuffer steht nur unter Linux bereit".into())
}

#[cfg(target_os = "linux")]
mod linux {
    use std::fs::{File, OpenOptions};
    use std::io::Write;
    use std::os::fd::AsRawFd;
    use std::os::unix::fs::FileExt;
    use std::path::Path;
    use std::thread;
    use std::time::{Duration, Instant};

    use screeno_device::{just_booted, Rgba, ScreenSize, SCREEN_FILE, SPLASH_HOLD};

    use super::{FbFix, FbVar, FBIOGET_FSCREENINFO, FBIOGET_VSCREENINFO, FBIOPAN_DISPLAY};
    use crate::show::Show;

    pub fn run(data: &Path) -> Result<(), String> {
        // HDMI und der Treiber kommen oft erst nach multi-user. Ein früher
        // Abbruch zählt bei systemd als Fehlstart, und nach wenigen Versuchen
        // bleibt der Bildschirm schwarz, während der Agent weiterläuft.
        let mut screens = wait_for_framebuffers();
        let primary = &screens[0];
        eprintln!(
            "ausgabe framebuffer {}x{} {}bpp",
            primary.width, primary.height, primary.bits
        );
        if let Some(size) = ScreenSize::new(primary.width, primary.height) {
            if let Err(err) = ScreenSize::store(&data.join(SCREEN_FILE), size) {
                eprintln!("bildschirm: {err}");
            }
        }
        // Die Konsole schreibt sonst danach einen leeren Schirm über den Code.
        claim_console();
        let pixels = if primary.is_rgb565() {
            crate::film::Pixels::Rgb565
        } else {
            crate::film::Pixels::Bgr0
        };
        let screen_w = primary.width;
        let screen_h = primary.height;
        let mut show = Show::with_pixels(screen_w, screen_h, pixels);
        if just_booted() {
            show.hold_splash(SPLASH_HOLD);
        }
        let mut plane = match crate::plane::Plane::open() {
            Ok(plane) => {
                eprintln!("ausgabe ebene");
                show.use_plane_scale();
                Some(plane)
            }
            Err(err) => {
                eprintln!("ebene: {err}");
                None
            }
        };
        let mut generation = u64::MAX;
        let mut painted = Instant::now() - Duration::from_secs(2);
        let mut backdrop_on = false;
        let mut pulse = crate::alive::Pulse::new(data);
        loop {
            pulse.tick();
            show.update(data, Instant::now());
            let due = painted.elapsed() >= Duration::from_secs(1);
            if show.generation() != generation || due {
                let fit = show.video_fit();
                if let Some((width, height, raw)) = show.video_bgr0() {
                    if plane.is_some() && !backdrop_on {
                        present_all(&mut screens, &show.backdrop())?;
                        backdrop_on = true;
                    }
                    let on_plane = plane.as_mut().is_some_and(|plane| {
                        plane.present(width, height, raw, fit, screen_w, screen_h)
                    });
                    if !on_plane && width == screen_w && height == screen_h {
                        present_bgr0_all(&mut screens, width, height, raw)?;
                        backdrop_on = false;
                    }
                } else {
                    if let Some(plane) = plane.as_mut() {
                        plane.hide();
                    }
                    present_all(&mut screens, show.frame())?;
                    backdrop_on = false;
                }
                generation = show.generation();
                painted = Instant::now();
            }
            thread::sleep(show.pace());
        }
    }

    fn wait_for_framebuffers() -> Vec<Fb> {
        let mut seen = String::new();
        loop {
            let found = open_framebuffers();
            if !found.is_empty() {
                return found;
            }
            let err = match Fb::open("/dev/fb0") {
                Ok(_) => "Framebuffer ohne Bild".to_string(),
                Err(err) => err,
            };
            if err != seen {
                eprintln!("framebuffer: {err}");
                seen = err;
            }
            thread::sleep(Duration::from_secs(1));
        }
    }

    fn open_framebuffers() -> Vec<Fb> {
        let mut found = Vec::new();
        for path in ["/dev/fb0", "/dev/fb1"] {
            match Fb::open(path) {
                Ok(fb) => found.push(fb),
                Err(err) => {
                    if path == "/dev/fb1" && !Path::new(path).exists() {
                        continue;
                    }
                    if path == "/dev/fb0" {
                        continue;
                    }
                    eprintln!("framebuffer {path}: {err}");
                }
            }
        }
        found
    }

    fn present_bgr0_all(
        screens: &mut [Fb],
        width: u32,
        height: u32,
        raw: &[u8],
    ) -> Result<(), String> {
        let mut primary = None;
        for (index, screen) in screens.iter_mut().enumerate() {
            if let Err(err) = screen.present_bgr0(width, height, raw) {
                if index == 0 {
                    primary = Some(err);
                } else {
                    eprintln!("framebuffer: {err}");
                }
            }
        }
        match primary {
            Some(err) => Err(err),
            None => Ok(()),
        }
    }

    fn present_all(screens: &mut [Fb], frame: &Rgba) -> Result<(), String> {
        let mut primary = None;
        for (index, screen) in screens.iter_mut().enumerate() {
            if let Err(err) = screen.present(frame) {
                if index == 0 {
                    primary = Some(err);
                } else {
                    eprintln!("framebuffer: {err}");
                }
            }
        }
        match primary {
            Some(err) => Err(err),
            None => Ok(()),
        }
    }

    /// KDSETMODE / KD_GRAPHICS. Die Textkonsole gibt den HDMI-Puffer frei.
    fn claim_console() {
        let Ok(tty) = OpenOptions::new().read(true).write(true).open("/dev/tty0") else {
            return;
        };
        let _ = unsafe {
            libc::ioctl(
                tty.as_raw_fd(),
                libc::c_ulong::from(0x4B3Au32),
                libc::c_int::from(1),
            )
        };
    }

    struct Fb {
        file: File,
        width: u32,
        height: u32,
        bits: u32,
        line_length: u32,
        xoffset: u32,
        yoffset: u32,
        double: bool,
        red: Channel,
        green: Channel,
        blue: Channel,
    }

    #[derive(Clone, Copy)]
    struct Channel {
        offset: u32,
        length: u32,
    }

    impl Fb {
        fn open(path: &str) -> Result<Self, String> {
            let file = OpenOptions::new()
                .read(true)
                .write(true)
                .open(path)
                .map_err(|err| format!("Framebuffer lässt sich nicht öffnen: {err}"))?;
            let var = var_info(file.as_raw_fd())?;
            let fix = fix_info(file.as_raw_fd())?;
            if var.red.msb_right != 0 || var.green.msb_right != 0 || var.blue.msb_right != 0 {
                return Err("Farbkanäle des Framebuffers sind umgekehrt".into());
            }
            if var.bits_per_pixel != 16 && var.bits_per_pixel != 32 {
                return Err(format!(
                    "Framebuffer mit {} Bit pro Pixel wird nicht unterstützt",
                    var.bits_per_pixel
                ));
            }
            if var.xres == 0 || var.yres == 0 || var.xres > 8192 || var.yres > 8192 {
                return Err(format!(
                    "Framebuffer {}x{} wird nicht unterstützt",
                    var.xres, var.yres
                ));
            }
            let bytes = var.bits_per_pixel / 8;
            if fix.line_length < var.xres * bytes {
                return Err("Zeilenlänge des Framebuffers ist zu kurz".into());
            }
            let (red, green, blue) = super::reported_channels(
                var.bits_per_pixel,
                (var.red.offset, var.red.length),
                (var.green.offset, var.green.length),
                (var.blue.offset, var.blue.length),
            );
            let mut fb = Self {
                file,
                width: var.xres,
                height: var.yres,
                bits: var.bits_per_pixel,
                line_length: fix.line_length,
                xoffset: var.xoffset,
                yoffset: var.yoffset,
                double: false,
                red: Channel {
                    offset: red.0,
                    length: red.1,
                },
                green: Channel {
                    offset: green.0,
                    length: green.1,
                },
                blue: Channel {
                    offset: blue.0,
                    length: blue.1,
                },
            };
            fb.enable_double();
            Ok(fb)
        }

        /// Zwei Seiten im Framebuffer. Gezeichnet wird auf die unsichtbare,
        /// danach schaltet `FBIOPAN_DISPLAY` um. Ohne zweite Seite bleibt der
        /// sichtbare Puffer, dann geht wenigstens das ganze Bild auf einmal raus.
        fn enable_double(&mut self) {
            let Ok(mut var) = var_info(self.file.as_raw_fd()) else {
                return;
            };
            if var.yres_virtual < self.height.saturating_mul(2) {
                var.yres_virtual = self.height.saturating_mul(2);
                var.activate = 0;
                if !ioctl(self.file.as_raw_fd(), FBIOSET_VSCREENINFO, &mut var) {
                    return;
                }
                let Ok(next) = var_info(self.file.as_raw_fd()) else {
                    return;
                };
                var = next;
            }
            let Ok(fix) = fix_info(self.file.as_raw_fd()) else {
                return;
            };
            if var.xres != self.width
                || var.yres != self.height
                || var.yres_virtual < self.height.saturating_mul(2)
                || fix.smem_len < fix.line_length.saturating_mul(var.yres_virtual)
            {
                return;
            }
            self.line_length = fix.line_length;
            self.yoffset = var.yoffset;
            self.double = true;
            eprintln!(
                "framebuffer doppelpuffer {}x{}",
                self.width, self.height
            );
        }

        fn draw_y(&self) -> u32 {
            if self.double {
                if self.yoffset == 0 {
                    self.height
                } else {
                    0
                }
            } else {
                self.yoffset
            }
        }

        fn flip(&mut self) {
            if self.double {
                self.yoffset = self.draw_y();
            }
            self.wait_vsync();
            self.pan();
        }

        fn wait_vsync(&self) {
            let mut arg = 0u32;
            let _ = ioctl(self.file.as_raw_fd(), FBIO_WAITFORVSYNC, &mut arg);
        }

        /// `bgr0` ist die Bytefolge Blau, Grün, Rot, unbenutzt. Passt das zum
        /// Puffer und zur Größe, ist das Abspielen eine Kopie.
        fn present_bgr0(&mut self, src_w: u32, src_h: u32, bgr0: &[u8]) -> Result<(), String> {
            let pixels = (src_w as usize).saturating_mul(src_h as usize);
            let src_bytes = pixels.saturating_mul(4);
            let need = if self.is_rgb565() {
                pixels.saturating_mul(2)
            } else {
                src_bytes
            };
            if src_w == 0 || src_h == 0 || bgr0.len() < need {
                return Err("Videobild passt nicht zum Bildschirm".into());
            }
            if src_w == self.width && src_h == self.height && self.is_rgb565() {
                let rgb565_bytes = (src_w as usize).saturating_mul(src_h as usize).saturating_mul(2);
                if bgr0.len() >= rgb565_bytes {
                    return self.blit_packed(&bgr0[..rgb565_bytes], 2);
                }
            }
            if src_w == self.width && src_h == self.height && self.is_bgrx() {
                return self.blit_packed(&bgr0[..src_bytes], 4);
            }
            let bytes_per_pixel = (self.bits / 8) as usize;
            let mut packed = vec![0u8; self.width as usize * self.height as usize * bytes_per_pixel];
            for y in 0..self.height {
                for x in 0..self.width {
                    let sx = ((u64::from(x) * u64::from(src_w)) / u64::from(self.width)) as u32;
                    let sy = ((u64::from(y) * u64::from(src_h)) / u64::from(self.height)) as u32;
                    let sx = sx.min(src_w - 1);
                    let sy = sy.min(src_h - 1);
                    let i = ((sy * src_w + sx) * 4) as usize;
                    let pixel = [bgr0[i + 2], bgr0[i + 1], bgr0[i], 255];
                    let value = pack(pixel, self.red, self.green, self.blue);
                    let at = (y as usize * self.width as usize + x as usize) * bytes_per_pixel;
                    if bytes_per_pixel == 2 {
                        packed[at..at + 2].copy_from_slice(&(value as u16).to_ne_bytes());
                    } else {
                        packed[at..at + 4].copy_from_slice(&value.to_ne_bytes());
                    }
                }
            }
            self.blit_packed(&packed, bytes_per_pixel)
        }

        fn blit_packed(&mut self, raw: &[u8], bpp: usize) -> Result<(), String> {
            let row_bytes = self.width as usize * bpp;
            let draw_y = self.draw_y();
            if self.xoffset == 0 && self.line_length as usize == row_bytes {
                let start = u64::from(draw_y) * u64::from(self.line_length);
                self.file
                    .write_at(raw, start)
                    .map_err(|err| format!("Framebuffer: {err}"))?;
            } else {
                for y in 0..self.height as usize {
                    let row = &raw[y * row_bytes..(y + 1) * row_bytes];
                    let offset = u64::from(y as u32 + draw_y) * u64::from(self.line_length)
                        + u64::from(self.xoffset) * bpp as u64;
                    self.file
                        .write_at(row, offset)
                        .map_err(|err| format!("Framebuffer: {err}"))?;
                }
            }
            let _ = self.file.flush();
            self.flip();
            Ok(())
        }

        fn is_rgb565(&self) -> bool {
            self.bits == 16
                && self.red.offset == 11
                && self.red.length == 5
                && self.green.offset == 5
                && self.green.length == 6
                && self.blue.offset == 0
                && self.blue.length == 5
        }

        fn is_bgrx(&self) -> bool {
            self.bits == 32
                && self.blue.offset == 0
                && self.blue.length == 8
                && self.green.offset == 8
                && self.green.length == 8
                && self.red.offset == 16
                && self.red.length == 8
        }

        fn present(&mut self, frame: &Rgba) -> Result<(), String> {
            let bytes_per_pixel = (self.bits / 8) as usize;
            let mut packed = vec![0u8; self.width as usize * self.height as usize * bytes_per_pixel];
            for y in 0..self.height {
                for x in 0..self.width {
                    let pixel = frame.sample(x, y, self.width, self.height);
                    let value = pack(pixel, self.red, self.green, self.blue);
                    let at = (y as usize * self.width as usize + x as usize) * bytes_per_pixel;
                    if bytes_per_pixel == 2 {
                        packed[at..at + 2].copy_from_slice(&(value as u16).to_ne_bytes());
                    } else {
                        packed[at..at + 4].copy_from_slice(&value.to_ne_bytes());
                    }
                }
            }
            self.blit_packed(&packed, bytes_per_pixel)
        }

        fn pan(&self) {
            let mut info = match var_info(self.file.as_raw_fd()) {
                Ok(info) => info,
                Err(_) => return,
            };
            info.xoffset = self.xoffset;
            info.yoffset = self.yoffset;
            let _ = ioctl(self.file.as_raw_fd(), FBIOPAN_DISPLAY, &mut info);
        }
    }

    fn pack(pixel: [u8; 4], red: Channel, green: Channel, blue: Channel) -> u32 {
        channel(pixel[0], red) | channel(pixel[1], green) | channel(pixel[2], blue)
    }

    fn channel(value: u8, channel: Channel) -> u32 {
        if channel.length == 0 {
            return 0;
        }
        let length = channel.length.min(8);
        let shifted = u32::from(value) >> (8 - length);
        shifted << channel.offset
    }

    fn var_info(fd: std::os::fd::RawFd) -> Result<FbVar, String> {
        let mut info = FbVar::zeroed();
        if !ioctl(fd, FBIOGET_VSCREENINFO, &mut info) {
            return Err("Framebuffer nennt seine Auflösung nicht".into());
        }
        Ok(info)
    }

    fn fix_info(fd: std::os::fd::RawFd) -> Result<FbFix, String> {
        let mut info = FbFix::zeroed();
        if !ioctl(fd, FBIOGET_FSCREENINFO, &mut info) {
            return Err("Framebuffer nennt seine Speicherzeile nicht".into());
        }
        Ok(info)
    }

    fn ioctl<T>(fd: std::os::fd::RawFd, request: u32, value: &mut T) -> bool {
        let rc = unsafe { libc::ioctl(fd, libc::c_ulong::from(request), value) };
        rc >= 0
    }
}

/// Layout aus `linux/fb.h` für 64-Bit. `libc` 0.2 stellt diese Typen auf
/// aarch64 nicht bereit. Die Größen sind am Pi-Header geprüft.
#[cfg(target_os = "linux")]
const FBIOGET_VSCREENINFO: u32 = 0x4600;
#[cfg(target_os = "linux")]
const FBIOSET_VSCREENINFO: u32 = 0x4601;
#[cfg(target_os = "linux")]
const FBIOGET_FSCREENINFO: u32 = 0x4602;
#[cfg(target_os = "linux")]
const FBIOPAN_DISPLAY: u32 = 0x4606;
#[cfg(target_os = "linux")]
const FBIO_WAITFORVSYNC: u32 = 0x4004_4620;

/// Meldet der Treiber keine Farbkanäle, wäre jeder Pixel schwarz.
/// Der Pi legt 32 Bit als XRGB und 16 Bit als RGB565.
fn reported_channels(
    bpp: u32,
    red: (u32, u32),
    green: (u32, u32),
    blue: (u32, u32),
) -> ((u32, u32), (u32, u32), (u32, u32)) {
    if red.1 > 0 || green.1 > 0 || blue.1 > 0 {
        return (red, green, blue);
    }
    if bpp == 16 {
        return ((11, 5), (5, 6), (0, 5));
    }
    ((16, 8), (8, 8), (0, 8))
}

#[repr(C)]
struct FbBitfield {
    offset: u32,
    length: u32,
    msb_right: u32,
}

#[repr(C)]
struct FbVar {
    xres: u32,
    yres: u32,
    xres_virtual: u32,
    yres_virtual: u32,
    xoffset: u32,
    yoffset: u32,
    bits_per_pixel: u32,
    grayscale: u32,
    red: FbBitfield,
    green: FbBitfield,
    blue: FbBitfield,
    transp: FbBitfield,
    nonstd: u32,
    activate: u32,
    height: u32,
    width: u32,
    accel_flags: u32,
    pixclock: u32,
    left_margin: u32,
    right_margin: u32,
    upper_margin: u32,
    lower_margin: u32,
    hsync_len: u32,
    vsync_len: u32,
    sync: u32,
    vmode: u32,
    rotate: u32,
    colorspace: u32,
    reserved: [u32; 4],
}

#[repr(C)]
struct FbFix {
    id: [u8; 16],
    smem_start: u64,
    smem_len: u32,
    kind: u32,
    type_aux: u32,
    visual: u32,
    xpanstep: u16,
    ypanstep: u16,
    ywrapstep: u16,
    pad_line: u16,
    line_length: u32,
    pad_mmio: u32,
    mmio_start: u64,
    mmio_len: u32,
    accel: u32,
    capabilities: u16,
    reserved: [u16; 2],
}

#[cfg(target_os = "linux")]
impl FbVar {
    fn zeroed() -> Self {
        unsafe { std::mem::zeroed() }
    }
}

#[cfg(target_os = "linux")]
impl FbFix {
    fn zeroed() -> Self {
        unsafe { std::mem::zeroed() }
    }
}

const _: () = assert!(std::mem::size_of::<FbVar>() == 160);
const _: () = assert!(std::mem::size_of::<FbFix>() == 80);
const _: () = assert!(std::mem::offset_of!(FbVar, yres) == 4);
const _: () = assert!(std::mem::offset_of!(FbVar, xoffset) == 16);
const _: () = assert!(std::mem::offset_of!(FbVar, bits_per_pixel) == 24);
const _: () = assert!(std::mem::offset_of!(FbVar, red) == 32);
const _: () = assert!(std::mem::offset_of!(FbVar, green) == 44);
const _: () = assert!(std::mem::offset_of!(FbVar, blue) == 56);
const _: () = assert!(std::mem::offset_of!(FbFix, smem_start) == 16);
const _: () = assert!(std::mem::offset_of!(FbFix, line_length) == 48);
const _: () = assert!(std::mem::offset_of!(FbFix, mmio_start) == 56);

#[cfg(test)]
mod tests {
    use super::reported_channels;

    #[test]
    fn empty_channels_use_the_pi_layout() {
        assert_eq!(
            reported_channels(32, (0, 0), (0, 0), (0, 0)),
            ((16, 8), (8, 8), (0, 8))
        );
        assert_eq!(
            reported_channels(16, (0, 0), (0, 0), (0, 0)),
            ((11, 5), (5, 6), (0, 5))
        );
    }

    #[test]
    fn reported_channels_stay() {
        assert_eq!(
            reported_channels(32, (0, 8), (8, 8), (16, 8)),
            ((0, 8), (8, 8), (16, 8))
        );
    }
}
