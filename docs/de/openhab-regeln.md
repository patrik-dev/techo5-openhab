[English](../en/openhab-rules.md) · **Deutsch**

# openHAB-Regeln für Ansagen und Klingelbild

Beispielregeln für **openHAB 5.2**, je einmal in der Regel-DSL (`.rules`-Datei) und in JavaScript
(JS Scripting, Add-on „JavaScript Scripting“, Bibliothek openhab-js). Sie rufen die HTTP-Schnittstelle
des Echo Show auf Port **8181** auf (Beschreibung: [HTTP-Schnittstelle](api.md)).

Alle Item-Namen hier sind Beispiele (`Beispiel_…`); sie müssen durch die eigenen ersetzt werden.
Ebenso `show.local`: das ist die Adresse des Echo Show im eigenen Netz (Name oder IP).

## Token ablegen (nie in den Regeltext)

Den Token erzeugst du auf der Einstellungsseite des Show unter **API-Token** („API-Token neu erzeugen“); er
erscheint genau einmal. In openHAB gehört er **nicht** in eine Regel, sondern an eine von zwei Stellen:

**A: Transformationsdatei (empfohlen).** Datei `$OPENHAB_CONF/transform/reloaded.map` anlegen
(braucht das Add-on „Map Transformation“), Inhalt eine Zeile:

```
token=HIER_DAS_TOKEN
```

Die Datei nur für den Benutzer `openhab` lesbar machen (`chmod 600`) und nicht in eine
Versionsverwaltung einchecken. Gelesen wird sie mit `transform("MAP", "reloaded.map", "token")`.

**B: String-Item.** Ein Item `Beispiel_Reloaded_Token` (Typ String) einmalig per REST oder Konsole auf
das Token setzen. Nachteil: Der Zustand eines Items ist für jeden sichtbar, der die openHAB-Oberfläche
oder die REST-API lesen darf. Das Item nicht persistieren und in keiner Seite anzeigen.

Die Beispiele unten nutzen in der DSL Variante A und in JavaScript Variante B; beide lassen sich
austauschen.

## Beispiel-Items

```
Switch  Beispiel_Klingel            "Klingel"
Switch  Beispiel_Waschmaschine_Laeuft "Waschmaschine läuft"
Contact Beispiel_Fenster_Bad        "Fenster Bad"
String  Beispiel_Meldung            "Nachricht"          // für Nachrichten, siehe unten
String  Beispiel_Reloaded_Token     "Token Echo Show"   // nur für Variante B
```

## Regel-DSL (`$OPENHAB_CONF/rules/echo-show.rules`)

```java
import java.util.HashMap

// Schickt eine Anfrage an den Echo Show; gibt die Antwort zurück (leer bei Fehler).
val post = [ String path, String json |
    val headers = new HashMap<String, String>()
    headers.put("Authorization", "Bearer " + transform("MAP", "reloaded.map", "token"))
    sendHttpPostRequest("http://show.local:8181" + path,
        "application/json; charset=UTF-8", json, headers, 5000)
]

var Timer fensterTimer = null

rule "Klingel: Bild und Ansage auf dem Echo Show"
when
    Item Beispiel_Klingel changed to ON
then
    // Zuerst das Bild (die Antwort kommt sofort; nur das Ersetzen einer anderen offenen Kamera dauert bis zu 2 s), dann die Ansage mit Gong.
    post.apply("/api/camera", '{"name":"haustuer","seconds":60}')
    post.apply("/api/announce", '{"text":"Es klingelt an der Haustür.","banner":true,"doorbell":true}')
end

rule "Waschmaschine fertig"
when
    Item Beispiel_Waschmaschine_Laeuft changed from ON to OFF
then
    post.apply("/api/announce", '{"text":"Die Waschmaschine ist fertig.","banner":true}')
end

rule "Fenster seit 15 Minuten offen"
when
    Item Beispiel_Fenster_Bad changed
then
    if (Beispiel_Fenster_Bad.state == OPEN) {
        fensterTimer?.cancel()
        fensterTimer = createTimer(now.plusMinutes(15), [ |
            if (Beispiel_Fenster_Bad.state == OPEN) {
                post.apply("/api/announce", '{"text":"Das Fenster im Bad ist seit einer Viertelstunde offen.","volume":4,"banner":true}')
            }
            fensterTimer = null
        ])
    } else {
        fensterTimer?.cancel()
        fensterTimer = null
    }
end
```

Hinweis: Eine Lambda (`post`) sieht in der DSL keine anderen globalen Werte; deshalb steht die Adresse
direkt in ihr.

## JavaScript (JS Scripting, `$OPENHAB_CONF/automation/js/echo-show.js`)

```javascript
const HashMap = Java.type('java.util.HashMap');

const ECHO_SHOW = 'http://show.local:8181';

// Schickt body als JSON an den Echo Show; gibt die Antwort zurück (null bei Fehler).
function echoShow(path, body) {
  const headers = new HashMap();
  headers.put('Authorization', 'Bearer ' + items.getItem('Beispiel_Reloaded_Token').state);
  // Variante A statt des Items:
  // headers.put('Authorization', 'Bearer ' + actions.Transformation.transform('MAP', 'reloaded.map', 'token'));
  return actions.HTTP.sendHttpPostRequest(ECHO_SHOW + path, 'application/json; charset=UTF-8',
    JSON.stringify(body), headers, 5000);
}

rules.JSRule({
  name: 'Klingel: Bild und Ansage auf dem Echo Show',
  triggers: [triggers.ItemStateChangeTrigger('Beispiel_Klingel', undefined, 'ON')],
  execute: () => {
    echoShow('/api/camera', { name: 'haustuer', seconds: 60 });
    echoShow('/api/announce', { text: 'Es klingelt an der Haustür.', banner: true, doorbell: true });
  }
});

rules.JSRule({
  name: 'Waschmaschine fertig',
  triggers: [triggers.ItemStateChangeTrigger('Beispiel_Waschmaschine_Laeuft', 'ON', 'OFF')],
  execute: () => {
    echoShow('/api/announce', { text: 'Die Waschmaschine ist fertig.', banner: true });
  }
});

let fensterTimer = null;
rules.JSRule({
  name: 'Fenster seit 15 Minuten offen',
  triggers: [triggers.ItemStateChangeTrigger('Beispiel_Fenster_Bad')],
  execute: (event) => {
    if (fensterTimer !== null) {
      fensterTimer.cancel();
      fensterTimer = null;
    }
    if (event.newState !== 'OPEN') {
      return;
    }
    fensterTimer = actions.ScriptExecution.createTimer(time.ZonedDateTime.now().plusMinutes(15), () => {
      fensterTimer = null;
      if (items.getItem('Beispiel_Fenster_Bad').state === 'OPEN') {
        echoShow('/api/announce', {
          text: 'Das Fenster im Bad ist seit einer Viertelstunde offen.', volume: 4, banner: true
        });
      }
    });
  }
});
```

## Nachrichten über ein Text-Item

Dafür braucht es weder Token noch HTTP: Trag das Item auf der Einstellungsseite unter **Benachrichtigungen** ein.
Jede Regel, die einen Text hineinschreibt, hinterlässt eine Nachricht.

```java
rule "Waschmaschine fertig: Nachricht hinterlassen"
when
    Item Beispiel_Waschmaschine_Laeuft changed from ON to OFF
then
    Beispiel_Meldung.sendCommand("Die Waschmaschine ist fertig.")
end
```

- Die Geräte leuchten orange, bis jemand die Nachricht anhört oder als erledigt markiert. Dann wird das Item geleert.
- Ein neuer Text ersetzt den alten. Sollen mehrere stehen bleiben, häng in der Regel an den vorhandenen an.
- `Beispiel_Meldung.sendCommand("")` nimmt die Nachricht zurück, etwa wenn das Fenster wieder zu ist. Auch `NULL`,
  `UNDEF` und `-` gelten als leer.
- Eine Ansage (oben) ist sofort zu hören und danach vorbei, eine Nachricht wartet.

## Was das Gerät daraus macht

- **Klingel**: Das Kamerabild erscheint sofort und hat Vorrang vor allem anderen, auch vor einer
  laufenden Sprachantwort (die Runde läuft darunter weiter). Die Ansage kommt mit Gong; läuft gerade
  eine Sprachrunde, wartet sie, bis diese endet (höchstens 30 s, sonst nur Banner). In der Ruhezeit
  ertönt bei `doorbell:true` nur der Gong (wenn `ring_in_quiet` an ist), der Text steht als Banner da.
  Tippen auf das Bild schließt es, sonst schließt es nach `seconds`.
- **Andere Ansagen**: Gong, dann Sprache. Steht der Text schon im Zwischenspeicher des Geräts, kommt
  er sofort und ohne Internet; sonst wird er einmal mit Gemini erzeugt und danach gespeichert. Ist das
  Tageskontingent aufgebraucht, gibt es nur Gong und Banner. In der Ruhezeit nur das Banner.
  Feste Texte (wie oben) lohnen sich daher: ab dem zweiten Mal kommen sie aus dem Speicher. Häufige
  Texte können unter `announce.phrases` in der Gerätekonfiguration vorab erzeugt werden.
- Während eine Ansage spricht, reagiert das Gerät nicht auf „Alexa“ (das Weckwort wird ignoriert und
  im Log vermerkt); danach wieder wie gewohnt.

## Fehlersuche

- Antwort `401`: Token falsch oder fehlt (Transformationsdatei bzw. Item prüfen).
- Keine Antwort: Gerät aus, anderes Netz oder TECHO5 statt reloaded aktiv; Port 8181 prüfen. Solange das ursprüngliche TECHO5 läuft, ist Port 8181 dessen eigener Webserver: openHAB bekommt dann eine Antwort vom falschen Dienst (und schickt das Token dorthin).
- Umlaute kommen falsch an: als `\u00fc` usw. im JSON schreiben.
- Das Token nie protokollieren: kein `logInfo`/`console.log` mit dem Token oder den Headern einbauen
  und die Log-Stufe für HTTP in openHAB auf dem Standard lassen (nicht auf DEBUG/TRACE stellen, sonst
  können Anfragen samt Headern im Log landen).
