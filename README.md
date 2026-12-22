# Screeno

Idee und Vorteile für Leser ohne technischen Hintergrund: [Idee und Vorteile](doc/Idee.md).

Screeno spielt Werbung und lokale Informationen auf Displays, die an einem Raspberry Pi 4 oder einem Raspberry Pi 5 hängen. Jeder Kunde hat einen Account auf dem zentralen Server. Von dort kommen Pläne, Medien und die Zuordnung der Geräte.

Dieser Stand läuft auf dem Raspberry Pi 4. Das Image kennt auch den Pi 5.

## Teile

- **Server** in `server/`. Accounts, Medien, Pläne, Kopplung und die Oberfläche. Die Daten liegen in SQLite.
- **Agent** in `pi/agent`. Paarung, Plan, Medien, Läufe und die WLAN-Einrichtung.
- **Player** in `pi/player`. Spielt die lokale Schleife stumm. Auf dem Pi schreibt er auf den HDMI-Ausgang, am Entwicklungsrechner öffnet er ein Fenster.
- **Image** in `image/`. Kartenabbild, Update-Paket und die Dateien für den USB-Stick.
- **Linux** in `deploy/`, `Dockerfile` und `compose.yaml`. Debian-Paket, systemd und Container für den Server.
- **Windows-Dienst** in `scripts/install-windows-service.ps1`.

Das Konzept steht in [doc/Konzept.md](doc/Konzept.md). Dazu gehören [Inhalte](doc/Inhalte.md), [Gerät](doc/Geraet.md), [Auswertung](doc/Auswertung.md) und [Quellen](doc/Quellen.md).

## Server starten

Der Server braucht Go 1.26. Im Verzeichnis `server`:

```
go run ./cmd/screeno
```

Er hört auf `:8090`. Datenbank und Bilder liegen unter `server/data`. Unter Windows macht `scripts/start-server.bat` dasselbe, unter Linux `scripts/start-server.sh`.

`SCREEN_ADMIN_EMAIL` und `SCREEN_ADMIN_PASSWORD` legen beim Start einen Administrator an, wenn noch keiner da ist. `SCREEN_ADMIN_NAME` setzt den Anzeigenamen, voreingestellt auf Plattform. `SCREEN_ADDR` ändert die Adresse, `SCREEN_DATA` das Datenverzeichnis und `SCREEN_DB` den Pfad der Datenbank. `SCREEN_PUBLIC_URL` ist die öffentliche Adresse für Links in Bestätigungsmails. Ohne sie nimmt der Server Host und Schema der Anfrage.

Ohne Anmeldung zeigt `/` die Startseite mit dem Konzept und der Karte im Umkreis von 10 km. Anmelden liegt unter `/anmelden`, Konto anlegen unter `/registrieren`. Administrator und Kunde melden sich auf derselben Seite mit E-Mail und Passwort an. Den Mailserver trägt der Administrator unter dem Menüpunkt Mailserver ein. Ein Kunde, der sich selbst anlegt, bekommt eine Bestätigungsmail und kann sich erst danach anmelden. Konten, die die Plattform anlegt, gelten sofort als bestätigt.

Tests laufen in `server/` mit `go test ./...`.

## Server auf Linux

Videos brauchen `ffmpeg` und `ffprobe` auf dem Server. Die Oberfläche, Leaflet und das Logo stecken in der Programmdatei.

Das Debian-Paket entsteht auf Linux mit Go 1.26 und `dpkg-deb`:

```
bash scripts/build-deb.sh
```

`amd64` oder `arm64` wählt die Architektur. Ohne Argument gilt der Rechner. Das Paket liegt unter `dist/`. Installation:

```
sudo apt install ./dist/screeno-server_1.18_amd64.deb
```

Der Dienst heißt `screeno`. Daten liegen unter `/var/lib/screeno`. Adresse, öffentliche URL und das erste Administratorkonto stehen in `/etc/screeno/server.env`. Danach `sudo systemctl restart screeno`. Ohne Paket installiert `sudo bash deploy/install.sh /pfad/zu/screeno` dieselbe Programmdatei, den Dienst und die Vorgabedatei.

Der Container bringt den Server und ffmpeg mit:

```
docker compose up -d --build
```

Er hört auf Port 8090. Die Daten liegen im Volume `screeno-data`. `SCREEN_PUBLIC_URL`, `SCREEN_ADMIN_EMAIL` und `SCREEN_ADMIN_PASSWORD` kommen aus der Umgebung oder aus einer Datei `.env` neben `compose.yaml`.

## Server auf Windows

Als Dienst startet der Server mit Windows. Die Installation braucht Administratorrechte und Go 1.26:

```
powershell -ExecutionPolicy Bypass -File scripts\install-windows-service.ps1
```

Das Skript baut `screeno.exe`, legt den Dienst `Screeno` an und startet ihn. Die Programmdatei liegt unter `C:\Program Files\Screeno`. Findet das Skript `ffmpeg` und `ffprobe`, kopiert es beide daneben. Daten, Log und Einstellungen liegen unter `C:\ProgramData\Screeno`. Adresse, öffentliche URL und das erste Administratorkonto stehen in `server.env`. Danach den Dienst neu starten.

```
powershell -ExecutionPolicy Bypass -File scripts\uninstall-windows-service.ps1
```

Das zweite Skript entfernt Dienst und Programmdateien. Die Daten bleiben.

## Webseite als Bild

Eine öffentliche Seite lässt sich in die beiden Fassungen für den Bildschirm wandeln. Das Werkzeug braucht Chrome, Chromium oder Edge. Im Verzeichnis `server`:

```
go run ./cmd/shot https://example.com
```

Es schreibt `example.com-quer.png` in 1920×1080 und `example.com-hoch.png` in 1080×1920. `-out` wählt das Verzeichnis, `-wait` die Pause nach dem Laden, voreingestellt zwei Sekunden. Cookie-Banner blendet das Werkzeug vor der Aufnahme aus. `SCREEN_BROWSER` setzt den Pfad zum Browser, falls er nicht an einem üblichen Ort liegt. Unter Windows macht `scripts/shot.bat` denselben Aufruf und legt die Dateien unter `server/data/shots` ab. Die PNG-Dateien gehen danach wie jedes andere Bild in den Upload.

## Agent und Player

Die Programme auf dem Pi sind Rust. Im Verzeichnis `pi`:

```
cargo run -p screeno-agent
cargo run -p screeno-player
```

Der Agent spricht `SCREENO_SERVER` an, voreingestellt `http://127.0.0.1:8090`. Agent und Player lesen und schreiben `SCREENO_DATA`, voreingestellt `data`. Aus `pi/` heraus ist das `pi/data`. Unter Windows starten `scripts/start-agent.bat` und `scripts/start-player.bat` beide gegen den lokalen Server. Das Player-Skript setzt `SCREENO_PRESENT=window`.

`SCREENO_PRESENT` wählt die Ausgabe: `auto`, `window`, `fullscreen` oder `fb`. `auto` nimmt auf Linux den Framebuffer `/dev/fb0` und öffnet sonst ein Fenster.

Tests laufen in `pi/` mit `cargo test`.

## Image

Kartendatei, Update-Paket und USB-Stick entstehen auf Linux mit demselben Ablauf wie im Image-Workflow. Das Skript holt Root, Loop-Geräte und den Kreuzcompiler für aarch64 selbst.

```
SCREENO_SERVER=http://192.168.1.10:8090 bash scripts/build-image.sh pi4
```

Das Argument wählt das Modell: `pi4`, `pi5` oder beide hintereinander. Ohne Argument entstehen Pi 4 und Pi 5. Im Image-Workflow steht dieselbe Wahl im Feld `board`. Die Ergebnisse liegen unter `image/out/`.

`SCREENO_SERVER` ist die Adresse, die der Pi aufruft. Der private Schlüssel der Signatur kommt aus `SCREENO_SIGNING_KEY`, aus `SCREENO_SIGNING_KEY_FILE` oder aus `/etc/screeno/signing.pem`. `SCREENO_DEBUG=1` schaltet SSH ein und legt die Startmeldungen auf HDMI. Der öffentliche Schlüssel steht dann in `SCREENO_DEBUG_SSH_KEY` oder in `SCREENO_DEBUG_SSH_KEY_FILE`.

## Lizenz

Copyright 2026 Stephan Winter.

Screeno steht unter der Apache License, Version 2.0. Der Wortlaut liegt in [LICENSE](LICENSE).
