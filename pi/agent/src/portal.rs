//! Die lokale Seite im Einrichtungswlan.
//!
//! Das Handy ist nur mit dem Pi verbunden. Die Seite zeigt die sichtbaren
//! Netze, nimmt das Passwort entgegen und startet auf Wunsch WPS.

use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::Duration;

pub const AP_ADDR: &str = "10.42.0.1";
pub const AP_SSID: &str = "Screeno";
pub const AP_NAME: &str = "Screeno-Einrichtung";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Visible {
    pub ssid: String,
    pub signal: u8,
    pub secured: bool,
    pub wps: bool,
}

#[derive(Clone, Debug, Default)]
pub struct View {
    pub networks: Vec<Visible>,
    pub banner: String,
    pub wps: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Action {
    Connect { ssid: String, password: String },
    Wps,
}

pub struct Outcome {
    pub status: u16,
    pub location: Option<String>,
    pub body: String,
    pub action: Option<Action>,
}

pub struct Server {
    run: Arc<AtomicBool>,
    thread: Option<JoinHandle<()>>,
}

impl Server {
    /// Bindet die Seite an die Adresse des Einrichtungswlans. `None`, solange die Adresse noch fehlt.
    pub fn start(view: Arc<Mutex<View>>, actions: Arc<Mutex<Vec<Action>>>) -> Option<Self> {
        let listener = TcpListener::bind((AP_ADDR, 80)).ok()?;
        let run = Arc::new(AtomicBool::new(true));
        let flag = Arc::clone(&run);
        let thread = thread::Builder::new()
            .name("einrichtung".into())
            .spawn(move || serve(listener, flag, view, actions))
            .ok()?;
        Some(Self {
            run,
            thread: Some(thread),
        })
    }

    pub fn stop(self) {
        drop(self);
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        self.run.store(false, Ordering::Relaxed);
        // connect_timeout needs a SocketAddr. Build it without `?` in drop.
        let addr: std::net::SocketAddr = format!("{AP_ADDR}:80")
            .parse()
            .unwrap_or_else(|_| std::net::SocketAddr::from(([127, 0, 0, 1], 9)));
        let _ = TcpStream::connect_timeout(&addr, Duration::from_millis(200));
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

fn serve(
    listener: TcpListener,
    run: Arc<AtomicBool>,
    view: Arc<Mutex<View>>,
    actions: Arc<Mutex<Vec<Action>>>,
) {
    let _ = listener.set_nonblocking(true);
    while run.load(Ordering::Relaxed) {
        match listener.accept() {
            Ok((mut sock, _)) => {
                let _ = sock.set_nonblocking(false);
                let _ = sock.set_read_timeout(Some(Duration::from_secs(5)));
                let _ = sock.set_write_timeout(Some(Duration::from_secs(5)));
                if let Ok((method, path, body)) = read_request(&mut sock) {
                    let current = view.lock().unwrap_or_else(|e| e.into_inner()).clone();
                    let outcome = respond(&method, &path, &body, &current);
                    if let Some(action) = outcome.action.clone() {
                        actions
                            .lock()
                            .unwrap_or_else(|e| e.into_inner())
                            .push(action);
                    }
                    let _ = sock.write_all(&bytes(&outcome));
                }
            }
            Err(err) if err.kind() == std::io::ErrorKind::WouldBlock => {
                thread::sleep(Duration::from_millis(200));
            }
            Err(_) => break,
        }
    }
}

pub fn respond(method: &str, path: &str, body: &str, view: &View) -> Outcome {
    let path = path.split('?').next().unwrap_or("/");
    if method == "POST" && path == "/verbinden" {
        return connect(body, view);
    }
    if method == "POST" && path == "/wps" {
        return wps(view);
    }
    if method != "GET" || !matches!(path, "/" | "/verbinden" | "/wps") {
        return Outcome {
            status: 302,
            location: Some(format!("http://{AP_ADDR}/")),
            body: String::new(),
            action: None,
        };
    }
    if view.wps {
        return page(view, Face::Wps, None);
    }
    page(view, Face::Form, None)
}

fn connect(body: &str, view: &View) -> Outcome {
    let ssid = form_value(body, "netz").unwrap_or_default();
    let password = form_value(body, "passwort").unwrap_or_default();
    let Some(net) = view.networks.iter().find(|net| net.ssid == ssid) else {
        return page(
            view,
            Face::Form,
            Some("Das Netz ist nicht mehr in der Liste."),
        );
    };
    if !valid_ssid(&ssid) {
        return page(view, Face::Form, Some("Der Name des Netzes ist ungültig."));
    }
    if net.secured {
        let len = password.chars().count();
        if !(8..=63).contains(&len) {
            return page(view, Face::Form, Some("Das Passwort hat 8 bis 63 Zeichen."));
        }
    }
    page(
        view,
        Face::Joining,
        Some("Das Display wechselt jetzt in das gewählte Netz."),
    )
    .with(Action::Connect { ssid, password })
}

fn wps(view: &View) -> Outcome {
    if !view.networks.iter().any(|net| net.wps) {
        return page(
            view,
            Face::Form,
            Some("Kein sichtbares Netz bietet WPS an."),
        );
    }
    page(view, Face::Wps, None).with(Action::Wps)
}

enum Face {
    Form,
    Joining,
    Wps,
}

fn page(view: &View, face: Face, banner: Option<&str>) -> Outcome {
    let banner = banner.unwrap_or(view.banner.as_str());
    Outcome {
        status: 200,
        location: None,
        body: render(view, face, banner),
        action: None,
    }
}

impl Outcome {
    fn with(mut self, action: Action) -> Self {
        self.action = Some(action);
        self
    }
}

fn render(view: &View, face: Face, banner: &str) -> String {
    let mut body = String::new();
    if !banner.is_empty() {
        body.push_str("<p class=\"notice\">");
        body.push_str(&escape(banner));
        body.push_str("</p>");
    }
    match face {
        Face::Joining => {
            body.push_str("<p>Bleib in der Nähe des Displays. Sobald die Uhr steht, erscheint der Kopplungscode.</p>");
        }
        Face::Wps => {
            body.push_str("<h1>Per WPS verbinden</h1>");
            body.push_str("<p>Drücke innerhalb von zwei Minuten die WPS-Taste am Router. Dieses Display hat keine Taste dafür.</p>");
            body.push_str("<p>WPS verbindet mit dem Netz, das der Router freigibt, meist dem Hauptnetz. Ein Gastnetz wählst du in der Liste.</p>");
        }
        Face::Form => {
            body.push_str("<h1>WLAN</h1>");
            body.push_str("<p>Wähle das Netz, mit dem dieses Display online geht.</p>");
            if view.networks.is_empty() {
                body.push_str("<p class=\"muted\">Gerade ist kein WLAN zu sehen. Die Liste aktualisiert sich.</p>");
            } else {
                body.push_str("<form method=\"post\" action=\"/verbinden\">");
                body.push_str("<fieldset>");
                for (index, net) in view.networks.iter().enumerate() {
                    let id = format!("netz-{index}");
                    body.push_str("<label class=\"net\" for=\"");
                    body.push_str(&id);
                    body.push_str("\"><input type=\"radio\" name=\"netz\" id=\"");
                    body.push_str(&id);
                    body.push_str("\" value=\"");
                    body.push_str(&escape(&net.ssid));
                    body.push_str("\"");
                    if index == 0 {
                        body.push_str(" required");
                    }
                    body.push_str("><span>");
                    body.push_str(&escape(&net.ssid));
                    body.push_str("</span><small>");
                    body.push_str(&net.signal.to_string());
                    body.push_str(" %");
                    if net.wps {
                        body.push_str(" · WPS");
                    }
                    if !net.secured {
                        body.push_str(" · offen");
                    }
                    body.push_str("</small></label>");
                }
                body.push_str("</fieldset>");
                body.push_str("<label for=\"passwort\">Passwort</label>");
                body.push_str("<input id=\"passwort\" name=\"passwort\" type=\"password\" autocomplete=\"off\" maxlength=\"63\">");
                body.push_str("<button type=\"submit\">Verbinden</button>");
                body.push_str("</form>");
            }
            if view.networks.iter().any(|net| net.wps) {
                body.push_str("<form method=\"post\" action=\"/wps\">");
                body.push_str("<button type=\"submit\" class=\"quiet\">Per WPS verbinden</button>");
                body.push_str("<p class=\"muted\">Danach innerhalb von zwei Minuten die WPS-Taste am Router drücken.</p>");
                body.push_str("</form>");
            }
        }
    }
    format!(
        "<!DOCTYPE html><html lang=\"de\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>WLAN · Screeno</title><style>{CSS}</style></head><body><main><p class=\"brand\">{MARK}Screeno</p>{body}</main></body></html>"
    )
}

const MARK: &str = r##"<svg class="mark" viewBox="106 65 436 346" aria-hidden="true"><defs><clipPath id="mark-disc"><circle cx="279" cy="238" r="164"/></clipPath></defs><circle cx="279" cy="238" r="168" fill="var(--paper)"/><g clip-path="url(#mark-disc)" fill="none" stroke="currentColor"><ellipse cx="279" cy="238" rx="164" ry="50" stroke-width="2.2" opacity="0.4"/><ellipse cx="279" cy="238" rx="116" ry="164" stroke-width="2" opacity="0.18"/><ellipse cx="279" cy="238" rx="58" ry="164" stroke-width="2.2" opacity="0.4"/></g><circle cx="279" cy="238" r="168" fill="none" stroke="currentColor" stroke-width="5"/><path d="M172 142 Q128 198 158 255 Q214 322 300 338" fill="none" stroke="var(--accent)" stroke-width="4.5" stroke-linecap="round"/><circle cx="172" cy="142" r="8" fill="var(--accent)"/><circle cx="158" cy="255" r="8" fill="var(--accent)"/><rect x="251" y="282" width="185" height="111" rx="18" fill="var(--paper)" stroke="currentColor" stroke-width="5"/><rect x="272" y="304" width="94" height="62" rx="9" fill="var(--accent)"/><rect x="390" y="200" width="147" height="193" rx="18" fill="var(--paper)" stroke="currentColor" stroke-width="5"/><rect x="414" y="233" width="99" height="99" rx="9" fill="var(--accent)"/></svg>"##;

const CSS: &str = "
:root { color-scheme: light; --bg:#f3f0e8; --paper:#fffdf8; --ink:#1c1915; --muted:#5e584e; --line:#e4dcd0; --accent:#1f6b4a; }
@media (prefers-color-scheme: dark) {
  :root { color-scheme: dark; --bg:#141311; --paper:#211e1a; --ink:#f3f0e8; --muted:#b7b0a4; --line:#3a342c; --accent:#8ed7b0; }
  input { background:#141311; color:var(--ink); }
}
* { box-sizing: border-box; }
body { margin:0; font:18px/1.45 'Segoe UI', sans-serif; background:var(--bg); color:var(--ink); }
main { max-width:32rem; margin:0 auto; padding:1.2rem 1rem 2.5rem; }
.brand { display:flex; align-items:center; gap:0.55rem; font-weight:600; margin:0 0 0.8rem; }
.mark { height:1.9rem; width:auto; flex:none; }
h1 { font-size:1.45rem; font-weight:600; margin:0 0 0.4rem; }
p { margin:0.4rem 0; }
.muted { color:var(--muted); }
.notice { color:var(--accent); }
form, fieldset { margin:0.8rem 0 0; }
fieldset { border:0; padding:0; }
.net { display:flex; align-items:center; gap:0.7rem; padding:0.75rem 0.2rem; border-bottom:1px solid var(--line); }
.net input { width:1.3rem; height:1.3rem; }
.net span { font-weight:600; }
.net small { margin-left:auto; color:var(--muted); font-size:0.85rem; }
label[for=passwort] { display:block; margin:1rem 0 0.3rem; }
input[type=password] { width:100%; font:inherit; padding:0.7rem 0.6rem; border:1px solid var(--line); border-radius:10px; background:#fff; color:var(--ink); }
button { display:block; width:100%; margin-top:1rem; font:inherit; font-weight:600; padding:0.8rem; border:0; border-radius:10px; background:var(--accent); color:#fff; }
button.quiet { background:transparent; color:var(--accent); border:1px solid var(--accent); }
";

fn bytes(outcome: &Outcome) -> Vec<u8> {
    let reason = match outcome.status {
        302 => "Found",
        _ => "OK",
    };
    let mut head = format!(
        "HTTP/1.1 {} {reason}\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nCache-Control: no-store\r\nConnection: close\r\n",
        outcome.status,
        outcome.body.len()
    );
    if let Some(location) = &outcome.location {
        head.push_str("Location: ");
        head.push_str(location);
        head.push_str("\r\n");
    }
    head.push_str("\r\n");
    let mut out = head.into_bytes();
    out.extend_from_slice(outcome.body.as_bytes());
    out
}

fn read_request(sock: &mut TcpStream) -> std::io::Result<(String, String, String)> {
    let mut buf = Vec::new();
    let mut tmp = [0u8; 1024];
    let header_end;
    loop {
        if buf.len() > 16 * 1024 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                "Anfrage zu groß",
            ));
        }
        let n = sock.read(&mut tmp)?;
        if n == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::UnexpectedEof,
                "Anfrage unvollständig",
            ));
        }
        buf.extend_from_slice(&tmp[..n]);
        if let Some(pos) = find_header_end(&buf) {
            header_end = pos;
            break;
        }
    }
    let head = String::from_utf8_lossy(&buf[..header_end]).into_owned();
    let mut lines = head.split("\r\n");
    let request = lines.next().unwrap_or("");
    let mut parts = request.split_whitespace();
    let method = parts.next().unwrap_or("").to_string();
    let path = parts.next().unwrap_or("/").to_string();
    let mut length = 0usize;
    for line in lines {
        if let Some(value) = line
            .split_once(':')
            .filter(|(name, _)| name.eq_ignore_ascii_case("content-length"))
            .map(|(_, value)| value.trim())
        {
            length = value.parse().unwrap_or(0).min(4096);
        }
    }
    let mut body = buf[header_end + 4..].to_vec();
    while body.len() < length {
        let n = sock.read(&mut tmp)?;
        if n == 0 {
            break;
        }
        body.extend_from_slice(&tmp[..n]);
        if body.len() > 4096 {
            body.truncate(4096);
            break;
        }
    }
    body.truncate(length);
    Ok((method, path, String::from_utf8_lossy(&body).into_owned()))
}

fn find_header_end(buf: &[u8]) -> Option<usize> {
    buf.windows(4).position(|w| w == b"\r\n\r\n")
}

fn form_value(body: &str, key: &str) -> Option<String> {
    for pair in body.split('&') {
        let (name, value) = pair.split_once('=').unwrap_or((pair, ""));
        if form_decode(name) == key {
            return Some(form_decode(value));
        }
    }
    None
}

fn form_decode(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        match bytes[i] {
            b'+' => {
                out.push(b' ');
                i += 1;
            }
            b'%' if i + 2 < bytes.len() => {
                let hex = std::str::from_utf8(&bytes[i + 1..i + 3]).unwrap_or("");
                if let Ok(value) = u8::from_str_radix(hex, 16) {
                    out.push(value);
                    i += 3;
                } else {
                    out.push(bytes[i]);
                    i += 1;
                }
            }
            byte => {
                out.push(byte);
                i += 1;
            }
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

pub fn valid_ssid(ssid: &str) -> bool {
    let len = ssid.len();
    (1..=32).contains(&len) && !ssid.chars().any(|ch| ch.is_control())
}

fn escape(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for ch in text.chars() {
        match ch {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            _ => out.push(ch),
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn net(ssid: &str, wps: bool, secured: bool) -> Visible {
        Visible {
            ssid: ssid.into(),
            signal: 70,
            secured,
            wps,
        }
    }

    fn view(networks: Vec<Visible>) -> View {
        View {
            networks,
            banner: String::new(),
            wps: false,
        }
    }

    #[test]
    fn the_form_lists_networks_and_asks_for_the_password() {
        let outcome = respond(
            "GET",
            "/",
            "",
            &view(vec![net("Gast", false, true), net("Offen", false, false)]),
        );
        assert_eq!(outcome.status, 200);
        assert!(outcome.body.contains("Gast"));
        assert!(outcome.body.contains("Offen"));
        assert!(outcome.body.contains("Passwort"));
        assert!(outcome.body.contains("Verbinden"));
        assert!(!outcome.body.contains("Per WPS verbinden"));
        assert!(outcome.action.is_none());
    }

    #[test]
    fn wps_appears_only_when_a_network_offers_it() {
        let outcome = respond("GET", "/", "", &view(vec![net("Heim", true, true)]));
        assert!(outcome.body.contains("Per WPS verbinden"));
        assert!(outcome.body.contains("WPS-Taste am Router"));
        let started = respond("POST", "/wps", "", &view(vec![net("Heim", true, true)]));
        assert_eq!(started.action, Some(Action::Wps));
        assert!(started.body.contains("zwei Minuten"));
        assert!(started.body.contains("keine Taste"));
    }

    #[test]
    fn a_quoted_name_is_escaped_and_the_password_is_accepted() {
        let outcome = respond("GET", "/", "", &view(vec![net("A\"B<C", false, true)]));
        assert!(outcome.body.contains("A&quot;B&lt;C"));
        assert!(!outcome.body.contains("A\"B"));
        let posted = respond(
            "POST",
            "/verbinden",
            "netz=A%22B%3CC&passwort=richtig12",
            &view(vec![net("A\"B<C", false, true)]),
        );
        assert_eq!(
            posted.action,
            Some(Action::Connect {
                ssid: "A\"B<C".into(),
                password: "richtig12".into(),
            })
        );
        assert!(!posted.body.contains("richtig12"));
    }

    #[test]
    fn a_short_password_stays_on_the_form() {
        let outcome = respond(
            "POST",
            "/verbinden",
            "netz=Heim&passwort=kurz",
            &view(vec![net("Heim", false, true)]),
        );
        assert!(outcome.action.is_none());
        assert!(outcome.body.contains("8 bis 63"));
    }

    #[test]
    fn an_open_network_needs_no_password() {
        let outcome = respond(
            "POST",
            "/verbinden",
            "netz=Offen&passwort=",
            &view(vec![net("Offen", false, false)]),
        );
        assert!(matches!(outcome.action, Some(Action::Connect { .. })));
    }

    #[test]
    fn captive_checks_are_sent_to_the_page() {
        for path in [
            "/generate_204",
            "/hotspot-detect.html",
            "/connecttest.txt",
            "/ncsi.txt",
        ] {
            let outcome = respond("GET", path, "", &view(vec![]));
            assert_eq!(outcome.status, 302, "{path}");
            assert_eq!(outcome.location.as_deref(), Some("http://10.42.0.1/"));
        }
    }
}
