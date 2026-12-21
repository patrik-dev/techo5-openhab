**English** · [Deutsch](../de/gemini.md)

# Gemini

techo5-openhab understands speech and answers with Google Gemini. You need your own API key; this page
says how to get one, what it costs, what goes to Google, and which models are used.

## Getting a key

1. Open [Google AI Studio](https://aistudio.google.com/apikey) with a Google account and create an API key
   ("Create API key").
2. Enter it on the Show's settings page under **Zugänge** (access), or answer the installer's question for
   it. The page never shows it again; the Show sends it only in the header `x-goog-api-key`, never in a URL.

## Costs and limits

- **Free tier:** costs nothing and is enough for everyday use in a household, with daily limits per model.
  When a limit is used up, the Show says so (with a sentence it has cached) and the panel, timers, radio and
  announcements already cached keep working. Limits seen on the free tier in December 2026: the speech
  models (TTS) allow 10 requests per day each, the lighter one also 3 per minute; Google changes these
  numbers, so check yours in AI Studio.
- **Paid tier:** with billing set up in Google Cloud, Google charges per use; the limits are much higher.
  The Show does not know which tier a key is on.

## What goes to Google

- the audio recorded after "Alexa", until you stop speaking (at most `voice.max_listen`, default 6 s), and
  in the follow-up window. The Show tells the end by level: about 0.6 s well below your loudest part, or
  about 0.7 s back at the room's level (measured before "Alexa", with music in the recording itself; in a
  quiet room only; so a soft "weiter" from across the room ends at once too; a word said with the chime
  counts too, then after 1.5 s of quiet);
- the names, labels, types and groups of the openHAB items the voice may use (the list of permissions),
  and the states the model asks for;
- the results of the tools it calls during a conversation: openHAB item states it reads, music search
  hits, what is playing, the list of running timers, the weather at home (without the location), and, only
  when [TimeTree](timetree.md) is set up, the hits of an event search (`calendar_search`: per hit title,
  date, time, end and whether it is a birthday, at most 8; never calendar, colour, notes, places or people); a
  follow-up question carries the previous exchange;
- the answer's text, to be spoken; texts of announcements that are not cached yet.

Under Google's terms for the free tier, Google may use what is sent to improve its products, and people may
review it; on the paid tier it does not. Read the current [Gemini API terms](https://ai.google.dev/gemini-api/terms).
Nothing else from your house goes to Google: no camera pictures, no tokens, no addresses.

## How it is set up

- Voice turns run over **Gemini Live** by default (`voice.mode` `live`, model `gemini-3.8-live`): the
  question goes up as audio, the answer comes back as speech; tool calls (switching in openHAB, timers,
  music, events) are checked and run by the Show itself. The tool `calendar_search` (search events, read
  only) is offered only while TimeTree is set up.
- The other path (`voice.mode` `tts`, and the per-turn fallback when a Live session cannot be used) is
  understanding with `gemini-3.5-flash-lite` (`model`) plus streaming speech with
  `gemini-3.8-flash-lite-tts` (`tts_model`), falling back to `gemini-3.8-flash-tts` (`tts_fallback`). The
  cached phrases (quota used up, offline, openHAB down, error, timer) are made with these TTS models too,
  once.
- The models are set in the `gemini` and `voice` sections of the configuration (the defaults fit; the
  settings page only takes the key); [config.example.json](../config.example.json) shows them.

## Measurement history

Measured in December 2026 with a free API key. Model names are the ones of that time.

- **Feasibility:** German speech to Gemini as `audio/wav` plus function calling works. The spoken sentence
  "Schalte bitte das Licht im Wohnzimmer ein." produced the verbatim transcript and the matching
  `send_command` call.
- **Speech output format:** `audio/L16;codec=pcm;rate=24000`, raw PCM s16le mono 24 kHz in `inlineData`
  (no WAV header). Some TTS models return `audio/wav` instead; the Show reads the MIME type and handles
  both.
- **Response times** (non-streaming): audio in plus function calling about 0.75 to 1.1 s; the full item
  list of a large house (about 225 labelled items, about 5500 prompt tokens) 0.9 s. Audio costs about 25 tokens per
  second. `gemini-flash-latest` took 26 s (thinking) and is too slow for voice.
- **Streaming TTS:** with `streamGenerateContent?alt=sse` the Show plays the first chunk while the rest is
  still arriving: from the end of the question to the first audio 2.0 to 2.5 s (before: 8.9 s of TTS
  alone). The models read an instruction prefix aloud, so only the bare sentence is sent.
- **Limits:** no rate-limit headers appeared in normal use; the free-tier limits above come from the
  quota IDs in 429 answers (`GenerateRequestsPerDayPerProjectPerModel-FreeTier`,
  `GenerateRequestsPerMinutePerProjectPerModel-FreeTier`).
