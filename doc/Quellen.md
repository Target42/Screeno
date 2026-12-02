# Screeno

Teil des [Konzepts](Konzept.md).

## Informative Quellen

Wetter und Unwetterwarnungen kommen aus den Open Data des Deutschen Wetterdienstes. Die Nutzung ist entgeltfrei und auch kommerziell erlaubt, Lizenz CC BY 4.0. Auf dem Spot steht der Quellenvermerk „Quelle: Deutscher Wetterdienst“. Der Server zeichnet Wetter und Unwetterwarnung als Bild in der Ausrichtung des Displays und setzt den Vermerk dort hinein.

Der DWD liefert die Daten als Open-Data-Dateien und hat dafür keine eigene JSON-Schnittstelle. Zum Abruf dient Bright Sky (`https://api.brightsky.dev`), eine offene JSON-API über diesen Daten. Der Server holt sie pro Display-Standort und hält sie vor. Der Pi speichert die letzte Fassung lokal, damit der Wetterspot auch ohne Netz weiterläuft. Die öffentliche Bright-Sky-Instanz ist ein Gemeinschaftsprojekt ohne Vertrag. Fällt sie aus, bleibt der direkte Abruf der DWD-Open-Data als Weg.

Redaktionelle Nachrichten haben keine vergleichbare offene Quelle. Meldungen der Tagesschau und anderer Redaktionen dürfen nur privat genutzt werden. Eine Übernahme auf die Displays wäre eine Veröffentlichung und braucht eine eigene Lizenz, etwa über eine Nachrichtenagentur oder das ARD Publishing Portal. Bis es die gibt, kommen Nachrichten-Spots vom Kunden selbst. Amtliche Unwetterwarnungen des DWD fallen unter die offenen Wetterdaten und können als informative Spots laufen.

Bevölkerungswarnungen aus NINA und MoWaS stehen nicht als öffentliche Schnittstelle bereit. Wer sie ausspielen will, schließt eine Multiplikatorenvereinbarung mit dem Bundesamt für Bevölkerungsschutz.
