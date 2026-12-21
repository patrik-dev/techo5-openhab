[English](../en/camera.md) · **Deutsch**

# Kamera (Türstation)

Klingelt es, kann der Show das Bild einer Türstation zeigen: zuerst einen Schnappschuss nach etwa einer
halben Sekunde, gut eine Sekunde später das Live-Bild. Ausgelöst wird es von openHAB, entweder über die
HTTP-Schnittstelle (`POST /api/camera`, siehe [HTTP-Schnittstelle](api.md#kamera-klingelbild) und
[openHAB-Regeln](openhab-regeln.md)) oder über ein Auslöse-Item ohne Regel. Ein Tipp auf das Bild schließt
es, sonst schließt es nach der eingestellten Zeit. Ton gibt es nicht.

## Welche Kameras

Getestet ist eine **Dahua-Türstation**. Der Show erwartet die Adressen, die Dahua-Geräte anbieten:

- Schnappschuss: `http://<adresse>/cgi-bin/snapshot.cgi?channel=1` mit HTTP-Digest-Anmeldung (MD5 oder
  SHA-256), JPEG bis 2 MiB, Antwort binnen 3 s;
- Live-Bild: `rtsp://<adresse>/cam/realmonitor?channel=1&subtype=0` (Hauptstream, `main`) oder
  `subtype=1` (Unterstream, `sub`), H.264.

Andere Kameras, die dieselben Adressen verstehen (viele Dahua-Kameras und baugleiche Geräte), sollten
ebenso gehen; getestet ist das nicht. Prüfen kannst du es am Rechner: Öffnet der Browser die
Schnappschuss-Adresse nach der Anmeldung als Bild, passt es.

## Einrichten

1. Auf der Türstation einen eigenen Benutzer nur zum Ansehen anlegen (empfohlen) und ihr im Router eine
   feste Adresse geben.
2. Auf der Einstellungsseite des Show unter **Zugänge → Kameras** „+ Kamera“ wählen und eintragen:
   - **Name**, etwa `haustuer`; den nennt openHAB später in `POST /api/camera`;
   - **Adresse**: nur Rechnername oder IP (`192.0.2.30` oder `tuer.local`), ohne `http://`, Benutzer oder
     Passwort; Schnappschuss und Live-Bild nutzen die Standard-Ports (80 und 554);
   - **Benutzer** und **Passwort** der Türstation;
   - **Bild**: Hauptstream (scharf) oder Unterstream (schneller, braucht weniger Rechenzeit);
   - **Anzeigedauer in Sekunden** (Standard 60, höchstens 600);
   - optional ein **Auslöse-Item** (unten).
3. **Speichern**. Der Show startet neu.
4. Testen, zum Beispiel vom Rechner aus:

   ```sh
   curl -X POST http://show.local:8181/api/camera \
     -H "Authorization: Bearer <API-TOKEN>" -H "Content-Type: application/json" \
     -d '{"name":"haustuer","seconds":20}'
   ```

Das Passwort zeigt die Seite nie wieder an. Ändert sich die Adresse der Kamera, muss das Passwort neu
eingegeben werden. Fehlermeldungen im Protokoll von reloaded enthalten keine Zugangsdaten.

## Auslöse-Item

Statt einer Regel in openHAB kann jede Kamera ein **Switch**-Item haben, etwa die Klingel. Wechselt es auf
`ON`, zeigt der Show diese Kamera für ihre Anzeigedauer. Der Show schaltet das Item nie selbst zurück; das
macht openHAB (zum Beispiel mit `expire`). Einzelheiten:
[HTTP-Schnittstelle](api.md#alternative-auslöse-item-ohne-regel-in-openhab).

## Wie es auf dem Gerät läuft

- Der Schnappschuss wird in Go geholt und dekodiert (das `techo5-ffmpeg` des Geräts kann diese JPEG-Antwort
  nicht öffnen).
- Das Live-Bild dekodiert `techo5-ffmpeg` als eigener Benutzer `techo5-video` mit begrenztem Speicher
  (640 MiB Adressraum) und niedrigerer Priorität, über TCP, ohne Ton, gedreht und skaliert auf den
  Hochkant-Bildschirm (480×960).
- Das Kamerabild hat Vorrang vor allem anderen, auch vor einer laufenden Sprachantwort; das Bedienfeld
  zeichnet darunter nicht.
- Die Firewall von TECHO5 wird für die Kamera nicht geändert: Der Show baut die Verbindung zur Türstation
  selbst auf.

## Am Gerät gemessen (Dezember 2026)

Dahua-Türstation, Hauptstream 1280×720 und Unterstream 352×288, je H.264 mit 25 Bildern/s.

| | Hauptstream (`main`) | Unterstream (`sub`) |
|---|---|---|
| Schnappschuss | 1280×720 in 0,18 s | 1280×720 in 0,18 s (immer in voller Größe) |
| erstes Live-Bild | ca. 1,6 s | ca. 1,4 s |
| Bilder/s | ca. 25–27 | ca. 25–27 |
| ffmpeg | ca. 2,2 bis 2,7 von 4 Kernen | ca. 40 % der Gesamtleistung |
| Speicher von ffmpeg | ca. 29 MB | ca. 16 MB |
| Schließen | ca. 0,35 s | ca. 0,4 s |

Im Betrieb (Klingel aus openHAB): Schnappschuss auf dem Schirm nach 0,48 s, erstes Live-Bild nach 1,57 s,
26,6 Bilder/s. Nach dem Schließen bleibt kein ffmpeg-Prozess übrig. Standard ist der Hauptstream; reicht
die Rechenzeit nicht (Bild und Sprache gleichzeitig), ist der Unterstream die Wahl.
