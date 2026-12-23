# Operation & emergency exit

Two programs run on the Echo Show: **reloaded** (this one, with the control panel and this page) and
the original **TECHO5**. When you switch it on, reloaded starts by itself. If something goes wrong,
TECHO5 takes over on its own. So the Show is never without a voice assistant and never restarts forever.

## Restart

- **Unplug it and plug it in again** to restart the Show. Until the control panel appears, it takes
  about as long as it used to with TECHO5. The logo while booting is still part of the start.
- If you save a setting here that needs a restart, reloaded restarts itself (about
  15 seconds, music stops). That does not count as a fault.

## The Show does not respond

1. **Wait a minute.** If reloaded crashes, a watchdog restarts it after a few seconds.
2. If that does not help: **unplug it**, wait a moment, plug it in again.
3. If the Show still does not come up properly, use the **emergency exit** (below) and tell
   whoever looks after the Show.

## When TECHO5 takes over

TECHO5 takes over by itself when reloaded cannot or should not run. While TECHO5 is running, there is no such
control panel and no such web page; the Show then looks and behaves as it used to.

Once reloaded is running again, the top of this page says **“TECHO5 took over last time”** with the reason and the
time (“today 16:17”). When you have read it, click **Read**: it disappears, also the
next time you open the page. It also disappears when reloaded is installed again. If TECHO5 takes over
once more later, it is back. The reasons are written in German by the watchdog; this is what they mean:

| Reason (start of the sentence) | What it means | What to do |
|---|---|---|
| „TECHO5 prüft gerade ein neues System …“ or „… einen neuen Kernel …“ | TECHO5 has received an update and has to test it by itself for a while. | Nothing. After the test, reloaded starts again the next time you switch it on. |
| „reloaded ist …-mal in 10 Minuten abgestürzt …“ or „… hat sich …-mal in 10 Minuten beendet …“ | reloaded has failed repeatedly. | The next time you switch it on, reloaded is tried again. If it happens more often: tell someone. |
| „reloaded ist …-mal hintereinander gestartet worden, ohne 10 Minuten zu laufen (Startschleife) …“ | The Show was restarted several times in quick succession, for example with the emergency exit. | TECHO5 stays, also after further restarts, until reloaded is installed again. Whoever looks after the Show does that. |
| „TECHO5 ließ sich nicht innerhalb von 15 Sekunden beenden …“ | reloaded could not take over from TECHO5 at the start. | Restart the Show once (plug). |
| „Der Aufpasser ist abgestürzt …“ | The part that watches over reloaded had a fault. | Restart the Show; if it happens again: tell someone. |
| „Welches System gestartet wurde, ist nicht bekannt …“ | To be on the safe side, TECHO5 starts then. | Restart the Show; if it stays like that: tell someone. |

## TECHO5 with a new version

If the top of this page says “TECHO5 vX has not been tested with this version”, the Show has a different
TECHO5 from the ones reloaded was tested with (the tested versions are in the message). reloaded keeps
running all the same, and TECHO5 does not take over because of it. Usually everything works; if you notice anything:
tell someone. Whoever looks after the Show checks it before an update with `reloaded -compat-check`.

## Emergency exit without a PC

If you want to go back to TECHO5 for good, say because reloaded does not run properly, you can do so without a PC,
with nothing but the plug:

**Unplug it and plug it in again, each time only after the clock and tiles of reloaded are visible
and you have then waited another 5 seconds. Do this five to six times within 10 minutes – after that
TECHO5 runs. Once more does no harm.**

- A start only counts once the **control panel of reloaded** (clock and tiles) appears. The logo
  while booting is not enough.
- After that TECHO5 stays, also after further restarts, until reloaded is installed again. When reloaded comes
  back, this page says “TECHO5 took over last time” with the reason „Startschleife“ (see above).

## The page cannot be reached

- Is **TECHO5** running (the Show looks as it used to, no control panel)? Then this page does not exist.
- Are the Show and your phone or PC on the **same Wi-Fi**?
- You find the right address with the **gear** on the Show under “Web page”, also as a QR code.
- If the Show is just restarting, wait half a minute and reload the page.
