**English** · [Deutsch](../de/openhab-regeln.md)

# openHAB rules for announcements and the doorbell picture

Example rules for **openHAB 5.2**, once in the rule DSL (`.rules` file) and once in JavaScript (JS
Scripting, add-on "JavaScript Scripting", library openhab-js). They call the Echo Show's HTTP API on port
**8181** (description: [HTTP API](api.md)).

All item names here are examples (`Beispiel_…`, German for "example"); replace them with your own. The
same goes for `show.local`: that is the Echo Show's address in your network (name or IP). The Show speaks
German, so the announcement texts are German.

## Storing the token (never in the rule text)

Create the token on the Show's settings page under **API-Token**, "API-Token neu erzeugen" (create
a new API token); it is shown exactly once. In openHAB it does **not** belong in a rule, but in one of two
places:

**A: a transformation file (recommended).** Create the file `$OPENHAB_CONF/transform/reloaded.map` (needs
the add-on "Map Transformation"), its content one line:

```
token=PUT_THE_TOKEN_HERE
```

Make the file readable for the user `openhab` only (`chmod 600`) and do not check it into version control.
It is read with `transform("MAP", "reloaded.map", "token")`.

**B: a String item.** Set an item `Beispiel_Reloaded_Token` (type String) to the token once, through REST
or the console. Drawback: an item's state is visible to anyone who may read the openHAB UI or the REST
API. Do not persist the item and do not show it on any page.

The examples below use variant A in the DSL and variant B in JavaScript; the two can be swapped.

## Example items

```
Switch  Beispiel_Klingel            "Klingel"
Switch  Beispiel_Waschmaschine_Laeuft "Waschmaschine läuft"
Contact Beispiel_Fenster_Bad        "Fenster Bad"
String  Beispiel_Meldung            "Nachricht"          // for messages, see below
String  Beispiel_Reloaded_Token     "Token Echo Show"   // only for variant B
```

(Klingel = doorbell, Waschmaschine läuft = washing machine running, Fenster Bad = bathroom window.)

## Rule DSL (`$OPENHAB_CONF/rules/echo-show.rules`)

```java
import java.util.HashMap

// Sends a request to the Echo Show; returns the answer (empty on an error).
val post = [ String path, String json |
    val headers = new HashMap<String, String>()
    headers.put("Authorization", "Bearer " + transform("MAP", "reloaded.map", "token"))
    sendHttpPostRequest("http://show.local:8181" + path,
        "application/json; charset=UTF-8", json, headers, 5000)
]

var Timer fensterTimer = null

rule "Doorbell: picture and announcement on the Echo Show"
when
    Item Beispiel_Klingel changed to ON
then
    // First the picture (the answer comes at once; only replacing another open camera takes up to 2 s), then the announcement with chime.
    post.apply("/api/camera", '{"name":"haustuer","seconds":60}')
    post.apply("/api/announce", '{"text":"Es klingelt an der Haustür.","banner":true,"doorbell":true}')
end

rule "Washing machine done"
when
    Item Beispiel_Waschmaschine_Laeuft changed from ON to OFF
then
    post.apply("/api/announce", '{"text":"Die Waschmaschine ist fertig.","banner":true}')
end

rule "Window open for 15 minutes"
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

Note: a lambda (`post`) in the DSL cannot see other global values; that is why the address is written
inside it.

## JavaScript (JS Scripting, `$OPENHAB_CONF/automation/js/echo-show.js`)

```javascript
const HashMap = Java.type('java.util.HashMap');

const ECHO_SHOW = 'http://show.local:8181';

// Sends body as JSON to the Echo Show; returns the answer (null on an error).
function echoShow(path, body) {
  const headers = new HashMap();
  headers.put('Authorization', 'Bearer ' + items.getItem('Beispiel_Reloaded_Token').state);
  // Variant A instead of the item:
  // headers.put('Authorization', 'Bearer ' + actions.Transformation.transform('MAP', 'reloaded.map', 'token'));
  return actions.HTTP.sendHttpPostRequest(ECHO_SHOW + path, 'application/json; charset=UTF-8',
    JSON.stringify(body), headers, 5000);
}

rules.JSRule({
  name: 'Doorbell: picture and announcement on the Echo Show',
  triggers: [triggers.ItemStateChangeTrigger('Beispiel_Klingel', undefined, 'ON')],
  execute: () => {
    echoShow('/api/camera', { name: 'haustuer', seconds: 60 });
    echoShow('/api/announce', { text: 'Es klingelt an der Haustür.', banner: true, doorbell: true });
  }
});

rules.JSRule({
  name: 'Washing machine done',
  triggers: [triggers.ItemStateChangeTrigger('Beispiel_Waschmaschine_Laeuft', 'ON', 'OFF')],
  execute: () => {
    echoShow('/api/announce', { text: 'Die Waschmaschine ist fertig.', banner: true });
  }
});

let fensterTimer = null;
rules.JSRule({
  name: 'Window open for 15 minutes',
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

## Messages through a text item

This needs neither a token nor HTTP: enter the item on the settings page under **Benachrichtigungen** (Notifications).
Every rule that writes a text into it leaves a message.

```java
rule "Washing machine done: leave a message"
when
    Item Beispiel_Waschmaschine_Laeuft changed from ON to OFF
then
    Beispiel_Meldung.sendCommand("The washing machine is done.")
end
```

- The devices light up orange until someone listens to the message or marks it as done. Then the item is emptied.
- A new text replaces the old one. To keep several, let the rule append to what is there.
- `Beispiel_Meldung.sendCommand("")` takes the message back, for example when the window is closed again. `NULL`,
  `UNDEF` and `-` also count as empty.
- An announcement (above) is heard at once and then gone; a message waits.

## What the device does with it

- **Doorbell**: the camera picture appears at once and comes before everything else, even a voice answer
  in progress (the turn goes on underneath). The announcement comes with a chime; if a voice turn is in
  progress, it waits until the turn ends (at most 30 s, otherwise only a banner). In quiet time, with
  `doorbell:true` only the chime sounds (if `ring_in_quiet` is on), and the text shows as a banner. A tap on
  the picture closes it; otherwise it closes after `seconds`.
- **Other announcements**: chime, then speech. If the text is already in the device's cache, it comes at
  once and without internet; otherwise it is made once with Gemini and stored afterwards. If the daily
  quota is used up, there is only the chime and the banner. In quiet time only the banner. Fixed texts
  (like the ones above) therefore pay off: from the second time on they come from the cache. Frequent
  texts can be made in advance under `announce.phrases` in the device configuration (settings page,
  **Ansagen**).
- While an announcement speaks, the device does not react to "Alexa" (the wake word is ignored and noted in
  the log); afterwards as usual.

## Troubleshooting

- Answer `401`: token wrong or missing (check the transformation file or the item).
- No answer: device off, another network, or TECHO5 instead of reloaded running; check port 8181. While
  the original TECHO5 runs, port 8181 is its own web server: openHAB then gets an answer from the wrong
  service (and sends the token there).
- Umlauts arrive wrong: write them as `\u00fc` etc. in the JSON.
- Never log the token: do not add a `logInfo`/`console.log` with the token or the headers, and leave the
  log level for HTTP in openHAB at its default (not DEBUG/TRACE, otherwise requests with their headers can
  end up in the log).
