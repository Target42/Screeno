# Screeno

Für Leser ohne technischen Hintergrund. Das technische Konzept steht in [Konzept](Konzept.md).

## Idee

Screeno zeigt Werbung und lokale Hinweise auf gewöhnlichen Bildschirmen. Am Bildschirm hängt ein Raspberry Pi, ein kleiner Standardcomputer. Er kostet deutlich weniger als die Spezialgeräte, die sonst für digitale Werbung eingesetzt werden. Der Betrieb pflegt seine Inhalte im Browser. Ein festgelegter Teil der Plätze kann Werbung anderer Betriebe aus der Umgebung oder Hinweise wie das Wetter zeigen.

Gedacht ist das für Läden, Cafés, Praxen, Vereine und ähnliche Betriebe: ein Bildschirm im Fenster, im Verkaufsraum oder im Wartebereich, mit dem Tagesangebot, einem Aushang oder den Öffnungszeiten. Der Monitor oder Fernseher ist ein übliches Gerät mit HDMI-Anschluss. Die Software auf dem Raspberry Pi ist fertig eingerichtet. Strom, Bildschirm und Netz reichen für den Start.

Ein Betrieb kann denselben Zugang auch ohne eigenen Bildschirm nutzen und nur in der Umgebung werben. Das Konto legt er auf der Webseite selbst an und bestätigt die E-Mail. Kauft er später einen Pi, hängt er ihn an dasselbe Konto.

Was laufen soll, legt der Betrieb im Browser fest. Ein Beitrag ist ein Bild, eine kurze Bildfolge oder ein stummes Video. Dazu kommen Wochentage, Uhrzeiten und Zeiträume, zum Beispiel der Mittagstisch von 11 bis 13 Uhr, das Wochenende oder die Tage vor Weihnachten. Mehrere Bildschirme können denselben Ablauf teilen. Ein Betrieb kann Geräte an mehreren Orten betreiben, im Querformat oder hochkant. Passt ein Beitrag nicht auf den ganzen Schirm, füllt der Hintergrund die freie Fläche. Voreingestellt ist Schwarz. Der Betrieb kann dort einen eigenen Satz einblenden und dazu einen QR-Code, den Gäste mit dem Handy öffnen.

## Was auf dem Bildschirm zu sehen ist

Die meisten Plätze gehören dem Betrieb. Er bestimmt die eigenen Beiträge.

Einen von der Plattform festgelegten Anteil der gezählten Plätze füllt das Netz. Der Startwert liegt bei etwa einem Viertel, also jedem vierten gezählten Platz. Hinweise, die der Betrieb fest in den Ablauf legt, zählen dabei nicht mit und verschieben den Rhythmus nicht.

Eine freie Stelle wird in fester Reihenfolge gefüllt:

1. Werbung eines anderen Betriebs, die an diesem Bildschirm erlaubt ist
2. ein Hinweis wie Wetter oder Unwetterwarnung
3. ein eigener Beitrag
4. das Logo der Plattform

So hat jede freie Stelle einen Inhalt. Fremde Werbung erscheint nur, wenn sie zum Bildschirm passt.

Sie passt, wenn der Bildschirm im Umkreis des werbenden Betriebs liegt. Diesen Umkreis legt der Auftraggeber in Kilometern um seinen Standort fest. Ein Bäcker bleibt nah, ein Autohaus darf weiter reichen. Dazu kann er festlegen, an welchen Tagen und zu welchen Uhrzeiten der Beitrag laufen darf. Ein Autohaus bleibt dann den ganzen Tag möglich, ein Mittagstisch nur zur Mittagszeit. Werbung aus dem eigenen Gewerbe ist voreingestellt aus. Ein Café sieht damit keine Beiträge anderer Cafés, Restaurants oder Imbisse. Gesperrt oder freigegeben wird immer die ganze Gewerbegruppe. Zusätzlich kann der Betrieb Themen zulassen oder ausschließen.

Wetter und Unwetterwarnungen kommen aus den offenen Daten des Deutschen Wetterdienstes. Die Nutzung ist kostenfrei, auch gewerblich. Auf dem Bild steht die Quelle.

Werbung läuft stumm. Ein Beitrag dauert höchstens 30 Sekunden. Bilder stehen voreingestellt 10 Sekunden.

## Vorteile

### Geringe Kosten am Gerät

Ein Raspberry Pi kostet einen Bruchteil eines Spezialplayers für digitale Werbeflächen. Der Bildschirm kann ein vorhandener Fernseher sein. Der Pi ist kaum größer als eine Scheckkarte und braucht im Betrieb nur wenige Watt. Der Bildschirm verbraucht mehr Strom als der Computer dahinter.

Fällt der Pi aus, ist der Ersatz ein Standardgerät. Inhalte, Pläne und die Zuordnung zum Betrieb liegen auf dem Server und auf der Speicherkarte.

### Einrichtung in wenigen Schritten

Mit einem Netzwerkkabel genügt es, das Gerät einzustecken. Es holt sich Adresse und Uhrzeit von selbst. Ohne Kabel spannt es ein eigenes WLAN mit dem Namen Screeno auf. Das Handy verbindet sich damit, die Einrichtungsseite öffnet sich, man wählt das Hausnetz und trägt das Passwort ein. Bietet der Router WPS, reicht oft die Taste am Router. Danach zeigt der Bildschirm einen sechsstelligen Code. Den gibt man auf der Webseite ein. Damit gehört der Bildschirm zum eigenen Zugang.

Das Gerät startet von selbst in die Wiedergabe. Solange noch kein Plan hinterlegt ist, zeigt ein gekoppelter Bildschirm das Logo der Plattform.

### Weiter bei Netzausfall

Ist der Server nicht erreichbar, spielt der Bildschirm mit dem letzten Plan und den bereits geladenen Medien weiter. Die Uhr des Geräts wählt das passende Zeitfenster. Auch die letzte Wetterfassung bleibt liegen. Neue Beiträge und Änderungen kommen mit der nächsten Verbindung. Läufe aus der Zeit ohne Netz werden nachgereicht.

### Pflege ohne Einsatz vor Ort

Inhalte, Zeiten und Geräte ändert man im Browser. Neue Software holt das Gerät selbst. Der Wechsel wartet auf eine ruhige Zeit, voreingestellt in der Nacht, und dauert etwa eine Minute. Der bisherige Stand bleibt auf dem Gerät. Läuft die Wiedergabe nach dem Wechsel, wird der neue Stand beibehalten. Sonst startet das Gerät wieder mit dem bisherigen Stand.

Die Speicherkarte ist für den Dauerbetrieb ausgelegt. Muss sie ersetzt werden, beschreibt ein USB-Stick die neue Karte direkt am Gerät. Bleibt der Inhalt der alten Karte lesbar, bleibt auch die Zuordnung zum Betrieb. Hängt die Wiedergabe, startet das Gerät sie neu. Hängt das ganze Gerät, startet es sich selbst neu.

### Nachweis, was wirklich lief

Gespeichert wird, welcher Beitrag wann und wie lange zu sehen war. Plan und tatsächlicher Lauf werden getrennt geführt.

Der Auftraggeber eines öffentlichen Beitrags sieht, auf wie vielen Geräten und in welchen Stunden er lief. Die Namen der fremden Betriebe bleiben für ihn unsichtbar. Der Betrieb mit dem Bildschirm sieht alles, was bei ihm lief, einschließlich fremder Beiträge und ihrer Auftraggeber. Die Plattform kann jedes Gerät einzeln einsehen.

### Offen für Zuschauer und Beanstandungen

Schaltet der Betrieb es ein, zeigt der Bildschirm einen QR-Code. Die Seite dahinter braucht keinen Zugang. Sie zeigt, was auf diesem Gerät in den letzten Stunden lief, mit Vorschaubild und dem Namen des Auftraggebers. Gibt er einen Kontakt frei, steht der dabei. Voreingestellt ist diese Seite aus. Sie reicht sieben Tage zurück, ein Aufruf umfasst höchstens zwei Stunden.

Eine öffentliche Seite zeigt gelaufene eigene und öffentliche Beiträge und lässt sie nach Ort finden. Öffentliche Beiträge kann man von dort beanstanden. Die Plattform kann einen solchen Beitrag dann von fremden Bildschirmen nehmen. Auf den eigenen Bildschirmen des Auftraggebers bleibt er, solange er in dessen Plan steht.

## Entgelt

Der Betrieb zahlt einen Grundbetrag für den Zugang zur Plattform und einen Betrag für den Speicher seiner Medien. Daraus trägt die Plattform ihre Server.

Das Erscheinen auf fremden Bildschirmen wird eigens bezahlt, nach Nutzung oder über ein Budget. Eigene Beiträge auf den eigenen Bildschirmen und zusätzliche Reichweite in der Umgebung sind damit getrennte Entscheidungen.

## Warum diese Technik reicht

Ein Werbebildschirm muss den richtigen Beitrag zur richtigen Zeit zeigen, bei einem Netzausfall weiterlaufen und sich melden, wenn etwas hakt. Diese Aufgabe liegt in der Reichweite eines Raspberry Pi 4 oder Raspberry Pi 5.

Die gemeinsame Plattform übernimmt Plan, Medien, Zuordnung, Nachweis und Updates. Jedes Gerät holt, was es für seine Bildschirmausrichtung braucht, und hält es lokal vor. Beide Pi-Modelle spielen dieselbe Rolle, jeweils mit einem eigenen, fertigen Kartenabbild.

Damit ein günstiges Gerät im Dauerbetrieb trägt, nimmt es nur Software an, deren Signatur zur Plattform passt. Ein Update wird vorbereitet, während der Bildschirm weiterläuft. Erst ein gelungener Neustart macht den neuen Stand zum Normalzustand. Eine kleine Gruppe von Geräten erhält ihn zuerst.

Die Hardware bleibt Standardware und ist austauschbar. Die Bedienung bleibt im Browser. Der Betrieb behält die Entscheidung, was auf seinen Bildschirmen läuft.

## Weiterlesen

Einzelheiten zu Inhalten, Gerät, Auswertung und Wetterquellen stehen im [Konzept](Konzept.md). Start und Aufbau beschreibt die [README](../README.md).
