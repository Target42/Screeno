# Screeno

Teil des [Konzepts](Konzept.md).

## Inhalte

Jeder Spot ist einer von drei Klassen zugeordnet:

- **intern:** läuft nur bei dem Kunden, der ihn eingestellt hat.
- **öffentlich:** darf auf fremden Displays laufen. Er trägt eine Kategorie, einen Standort als Mittelpunkt und einen Radius in Kilometern. Der Standort wird beim Upload festgelegt. Voreingestellt ist die Adresse des Kunden. Hat der Kunde mehrere Standorte, wählt er den Mittelpunkt.
- **informativ:** Wetter, Unwetterwarnung und vergleichbare Hinweise. Kann eine Lücke füllen oder fest in einem Plan stehen.

Die Verantwortung für einen Spot liegt beim Kunden, der ihn hochlädt. Ein öffentlicher Spot geht mit dem Upload in die Ausspielung. Sieht ein anderer Kunde einen öffentlichen Spot, kann er sich bei der Plattform beschweren. Ein Gast tut dasselbe von der [Nachschlagseite](Auswertung.md) eines Displays aus oder von der [öffentlichen Seite](Auswertung.md). Die Plattform kann den Spot dann aus der öffentlichen Ausspielung nehmen. Auf den eigenen Displays des Auftraggebers bleibt er, solange er in dessen Plan steht.

Interne und öffentliche Spots, die gelaufen sind, stehen auf der öffentlichen Seite. Ein interner Spot läuft weiter nur bei dem Kunden, der ihn eingestellt hat. Sein Ort auf der Seite ist der Standort der Displays, auf denen er lief. Der Ort eines öffentlichen Spots ist der am Spot gespeicherte Standort.

## Medien

Ein Spot ist ein Bild, eine Bildfolge oder ein Video. Jedes davon ergibt einen Lauf. Die Ausspielung ist stumm.

Der Server hält zu jedem Spot eine Fassung quer, 1920×1080. Liefert der Kunde eine hochkantige Vorlage, entsteht dazu eine Fassung hochkant, 1080×1920. Der Pi holt die Fassung seiner Ausrichtung. Fehlt sie, zeigt er die vorhandene vollständig und zentriert, der Rest des Bildes bleibt schwarz. Was sich nicht wandeln lässt, lehnt der Upload ab.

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

Ein öffentlicher Spot ist auf einem Display erlaubt, wenn drei Dinge zutreffen:

- Das Display liegt im Radius des Spots. Mittelpunkt ist der am Spot gespeicherte Standort, die Reichweite ist eine Kilometerzahl.
- Die Wettbewerbsgruppe des Spots ist auf dem Display nicht gesperrt.
- Die Kategorie lässt den Spot durch.

Die Plattform pflegt die Wettbewerbsgruppen. Jedes Gewerbe hängt in genau einer Gruppe. Bistro, Restaurant, Café und Imbiss liegen gemeinsam in der Gastronomie. Bei einfachen Berufen umfasst die Gruppe nur diesen Beruf und seine Schreibweisen. Voreingestellt ist auf dem Display die eigene Gruppe des Kunden gesperrt. Der Kunde kann die gesperrten Gruppen selbst festlegen. Gesperrt wird immer die ganze Gruppe. Einzelne Konkurrenten wählt er nicht.

Die Kategorie verfeinert diese Sperre. Der Kunde kann Kategorien nennen, die er sehen will, und Kategorien, die er ausschließt. Solange er nichts angibt, schränkt die Kategorie nicht ein.

Die Plattform setzt eine maximale Spotlänge. Startwert sind 30 Sekunden. Längere Dateien werden beim Upload abgelehnt.

## Pläne und Geräte

Jedes Display ist ein eigener Pi und gehört zu genau einer Gerätegruppe des Kunden. Die Gruppe aller eigenen Geräte ist der Normalfall. Eine Gruppe darf auch nur ein Gerät enthalten.

Eine Gerätegruppe hat Zeitfenster mit Wochentagen und Uhrzeiten. Jedes Fenster hat eine eigene Schleife. Trifft kein Fenster zu, läuft die Standard-Schleife der Gruppe.

Jedes Display speichert einen eigenen Standort. Vorgeschlagen wird die Adresse des Kunden. Eine Gerätegruppe kann einen anderen Vorschlag tragen. Ein Kunde kann Displays an mehreren Orten betreiben. Der Radius eines öffentlichen Spots wird gegen den gespeicherten Standort des Displays geprüft.

Jedes Display hat eine Ausrichtung, quer oder hochkant. Voreingestellt ist quer. Bei Hochkant legt der Kunde fest, welche Kante unten ist. Dieselbe Schleife gilt für beide Ausrichtungen. Die Ausrichtung wählt nur die Fassung. Gedreht wird auf dem Pi. Im Menü des Bildschirms bleibt die Drehung aus.

## Offen

- Der genaue Katalog der Kategorien und Wettbewerbsgruppen. Ihn legt die Plattform an.
