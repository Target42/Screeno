# Screeno

Teil des [Konzepts](Konzept.md).

## Raspberry Pi

Jedes Display ist ein Raspberry Pi 5. Er startet von einer High-Endurance-SD-Karte mit 32 GB. Die Anleitung nennt das Kartenmodell. Das Image der Plattform liegt vollständig auf dieser Karte. Der Bootloader sitzt im EEPROM der Platine. Das Netzteil liefert 5 V mit 5 A.

Das Image baut auf Raspberry Pi OS Lite auf, 64-bit, Debian 13 Trixie, ohne Desktop. Es ist fertig eingerichtet. Es gibt kein Login und kein SSH. Der Bildschirm bleibt bis zum Player schwarz. Der HDMI-Ausgang steht auf 1920×1080. Die Drehung des Bildes übernimmt der Player. Temporäre Dateien und Logs liegen im Arbeitsspeicher. Zwei Dienste laufen: der Player im Vollbild direkt auf der Grafikausgabe, und der Agent für Paarung, Plan, Medien, Läufe und Update. Die Zeitzone ist Europe/Berlin, bis der Server zum Standort eine andere schickt. Der öffentliche Schlüssel der Update-Signatur liegt im Image.

Die Karte hat vier Partitionen:

- **Boot:** Bootdateien und die Markierung, welcher Systemstand startet
- **System A** und **System B:** Betriebssystem und Player, nur lesbar
- **Daten:** UUID, Geheimnis, Plan, Medien und Läufe

Geschrieben wird nur die Datenpartition. Ein Update ersetzt die gerade nicht laufende Systempartition.

Der Kunde schreibt das Image mit dem Raspberry Pi Imager auf die Karte, oder das Gerät wird fertig beschrieben geliefert. Dieselbe Datei schreibt auch ein USB-Stick im Pi auf eine leere Karte. Jedes Gerät bekommt dieselbe Datei. Bei später ausgelieferten Fertiggeräten kann dieselbe Datei vollständig auf einer SSD liegen. Die Plattform signiert die Kartendatei. Die Signatur wird vor dem Schreiben geprüft. Der private Schlüssel bleibt bei der Plattform.

Der Stick trägt ein kleines Alpine, das aus dem Arbeitsspeicher läuft, und die signierte Kartendatei. Die Karte im Schacht ist leer oder startet nicht mehr. Der Bootloader versucht zuerst die Karte und startet dann vom Stick. Alpine prüft die Signatur und schreibt die Datei auf die Karte. Der Bildschirm zeigt, dass geschrieben wird und das Gerät eingeschaltet bleibt. Danach zieht man den Stick ab und startet neu. Eine Karte, die noch startet, lässt der Stick unverändert. Eine Karte, auf der Screeno schon eingerichtet ist, beschreibt er nicht neu. Der Stick erlaubt den USB-Start auch an einem schwächeren Netzteil, sonst wartet der Bootloader auf die Einschalttaste.

Beim ersten Start legt der Pi auf der Datenpartition eine UUID und ein Geheimnis an und meldet sich ungepaart beim Server. Den sechsstelligen Code zeigt er, sobald die Uhr über das Netz gestellt ist. Der Pi 5 hat eine Uhr, die nur mit einer Batterie weiterläuft. Das Gerät hat keine. Der Code wird wie ein TOTP aus dem Geheimnis und der Uhrzeit gebildet und verfällt mit dem Zeitfenster. Der Kunde tippt diese sechs Stellen in der Oberfläche ein. Der Server prüft sie gegen die Geräte, die gerade auf eine Kopplung warten, und hängt das passende an den Account. Die UUID bleibt die interne Kennung. Zum Koppeln muss der Pi online sein.

Netz über LAN braucht keine Eingabe. Der Pi holt Adresse und Uhr per DHCP und zeigt danach den Code. Wer die Karte selbst schreibt, trägt Name und Passwort des WLANs im Imager ein, bevor die Karte ins Gerät kommt.

Ein fertig geliefertes Gerät ohne LAN öffnet ein Einrichtungswlan. Fehlt das gespeicherte Netz später, öffnet der Pi es erneut. Das Handy verbindet sich damit. Der Pi liefert dort eine lokale Seite aus. Sie zeigt die sichtbaren Netze und nimmt das Passwort entgegen. Der Pi speichert das Netz, wechselt hinein und zeigt den Code, sobald die Uhr steht.

Bietet ein sichtbares Netz WPS an, steht auf derselben Seite „Per WPS verbinden“. Wer den Knopf drückt, drückt danach innerhalb von zwei Minuten die WPS-Taste am Router. Der Pi übernimmt den Schlüssel und speichert ihn wie ein eingetragenes Netz. Die PIN-Variante gibt es nicht. Für WPS hat der Pi keine Taste. Denselben Hinweis zeigt das Display. WPS verbindet mit dem Netz, das der Router freigibt, meist dem Hauptnetz. Ein bestimmtes Gastnetz wählt man in der Liste.

NetworkManager kann einen normalen Zugang per WPS nicht einrichten. Dafür spricht der Agent wpa_supplicant direkt an, neben NetworkManager. Das wird auf einem Pi geprüft, bevor es ins Image kommt.

Fernwartung läuft über den Agenten. Der Server kann in der normalen Abfrage anweisen, den Player neu zu starten, das Gerät neu zu starten, die Logs der letzten Stunden hochzuladen, das Update sofort zu holen oder das Einrichtungswlan noch einmal zu öffnen. Der Server speichert jeden Befehl mit Gerät und Zeitpunkt.

Ein Build erzeugt die Kartendatei und das Update-Paket und signiert beide mit demselben Schlüssel. Er prüft das fertige Image ohne Gerät: Partitionen, Dienste, kein Login und die Signatur. Bevor eine Version angeboten wird, werden Start, Update und Rückfall auf einem Pi geprüft.

Software und Betriebssystem sind ein Stand. Der Server bietet die Version in der normalen Abfrage an. Jedes Gerät lädt das signierte Paket selbst vom Server. Geräte geben es nicht untereinander weiter. Der Pi prüft das Paket und schreibt es auf die inaktive Systempartition, während der bisherige Stand weiterspielt. Ein Neustart probiert den neuen Stand einmal. Spielt der Player danach die lokale Schleife, wird dieser Stand der Normalstart. Sonst startet das Gerät wieder mit dem alten Stand. Der Neustart wartet auf ein ruhiges Fenster, voreingestellt in der Nacht, und dauert etwa eine Minute. Ein neuer Stand geht zuerst an eine kleine Gruppe von Geräten. Gemeldet wird die Version, die nach dem Neustart läuft.

Der Pi sitzt im Normalfall hinter dem Display und ist dort befestigt. Die Karte ist nicht verschlüsselt.

Geht die Karte kaputt, kommt eine neue beschriebene Karte, oder der Stick schreibt eine leere. Danach koppelt der Kunde den Pi erneut. Der Server verwirft dabei das Geheimnis der alten Karte. Läufe, die noch auf der alten Karte lagen, sind dann weg.

Ist der Server nicht erreichbar, spielt der Pi mit den lokalen Daten weiter: letzter Plan, Medien und die noch nicht gemeldeten Läufe. Neue Spots und aus der öffentlichen Ausspielung genommene Inhalte erreichen das Gerät erst mit der nächsten Verbindung.

Der Player bestätigt alle paar Sekunden, dass er einen Frame ausgibt. Die Bestätigung kommt aus der Wiedergabe. Endet der Prozess, startet das System ihn neu. Bleibt die Bestätigung aus, startet das System ihn ebenfalls neu. Hängt das Gerät, startet der Hardware-Watchdog des Pi es neu.

Stürzt derselbe Spot zweimal hintereinander ab, überspringt der Player ihn und meldet das. Danach läuft der nächste Spot. Kommt der Player nicht wieder hoch, startet der Pi einmal neu. Bleibt der Fehler, zeigt er einen kurzen Hinweis und bleibt erreichbar.

In der normalen Abfrage meldet der Agent, ob der Player spielt, neu startet oder den Hinweis zeigt. Der Paarungscode und die Eigenwerbung gelten dabei als laufende Ausgabe, solange dieses Bild zu sehen ist.
