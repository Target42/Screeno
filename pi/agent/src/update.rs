//! Update auf die inaktive Systempartition.
//!
//! Der Server nennt in der Abfrage Version, Paket und Signatur. Der Agent prüft
//! die Signatur, entpackt das Paket auf den anderen Systemstand und startet den
//! einmal. Spielt der Player danach, wird dieser Stand der Normalstart. Sonst
//! startet das Gerät wieder mit dem bisherigen Stand. Ohne `immediate` wartet
//! der Neustart auf die Nacht, zwei Uhr bis fünf Uhr Ortszeit.

use std::fs::{self, File, OpenOptions};
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use chrono::{TimeZone, Timelike, Utc};
use chrono_tz::Tz;
use screeno_device::{atomic_write, SyncUpdate, PLAYER_ALIVE};

use crate::software::release_ok;
use crate::Agent;

const DISK_ID: &str = "5cee0001";
/// Systempartition aus `image/layout.env`: 6291456 Sektoren zu 512 Byte.
pub(crate) const SYSTEM_BYTES: u64 = 6_291_456 * 512;
const NIGHT_START: u32 = 2 * 60;
const NIGHT_END: u32 = 5 * 60;
const TRIAL_LIMIT: u64 = 180;
const PLAYER_FRESH: Duration = Duration::from_secs(20);
const DOWNLOAD_LIMIT: Duration = Duration::from_secs(30 * 60);

const STATE_FILE: &str = "update.json";
const REBOOT_FILE: &str = "reboot.action";
const STAGE_FILE: &str = "update.zst";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Slot {
    A,
    B,
}

impl Slot {
    fn other(self) -> Self {
        match self {
            Slot::A => Slot::B,
            Slot::B => Slot::A,
        }
    }

    fn as_str(self) -> &'static str {
        match self {
            Slot::A => "A",
            Slot::B => "B",
        }
    }

    fn part(self) -> &'static str {
        match self {
            Slot::A => "02",
            Slot::B => "03",
        }
    }

    fn parse(text: &str) -> Option<Self> {
        match text.trim() {
            "A" => Some(Slot::A),
            "B" => Some(Slot::B),
            _ => None,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Stage {
    Written,
    Trying,
    Failed,
}

impl Stage {
    fn as_str(self) -> &'static str {
        match self {
            Stage::Written => "written",
            Stage::Trying => "trying",
            Stage::Failed => "failed",
        }
    }

    fn parse(text: &str) -> Option<Self> {
        match text {
            "written" => Some(Stage::Written),
            "trying" => Some(Stage::Trying),
            "failed" => Some(Stage::Failed),
            _ => None,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
struct UpdateState {
    version: String,
    board: String,
    slot: Slot,
    stage: Stage,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Trial {
    Wait,
    Commit,
    Fallback,
    GaveUp,
}

struct Prepared {
    version: String,
    board: String,
    immediate: bool,
}

impl Agent {
    pub(crate) fn settle_trial(&mut self) {
        if let Err(err) = self.finish_trial() {
            eprintln!("update: {err}");
            self.remember_error(&format!("update: {err}"));
        }
    }

    pub(crate) fn follow_update(&mut self, offer: Option<&SyncUpdate>, timezone: &str) {
        if let Err(err) = self.take_update(offer, timezone) {
            eprintln!("update: {err}");
            self.remember_error(&format!("update: {err}"));
        }
    }

    fn finish_trial(&mut self) -> Result<(), String> {
        let Some(state) = read_state(&self.cfg.data.join(STATE_FILE))? else {
            return Ok(());
        };
        if state.stage != Stage::Trying {
            return Ok(());
        }
        let running = read_slot(&self.cfg.cmdline)?;
        let pending = reboot_word(&self.cfg.data).as_deref() == Some("tryboot");
        match trial_decision(
            running,
            state.slot,
            player_fresh(&self.cfg.data),
            uptime_secs(),
            pending,
        ) {
            Trial::Wait => Ok(()),
            Trial::Commit => self.commit_slot(state.slot),
            Trial::Fallback => {
                self.note(format!("update {} wird verworfen", state.version));
                write_state(
                    &self.cfg.data.join(STATE_FILE),
                    &UpdateState {
                        stage: Stage::Failed,
                        ..state
                    },
                )?;
                self.request_reboot(false)
            }
            Trial::GaveUp => {
                self.note(format!("update {} ist zurückgefallen", state.version));
                write_state(
                    &self.cfg.data.join(STATE_FILE),
                    &UpdateState {
                        stage: Stage::Failed,
                        ..state
                    },
                )
            }
        }
    }

    fn take_update(&mut self, offer: Option<&SyncUpdate>, timezone: &str) -> Result<(), String> {
        let Some(offer) = offer else {
            return Ok(());
        };
        let Some(prepared) = accept_offer(offer, &self.software.release, &self.software.board)
        else {
            return Ok(());
        };
        if let Some(state) = read_state(&self.cfg.data.join(STATE_FILE))? {
            if state.version == prepared.version && state.board == prepared.board {
                return match state.stage {
                    Stage::Failed | Stage::Trying => Ok(()),
                    Stage::Written => self.try_when_due(&prepared, state.slot, timezone),
                };
            }
            if state.stage == Stage::Trying {
                return Ok(());
            }
        }
        let slot = self.install_package(&prepared)?;
        self.try_when_due(&prepared, slot, timezone)
    }

    fn install_package(&mut self, offer: &Prepared) -> Result<Slot, String> {
        let current = committed_slot(&self.cfg.boot, &self.cfg.cmdline)?;
        let slot = current.other();
        let sig_name = format!("/v1/updates/{}/{}/signature", offer.version, offer.board);
        let pkg_name = format!("/v1/updates/{}/{}", offer.version, offer.board);
        self.note(format!("update {} wird geladen", offer.version));
        let signature = self.download_bytes(&sig_name, 8192)?;
        let stage = self.download_package(&pkg_name)?;
        let on_root = stage.starts_with("/usr/lib/screeno");
        let forget = |path: &Path| {
            let _ = fs::remove_file(path);
            if on_root {
                remount(Path::new("/"), false);
            }
        };
        if let Err(err) =
            verify_signature(&self.cfg.openssl, &self.cfg.update_key, &stage, &signature)
        {
            forget(&stage);
            return Err(err);
        }
        let device = match slot {
            Slot::A => &self.cfg.slot_a,
            Slot::B => &self.cfg.slot_b,
        };
        if let Err(err) = write_image(&stage, device, self.cfg.image_bytes) {
            forget(&stage);
            return Err(err);
        }
        forget(&stage);
        if let Err(err) = sync_boot_from_device(&self.cfg.boot, device, current) {
            return Err(err);
        }
        write_state(
            &self.cfg.data.join(STATE_FILE),
            &UpdateState {
                version: offer.version.clone(),
                board: offer.board.clone(),
                slot,
                stage: Stage::Written,
            },
        )?;
        self.note(format!(
            "update {} liegt auf System {}",
            offer.version,
            slot.as_str()
        ));
        Ok(slot)
    }

    fn try_when_due(&mut self, offer: &Prepared, slot: Slot, timezone: &str) -> Result<(), String> {
        let now = self
            .clock
            .now(SystemTime::now())
            .unwrap_or_else(SystemTime::now);
        if !offer.immediate && !night_window(now, timezone) {
            self.note(format!("update {} wartet auf die Nacht", offer.version));
            return Ok(());
        }
        self.arm_tryboot(slot)?;
        write_state(
            &self.cfg.data.join(STATE_FILE),
            &UpdateState {
                version: offer.version.clone(),
                board: offer.board.clone(),
                slot,
                stage: Stage::Trying,
            },
        )?;
        let when = if offer.immediate {
            "jetzt"
        } else {
            "in der Nacht"
        };
        self.note(format!("update {} startet {when}", offer.version));
        self.request_reboot(true)
    }

    fn arm_tryboot(&mut self, slot: Slot) -> Result<(), String> {
        let boot = &self.cfg.boot;
        if !boot.is_dir() {
            return Err("Bootpartition fehlt".into());
        }
        let rewrite = remount(boot, true);
        let cmdline = fs::read_to_string(boot.join("cmdline.txt")).map_err(|e| e.to_string())?;
        let config = fs::read_to_string(boot.join("config.txt")).unwrap_or_default();
        fs::write(
            boot.join("cmdline-try.txt"),
            retarget_cmdline(&cmdline, slot),
        )
        .map_err(|e| e.to_string())?;
        fs::write(
            boot.join("tryboot.txt"),
            tryboot_config(&config, "cmdline-try.txt"),
        )
        .map_err(|e| e.to_string())?;
        if rewrite {
            remount(boot, false);
        }
        Ok(())
    }

    fn commit_slot(&mut self, slot: Slot) -> Result<(), String> {
        let boot = &self.cfg.boot;
        if !boot.is_dir() {
            return Err("Bootpartition fehlt".into());
        }
        let rewrite = remount(boot, true);
        let result: Result<(), String> = (|| {
            let cmdline =
                fs::read_to_string(boot.join("cmdline.txt")).map_err(|e| e.to_string())?;
            fs::write(boot.join("cmdline.txt"), retarget_cmdline(&cmdline, slot))
                .map_err(|e| e.to_string())?;
            fs::write(boot.join("screeno.slot"), format!("{}\n", slot.as_str()))
                .map_err(|e| e.to_string())?;
            let config = fs::read_to_string(boot.join("config.txt")).unwrap_or_default();
            fs::write(
                boot.join("tryboot.txt"),
                tryboot_config(&config, "cmdline.txt"),
            )
            .map_err(|e| e.to_string())?;
            let _ = fs::remove_file(boot.join("cmdline-try.txt"));
            write_boot_stamp(boot, &self.cfg.build_env)?;
            Ok(())
        })();
        if rewrite {
            remount(boot, false);
        }
        result?;
        let _ = fs::remove_file(self.cfg.data.join(STATE_FILE));
        let _ = fs::remove_file(self.cfg.data.join(REBOOT_FILE));
        self.note(format!(
            "update ist der Normalstart auf System {}",
            slot.as_str()
        ));
        Ok(())
    }

    fn download_package(&self, path: &str) -> Result<PathBuf, String> {
        let response = self
            .authed(self.http.get(&self.url(path)))
            .timeout(DOWNLOAD_LIMIT)
            .call()
            .map_err(fetch_error)?;
        let length = response
            .header("Content-Length")
            .and_then(|value| value.parse::<u64>().ok())
            .unwrap_or(0);
        if length > SYSTEM_BYTES {
            return Err("Update ist zu groß".into());
        }
        let need = length.max(1);
        let dest = self.stage_for(need)?;
        if let Some(parent) = dest.parent() {
            fs::create_dir_all(parent).map_err(|e| e.to_string())?;
        }
        let mut file = File::create(&dest).map_err(|e| e.to_string())?;
        let n = io::copy(
            &mut response.into_reader().take(SYSTEM_BYTES + 1),
            &mut file,
        )
        .map_err(|e| e.to_string())?;
        file.sync_all().map_err(|e| e.to_string())?;
        if n == 0 || n > SYSTEM_BYTES {
            let _ = fs::remove_file(&dest);
            return Err(if n == 0 {
                "Update ist leer".into()
            } else {
                "Update ist zu groß".into()
            });
        }
        Ok(dest)
    }

    fn stage_for(&self, need: u64) -> Result<PathBuf, String> {
        let on_data = self.cfg.data.join(STAGE_FILE);
        if room(&self.cfg.data, need.saturating_add(32 * 1024 * 1024)) {
            return Ok(on_data);
        }
        let tmp = std::env::temp_dir().join("screeno-update.zst");
        if room(
            std::env::temp_dir().as_path(),
            need.saturating_add(32 * 1024 * 1024),
        ) {
            return Ok(tmp);
        }
        if remount(Path::new("/"), true) {
            return Ok(PathBuf::from("/usr/lib/screeno/pending-update.zst"));
        }
        Err("Kein Platz für das Update".into())
    }

    fn download_bytes(&self, path: &str, max: u64) -> Result<Vec<u8>, String> {
        let response = self
            .authed(self.http.get(&self.url(path)))
            .timeout(DOWNLOAD_LIMIT)
            .call()
            .map_err(|err| fetch_error(err))?;
        let mut bytes = Vec::new();
        response
            .into_reader()
            .take(max + 1)
            .read_to_end(&mut bytes)
            .map_err(|e| e.to_string())?;
        if bytes.is_empty() {
            return Err("Update ist leer".into());
        }
        if bytes.len() as u64 > max {
            return Err("Update ist zu groß".into());
        }
        Ok(bytes)
    }

    fn request_reboot(&self, tryboot: bool) -> Result<(), String> {
        let word = if tryboot { "tryboot" } else { "normal" };
        atomic_write(&self.cfg.data.join(REBOOT_FILE), word.as_bytes())
            .map_err(|e| e.to_string())?;
        if !self.cfg.reboot {
            return Ok(());
        }
        let _ = Command::new("sync").status();
        let status = if tryboot {
            Command::new("systemctl")
                .args(["reboot", "--reboot-arg=0 tryboot"])
                .status()
        } else {
            Command::new("systemctl").arg("reboot").status()
        };
        match status {
            Ok(status) if status.success() => Ok(()),
            _ => {
                let fallback = if tryboot {
                    Command::new("reboot").arg("0 tryboot").status()
                } else {
                    Command::new("reboot").status()
                };
                match fallback {
                    Ok(status) if status.success() => Ok(()),
                    Ok(status) => Err(format!("Neustart endete mit {status}")),
                    Err(err) => Err(format!("Neustart: {err}")),
                }
            }
        }
    }
}

fn accept_offer(offer: &SyncUpdate, release: &str, board: &str) -> Option<Prepared> {
    if !release_ok(&offer.version) || (offer.board != "pi4" && offer.board != "pi5") {
        return None;
    }
    if !board.is_empty() && offer.board != board {
        return None;
    }
    if !release.is_empty() && offer.version == release {
        return None;
    }
    let pkg = format!("/v1/updates/{}/{}", offer.version, offer.board);
    let sig = format!("{pkg}/signature");
    if offer.url != pkg || offer.signature_url != sig {
        return None;
    }
    Some(Prepared {
        version: offer.version.clone(),
        board: offer.board.clone(),
        immediate: offer.immediate,
    })
}

fn trial_decision(
    running: Option<Slot>,
    target: Slot,
    player: bool,
    uptime: u64,
    reboot_pending: bool,
) -> Trial {
    if running == Some(target) {
        if player {
            return Trial::Commit;
        }
        if uptime >= TRIAL_LIMIT {
            return Trial::Fallback;
        }
        return Trial::Wait;
    }
    if reboot_pending {
        return Trial::Wait;
    }
    if uptime >= 30 {
        return Trial::GaveUp;
    }
    Trial::Wait
}

/// `night_window` ist zwei Uhr bis fünf Uhr in der Zeitzone des Geräts.
pub(crate) fn night_window(utc: SystemTime, timezone: &str) -> bool {
    let tz: Tz = timezone.parse().unwrap_or(chrono_tz::Europe::Berlin);
    let secs = utc
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0);
    let Some(moment) = Utc.timestamp_opt(secs, 0).single() else {
        return false;
    };
    let local = moment.with_timezone(&tz);
    let minute = local.hour() * 60 + local.minute();
    (NIGHT_START..NIGHT_END).contains(&minute)
}

fn retarget_cmdline(line: &str, slot: Slot) -> String {
    let root = format!("root=PARTUUID={DISK_ID}-{}", slot.part());
    let mut parts: Vec<String> = line.split_whitespace().map(str::to_string).collect();
    let mut found = false;
    for part in &mut parts {
        if part.starts_with("root=") {
            *part = root.clone();
            found = true;
        }
    }
    if !found {
        parts.insert(0, root);
    }
    let mut out = parts.join(" ");
    out.push('\n');
    out
}

fn tryboot_config(config: &str, cmdline: &str) -> String {
    let mut lines: Vec<String> = config
        .lines()
        .filter(|line| !line.trim_start().starts_with("cmdline="))
        .map(str::to_string)
        .collect();
    lines.push(format!("cmdline={cmdline}"));
    let mut out = lines.join("\n");
    out.push('\n');
    out
}

fn slot_of_cmdline(line: &str) -> Option<Slot> {
    let a = format!("PARTUUID={DISK_ID}-02");
    let b = format!("PARTUUID={DISK_ID}-03");
    if line.contains(&b) {
        Some(Slot::B)
    } else if line.contains(&a) {
        Some(Slot::A)
    } else {
        None
    }
}

fn committed_slot(boot: &Path, cmdline: &Path) -> Result<Slot, String> {
    if let Ok(text) = fs::read_to_string(boot.join("screeno.slot")) {
        if let Some(slot) = Slot::parse(&text) {
            return Ok(slot);
        }
    }
    read_slot(cmdline)?.ok_or_else(|| "Systemstand fehlt".into())
}

fn read_slot(cmdline: &Path) -> Result<Option<Slot>, String> {
    match fs::read_to_string(cmdline) {
        Ok(text) => Ok(slot_of_cmdline(&text)),
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(err) => Err(err.to_string()),
    }
}

fn read_state(path: &Path) -> Result<Option<UpdateState>, String> {
    let text = match fs::read_to_string(path) {
        Ok(text) => text,
        Err(err) if err.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(err) => return Err(err.to_string()),
    };
    let value: serde_json::Value = serde_json::from_str(&text).map_err(|e| e.to_string())?;
    let version = value["version"].as_str().unwrap_or("").to_string();
    let board = value["board"].as_str().unwrap_or("").to_string();
    let slot = Slot::parse(value["slot"].as_str().unwrap_or(""));
    let stage = Stage::parse(value["stage"].as_str().unwrap_or(""));
    match (slot, stage) {
        (Some(slot), Some(stage)) if release_ok(&version) => Ok(Some(UpdateState {
            version,
            board,
            slot,
            stage,
        })),
        _ => Ok(None),
    }
}

fn write_state(path: &Path, state: &UpdateState) -> Result<(), String> {
    let body = serde_json::json!({
        "version": state.version,
        "board": state.board,
        "slot": state.slot.as_str(),
        "stage": state.stage.as_str(),
    });
    let bytes = serde_json::to_vec(&body).map_err(|e| e.to_string())?;
    atomic_write(path, &bytes).map_err(|e| e.to_string())
}

fn reboot_word(data: &Path) -> Option<String> {
    fs::read_to_string(data.join(REBOOT_FILE))
        .ok()
        .map(|text| text.trim().to_string())
        .filter(|text| !text.is_empty())
}

fn player_fresh(data: &Path) -> bool {
    let Ok(text) = fs::read_to_string(data.join(PLAYER_ALIVE)) else {
        return false;
    };
    let Ok(secs) = text.trim().parse::<u64>() else {
        return false;
    };
    let then = UNIX_EPOCH + Duration::from_secs(secs);
    SystemTime::now()
        .duration_since(then)
        .map(|age| age <= PLAYER_FRESH)
        .unwrap_or(false)
}

fn uptime_secs() -> u64 {
    let Ok(text) = fs::read_to_string("/proc/uptime") else {
        return 0;
    };
    let Some(first) = text.split_whitespace().next() else {
        return 0;
    };
    first.parse::<f64>().unwrap_or(0.0) as u64
}

fn write_boot_stamp(boot: &Path, build_env: &Path) -> Result<(), String> {
    let Ok(text) = fs::read_to_string(build_env) else {
        return Ok(());
    };
    let mut release = String::new();
    let mut built = String::new();
    let mut git = String::new();
    for line in text.lines() {
        let Some((key, value)) = line.split_once('=') else {
            continue;
        };
        match key.trim() {
            "RELEASE" => release = value.trim().to_string(),
            "BUILT" => built = value.trim().to_string(),
            "GIT" => git = value.trim().to_string(),
            _ => {}
        }
    }
    if release_ok(&release) {
        fs::write(boot.join("screeno.release"), format!("{release}\n"))
            .map_err(|e| e.to_string())?;
    }
    if !built.is_empty() {
        fs::write(boot.join("screeno.built"), format!("{built}\n")).map_err(|e| e.to_string())?;
    }
    if git.len() == 12 && git.bytes().all(|b| b.is_ascii_hexdigit()) {
        fs::write(boot.join("screeno.version"), format!("{git}\n")).map_err(|e| e.to_string())?;
    }
    Ok(())
}

fn verify_signature(
    openssl: &Path,
    pubkey: &Path,
    package: &Path,
    signature: &[u8],
) -> Result<(), String> {
    if !pubkey.is_file() {
        return Err("Signaturschlüssel fehlt".into());
    }
    let sig_path = package.with_extension("sig");
    fs::write(&sig_path, signature).map_err(|e| e.to_string())?;
    let result = Command::new(openssl)
        .args(["dgst", "-sha256", "-verify"])
        .arg(pubkey)
        .arg("-signature")
        .arg(&sig_path)
        .arg(package)
        .output();
    let _ = fs::remove_file(&sig_path);
    match result {
        Ok(output) if output.status.success() => Ok(()),
        Ok(_) => Err("Signatur ungültig".into()),
        Err(err) => Err(format!("Signatur: {err}")),
    }
}

fn write_image(package: &Path, device: &Path, expect: u64) -> Result<(), String> {
    let input = File::open(package).map_err(|e| e.to_string())?;
    let mut decoder = ruzstd::decoding::StreamingDecoder::new(input)
        .map_err(|err| format!("Paket lässt sich nicht entpacken: {err}"))?;
    if let Some(parent) = device.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent).map_err(|e| e.to_string())?;
        }
    }
    let mut output = OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .open(device)
        .map_err(|e| format!("Systempartition: {e}"))?;
    let limit = if expect == 0 { SYSTEM_BYTES } else { expect };
    let n =
        io::copy(&mut (&mut decoder).take(limit + 1), &mut output).map_err(|e| e.to_string())?;
    output.sync_all().map_err(|e| e.to_string())?;
    if n == 0 || n > limit {
        return Err("Paket hat die falsche Größe".into());
    }
    if expect != 0 && n != expect {
        return Err("Paket hat die falsche Größe".into());
    }
    let _ = output.set_len(n);
    Ok(())
}

const BOOT_PAYLOAD: &str = "/usr/lib/screeno/bootfs";
const BOOT_FILES: &[&str] = &[
    "initramfs8",
    "initramfs_2712",
    "kernel8.img",
    "kernel_2712.img",
];

/// Übernimmt Kernel, Initramfs und Kernelzeile aus dem laufenden Systemstand.
pub(crate) fn sync_running_boot(boot: &Path, cmdline: &Path) {
    let payload = Path::new(BOOT_PAYLOAD);
    if !boot.is_dir() || !payload.is_dir() {
        return;
    }
    let slot = read_slot(cmdline).ok().flatten().unwrap_or(Slot::A);
    if let Err(err) = sync_boot_files(boot, payload, slot) {
        eprintln!("boot: {err}");
    }
}

fn sync_boot_from_device(boot: &Path, device: &Path, slot: Slot) -> Result<(), String> {
    if !boot.is_dir() {
        return Ok(());
    }
    let mnt = std::env::temp_dir().join(format!("screeno-slot-{}", std::process::id()));
    fs::create_dir_all(&mnt).map_err(|e| e.to_string())?;
    let mounted = Command::new("mount")
        .args(["-o", "ro"])
        .arg(device)
        .arg(&mnt)
        .status()
        .map(|status| status.success())
        .unwrap_or(false);
    if !mounted {
        let _ = fs::remove_dir(&mnt);
        if device.is_file() {
            return Ok(());
        }
        return Err("neue Systempartition lässt sich nicht einhängen".into());
    }
    let payload = mnt.join("usr/lib/screeno/bootfs");
    let result = if payload.is_dir() {
        sync_boot_files(boot, &payload, slot)
    } else {
        Ok(())
    };
    let _ = Command::new("umount").arg(&mnt).status();
    let _ = fs::remove_dir(&mnt);
    result
}

fn sync_boot_files(boot: &Path, payload: &Path, slot: Slot) -> Result<(), String> {
    let rewrite = remount(boot, true);
    let result = (|| {
        for name in BOOT_FILES {
            let src = payload.join(name);
            if src.is_file() {
                copy_if_different(&src, &boot.join(name))?;
            }
        }
        let line = fs::read_to_string(payload.join("cmdline.txt")).map_err(|e| e.to_string())?;
        fs::write(boot.join("cmdline.txt"), retarget_cmdline(&line, slot))
            .map_err(|e| e.to_string())?;
        Ok(())
    })();
    if rewrite {
        remount(boot, false);
    }
    result
}

fn copy_if_different(src: &Path, dest: &Path) -> Result<(), String> {
    let incoming = fs::read(src).map_err(|e| e.to_string())?;
    if fs::read(dest).ok().as_ref() == Some(&incoming) {
        return Ok(());
    }
    fs::write(dest, incoming).map_err(|e| e.to_string())
}

fn remount(path: &Path, writable: bool) -> bool {
    let mode = if writable { "remount,rw" } else { "remount,ro" };
    Command::new("mount")
        .args(["-o", mode])
        .arg(path)
        .status()
        .map(|status| status.success())
        .unwrap_or(false)
}

fn room(path: &Path, need: u64) -> bool {
    let Ok(path) = path.to_str().ok_or(()) else {
        return true;
    };
    let Ok(output) = Command::new("df")
        .args(["-B1", "--output=avail", path])
        .output()
    else {
        return true;
    };
    if !output.status.success() {
        return true;
    }
    let text = String::from_utf8_lossy(&output.stdout);
    let Some(avail) = text
        .split_whitespace()
        .find_map(|word| word.parse::<u64>().ok())
    else {
        return true;
    };
    avail >= need
}

fn fetch_error(err: ureq::Error) -> String {
    match err {
        ureq::Error::Status(code, response) => crate::status_error(code, response),
        err => err.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn night_is_two_until_five_in_berlin() {
        let at = |text: &str| chrono::DateTime::parse_from_rfc3339(text).unwrap().into();
        assert!(!night_window(at("2005-03-18T00:59:00Z"), "Europe/Berlin"));
        assert!(night_window(at("2005-03-18T01:00:00Z"), "Europe/Berlin"));
        assert!(night_window(at("2005-03-18T03:59:00Z"), "Europe/Berlin"));
        assert!(!night_window(at("2005-03-18T04:00:00Z"), "Europe/Berlin"));
        assert!(!night_window(at("2005-06-17T23:30:00Z"), "Europe/Berlin"));
        assert!(night_window(at("2005-06-18T00:30:00Z"), "Europe/Berlin"));
        assert!(night_window(at("2005-06-18T01:00:00Z"), ""));
    }

    #[test]
    fn cmdline_points_at_the_other_slot() {
        let line = "console=serial0 root=PARTUUID=5cee0001-02 rootwait quiet";
        let next = retarget_cmdline(line, Slot::B);
        assert!(next.contains("root=PARTUUID=5cee0001-03"));
        assert!(!next.contains("5cee0001-02"));
        assert!(next.contains("quiet"));
        assert_eq!(slot_of_cmdline(&next), Some(Slot::B));
    }

    #[test]
    fn boot_payload_replaces_kernel_and_keeps_the_running_slot() {
        let root = std::env::temp_dir().join(format!(
            "screeno-bootfs-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        let boot = root.join("boot");
        let payload = root.join("bootfs");
        fs::create_dir_all(&boot).unwrap();
        fs::create_dir_all(&payload).unwrap();
        fs::write(boot.join("cmdline.txt"), "console=tty1 root=PARTUUID=5cee0001-02\n").unwrap();
        fs::write(boot.join("initramfs8"), b"old-initramfs").unwrap();
        fs::write(
            payload.join("cmdline.txt"),
            "console=tty3 root=PARTUUID=5cee0001-02 quiet splash\n",
        )
        .unwrap();
        fs::write(payload.join("initramfs8"), b"new-initramfs").unwrap();
        sync_boot_files(&boot, &payload, Slot::A).unwrap();
        let cmdline = fs::read_to_string(boot.join("cmdline.txt")).unwrap();
        assert!(cmdline.contains("quiet splash"), "{cmdline}");
        assert!(cmdline.contains("console=tty3"), "{cmdline}");
        assert!(cmdline.contains("root=PARTUUID=5cee0001-02"), "{cmdline}");
        assert!(!cmdline.contains("console=tty1"), "{cmdline}");
        assert_eq!(fs::read(boot.join("initramfs8")).unwrap(), b"new-initramfs");
        let _ = fs::remove_dir_all(root);
    }

    #[test]
    fn tryboot_uses_its_own_cmdline() {
        let config = "disable_splash=1\ncmdline=cmdline.txt\n";
        let tryboot = tryboot_config(config, "cmdline-try.txt");
        assert!(tryboot.contains("disable_splash=1"));
        assert!(tryboot.contains("cmdline=cmdline-try.txt"));
        assert!(!tryboot.contains("cmdline=cmdline.txt"));
    }

    #[test]
    fn a_playing_trial_is_kept_and_a_silent_one_falls_back() {
        assert_eq!(
            trial_decision(Some(Slot::B), Slot::B, true, 10, false),
            Trial::Commit
        );
        assert_eq!(
            trial_decision(Some(Slot::B), Slot::B, false, 10, false),
            Trial::Wait
        );
        assert_eq!(
            trial_decision(Some(Slot::B), Slot::B, false, 180, false),
            Trial::Fallback
        );
        assert_eq!(
            trial_decision(Some(Slot::A), Slot::B, false, 40, true),
            Trial::Wait
        );
        assert_eq!(
            trial_decision(Some(Slot::A), Slot::B, false, 40, false),
            Trial::GaveUp
        );
    }

    #[test]
    fn offer_must_name_the_signed_package() {
        let offer = SyncUpdate {
            version: "1.1".into(),
            board: "pi5".into(),
            url: "/v1/updates/1.1/pi5".into(),
            signature_url: "/v1/updates/1.1/pi5/signature".into(),
            immediate: true,
        };
        assert!(accept_offer(&offer, "1.0", "pi5").is_some());
        assert!(accept_offer(&offer, "1.1", "pi5").is_none());
        assert!(accept_offer(&offer, "1.0", "pi4").is_none());
        let mut foreign = offer.clone();
        foreign.url = "https://example.test/v1/updates/1.1/pi5".into();
        assert!(accept_offer(&foreign, "1.0", "pi5").is_none());
    }
}
