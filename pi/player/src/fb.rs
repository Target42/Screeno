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

    use screeno_device::{Rgba, ScreenSize, SCREEN_FILE};

    use super::{FbFix, FbVar, FBIOGET_FSCREENINFO, FBIOGET_VSCREENINFO};
    use crate::show::Show;

    pub fn run(data: &Path) -> Result<(), String> {
        // HDMI und der Treiber kommen oft erst nach multi-user. Ein früher
        // Abbruch zählt bei systemd als Fehlstart, und nach wenigen Versuchen
        // bleibt der Bildschirm schwarz, während der Agent weiterläuft.
        let mut fb = wait_for_framebuffer();
        eprintln!(
            "ausgabe framebuffer {}x{} {}bpp",
            fb.width, fb.height, fb.bits
        );
        if let Some(size) = ScreenSize::new(fb.width, fb.height) {
            if let Err(err) = ScreenSize::store(&data.join(SCREEN_FILE), size) {
                eprintln!("bildschirm: {err}");
            }
        }
        let mut show = Show::new(fb.width, fb.height);
        let mut generation = u64::MAX;
        let mut pulse = crate::alive::Pulse::new(data);
        loop {
            pulse.tick();
            show.update(data, Instant::now());
            if show.generation() != generation {
                fb.present(show.frame())?;
                generation = show.generation();
            }
            thread::sleep(show.pace());
        }
    }

    fn wait_for_framebuffer() -> Fb {
        let mut seen = String::new();
        loop {
            match Fb::open() {
                Ok(fb) => return fb,
                Err(err) => {
                    if err != seen {
                        eprintln!("framebuffer: {err}");
                        seen = err;
                    }
                    thread::sleep(Duration::from_secs(1));
                }
            }
        }
    }

    struct Fb {
        file: File,
        width: u32,
        height: u32,
        bits: u32,
        line_length: u32,
        xoffset: u32,
        yoffset: u32,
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
        fn open() -> Result<Self, String> {
            let file = OpenOptions::new()
                .read(true)
                .write(true)
                .open("/dev/fb0")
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
            Ok(Self {
                file,
                width: var.xres,
                height: var.yres,
                bits: var.bits_per_pixel,
                line_length: fix.line_length,
                xoffset: var.xoffset,
                yoffset: var.yoffset,
                red: Channel {
                    offset: var.red.offset,
                    length: var.red.length,
                },
                green: Channel {
                    offset: var.green.offset,
                    length: var.green.length,
                },
                blue: Channel {
                    offset: var.blue.offset,
                    length: var.blue.length,
                },
            })
        }

        fn present(&mut self, frame: &Rgba) -> Result<(), String> {
            let bytes_per_pixel = (self.bits / 8) as usize;
            let mut row = vec![0u8; self.width as usize * bytes_per_pixel];
            for y in 0..self.height {
                for x in 0..self.width {
                    let pixel = frame.sample(x, y, self.width, self.height);
                    let packed = pack(pixel, self.red, self.green, self.blue);
                    let at = x as usize * bytes_per_pixel;
                    if bytes_per_pixel == 2 {
                        row[at..at + 2].copy_from_slice(&(packed as u16).to_ne_bytes());
                    } else {
                        row[at..at + 4].copy_from_slice(&packed.to_ne_bytes());
                    }
                }
                let offset = u64::from(y + self.yoffset) * u64::from(self.line_length)
                    + u64::from(self.xoffset) * bytes_per_pixel as u64;
                self.file
                    .write_at(&row, offset)
                    .map_err(|err| format!("Framebuffer: {err}"))?;
            }
            let _ = self.file.flush();
            Ok(())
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
const FBIOGET_FSCREENINFO: u32 = 0x4602;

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
