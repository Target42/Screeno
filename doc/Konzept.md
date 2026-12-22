# Screeno

## Konzept

### Idee

Screeno ist ein Werbeportal. Werbung und lokale Informationen laufen auf Displays, die an einem Raspberry Pi 4 oder einem Raspberry Pi 5 hängen. Jeder Kunde hat einen Account auf dem zentralen Server. Von dort kommen Pläne, Medien und die Zuordnung der Geräte.

Ein Kundenkonto braucht kein Gerät. Derselbe Zugang kann zuerst nur öffentliche Spots schalten. Kauft der Kunde später einen Pi, koppelt er ihn an dieses Konto. Bilder, öffentliche Spots und die Auswertung bleiben. Dazu kommen Geräte, Schleife und Spielplan.

Der Kunde legt sein Konto selbst an und bestätigt die E-Mail über einen Link. Die Plattform kann Kundenkonten weiter anlegen; diese Konten gelten sofort als bestätigt. Den Mailserver trägt die Plattform ein.

Ein Teil der Spots gehört dem Kunden. Einen von der Plattform festgelegten Anteil der gezählten Spots füllt das Netz mit fremden oder informativen Inhalten.

### Entgelt

Der Kunde zahlt einen Basisbetrag für den Zugang zur Infrastruktur und einen Betrag für den Speicherplatz seiner Medien auf dem Server. Daraus trägt die Plattform ihre Server-Infrastruktur.

Das Schalten eines öffentlichen Spots auf fremden Displays wird eigens bezahlt. Das geht nach Nutzung oder über ein Budget.

### Teile

- [Inhalte](Inhalte.md). Klassen der Spots, Medien, Ausspielung und Pläne.
- [Gerät](Geraet.md). Image, Kopplung, Update und Betrieb des Pi.
- [Auswertung](Auswertung.md). Läufe, Sichten, die Nachschlagseite und die öffentliche Seite.
- [Quellen](Quellen.md). Wetter und weitere informative Inhalte.
