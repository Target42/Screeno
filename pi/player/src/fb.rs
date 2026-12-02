//! Framebuffer des Pi. Der HDMI-Ausgang ist bereits 1920×1080. Wir ändern den Modus
//! nicht, sondern schreiben die Pixel in den laufenden Puffer.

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

    use screeno_device::Rgba;

    use crate::show::Show;

    pub fn run(data: &Path) -> Result<(), String> {
        let mut fb = Fb::open()?;
        eprintln!(
            "ausgabe framebuffer {}x{} {}bpp",
            fb.width, fb.height, fb.bits
        );
        let mut show = Show::new();
        let mut generation = u64::MAX;
        loop {
            show.update(data, Instant::now());
            if show.generation() != generation {
                fb.present(show.frame())?;
                generation = show.generation();
            }
            thread::sleep(Duration::from_millis(100));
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

    fn var_info(fd: std::os::fd::RawFd) -> Result<libc::fb_var_screeninfo, String> {
        let mut info: libc::fb_var_screeninfo = unsafe { std::mem::zeroed() };
        let rc = unsafe { libc::ioctl(fd, libc::FBIOGET_VSCREENINFO, &mut info) };
        if rc < 0 {
            return Err("Framebuffer nennt seine Auflösung nicht".into());
        }
        Ok(info)
    }

    fn fix_info(fd: std::os::fd::RawFd) -> Result<libc::fb_fix_screeninfo, String> {
        let mut info: libc::fb_fix_screeninfo = unsafe { std::mem::zeroed() };
        let rc = unsafe { libc::ioctl(fd, libc::FBIOGET_FSCREENINFO, &mut info) };
        if rc < 0 {
            return Err("Framebuffer nennt seine Speicherzeile nicht".into());
        }
        Ok(info)
    }
}
