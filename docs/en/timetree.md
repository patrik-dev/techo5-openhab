**English** · [Deutsch](../de/timetree.md)

# TimeTree (unofficial, read-only)

> **Warning: unofficial.** This link uses TimeTree's web interface, which TimeTree did not make for third
> parties. It is **not made by TimeTree**, it **may break at any time** (when TimeTree changes something) and
> TimeTree may shut it off. Report problems to this project, not to TimeTree.

The Show reads the shared calendar from TimeTree, shows it on a **calendar page** of the panel and answers
questions about events by voice. It **only reads**: it cannot create, change or delete events. Creating events by
voice comes later.

The Show speaks, shows and is set up in German; the quoted texts below are the German ones.

## Setting it up

1. On the settings page, open the card **TimeTree (inoffiziell)** (see [Settings](settings.md)).
2. Switch **Kalender von TimeTree lesen** on, enter the TimeTree account's **E-Mail** and its **Passwort**
   (password), then **Speichern** (save). The change applies without a restart.

Only an account with an e-mail and a password works (no sign-in through another service). You only ever enter
the password: the page never shows it again ("gesetzt ✓", set), and an empty field keeps the saved one. If the
e-mail address changes, you must enter the password again, and the Show then drops the old account's events.
Switching off stops everything; the saved session and the cache stay (see below) and are used again when you switch
on, if it is the same account.

Under the card it says how it is going: "verbunden, 2 Kalender, zuletzt abgeglichen 13:10" (connected, 2
calendars, last synced 13:10), before the first sync "wartet auf ersten Abgleich" (waiting for the first sync),
or why it does not work. The line is read when the page loads.

## What is read

- **All calendars** of the account, with their events, **recurrences** (the Show works them out itself) and
  **birthdays**, in a search window of about one year back to about one year ahead.
- **Not read** are notes, places and attendees.

## What Gemini sees

Only when you ask about events, and only what fits the question: per hit the **title, date, time, end** and
whether it is a **birthday**, at most **8 hits**. The calendar, its colour, notes, places and people do not go out,
nor do the e-mail and the password. More on everything that goes to Google under
[Gemini](gemini.md#what-goes-to-google). Without a question about events, nothing from the calendar goes to Google.

## Sync, waits and lock

- The Show syncs **every 15 minutes** and does **one full sync after each start**.
- After **errors** it waits **15 minutes**, doubling with each further error, **at most 2 hours**. A successful
  sync resets this.
- If TimeTree reports **too many sign-ins** (error code -495), the Show does not sign in for **60 minutes**.
- If **e-mail or password are wrong**, or TimeTree answers the sign-in with something the Show does not know
  (such as a confirmation), it **does not try again until you change the e-mail or the password**. This way it
  does not lock your account by accident. This state and the 60-minute lock **survive a restart**.

## Files on the Show

Both are in `/data/misc/techo-reloaded/`, readable only by the service (mode 0600):

| File | Content |
|---|---|
| `timetree-session.json` | the signed-in session (never your password), and a lock state if there is one |
| `timetree-cache.json` | the worked-out events of the search window (title, times, colour, birthday); written only when something changed |

The cache gives the calendar page and the voice search events at once after a restart, even when TimeTree does not
answer. You may delete both files; the Show then signs in again and loads everything again. `install.py uninstall
--purge` removes them with the rest of the data.

## The calendar page

At the very back of the panel: on the last tile page, swipe left (one more dot appears at the bottom). On the left,
large, is the **next event that has not started yet**, with its day, time and how soon it comes ("in 3 Std.",
"morgen"). On the right is the list: first what is **running** ("läuft bis 18:00"), then the ones that follow, each
with its time, a colour dot (a cake for birthdays) and its title. A swipe to the right closes it; after **60
seconds** without a touch, page 1 comes back. More under [Panel](panel.md#the-calendar-page).

## Asking by voice

Gemini has the tool `calendar_search` for this, which is **offered only while TimeTree is set up**. Examples (in
German, as the Show listens):

- "Was steht morgen an?" (what is on tomorrow?)
- "Wann ist der nächste Zahnarzttermin?" (when is the next dentist appointment?)
- "Was haben wir am Samstag vor?" (what are we doing on Saturday?)
- "Wann hat Oma Geburtstag?" (when is Grandma's birthday?)
- "Wann war der letzte Elternabend?" (when was the last parents' evening?)

The answer comes from the cache, so it costs no network call. If the data is older than an hour, the Show says
how old. It cannot create or change events yet, and says so.

## Error messages

These texts appear under the card, on the calendar page and in the voice's answer:

| Text | What to do |
|---|---|
| E-Mail oder Passwort falsch – bitte in den Einstellungen prüfen. (e-mail or password wrong) | Sign in at TimeTree itself to check the details, then enter e-mail and password on the card again. Until then the Show does not sign in. |
| TimeTree hat zu viele Anmeldungen gemeldet; nächster Versuch um HH:MM. (too many sign-ins; next try at the time named) | Wait; the Show tries again by itself at that time (after 60 minutes). Changing nothing is right; a change does not help. |
| Die Anmeldung bei TimeTree ging nicht (vielleicht verlangt TimeTree eine Bestätigung); bitte in den Einstellungen neu eintragen. (sign-in failed, maybe a confirmation is needed) | Sign in at TimeTree itself and do any confirmation it asks for, then enter e-mail and password again. |
| TimeTree ist gerade nicht erreichbar. (not reachable) | Usually the network or TimeTree itself; the Show tries again with growing pauses (15 minutes to 2 hours). The events synced last stay visible. |
| TimeTree antwortet anders als erwartet (die inoffizielle Schnittstelle hat sich vielleicht geändert). (answers unexpectedly; the unofficial interface may have changed) | TimeTree probably changed something. Wait for an update of this project; a bug report helps. |

reloaded's log names the sync only when its state changes (the first success, a new error, the recovery after it:
"timetree: synced", "timetree: sync failed"), so not every 15 minutes, and without the e-mail, the password or
anything TimeTree answered (see the [guide](guide.md#when-something-goes-wrong-on-the-computer)).

## Privacy

The Show talks to TimeTree's servers and to no one else, and sends TimeTree only the sign-in and the request for your
calendars. Nothing goes to the author of this project. What goes to Google on a voice question is described above.
