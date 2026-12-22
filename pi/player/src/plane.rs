//! Vergrößert das Video in der Anzeige des Pi. Die Farbumwandlung auf die
//! volle Bildschirmgröße ist auf dem Prozessor zu langsam. Eine Ebene darüber
//! skaliert das kleine Bild in Hardware.

use std::fs::{File, OpenOptions};
use std::os::fd::AsRawFd;

use screeno_device::Fit;

const RGB565: u32 = u32::from_le_bytes(*b"RG16");
const CONNECTED: u32 = 1;
const PLANE_OVERLAY: u64 = 0;
const OBJECT_PLANE: u32 = 0xeeeeeeee;
const UNIVERSAL_PLANES: u64 = 2;

pub struct Plane {
    file: File,
    plane_id: u32,
    crtc_id: u32,
    buffer: Option<Buffer>,
    visible: bool,
    placed: Option<Placement>,
}

struct Buffer {
    handle: u32,
    fb_id: u32,
    width: u32,
    height: u32,
    pitch: u32,
    map: *mut u8,
    size: usize,
}

#[derive(Clone, Copy, PartialEq, Eq)]
struct Placement {
    x: i32,
    y: i32,
    w: u32,
    h: u32,
}

impl Plane {
    pub fn open() -> Result<Self, String> {
        let file = open_card()?;
        let fd = file.as_raw_fd();
        let mut cap = ClientCap {
            capability: UNIVERSAL_PLANES,
            value: 1,
        };
        if !ioctl(fd, IOCTL_SET_CLIENT_CAP, &mut cap) {
            return Err("DRM-Ebenen lassen sich nicht einschalten".into());
        }
        if !ioctl_raw(fd, IOCTL_SET_MASTER) {
            return Err("Die Anzeige gehört einem anderen Programm".into());
        }
        let (crtc_id, crtc_index) = match find_crtc(fd) {
            Some(found) => found,
            None => {
                let _ = ioctl_raw(fd, IOCTL_DROP_MASTER);
                return Err("Kein angeschlossener Bildschirm".into());
            }
        };
        let Some(plane_id) = find_overlay(fd, crtc_index) else {
            let _ = ioctl_raw(fd, IOCTL_DROP_MASTER);
            return Err("Keine Ebene für das Video".into());
        };
        Ok(Self {
            file,
            plane_id,
            crtc_id,
            buffer: None,
            visible: false,
            placed: None,
        })
    }

    /// Kopiert ein RGB565-Bild und legt es über den ganzen Schirm.
    /// `false` lässt den Aufrufer auf den normalen Puffer zurückfallen.
    pub fn present(
        &mut self,
        width: u32,
        height: u32,
        raw: &[u8],
        fit: Fit,
        screen_w: u32,
        screen_h: u32,
    ) -> bool {
        let row = (width as usize).saturating_mul(2);
        if width == 0
            || height == 0
            || screen_w == 0
            || screen_h == 0
            || raw.len() < row.saturating_mul(height as usize)
        {
            return false;
        }
        if self.buffer.as_ref().map(|buf| (buf.width, buf.height)) != Some((width, height))
            && !self.allocate(width, height)
        {
            return false;
        }
        {
            let Some(buf) = self.buffer.as_ref() else {
                return false;
            };
            if (buf.pitch as usize) < row {
                return false;
            }
            unsafe {
                let dst = std::slice::from_raw_parts_mut(buf.map, buf.size);
                for y in 0..height as usize {
                    let from = y * row;
                    let at = y * buf.pitch as usize;
                    dst[at..at + row].copy_from_slice(&raw[from..from + row]);
                }
            }
        }
        let place = placement(width, height, screen_w, screen_h, fit);
        if self.visible && self.placed == Some(place) {
            return true;
        }
        if self.show(&place) {
            self.visible = true;
            self.placed = Some(place);
            true
        } else {
            false
        }
    }

    pub fn hide(&mut self) {
        if !self.visible {
            return;
        }
        let mut set = SetPlane {
            plane_id: self.plane_id,
            crtc_id: self.crtc_id,
            fb_id: 0,
            ..SetPlane::zero()
        };
        let _ = ioctl(self.file.as_raw_fd(), IOCTL_SET_PLANE, &mut set);
        self.visible = false;
        self.placed = None;
    }

    fn allocate(&mut self, width: u32, height: u32) -> bool {
        self.hide();
        self.release_buffer();
        let fd = self.file.as_raw_fd();
        let mut create = CreateDumb {
            height,
            width,
            bpp: 16,
            ..CreateDumb::zero()
        };
        if !ioctl(fd, IOCTL_CREATE_DUMB, &mut create) || create.handle == 0 || create.pitch == 0 {
            return false;
        }
        let mut fb = FbCmd2 {
            width,
            height,
            pixel_format: RGB565,
            handles: [create.handle, 0, 0, 0],
            pitches: [create.pitch, 0, 0, 0],
            ..FbCmd2::zero()
        };
        if !ioctl(fd, IOCTL_ADDFB2, &mut fb) || fb.fb_id == 0 {
            let mut destroy = DestroyDumb {
                handle: create.handle,
            };
            let _ = ioctl(fd, IOCTL_DESTROY_DUMB, &mut destroy);
            return false;
        }
        let mut map = MapDumb {
            handle: create.handle,
            ..MapDumb::zero()
        };
        if !ioctl(fd, IOCTL_MAP_DUMB, &mut map) {
            let _ = remove_fb(fd, fb.fb_id);
            let mut destroy = DestroyDumb {
                handle: create.handle,
            };
            let _ = ioctl(fd, IOCTL_DESTROY_DUMB, &mut destroy);
            return false;
        }
        let size = create.size as usize;
        let mem = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                size,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED,
                fd,
                map.offset as libc::off_t,
            )
        };
        if mem == libc::MAP_FAILED {
            let _ = remove_fb(fd, fb.fb_id);
            let mut destroy = DestroyDumb {
                handle: create.handle,
            };
            let _ = ioctl(fd, IOCTL_DESTROY_DUMB, &mut destroy);
            return false;
        }
        self.buffer = Some(Buffer {
            handle: create.handle,
            fb_id: fb.fb_id,
            width,
            height,
            pitch: create.pitch,
            map: mem.cast(),
            size,
        });
        true
    }

    fn show(&self, place: &Placement) -> bool {
        let Some(buf) = self.buffer.as_ref() else {
            return false;
        };
        let mut set = SetPlane {
            plane_id: self.plane_id,
            crtc_id: self.crtc_id,
            fb_id: buf.fb_id,
            flags: 0,
            crtc_x: place.x,
            crtc_y: place.y,
            crtc_w: place.w.max(1),
            crtc_h: place.h.max(1),
            src_x: 0,
            src_y: 0,
            src_h: buf.height << 16,
            src_w: buf.width << 16,
        };
        ioctl(self.file.as_raw_fd(), IOCTL_SET_PLANE, &mut set)
    }

    fn release_buffer(&mut self) {
        let Some(buf) = self.buffer.take() else {
            return;
        };
        let fd = self.file.as_raw_fd();
        unsafe {
            libc::munmap(buf.map.cast(), buf.size);
        }
        let _ = remove_fb(fd, buf.fb_id);
        let mut destroy = DestroyDumb { handle: buf.handle };
        let _ = ioctl(fd, IOCTL_DESTROY_DUMB, &mut destroy);
    }
}

impl Drop for Plane {
    fn drop(&mut self) {
        self.hide();
        self.release_buffer();
        let _ = ioctl_raw(self.file.as_raw_fd(), IOCTL_DROP_MASTER);
    }
}

fn placement(src_w: u32, src_h: u32, screen_w: u32, screen_h: u32, fit: Fit) -> Placement {
    if fit != Fit::Contain || src_w == 0 || src_h == 0 {
        return Placement {
            x: 0,
            y: 0,
            w: screen_w,
            h: screen_h,
        };
    }
    let wider = u64::from(src_w) * u64::from(screen_h) >= u64::from(src_h) * u64::from(screen_w);
    let (w, h) = if wider {
        (
            screen_w,
            ((u64::from(src_h) * u64::from(screen_w)) / u64::from(src_w)) as u32,
        )
    } else {
        (
            ((u64::from(src_w) * u64::from(screen_h)) / u64::from(src_h)) as u32,
            screen_h,
        )
    };
    Placement {
        x: ((screen_w.saturating_sub(w)) / 2) as i32,
        y: ((screen_h.saturating_sub(h)) / 2) as i32,
        w: w.max(1),
        h: h.max(1),
    }
}

fn open_card() -> Result<File, String> {
    for path in ["/dev/dri/card1", "/dev/dri/card0"] {
        if let Ok(file) = OpenOptions::new().read(true).write(true).open(path) {
            return Ok(file);
        }
    }
    Err("Keine DRM-Karte".into())
}

fn find_crtc(fd: std::os::fd::RawFd) -> Option<(u32, u32)> {
    let mut res = CardRes::zero();
    if !ioctl(fd, IOCTL_GET_RESOURCES, &mut res) {
        return None;
    }
    let mut connectors = vec![0u32; res.count_connectors as usize];
    let mut crtcs = vec![0u32; res.count_crtcs as usize];
    res.connector_id_ptr = connectors.as_mut_ptr() as u64;
    res.crtc_id_ptr = crtcs.as_mut_ptr() as u64;
    res.count_fbs = 0;
    res.count_encoders = 0;
    if !ioctl(fd, IOCTL_GET_RESOURCES, &mut res) {
        return None;
    }
    for id in connectors {
        let mut conn = GetConnector {
            connector_id: id,
            ..GetConnector::zero()
        };
        if !ioctl(fd, IOCTL_GET_CONNECTOR, &mut conn) {
            continue;
        }
        if conn.connection != CONNECTED || conn.encoder_id == 0 {
            continue;
        }
        let mut enc = GetEncoder {
            encoder_id: conn.encoder_id,
            ..GetEncoder::zero()
        };
        if !ioctl(fd, IOCTL_GET_ENCODER, &mut enc) || enc.crtc_id == 0 {
            continue;
        }
        let Some(index) = crtcs.iter().position(|crtc| *crtc == enc.crtc_id) else {
            continue;
        };
        return Some((enc.crtc_id, index as u32));
    }
    None
}

fn find_overlay(fd: std::os::fd::RawFd, crtc_index: u32) -> Option<u32> {
    let mut res = PlaneRes::zero();
    if !ioctl(fd, IOCTL_GET_PLANE_RES, &mut res) {
        return None;
    }
    let mut ids = vec![0u32; res.count_planes as usize];
    res.plane_id_ptr = ids.as_mut_ptr() as u64;
    if !ioctl(fd, IOCTL_GET_PLANE_RES, &mut res) {
        return None;
    }
    let mask = 1u32 << crtc_index;
    for id in ids {
        let mut plane = GetPlane {
            plane_id: id,
            ..GetPlane::zero()
        };
        if !ioctl(fd, IOCTL_GET_PLANE, &mut plane) {
            continue;
        }
        if plane.possible_crtcs & mask == 0 || plane.count_format_types == 0 {
            continue;
        }
        let mut formats = vec![0u32; plane.count_format_types as usize];
        plane.format_type_ptr = formats.as_mut_ptr() as u64;
        if !ioctl(fd, IOCTL_GET_PLANE, &mut plane) {
            continue;
        }
        if !formats.contains(&RGB565) || plane_type(fd, id) != Some(PLANE_OVERLAY) {
            continue;
        }
        return Some(id);
    }
    None
}

fn plane_type(fd: std::os::fd::RawFd, plane_id: u32) -> Option<u64> {
    let mut props = ObjProps {
        obj_id: plane_id,
        obj_type: OBJECT_PLANE,
        ..ObjProps::zero()
    };
    if !ioctl(fd, IOCTL_OBJ_PROPS, &mut props) || props.count_props == 0 {
        return None;
    }
    let mut ids = vec![0u32; props.count_props as usize];
    let mut values = vec![0u64; props.count_props as usize];
    props.props_ptr = ids.as_mut_ptr() as u64;
    props.prop_values_ptr = values.as_mut_ptr() as u64;
    if !ioctl(fd, IOCTL_OBJ_PROPS, &mut props) {
        return None;
    }
    for (id, value) in ids.into_iter().zip(values) {
        let mut prop = GetProperty {
            prop_id: id,
            ..GetProperty::zero()
        };
        if ioctl(fd, IOCTL_GET_PROPERTY, &mut prop) && prop.name.starts_with(b"type\0") {
            return Some(value);
        }
    }
    None
}

fn remove_fb(fd: std::os::fd::RawFd, fb_id: u32) -> bool {
    let mut id = fb_id;
    ioctl(fd, IOCTL_RMFB, &mut id)
}

fn ioctl<T>(fd: std::os::fd::RawFd, request: libc::c_ulong, value: &mut T) -> bool {
    let rc = unsafe { libc::ioctl(fd, request, value) };
    rc >= 0
}

fn ioctl_raw(fd: std::os::fd::RawFd, request: libc::c_ulong) -> bool {
    let rc = unsafe { libc::ioctl(fd, request, std::ptr::null_mut::<u8>()) };
    rc >= 0
}

const IOCTL_SET_MASTER: libc::c_ulong = 0x641e;
const IOCTL_DROP_MASTER: libc::c_ulong = 0x641f;
const IOCTL_SET_CLIENT_CAP: libc::c_ulong = 0x4010640d;
const IOCTL_GET_RESOURCES: libc::c_ulong = 0xc04064a0;
const IOCTL_GET_CONNECTOR: libc::c_ulong = 0xc05064a7;
const IOCTL_GET_ENCODER: libc::c_ulong = 0xc01464a6;
const IOCTL_GET_PLANE_RES: libc::c_ulong = 0xc01064b5;
const IOCTL_GET_PLANE: libc::c_ulong = 0xc02064b6;
const IOCTL_OBJ_PROPS: libc::c_ulong = 0xc02064b9;
const IOCTL_GET_PROPERTY: libc::c_ulong = 0xc04064aa;
const IOCTL_CREATE_DUMB: libc::c_ulong = 0xc02064b2;
const IOCTL_MAP_DUMB: libc::c_ulong = 0xc01064b3;
const IOCTL_DESTROY_DUMB: libc::c_ulong = 0xc00464b4;
const IOCTL_ADDFB2: libc::c_ulong = 0xc06864b8;
const IOCTL_RMFB: libc::c_ulong = 0xc00464af;
const IOCTL_SET_PLANE: libc::c_ulong = 0xc03064b7;

#[repr(C)]
struct ClientCap {
    capability: u64,
    value: u64,
}

#[repr(C)]
struct CardRes {
    fb_id_ptr: u64,
    crtc_id_ptr: u64,
    connector_id_ptr: u64,
    encoder_id_ptr: u64,
    count_fbs: u32,
    count_crtcs: u32,
    count_connectors: u32,
    count_encoders: u32,
    min_width: u32,
    max_width: u32,
    min_height: u32,
    max_height: u32,
}

#[repr(C)]
struct GetConnector {
    encoders_ptr: u64,
    modes_ptr: u64,
    props_ptr: u64,
    prop_values_ptr: u64,
    count_modes: u32,
    count_props: u32,
    count_encoders: u32,
    encoder_id: u32,
    connector_id: u32,
    connector_type: u32,
    connector_type_id: u32,
    connection: u32,
    mm_width: u32,
    mm_height: u32,
    subpixel: u32,
    pad: u32,
}

#[repr(C)]
struct GetEncoder {
    encoder_id: u32,
    encoder_type: u32,
    crtc_id: u32,
    possible_crtcs: u32,
    possible_clones: u32,
}

#[repr(C)]
struct PlaneRes {
    plane_id_ptr: u64,
    count_planes: u32,
    pad: u32,
}

#[repr(C)]
struct GetPlane {
    plane_id: u32,
    crtc_id: u32,
    fb_id: u32,
    possible_crtcs: u32,
    gamma_size: u32,
    count_format_types: u32,
    format_type_ptr: u64,
}

#[repr(C)]
struct ObjProps {
    props_ptr: u64,
    prop_values_ptr: u64,
    count_props: u32,
    obj_id: u32,
    obj_type: u32,
    pad: u32,
}

#[repr(C)]
struct GetProperty {
    values_ptr: u64,
    enum_blob_ptr: u64,
    prop_id: u32,
    flags: u32,
    name: [u8; 32],
    count_values: u32,
    count_enum_blobs: u32,
}

#[repr(C)]
struct CreateDumb {
    height: u32,
    width: u32,
    bpp: u32,
    flags: u32,
    handle: u32,
    pitch: u32,
    size: u64,
}

#[repr(C)]
struct MapDumb {
    handle: u32,
    pad: u32,
    offset: u64,
}

#[repr(C)]
struct DestroyDumb {
    handle: u32,
}

#[repr(C)]
struct FbCmd2 {
    fb_id: u32,
    width: u32,
    height: u32,
    pixel_format: u32,
    flags: u32,
    handles: [u32; 4],
    pitches: [u32; 4],
    offsets: [u32; 4],
    modifier: [u64; 4],
}

#[repr(C)]
struct SetPlane {
    plane_id: u32,
    crtc_id: u32,
    fb_id: u32,
    flags: u32,
    crtc_x: i32,
    crtc_y: i32,
    crtc_w: u32,
    crtc_h: u32,
    src_x: u32,
    src_y: u32,
    src_h: u32,
    src_w: u32,
}

trait Zeroed: Sized {
    fn zero() -> Self {
        unsafe { std::mem::zeroed() }
    }
}

impl Zeroed for ClientCap {}
impl Zeroed for CardRes {}
impl Zeroed for GetConnector {}
impl Zeroed for GetEncoder {}
impl Zeroed for PlaneRes {}
impl Zeroed for GetPlane {}
impl Zeroed for ObjProps {}
impl Zeroed for GetProperty {}
impl Zeroed for CreateDumb {}
impl Zeroed for MapDumb {}
impl Zeroed for FbCmd2 {}
impl Zeroed for SetPlane {}

const _: () = assert!(std::mem::size_of::<CardRes>() == 64);
const _: () = assert!(std::mem::size_of::<GetConnector>() == 80);
const _: () = assert!(std::mem::size_of::<GetEncoder>() == 20);
const _: () = assert!(std::mem::size_of::<PlaneRes>() == 16);
const _: () = assert!(std::mem::size_of::<GetPlane>() == 32);
const _: () = assert!(std::mem::size_of::<ObjProps>() == 32);
const _: () = assert!(std::mem::size_of::<GetProperty>() == 64);
const _: () = assert!(std::mem::size_of::<CreateDumb>() == 32);
const _: () = assert!(std::mem::size_of::<MapDumb>() == 16);
const _: () = assert!(std::mem::size_of::<DestroyDumb>() == 4);
const _: () = assert!(std::mem::size_of::<FbCmd2>() == 104);
const _: () = assert!(std::mem::size_of::<SetPlane>() == 48);
const _: () = assert!(std::mem::size_of::<ClientCap>() == 16);

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn contain_keeps_the_aspect_inside_the_screen() {
        let place = placement(1920, 804, 3440, 1440, Fit::Contain);
        assert_eq!(place.h, 1440);
        assert!(place.w < 3440);
        assert!(place.x > 0);
    }

    #[test]
    fn exact_fills_the_screen() {
        let place = placement(1920, 804, 3440, 1440, Fit::Exact);
        assert_eq!((place.x, place.y, place.w, place.h), (0, 0, 3440, 1440));
    }
}
