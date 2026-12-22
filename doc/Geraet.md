# Screeno

Teil des [Konzepts](Konzept.md).

## Raspberry Pi

Jedes Display ist ein Raspberry Pi 4 oder ein Raspberry Pi 5. Er startet von einer High-Endurance-SD-Karte mit 32 GB. Die Anleitung nennt das Kartenmodell. Das Image der Plattform liegt vollständig auf dieser Karte und startet nur auf seinem Modell. Der Bootloader sitzt im EEPROM der Platine. Das Netzteil des Pi 4 liefert 5 V mit 3 A, das des Pi 5 liefert 5 V mit 5 A.

Das Image baut auf Raspberry Pi OS Lite auf, 64-bit, Debian 13 Trixie, ohne Desktop. Es ist fertig eingerichtet. Es gibt kein Login und kein SSH. Beim Start zeigt das Gerät das Screeno-Logo, sobald die Grafikausgabe steht. Der Player übernimmt dasselbe Bild. Das Logo bleibt mindestens 15 Sekunden stehen. Mit einer LAN-Verbindung zeigt er danach „Versuche mich zu verbinden“, bis der Server antwortet. Der HDMI-Ausgang übernimmt die Größe, die der Bildschirm anbietet. Der Pi meldet Breite und Höhe. Die Ausrichtung, quer, quer überkopf oder hochkant, stellt der Kunde auf der Geräteseite ein. Die Drehung des Bildes übernimmt der Player. Temporäre Dateien und Logs liegen im Arbeitsspeicher. Zwei Dienste laufen: der Player im Vollbild direkt auf der Grafikausgabe, und der Agent für Paarung, Plan, Medien, Läufe und Update. Die Zeitzone ist Europe/Berlin, bis der Server zum Standort eine andere schickt. Der öffentliche Schlüssel der Update-Signatur liegt im Image.

Die Karte hat vier Partitionen:

- **Boot:** Bootdateien und die Markierung, welcher Systemstand startet
- **System A** und **System B:** Betriebssystem und Player, nur lesbar
- **Daten:** UUID, Geheimnis, Plan, Medien und Läufe

Geschrieben wird nur die Datenpartition. Ein Update ersetzt die gerade nicht laufende Systempartition.

Das Gerät kommt in der Regel mit beschriebener Karte. Eine SD-Karte selbst zu schreiben braucht ein Lesegerät, das die meisten Kunden nicht haben. Muss der Kunde die Karte ersetzen, kopiert er die Dateien aus dem Build auf einen USB-Stick. Wer ein Lesegerät hat, schreibt dieselbe Datei mit dem Raspberry Pi Imager direkt auf die Karte. Das beschreibt die Karte vollständig, auch die Datenpartition. Jedes Gerät eines Modells bekommt dieselbe Datei. Beim Pi 5 kann dieselbe Datei später vollständig auf einer SSD liegen. Die Plattform signiert die Kartendatei. Die Signatur wird vor dem Schreiben geprüft. Der private Schlüssel bleibt bei der Plattform.

Der Stick ist FAT32. Die Dateien liegen direkt darauf, nicht in einem Ordner. Er trägt ein kleines Alpine, das aus dem Arbeitsspeicher läuft, und die signierte Kartendatei. Am Pi ist dafür nichts einzustellen. Der Bootloader im EEPROM des Pi 4 versucht ab Werk zuerst die Karte und dann USB. Der des Pi 5 versucht zuerst die Karte, dann eine SSD und dann USB. Screeno hat keine SSD. Zum Beschreiben steckt man den Stick und startet ohne SD-Karte. Fehlt die Karte, startet der Stick. Die Reihenfolge bleibt so. USB steht nicht vor der Karte, sonst ginge ein eingesteckter Stick an einem laufenden Gerät vor. Der Bildschirm fordert dann auf, eine Karte einzulegen, und wartet, bis das Gerät sie erkennt. Hat die Karte keine Startdateien mehr, startet der Stick auch, wenn sie schon steckt. Stimmt die Version auf der Karte mit dem Stick überein, bleibt die Karte. Fehlt die Version oder weicht sie ab, schreibt der Stick Boot und die beiden Systempartitionen neu, wenn die Datenpartition lesbar ist und an derselben Stelle beginnt. Eine andere Karte, die noch startet, bleibt. UUID, Geheimnis, WLAN, Plan, Medien und Läufe bleiben. Die Kopplung bleibt. Liegen Boot oder die Systempartitionen anders, bleibt die Karte. Lässt sich die Datenpartition nicht lesen, bleibt die Karte. Alpine prüft die Signatur und schreibt auf die Karte. Der Bildschirm zeigt, dass geschrieben wird und das Gerät eingeschaltet bleibt. Danach zieht man den Stick ab und startet neu. Mit dem vorgesehenen Netzteil startet der USB-Boot von selbst. Am Pi 5 wartet ein schwächeres Netzteil auf die Einschalttaste. Die Startkonfiguration auf dem Stick des Pi 5 gibt den USB-Start auch dann frei.

Beim ersten Start legt der Pi auf der Datenpartition eine UUID und ein Geheimnis an und meldet sich ungepaart beim Server. Den sechsstelligen Code zeigt er, sobald die Uhr über das Netz gestellt ist. Der Pi 4 hat keine eigene Uhr. Der Pi 5 hat eine Uhr, die nur mit einer Batterie weiterläuft. Das Gerät hat keine. Der Code wird wie ein TOTP aus dem Geheimnis und der Uhrzeit gebildet und verfällt mit dem Zeitfenster. Der Kunde tippt diese sechs Stellen in der Oberfläche ein. Der Server prüft sie gegen die Geräte, die gerade auf eine Kopplung warten, und hängt das passende an den Account. Die UUID bleibt die interne Kennung. Zum Koppeln muss der Pi online sein.

Netz über LAN braucht keine Eingabe. Der Pi holt Adresse und Uhr per DHCP. Solange der Server nicht antwortet, zeigt er „Versuche mich zu verbinden“, danach den Code. Wer die Karte mit dem Imager selbst schreibt, kann Name und Passwort des WLANs dort eintragen, bevor die Karte ins Gerät kommt.

Eine fertig gelieferte Karte und eine vom Stick geschriebene Karte enthalten kein WLAN. Ohne LAN öffnet der Pi ein Einrichtungswlan. Es heißt Screeno und hat kein Passwort. Das Display zeigt diesen Namen. Fehlt das gespeicherte Netz später, öffnet der Pi es erneut. Das Handy verbindet sich damit und bekommt die lokale Seite von selbst. Sie zeigt die sichtbaren Netze und nimmt das Passwort entgegen. Über diese Seite laufen nur die WLAN-Daten. Der Pi speichert das Netz auf der Datenpartition, wechselt hinein und zeigt den Code, sobald die Uhr steht.

Bietet ein sichtbares Netz WPS an, steht auf derselben Seite „Per WPS verbinden“. Wer den Knopf drückt, drückt danach innerhalb von zwei Minuten die WPS-Taste am Router. Der Pi übernimmt den Schlüssel und speichert ihn wie ein eingetragenes Netz. Die PIN-Variante gibt es nicht. Für WPS hat der Pi keine Taste. Das Display zeigt in der Zeit „WPS am Router“. WPS verbindet mit dem Netz, das der Router freigibt, meist dem Hauptnetz. Ein bestimmtes Gastnetz wählt man in der Liste.

NetworkManager kann einen normalen Zugang per WPS nicht einrichten. Dafür spricht der Agent wpa_supplicant direkt an, neben NetworkManager. Das wird auf einem Pi 4 und einem Pi 5 geprüft, bevor es ins Image kommt.

Fernwartung läuft über den Agenten. Der Server kann in der normalen Abfrage anweisen, den Player neu zu starten, das Gerät neu zu starten, die Logs der letzten Stunden hochzuladen, das Update sofort zu holen oder das Einrichtungswlan noch einmal zu öffnen. Der Server speichert jeden Befehl mit Gerät und Zeitpunkt.

Ein Build erzeugt je Modell die Kartendatei, die Dateien für den Stick und das Update-Paket und signiert Karte und Update mit demselben Schlüssel. Er prüft jedes fertige Image ohne Gerät: Partitionen, Dienste, kein Login, das Modell und die Signatur. Die Stick-Dateien prüft er ebenfalls ohne Gerät. Bevor eine Version angeboten wird, werden Start, Update und Rückfall auf einem Pi 4 und einem Pi 5 geprüft.

Software und Betriebssystem sind ein Stand. Der Server bietet die Version in der normalen Abfrage an. Jedes Gerät lädt das signierte Paket selbst vom Server. Geräte geben es nicht untereinander weiter. Der Pi prüft das Paket und schreibt es auf die inaktive Systempartition, während der bisherige Stand weiterspielt. Ein Neustart probiert den neuen Stand einmal. Spielt der Player danach die lokale Schleife, wird dieser Stand der Normalstart. Sonst startet das Gerät wieder mit dem alten Stand. Der Neustart wartet auf ein ruhiges Fenster, voreingestellt in der Nacht, und dauert etwa eine Minute. Ein neuer Stand geht zuerst an eine kleine Gruppe von Geräten. Gemeldet wird die Version, die nach dem Neustart läuft.

Der Pi sitzt im Normalfall hinter dem Display und ist dort befestigt. Die Karte ist nicht verschlüsselt.

Geht die Karte kaputt, steckt der Kunde den Stick und startet ohne Karte. Der Bildschirm fordert auf, eine Karte einzulegen. Er legt die neue oder die defekte Karte ein, und der Stick beschreibt sie. Eine neue, schon beschriebene Karte bleibt möglich. Ist die Datenpartition lesbar, bleibt ihre Kopplung. Ist sie leer, legt der Pi beim Start eine neue Kennung an. Der Kunde koppelt ihn. Der Server verwirft dabei das Geheimnis der alten Karte. Läufe, die noch auf der alten Karte lagen, sind dann weg.

Liegen die Bilder der Schleife auf dem Pi, fragt er alle fünf Minuten nach einem neuen Plan. Fehlt ein Bild, fragt er öfter, bis es da ist. Ist der Server nicht erreichbar, spielt der Pi mit den lokalen Daten weiter: letzter Plan, Medien und die noch nicht gemeldeten Läufe. Der Plan enthält die Schleifen als konkrete Fenster, ohne den Verweis „Wie Vortag“. Der Player wählt das Fenster nach der Geräteuhr, auch ohne Server. Wechselt das Fenster, nimmt er den nächsten Spot. Ein laufendes Video spielt zu Ende. Neue Spots und aus der öffentlichen Ausspielung genommene Inhalte erreichen das Gerät erst mit der nächsten Abfrage.

Der Player bestätigt alle paar Sekunden, dass er einen Frame ausgibt. Die Bestätigung kommt aus der Wiedergabe. Endet der Prozess, startet das System ihn neu. Bleibt die Bestätigung aus, startet das System ihn ebenfalls neu. Hängt das Gerät, startet der Hardware-Watchdog des Pi es neu.

Stürzt derselbe Spot zweimal hintereinander ab, überspringt der Player ihn und meldet das. Danach läuft der nächste Spot. Kommt der Player nicht wieder hoch, startet der Pi einmal neu. Bleibt der Fehler, zeigt er einen kurzen Hinweis und bleibt erreichbar.

In der normalen Abfrage meldet der Agent, ob der Player spielt, neu startet oder den Hinweis zeigt. Der Paarungscode und die Eigenwerbung gelten dabei als laufende Ausgabe, solange dieses Bild zu sehen ist.
