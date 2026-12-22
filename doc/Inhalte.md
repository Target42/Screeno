# Screeno

Teil des [Konzepts](Konzept.md).

## Inhalte

Jeder Spot ist einer von drei Klassen zugeordnet:

- **intern:** läuft nur bei dem Kunden, der ihn eingestellt hat.
- **öffentlich:** darf auf fremden Displays laufen. Er trägt eine Kategorie, einen Standort als Mittelpunkt, einen Radius in Kilometern und seine Werbezeiten.
- **informativ:** Wetter, Unwetterwarnung und vergleichbare Hinweise. Kann eine Lücke füllen oder fest in einem Plan stehen.

Ein hochgeladener Spot ist zuerst intern. Der Kunde kann ihn öffentlich schalten. Dafür braucht das Konto eine Adresse und ein Gewerbe. Ohne Gerät gilt die Adresse des Kunden. Hat der Kunde Geräte, gehören deren Standorte zu den wählbaren Mittelpunkten. Voreingestellt ist die Adresse des Kunden. Hat der Kunde mehrere Standorte, wählt er den Mittelpunkt.

Den Radius stellt der Kunde am Spot ein. Ein Bäcker bleibt in der Nähe, ein Autohaus darf weiter reichen. Die Plattform setzt Untergrenze, Obergrenze und Startwert. Startwerte sind 1 Kilometer, 50 Kilometer und 10 Kilometer.

Die Werbezeiten hängen am Spot. Voreingestellt darf der Spot jederzeit eine Lücke füllen. Der Kunde kann Wochentage nennen, Uhrzeiten und einen Zeitraum mit erstem und letztem Tag. Ohne Wochentage gilt jeder Tag. Eine Uhrzeit beginnt und endet am selben Tag. Mehrere Uhrzeiten an einem Tag sind erlaubt, etwa Mittag und Abend. Die Zeiten gelten in der Zeitzone des Displays, das den Spot zeigt. Einen Wochenplan mit Schleifen und dem Verweis „Wie Vortag“ gibt es für öffentliche Spots nicht.

Mit dem Speichern geht der öffentliche Spot in die Ausspielung. Die Verantwortung liegt beim Kunden, der ihn hochlädt. Sieht ein anderer Kunde einen öffentlichen Spot, kann er sich bei der Plattform beschweren. Ein Gast tut dasselbe von der [Nachschlagseite](Auswertung.md) eines Displays aus oder von der [öffentlichen Seite](Auswertung.md). Die Plattform kann den Spot dann aus der öffentlichen Ausspielung nehmen. Auf den eigenen Displays des Auftraggebers bleibt er, solange er in dessen Plan steht. Die Werbezeiten gelten für die eigenen Displays nicht. Dort gilt der Plan des Geräts.

Interne und öffentliche Spots, die gelaufen sind, stehen auf der öffentlichen Seite. Ein interner Spot läuft weiter nur bei dem Kunden, der ihn eingestellt hat. Sein Ort auf der Seite ist der Standort der Displays, auf denen er lief. Der Ort eines öffentlichen Spots ist der am Spot gespeicherte Standort.

## Medien

Ein Spot ist ein Bild, eine Bildfolge oder ein Video. Jedes davon ergibt einen Lauf. Die Ausspielung ist stumm.

Der Server hält zu jedem Spot eine Fassung quer. Liefert der Kunde eine hochkantige Vorlage, entsteht dazu eine Fassung hochkant. Die Kanten sind die des größten gemeldeten Bildschirms dieser Ausrichtung. Hat noch kein Display eine Größe gemeldet, bleibt die Fassung quer 1920×1080 und hochkant 1080×1920. Größere Vorlagen rechnet der Browser vor dem Hochladen auf diese Größe herunter. Der Pi holt die Fassung seiner Ausrichtung und setzt sie in die gemeldete Bildschirmgröße. Fehlt sie, zeigt er die vorhandene vollständig und zentriert, der Rest des Bildes bleibt schwarz. Was sich nicht wandeln lässt, lehnt der Upload ab. Die Bildschirmgröße legt die Ausrichtung nicht fest.

Passt ein Spot nicht auf den ganzen Schirm, füllt der Player die freie Fläche mit der Hintergrundfarbe des Displays. Voreingestellt ist Schwarz. Die Wahl gilt je Display, auf der Seite Rand. Der Betrieb kann einen eigenen Text setzen, höchstens 80 Zeichen, oder denselben Text zusammen mit einem QR-Code. Der QR-Code öffnet eine Adresse, die der Betrieb einträgt, etwa Speisekarte, Website oder Terminbuchung. Fehlt die Adresse das Schema, gilt https. Die Einblendung erscheint nur, wenn der freie Streifen breit oder hoch genug ist. Das Spotbild bleibt frei. Auf einem vollen 16:9-Bild auf einem 16:9-Schirm bleibt nur der Spot zu sehen.

- **Bild:** JPEG oder PNG in der Größe der Fassung. Die Anzeigedauer steht im Plan. Voreingestellt sind 10 Sekunden. Die Obergrenze ist die maximale Spotlänge.
- **Bildfolge:** geordnete Bilder in der Größe der Fassung. Die Dauer der Folge steht im Plan, voreingestellt sind 10 Sekunden, und wird gleichmäßig auf die Bilder verteilt. Der Plan kann einzelnen Bildern eine eigene Zeit geben. Die Summe bleibt innerhalb der maximalen Spotlänge.
- **Video:** MP4 mit H.264 in der Größe der Fassung. Der Pi 4 decodiert die querformatige Fassung, 1920×1080, in der Hardware. Die hochkantige Fassung, 1080×1920, decodiert er auf dem Prozessor. Der Pi 5 decodiert H.264 in beiden Größen auf dem Prozessor. Das Video spielt einmal durch. Seine Länge ist die Spieldauer.

## Ausspielung

Gezählt werden Spots, nicht Sekunden. Die Quote ist eine Einstellung der Plattform und legt fest, jeder wievielte gezählte Spot eine Lücke ist. Startwert sind etwa 25 Prozent, also jeder vierte gezählte Spot.

Gezählt werden eigene Werbespots und die Lücken. Ein informativer Inhalt, den der Kunde fest in den Zyklus einträgt, zählt nicht mit und verschiebt den Rhythmus nicht.

Eine Lücke wird in dieser Reihenfolge gefüllt:

1. der nächste öffentliche Spot, der auf diesem Display erlaubt ist
2. ein informativer Inhalt als Fallback, Wetter oder Unwetterwarnung
3. ein eigener Spot des Kunden
4. die Eigenwerbung der Plattform

Die Eigenwerbung ist ein Standbild mit dem Logo. Dasselbe Bild zeigt ein gekoppeltes Display ohne Plan.

Pro Display führt eine feste Reihe durch die gerade erlaubten fremden Spots. Die nächste Lücke nimmt den nächsten Spot dieser Reihe. Eigene Spots laufen in der Reihenfolge des Plans.

Ein öffentlicher Spot ist auf einem Display erlaubt, wenn diese Dinge zutreffen:

- Das Display liegt im Radius des Spots. Mittelpunkt ist der am Spot gespeicherte Standort, die Reichweite ist die am Spot eingestellte Kilometerzahl.
- Die Wettbewerbsgruppe des Spots ist auf dem Display nicht gesperrt.
- Die Kategorie lässt den Spot durch.
- Die Uhr des Displays liegt in den Werbezeiten des Spots.

Die Plattform pflegt die Wettbewerbsgruppen. Jedes Gewerbe hängt in genau einer Gruppe. Bistro, Restaurant, Café und Imbiss liegen gemeinsam in der Gastronomie. Bei einfachen Berufen umfasst die Gruppe nur diesen Beruf und seine Schreibweisen. Voreingestellt ist auf dem Display die eigene Gruppe des Kunden gesperrt. Der Kunde kann die gesperrten Gruppen selbst festlegen. Gesperrt wird immer die ganze Gruppe. Einzelne Konkurrenten wählt er nicht.

Die Kategorie verfeinert diese Sperre. Der Kunde kann Kategorien nennen, die er sehen will, und Kategorien, die er ausschließt. Solange er nichts angibt, schränkt die Kategorie nicht ein.

Die Plattform setzt eine maximale Spotlänge. Startwert sind 30 Sekunden. Längere Dateien werden beim Upload abgelehnt.

## Pläne und Geräte

Jedes Kundenkonto hat einen Titel, zum Beispiel den Firmennamen. Voreingestellt ist der Name des Kontos. Der Titel steht auf der öffentlichen Karte. Das Konto speichert eine Adresse und ein Gewerbe. Die Adresse ist der Vorschlag für neue Geräte und der voreingestellte Mittelpunkt eines öffentlichen Spots. Ohne Koordinaten erscheint der Kunde nicht auf der Karte. Ein Konto ohne Gerät bleibt ein normales Kundenkonto.

Jedes Display ist ein eigener Pi und gehört zu genau einer Gerätegruppe des Kunden. Die Gruppe aller eigenen Geräte ist der Normalfall. Eine Gruppe darf auch nur ein Gerät enthalten. Ein Konto darf auch kein Gerät haben.

Eine Gerätegruppe hat eine Standard-Schleife. Sie läuft, solange weder der Wochenplan noch ein Zeitraum eine andere Schleife nennt. Wochentage, Uhrzeiten und Zeiträume trägt man nur ein, wo sich die Schleife ändern soll.

Der Wochenplan gilt an jedem Datum. Ein Wochentag hat eine eigene Schleife, den Verweis „Wie Vortag“ oder keine Angabe. Ohne Angabe läuft an diesem Tag die Standard-Schleife. „Wie Vortag“ übernimmt den ganzen vorherigen Wochentag, samt seiner Uhrzeiten. Der Donnerstag folgt damit dem Mittwoch. Eine Änderung an der Quelle gilt auch für die Tage, die noch auf sie zeigen. Die Kette läuft zurück, bis ein Tag eine eigene Schleife hat. Zeigen alle sieben nur auf den Vortag, läuft die Standard-Schleife.

Ein Wochentag mit eigener Schleife kann Uhrzeiten dazunehmen. In so einem Fenster läuft eine eigene Schleife, zum Beispiel von 11 bis 13 Uhr die Werbung für den Mittagstisch. Darin stehen die Spots, die in dieser Zeit laufen sollen. Mit dem Ende der Uhrzeit gilt wieder die Schleife des Tages. Die Fenster eines Tages überlappen sich nicht. Ein Fenster beginnt und endet am selben Tag. Für jede Schleife gelten die Regeln der Ausspielung.

Ein Zeitraum ist ein weiterer Wochenplan mit erstem und letztem Tag, etwa vom 1.12.2026 bis zum 14.12.2026. Beide Tage gehören dazu. An diesen Tagen gilt nur dieser Plan, mit eigener Standard-Schleife, eigenen Wochentagen und eigenen Uhrzeiten. Liegen zwei Zeiträume auf demselben Tag, gilt der kürzere. Sind beide gleich lang, gilt der mit dem späteren Anfang.

Die Zeiten gelten in der Zeitzone des Displays. Der Server löst „Wie Vortag“ auf und schickt dem Gerät nur konkrete Fenster.

Die Karte unter `/karte` braucht keine Anmeldung. Sie zeigt nur die Karte mit Stecknadeln. An jeder Nadel steht der Titel des Kunden. Hat ein Gerät einen Standort, gilt der. Ohne Gerätestandort gilt der Standort des Kunden. Fehlen Koordinaten, erscheint der Kunde nicht.

Jedes Display speichert einen eigenen Standort. Vorgeschlagen wird die Adresse des Kunden. Eine Gerätegruppe kann einen anderen Vorschlag tragen. Ein Kunde kann Displays an mehreren Orten betreiben. Der Kunde setzt den Standort auf der Geräteseite in einem kurzen Fenster, die Koordinaten per Karte. Der Radius eines öffentlichen Spots wird gegen den gespeicherten Standort des Displays geprüft.

Jedes Display hat eine Ausrichtung: quer, quer überkopf oder hochkant. Voreingestellt ist quer. Bei Hochkant legt der Kunde fest, welche Kante unten ist. Die gemeldete Bildgröße ändert daran nichts. Der Kunde stellt die Ausrichtung auf der Geräteseite ein. Dieselbe Schleife gilt für alle Ausrichtungen. Die Ausrichtung wählt nur die Fassung. Gedreht wird auf dem Pi. Im Menü des Bildschirms bleibt die Drehung aus. Aus der gemeldeten Bildgröße, der Ausrichtung und der Bildgröße zeigt die Bilderseite den freien Rand jedes Bildes.

## Offen

- Der genaue Katalog der Kategorien und Wettbewerbsgruppen. Ihn legt die Plattform an.
