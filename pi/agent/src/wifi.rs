//! Einrichtungswlan, gespeichertes Netz und WPS.
//!
//! NetworkManager speichert ein gewähltes Netz und schaltet den Zugangspunkt.
//! WPS kann es nicht einrichten. Dafür spricht der Agent wpa_supplicant direkt
//! an und übernimmt den Schlüssel danach wie ein eingetragenes Netz.
//!
//! Auf einem Entwicklungsrechner bleibt das aus. Am Pi läuft es von selbst,
//! `SCREENO_WIFI=0` schaltet es ab und `SCREENO_WIFI=1` erzwingt es.

use std::fs;
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use screeno_device::{SETUP_NOTICE, WPS_NOTICE};

use crate::portal::{self, Action, Server, View, Visible, AP_NAME, AP_SSID};

const WPS_WINDOW: Duration = Duration::from_secs(120);
const SCAN_EVERY: Duration = Duration::from_secs(8);
const JOIN_GRACE: Duration = Duration::from_secs(20);
const WPA_CONF: &str = "/run/screeno/wpa.conf";
const WPA_DIR: &str = "/run/screeno/wpa";
const WPA_PID: &str = "/run/screeno/wpa.pid";

pub struct Setup {
    hint: Arc<Mutex<Option<String>>>,
    ethernet: Arc<Mutex<bool>>,
}

impl Setup {
    pub fn spawn() -> Self {
        let hint = Arc::new(Mutex::new(None));
        let ethernet = Arc::new(Mutex::new(false));
        if enabled() {
            let hint = Arc::clone(&hint);
            let ethernet = Arc::clone(&ethernet);
            let _ = thread::Builder::new()
                .name("wlan".into())
                .spawn(move || run_hub(hint, ethernet));
        }
        Self { hint, ethernet }
    }

    pub fn hint(&self) -> Option<String> {
        self.hint
            .lock()
            .unwrap_or_else(|err| err.into_inner())
            .clone()
    }

    pub fn ethernet(&self) -> bool {
        *self
            .ethernet
            .lock()
            .unwrap_or_else(|err| err.into_inner())
    }
}

pub fn enabled() -> bool {
    match std::env::var("SCREENO_WIFI") {
        Ok(value) if value == "0" || value.eq_ignore_ascii_case("off") => return false,
        Ok(value) if value == "1" || value.eq_ignore_ascii_case("on") => return true,
        _ => {}
    }
    pi_image()
}

fn pi_image() -> bool {
    #[cfg(all(target_os = "linux", not(test)))]
    {
        fs::read("/proc/device-tree/model")
            .map(|bytes| String::from_utf8_lossy(&bytes).contains("Raspberry Pi"))
            .unwrap_or(false)
    }
    #[cfg(not(all(target_os = "linux", not(test))))]
    false
}

struct RadioStatus {
    ethernet: bool,
    customer_wifi: bool,
    saved: Option<String>,
}

enum WpsPoll {
    Running,
    Done { ssid: String, password: String },
    Failed(String),
}

trait Radio {
    fn status(&mut self) -> Result<RadioStatus, String>;
    fn scan(&mut self) -> Result<Vec<Visible>, String>;
    fn open_ap(&mut self) -> Result<(), String>;
    fn close_ap(&mut self) -> Result<(), String>;
    fn connect_saved(&mut self, ssid: &str) -> Result<(), String>;
    fn connect_password(&mut self, ssid: &str, password: &str) -> Result<(), String>;
    fn start_wps(&mut self) -> Result<(), String>;
    fn poll_wps(&mut self) -> WpsPoll;
    fn stop_wps(&mut self);
}

struct Hub<R: Radio> {
    radio: R,
    phase: Phase,
    networks: Vec<Visible>,
    banner: String,
    last_scan: Option<Instant>,
    hold_saved: bool,
    logged: bool,
    ethernet: bool,
}

enum Phase {
    Off,
    Ap,
    Wps { until: Instant },
    Joined { until: Instant },
}

impl<R: Radio> Hub<R> {
    fn new(radio: R) -> Self {
        Self {
            radio,
            phase: Phase::Off,
            networks: Vec::new(),
            banner: String::new(),
            last_scan: None,
            hold_saved: false,
            logged: false,
            ethernet: false,
        }
    }

    fn view(&self) -> View {
        View {
            networks: self.networks.clone(),
            banner: self.banner.clone(),
            wps: matches!(self.phase, Phase::Wps { .. }),
        }
    }

    fn serve(&self) -> bool {
        matches!(self.phase, Phase::Ap)
    }

    fn step(&mut self, now: Instant, actions: &[Action]) -> Option<String> {
        let status = match self.radio.status() {
            Ok(status) => status,
            Err(err) => {
                self.ethernet = false;
                if !self.logged {
                    eprintln!("wlan: {err}");
                    self.logged = true;
                }
                return self.hint();
            }
        };
        self.logged = false;
        self.ethernet = status.ethernet;

        if status.ethernet || status.customer_wifi {
            if matches!(self.phase, Phase::Wps { .. }) {
                self.radio.stop_wps();
            }
            self.shut();
            return None;
        }

        if let Phase::Wps { until } = self.phase {
            if now >= until {
                self.radio.stop_wps();
                self.banner = "Die zwei Minuten für WPS sind um.".into();
                self.phase = Phase::Off;
            } else {
                match self.radio.poll_wps() {
                    WpsPoll::Running => return Some(WPS_NOTICE.into()),
                    WpsPoll::Failed(err) => {
                        self.radio.stop_wps();
                        self.banner = err;
                        self.phase = Phase::Off;
                    }
                    WpsPoll::Done { ssid, password } => {
                        self.radio.stop_wps();
                        return self.finish_join(&ssid, &password);
                    }
                }
            }
        }

        if let Phase::Joined { until } = self.phase {
            if now < until {
                return Some(SETUP_NOTICE.into());
            }
            self.banner = "Das Netz hat das Display nicht aufgenommen.".into();
            self.phase = Phase::Off;
        }

        for action in actions {
            match action {
                Action::Connect { ssid, password } => {
                    return self.finish_join(ssid, password);
                }
                Action::Wps => {
                    self.radio.close_ap().ok();
                    if let Err(err) = self.radio.start_wps() {
                        self.banner = err;
                        self.phase = Phase::Off;
                    } else {
                        self.banner.clear();
                        self.phase = Phase::Wps {
                            until: now + WPS_WINDOW,
                        };
                        return Some(WPS_NOTICE.into());
                    }
                }
            }
        }

        let due = self
            .last_scan
            .map(|at| now.saturating_duration_since(at) >= SCAN_EVERY)
            .unwrap_or(true);
        if due {
            match self.radio.scan() {
                Ok(networks) => {
                    self.networks = networks;
                    self.last_scan = Some(now);
                }
                Err(err) => {
                    if !self.logged {
                        eprintln!("wlan suche: {err}");
                    }
                }
            }
        }

        if let Some(ssid) = status.saved.clone() {
            let visible = self.networks.iter().any(|net| net.ssid == ssid);
            if !visible {
                self.hold_saved = false;
            } else if !self.hold_saved {
                self.hold_saved = true;
                self.radio.close_ap().ok();
                match self.radio.connect_saved(&ssid) {
                    Ok(()) => {
                        self.phase = Phase::Joined {
                            until: now + JOIN_GRACE,
                        };
                        self.banner.clear();
                        return None;
                    }
                    Err(_) => {
                        self.banner = "Das gespeicherte Netz nimmt das Display nicht an.".into();
                    }
                }
            }
        }

        if !matches!(self.phase, Phase::Ap) {
            match self.radio.open_ap() {
                Ok(()) => {
                    self.phase = Phase::Ap;
                }
                Err(err) => {
                    if !self.logged {
                        eprintln!("einrichtungswlan: {err}");
                        self.logged = true;
                    }
                    return self.hint();
                }
            }
        }
        Some(SETUP_NOTICE.into())
    }

    fn finish_join(&mut self, ssid: &str, password: &str) -> Option<String> {
        self.radio.close_ap().ok();
        self.phase = Phase::Off;
        match self.radio.connect_password(ssid, password) {
            Ok(()) => {
                self.banner.clear();
                self.hold_saved = true;
                self.phase = Phase::Joined {
                    until: Instant::now() + JOIN_GRACE,
                };
                None
            }
            Err(_) => {
                self.banner = "Das Passwort wurde nicht angenommen.".into();
                self.step_open()
            }
        }
    }

    fn step_open(&mut self) -> Option<String> {
        match self.radio.open_ap() {
            Ok(()) => {
                self.phase = Phase::Ap;
                Some(SETUP_NOTICE.into())
            }
            Err(err) => {
                eprintln!("einrichtungswlan: {err}");
                None
            }
        }
    }

    fn shut(&mut self) {
        if !matches!(self.phase, Phase::Off) {
            self.radio.close_ap().ok();
        }
        self.phase = Phase::Off;
        self.banner.clear();
    }

    fn hint(&self) -> Option<String> {
        match self.phase {
            Phase::Ap | Phase::Joined { .. } => Some(SETUP_NOTICE.into()),
            Phase::Wps { .. } => Some(WPS_NOTICE.into()),
            Phase::Off => None,
        }
    }
}

fn run_hub(hint: Arc<Mutex<Option<String>>>, ethernet: Arc<Mutex<bool>>) {
    let mut hub = Hub::new(LinuxRadio::new());
    let view = Arc::new(Mutex::new(View::default()));
    let actions = Arc::new(Mutex::new(Vec::new()));
    let mut server: Option<Server> = None;
    loop {
        let pending = {
            let mut guard = actions.lock().unwrap_or_else(|err| err.into_inner());
            std::mem::take(&mut *guard)
        };
        let text = hub.step(Instant::now(), &pending);
        *hint.lock().unwrap_or_else(|err| err.into_inner()) = text;
        *ethernet.lock().unwrap_or_else(|err| err.into_inner()) = hub.ethernet;
        *view.lock().unwrap_or_else(|err| err.into_inner()) = hub.view();
        if hub.serve() {
            if server.is_none() {
                server = Server::start(Arc::clone(&view), Arc::clone(&actions));
            }
        } else if let Some(running) = server.take() {
            running.stop();
        }
        thread::sleep(Duration::from_secs(1));
    }
}

struct LinuxRadio {
    iface: Option<String>,
}

impl LinuxRadio {
    fn new() -> Self {
        Self { iface: None }
    }

    fn iface(&mut self) -> Result<String, String> {
        if let Some(iface) = &self.iface {
            return Ok(iface.clone());
        }
        let text = run(
            "nmcli",
            &["-t", "-f", "DEVICE,TYPE,STATE", "device"],
        )?;
        let iface = wifi_device(&text).ok_or_else(|| "kein WLAN-Gerät".to_string())?;
        self.iface = Some(iface.clone());
        Ok(iface)
    }
}

impl Radio for LinuxRadio {
    fn status(&mut self) -> Result<RadioStatus, String> {
        let devices = run(
            "nmcli",
            &["-t", "-f", "DEVICE,TYPE,STATE", "device"],
        )?;
        if self.iface.is_none() {
            self.iface = wifi_device(&devices);
        }
        let active = run(
            "nmcli",
            &["-t", "-f", "NAME,TYPE", "connection", "show", "--active"],
        )
        .unwrap_or_default();
        Ok(RadioStatus {
            ethernet: ethernet_up(&devices),
            customer_wifi: customer_wifi(&active),
            saved: saved_ssid(),
        })
    }

    fn scan(&mut self) -> Result<Vec<Visible>, String> {
        let iface = self.iface()?;
        let text = run("iw", &["dev", &iface, "scan"])?;
        Ok(parse_iw_scan(&text))
    }

    fn open_ap(&mut self) -> Result<(), String> {
        let iface = self.iface()?;
        let names = run("nmcli", &["-t", "-f", "NAME", "connection", "show"]).unwrap_or_default();
        if !names.lines().any(|line| line.trim() == AP_NAME) {
            run(
                "nmcli",
                &[
                    "connection",
                    "add",
                    "type",
                    "wifi",
                    "ifname",
                    &iface,
                    "con-name",
                    AP_NAME,
                    "autoconnect",
                    "no",
                    "ssid",
                    AP_SSID,
                ],
            )?;
        }
        run(
            "nmcli",
            &[
                "connection",
                "modify",
                AP_NAME,
                "connection.interface-name",
                &iface,
                "802-11-wireless.mode",
                "ap",
                "802-11-wireless.band",
                "bg",
                "ipv4.method",
                "shared",
                "ipv6.method",
                "disabled",
            ],
        )?;
        // key-mgmt none legt bei NetworkManager ein WEP-Netz an. Der
        // Zugangspunkt verlangt dann einen Schlüssel und kommt nicht hoch.
        // Ein gespeichertes Profil von früher wird hier mit bereinigt.
        let _ = run(
            "nmcli",
            &[
                "connection",
                "modify",
                AP_NAME,
                "remove",
                "802-11-wireless-security",
            ],
        );
        run("nmcli", &["--wait", "20", "connection", "up", AP_NAME])?;
        Ok(())
    }

    fn close_ap(&mut self) -> Result<(), String> {
        let _ = run("nmcli", &["connection", "down", AP_NAME]);
        Ok(())
    }

    fn connect_saved(&mut self, ssid: &str) -> Result<(), String> {
        let name = connection_name(ssid).ok_or_else(|| "gespeichertes Netz fehlt".to_string())?;
        run("nmcli", &["--wait", "25", "connection", "up", &name])?;
        Ok(())
    }

    fn connect_password(&mut self, ssid: &str, password: &str) -> Result<(), String> {
        let iface = self.iface()?;
        if password.is_empty() {
            run(
                "nmcli",
                &[
                    "--wait", "25", "device", "wifi", "connect", ssid, "ifname", &iface,
                ],
            )?;
        } else {
            run(
                "nmcli",
                &[
                    "--wait",
                    "25",
                    "device",
                    "wifi",
                    "connect",
                    ssid,
                    "password",
                    password,
                    "ifname",
                    &iface,
                ],
            )?;
        }
        Ok(())
    }

    fn start_wps(&mut self) -> Result<(), String> {
        let iface = self.iface()?;
        stop_wpa();
        run("nmcli", &["device", "set", &iface, "managed", "no"])?;
        fs::create_dir_all(WPA_DIR).map_err(|err| err.to_string())?;
        fs::write(
            WPA_CONF,
            format!(
                "ctrl_interface={WPA_DIR}\nupdate_config=1\nconfig_methods=virtual_push_button\n"
            ),
        )
        .map_err(|err| err.to_string())?;
        let bin = wpa_bin()?;
        let child = Command::new(bin)
            .args(["-B", "-i", &iface, "-c", WPA_CONF, "-P", WPA_PID])
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .map_err(|err| format!("wpa_supplicant: {err}"))?;
        if !child.success() {
            let _ = run("nmcli", &["device", "set", &iface, "managed", "yes"]);
            return Err("WPS lässt sich nicht starten.".into());
        }
        thread::sleep(Duration::from_millis(400));
        run("wpa_cli", &["-p", WPA_DIR, "-i", &iface, "wps_pbc"])?;
        Ok(())
    }

    fn poll_wps(&mut self) -> WpsPoll {
        match fs::read_to_string(WPA_CONF) {
            Ok(text) => match parse_wpa_network(&text) {
                Some((ssid, password)) => WpsPoll::Done { ssid, password },
                None => WpsPoll::Running,
            },
            Err(_) => WpsPoll::Failed("WPS hat keine Antwort geschrieben.".into()),
        }
    }

    fn stop_wps(&mut self) {
        stop_wpa();
        if let Ok(iface) = self.iface() {
            let _ = run("nmcli", &["device", "set", &iface, "managed", "yes"]);
        }
    }
}

fn stop_wpa() {
    if let Ok(pid) = fs::read_to_string(WPA_PID) {
        let pid = pid.trim();
        if !pid.is_empty() {
            let _ = Command::new("kill").arg(pid).status();
        }
    }
    let _ = fs::remove_file(WPA_PID);
}

fn wpa_bin() -> Result<&'static str, String> {
    for path in ["/usr/sbin/wpa_supplicant", "/sbin/wpa_supplicant"] {
        if Path::new(path).is_file() {
            return Ok(path);
        }
    }
    Err("wpa_supplicant fehlt".into())
}

fn saved_ssid() -> Option<String> {
    let list = run("nmcli", &["-t", "-f", "NAME,TYPE", "connection", "show"]).ok()?;
    for fields in list.lines().map(split_nm) {
        if fields.len() < 2 || fields[0] == AP_NAME || !is_wifi(&fields[1]) {
            continue;
        }
        let Ok(ssid) = run(
            "nmcli",
            &["-g", "802-11-wireless.ssid", "connection", "show", &fields[0]],
        ) else {
            continue;
        };
        let ssid = ssid.trim();
        if !ssid.is_empty() {
            return Some(ssid.to_string());
        }
    }
    None
}

fn connection_name(ssid: &str) -> Option<String> {
    let list = run("nmcli", &["-t", "-f", "NAME,TYPE", "connection", "show"]).ok()?;
    for fields in list.lines().map(split_nm) {
        if fields.len() < 2 || fields[0] == AP_NAME || !is_wifi(&fields[1]) {
            continue;
        }
        let stored = run(
            "nmcli",
            &["-g", "802-11-wireless.ssid", "connection", "show", &fields[0]],
        )
        .unwrap_or_default();
        if stored.trim() == ssid {
            return Some(fields[0].clone());
        }
    }
    None
}

fn run(bin: &str, args: &[&str]) -> Result<String, String> {
    let output = Command::new(bin)
        .args(args)
        .stdin(Stdio::null())
        .output()
        .map_err(|_| format!("{bin} fehlt"))?;
    if output.status.success() {
        Ok(String::from_utf8_lossy(&output.stdout).into_owned())
    } else {
        Err(format!("{bin} wurde abgewiesen"))
    }
}

pub fn parse_iw_scan(text: &str) -> Vec<Visible> {
    let mut found: Vec<Visible> = Vec::new();
    let mut current: Option<Partial> = None;
    for line in text.lines() {
        if line.starts_with("BSS ") {
            push_net(&mut found, current.take());
            current = Some(Partial::default());
            continue;
        }
        let Some(net) = current.as_mut() else {
            continue;
        };
        let line = line.trim();
        if let Some(rest) = line.strip_prefix("signal:") {
            net.signal = signal_percent(rest);
        } else if let Some(rest) = line.strip_prefix("SSID:") {
            net.ssid = rest.trim().to_string();
        } else if line.starts_with("WPS:") {
            net.wps = true;
        } else if line.starts_with("RSN:") || line.starts_with("WPA:") {
            net.secured = true;
        }
    }
    push_net(&mut found, current);
    found.sort_by(|a, b| b.signal.cmp(&a.signal));
    found
}

struct Partial {
    ssid: String,
    signal: u8,
    secured: bool,
    wps: bool,
}

impl Default for Partial {
    fn default() -> Self {
        Self {
            ssid: String::new(),
            signal: 0,
            secured: false,
            wps: false,
        }
    }
}

fn push_net(found: &mut Vec<Visible>, net: Option<Partial>) {
    let Some(net) = net else {
        return;
    };
    if !portal::valid_ssid(&net.ssid) {
        return;
    }
    if let Some(existing) = found.iter_mut().find(|item| item.ssid == net.ssid) {
        if net.signal > existing.signal {
            existing.signal = net.signal;
            existing.secured = net.secured;
        }
        existing.wps |= net.wps;
        return;
    }
    found.push(Visible {
        ssid: net.ssid,
        signal: net.signal,
        secured: net.secured,
        wps: net.wps,
    });
}

fn signal_percent(text: &str) -> u8 {
    let number: f32 = text
        .split_whitespace()
        .next()
        .and_then(|part| part.parse().ok())
        .unwrap_or(-100.0);
    let percent = ((number + 100.0) * 2.0).round();
    percent.clamp(0.0, 100.0) as u8
}

pub fn ethernet_up(text: &str) -> bool {
    text.lines().map(split_nm).any(|fields| {
        fields.len() >= 3 && is_ethernet(&fields[1]) && fields[2].starts_with("connected")
    })
}

pub fn wifi_device(text: &str) -> Option<String> {
    text.lines().map(split_nm).find_map(|fields| {
        if fields.len() >= 2 && is_wifi(&fields[1]) && !fields[0].is_empty() {
            Some(fields[0].clone())
        } else {
            None
        }
    })
}

fn customer_wifi(text: &str) -> bool {
    text.lines().map(split_nm).any(|fields| {
        fields.len() >= 2 && is_wifi(&fields[1]) && fields[0] != AP_NAME && !fields[0].is_empty()
    })
}

fn is_wifi(kind: &str) -> bool {
    kind == "wifi" || kind.contains("wireless")
}

fn is_ethernet(kind: &str) -> bool {
    kind == "ethernet" || kind == "802-3-ethernet"
}

fn split_nm(line: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut chars = line.chars();
    while let Some(ch) = chars.next() {
        if ch == '\\' {
            match chars.next() {
                Some(':') => cur.push(':'),
                Some('\\') => cur.push('\\'),
                Some('n') => cur.push('\n'),
                Some(other) => {
                    cur.push('\\');
                    cur.push(other);
                }
                None => cur.push('\\'),
            }
        } else if ch == ':' {
            out.push(std::mem::take(&mut cur));
        } else {
            cur.push(ch);
        }
    }
    out.push(cur);
    out
}

pub fn parse_wpa_network(text: &str) -> Option<(String, String)> {
    let mut ssid = None;
    let mut password = None;
    for line in text.lines() {
        let line = line.trim();
        if let Some(value) = line.strip_prefix("ssid=") {
            ssid = Some(unquote_wpa(value)?);
        } else if let Some(value) = line.strip_prefix("psk=") {
            password = Some(unquote_wpa(value)?);
        }
    }
    Some((ssid?, password?))
}

fn unquote_wpa(value: &str) -> Option<String> {
    let value = value.trim();
    if let Some(inner) = value.strip_prefix('"').and_then(|rest| rest.strip_suffix('"')) {
        return Some(inner.replace("\\\"", "\""));
    }
    if value.len() % 2 == 0 && value.bytes().all(|byte| byte.is_ascii_hexdigit()) && !value.is_empty()
    {
        let mut bytes = Vec::new();
        let chars = value.as_bytes();
        let mut i = 0;
        while i + 1 < chars.len() {
            let hex = std::str::from_utf8(&chars[i..i + 2]).ok()?;
            bytes.push(u8::from_str_radix(hex, 16).ok()?);
            i += 2;
        }
        return String::from_utf8(bytes).ok();
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_scan_keeps_the_stronger_beacon_and_marks_wps() {
        let text = "\
BSS aa:bb:cc:dd:ee:01(on wlan0)
\tsignal: -80.00 dBm
\tSSID: Heim
\tRSN:\t * Version: 1
BSS aa:bb:cc:dd:ee:02(on wlan0)
\tsignal: -40.00 dBm
\tSSID: Heim
\tRSN:\t * Version: 1
\tWPS:\t * Version: 1.0
BSS aa:bb:cc:dd:ee:03(on wlan0)
\tsignal: -60.00 dBm
\tSSID: Offen
BSS aa:bb:cc:dd:ee:04(on wlan0)
\tsignal: -50.00 dBm
\tSSID:
";
        let nets = parse_iw_scan(text);
        assert_eq!(nets.len(), 2);
        assert_eq!(nets[0].ssid, "Heim");
        assert!(nets[0].wps);
        assert!(nets[0].secured);
        assert!(nets[0].signal > nets[1].signal);
        assert!(!nets[1].secured);
    }

    #[test]
    fn ethernet_and_the_wifi_device_come_from_nmcli() {
        let text = "eth0:ethernet:connected\nwlan0:wifi:disconnected\n";
        assert!(ethernet_up(text));
        assert_eq!(wifi_device(text).as_deref(), Some("wlan0"));
        assert!(!ethernet_up("eth0:ethernet:unavailable\n"));
    }

    #[test]
    fn a_wpa_config_yields_the_received_key() {
        let text = "ctrl_interface=/run/screeno/wpa\nnetwork={\n\tssid=\"Heim\"\n\tpsk=\"richtig12\"\n}\n";
        assert_eq!(
            parse_wpa_network(text),
            Some(("Heim".into(), "richtig12".into()))
        );
        assert!(parse_wpa_network("network={\n}\n").is_none());
    }

    struct Fake {
        ethernet: bool,
        customer: bool,
        saved: Option<String>,
        nets: Vec<Visible>,
        fail_saved: bool,
        fail_password: bool,
        wps: Option<(String, String)>,
        wps_running: bool,
        ap: bool,
        log: Vec<&'static str>,
    }

    impl Radio for Fake {
        fn status(&mut self) -> Result<RadioStatus, String> {
            Ok(RadioStatus {
                ethernet: self.ethernet,
                customer_wifi: self.customer,
                saved: self.saved.clone(),
            })
        }
        fn scan(&mut self) -> Result<Vec<Visible>, String> {
            self.log.push("scan");
            Ok(self.nets.clone())
        }
        fn open_ap(&mut self) -> Result<(), String> {
            self.ap = true;
            self.log.push("open");
            Ok(())
        }
        fn close_ap(&mut self) -> Result<(), String> {
            self.ap = false;
            self.log.push("close");
            Ok(())
        }
        fn connect_saved(&mut self, _ssid: &str) -> Result<(), String> {
            self.log.push("saved");
            if self.fail_saved {
                return Err("nein".into());
            }
            self.customer = true;
            Ok(())
        }
        fn connect_password(&mut self, _ssid: &str, password: &str) -> Result<(), String> {
            self.log.push("password");
            if self.fail_password || password == "falsch123" {
                return Err("nein".into());
            }
            self.customer = true;
            Ok(())
        }
        fn start_wps(&mut self) -> Result<(), String> {
            self.wps_running = true;
            self.log.push("wps");
            Ok(())
        }
        fn poll_wps(&mut self) -> WpsPoll {
            if let Some((ssid, password)) = self.wps.clone() {
                WpsPoll::Done { ssid, password }
            } else if self.wps_running {
                WpsPoll::Running
            } else {
                WpsPoll::Failed("aus".into())
            }
        }
        fn stop_wps(&mut self) {
            self.wps_running = false;
            self.log.push("stop-wps");
        }
    }

    fn fake() -> Fake {
        Fake {
            ethernet: false,
            customer: false,
            saved: None,
            nets: vec![Visible {
                ssid: "Heim".into(),
                signal: 80,
                secured: true,
                wps: true,
            }],
            fail_saved: false,
            fail_password: false,
            wps: None,
            wps_running: false,
            ap: false,
            log: Vec::new(),
        }
    }

    #[test]
    fn without_lan_and_without_a_saved_network_the_portal_opens() {
        let mut hub = Hub::new(fake());
        let hint = hub.step(Instant::now(), &[]);
        assert_eq!(hint.as_deref(), Some(SETUP_NOTICE));
        assert!(hub.serve());
        assert!(hub.radio.ap);
    }

    #[test]
    fn lan_keeps_the_portal_closed() {
        let mut radio = fake();
        radio.ethernet = true;
        let mut hub = Hub::new(radio);
        assert_eq!(hub.step(Instant::now(), &[]), None);
        assert!(!hub.radio.ap);
    }

    #[test]
    fn a_visible_saved_network_is_joined_and_a_missing_one_opens_the_portal() {
        let mut radio = fake();
        radio.saved = Some("Heim".into());
        let mut hub = Hub::new(radio);
        assert_eq!(hub.step(Instant::now(), &[]), None);
        assert!(hub.radio.customer);
        assert!(!hub.serve());

        hub.radio.customer = false;
        hub.radio.nets.clear();
        hub.last_scan = None;
        let hint = hub.step(Instant::now() + JOIN_GRACE + Duration::from_secs(1), &[]);
        assert_eq!(hint.as_deref(), Some(SETUP_NOTICE));
        assert!(hub.serve());
    }

    #[test]
    fn a_rejected_password_brings_the_page_back() {
        let mut hub = Hub::new(fake());
        hub.step(Instant::now(), &[]);
        let hint = hub.step(
            Instant::now(),
            &[Action::Connect {
                ssid: "Heim".into(),
                password: "falsch123".into(),
            }],
        );
        assert_eq!(hint.as_deref(), Some(SETUP_NOTICE));
        assert!(hub.view().banner.contains("Passwort"));
        assert!(hub.serve());
    }

    #[test]
    fn wps_shows_the_hint_and_then_stores_the_key() {
        let mut hub = Hub::new(fake());
        let now = Instant::now();
        let hint = hub.step(now, &[Action::Wps]);
        assert_eq!(hint.as_deref(), Some(WPS_NOTICE));
        assert!(!hub.serve());
        hub.radio.wps = Some(("Heim".into(), "richtig12".into()));
        assert_eq!(hub.step(now + Duration::from_secs(1), &[]), None);
        assert!(hub.radio.customer);
        assert!(hub.radio.log.contains(&"stop-wps"));
    }

    #[test]
    fn wps_ends_after_two_minutes() {
        let mut hub = Hub::new(fake());
        let now = Instant::now();
        hub.step(now, &[Action::Wps]);
        let hint = hub.step(now + WPS_WINDOW, &[]);
        assert_eq!(hint.as_deref(), Some(SETUP_NOTICE));
        assert!(hub.view().banner.contains("zwei Minuten"));
        assert!(hub.radio.log.contains(&"stop-wps"));
    }
}
