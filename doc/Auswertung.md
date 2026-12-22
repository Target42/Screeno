# Screeno

Teil des [Konzepts](Konzept.md).

## Server und Auswertung

Der Server ist die zentrale Instanz. Geräte melden sich dort an. Gespeichert werden Erreichbarkeit, Zustand des Players, Softwarestand und die Läufe.

Erfasst wird, was auf dem Display tatsächlich zu sehen war: welcher Spot, wann, wie lange. Geplanter und gelaufener Spot sind zwei verschiedene Dinge. Läufe, die während eines Netzausfalls entstanden sind, werden nachgereicht.

Drei Sichten:

- Der Auftraggeber eines öffentlichen Spots sieht, auf wie vielen Geräten und in welchen Stunden der Spot lief. Die Namen der fremden Betriebe sieht er nicht. Das gilt auch, wenn sein Konto noch kein eigenes Display hat.
- Der Kunde sieht alles, was auf seinen Displays lief, einschließlich fremder Spots und wem sie gehören. Damit kann er den Auftraggeber kontaktieren. Er grenzt die Sicht auf ein Display und einen Zeitraum ein. Ohne eigenes Display entfällt diese Sicht.
- Die Plattform kann jeden Pi einzeln einsehen.

Jedes Display hat eine Nachschlagseite. Der Kunde schaltet sie für das Gerät ein. Voreingestellt ist sie aus. Solange sie an ist, öffnet ein QR-Code am Display die Seite dieses Geräts. Wer sie öffnet, braucht keinen Account. Ist sie aus, zeigt der Verweis keinen Verlauf.

Die Seite zeigt die Läufe, die auf diesem Display in einem genannten Zeitfenster zu sehen waren, nicht den Plan. Läufe erscheinen, sobald das Gerät sie gemeldet hat. Das Fenster ist höchstens zwei Stunden lang. Die Obergrenze setzt die Plattform. Startwert sind zwei Stunden. Gezeigt wird jeder Lauf aus diesem Fenster: eigene Spots, öffentliche Spots, informative Inhalte und die Eigenwerbung. Jeder Lauf erscheint als Vorschaubild, in der Reihenfolge, in der er lief.

Zu einem eigenen oder öffentlichen Spot steht der Name des Auftraggebers. Gibt er einen Kontakt frei, steht der Kontakt dabei. Zur Eigenwerbung steht die Plattform. Ein informativer Inhalt trägt keinen Auftraggeber. Die Seite nennt keine anderen Displays und keine anderen Betriebe.

Die Seite reicht sieben Tage zurück. Die Frist setzt die Plattform. Startwert sind sieben Tage. Ältere Läufe bleiben in der Sicht des Kunden und der Plattform.

Wählt der Gast auf der Seite einen öffentlichen Spot und beschwert sich, gilt derselbe Weg wie bei der [Beschwerde eines Kunden](Inhalte.md).

## Öffentliche Seite

Die öffentliche Seite braucht keinen Account. Sie zeigt interne und öffentliche Spots, die auf einem Display zu sehen waren.

Ein interner Spot steht dort, sobald er gelaufen ist, und bleibt, solange er in einem Plan seines Kunden steht. Ein öffentlicher Spot steht dort, sobald er gelaufen ist, und bleibt, solange er in der öffentlichen Ausspielung ist. Nimmt die Plattform ihn aus der öffentlichen Ausspielung, verschwindet er von der Seite. Informative Inhalte und die Eigenwerbung der Plattform haben keinen Eintrag.

Zu jedem Spot stehen das Vorschaubild und der Name des Auftraggebers. Gibt er einen Kontakt frei, steht der Kontakt dabei. Die Namen der Betriebe, auf deren Displays ein öffentlicher Spot lief, bleiben unsichtbar.

Der Zielort eines öffentlichen Spots ist der am Spot gespeicherte Standort. Der Radius bleibt die Reichweite der Ausspielung. Der Zielort eines internen Spots ist der gespeicherte Standort der Displays, auf denen er lief. Mehrere Displays am selben Ort ergeben einen Eintrag. Lief er an mehreren Orten, steht er bei jedem dieser Orte. Dazu steht das Gewerbe des Kunden.

Ein öffentlicher Spot wird über Kategorie und Ort gefunden, ein interner über Ort und Gewerbe des Kunden.

Auch von dieser Seite aus kann man einen öffentlichen Spot beanstanden. Es gilt derselbe Weg wie bei der [Beschwerde eines Kunden](Inhalte.md).
