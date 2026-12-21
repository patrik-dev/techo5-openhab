[English](../en/gemini.md) · **Deutsch**

# Gemini

techo5-openhab versteht Sprache und antwortet mit Google Gemini. Du brauchst einen eigenen API-Schlüssel;
diese Seite sagt, wie du ihn bekommst, was er kostet, was an Google geht und welche Modelle benutzt werden.

## Schlüssel besorgen

1. [Google AI Studio](https://aistudio.google.com/apikey) mit einem Google-Konto öffnen und einen
   API-Schlüssel erzeugen („Create API key“).
2. Ihn auf der Einstellungsseite des Show unter **Zugänge** eintragen oder bei der Frage des Installers
   angeben. Die Seite zeigt ihn nie wieder an; der Show schickt ihn nur im Header `x-goog-api-key`, nie in
   einer URL.

## Kosten und Limits

- **Kostenlose Stufe:** kostet nichts und reicht für den Alltag in einem Haushalt, mit Tageslimits je
  Modell. Ist ein Limit aufgebraucht, sagt der Show das (mit einem zwischengespeicherten Satz), und
  Bedienfeld, Timer, Radio und schon zwischengespeicherte Ansagen gehen weiter. Gesehene Limits der
  kostenlosen Stufe im Dezember 2026: Die Sprach-Modelle für das Vorlesen (TTS) erlauben je 10 Anfragen pro Tag, das
  leichtere zusätzlich 3 pro Minute; Google ändert diese Zahlen, prüfe deine in AI Studio.
- **Bezahlte Stufe:** Mit eingerichteter Abrechnung in Google Cloud rechnet Google nach Nutzung ab; die
  Limits sind viel höher. Der Show weiß nicht, auf welcher Stufe ein Schlüssel ist.

## Was an Google geht

- der Ton, der nach „Alexa“ aufgenommen wird, bis du aufhörst zu sprechen (höchstens `voice.max_listen`,
  Standard 8 s), und im Rückfragefenster;
- Namen, Bezeichnungen, Typen und Gruppen der openHAB-Items, die die Stimme nutzen darf (die Freigabeliste),
  und die Zustände, nach denen das Modell fragt;
- die Ergebnisse der Werkzeuge, die es im Gespräch aufruft: gelesene Zustände von openHAB-Items, Treffer
  der Musiksuche, was gerade läuft, die Liste laufender Timer; eine Rückfrage enthält das vorige Gespräch;
- der Text der Antwort, damit er gesprochen wird; Texte von Ansagen, die noch nicht zwischengespeichert sind.

Nach Googles Bedingungen für die kostenlose Stufe darf Google das Gesendete zur Verbesserung seiner Produkte
nutzen, und Menschen können es ansehen; bei der bezahlten Stufe nicht. Lies die aktuellen
[Gemini-API-Bedingungen](https://ai.google.dev/gemini-api/terms). Sonst geht nichts aus deinem Haus an
Google: keine Kamerabilder, keine Tokens, keine Adressen.

## Wie es eingerichtet ist

- Sprachrunden laufen standardmäßig über **Gemini Live** (`voice.mode` `live`, Modell `gemini-3.8-live`):
  Die Frage geht als Ton hinauf, die Antwort kommt als Sprache zurück; Werkzeugaufrufe (Schalten in openHAB,
  Timer, Musik) prüft und führt der Show selbst aus.
- Der andere Weg (`voice.mode` `tts`, und der Ersatz je Runde, wenn keine Live-Sitzung möglich ist) ist
  Verstehen mit `gemini-3.5-flash-lite` (`model`) plus gestreamte Sprache mit `gemini-3.8-flash-lite-tts`
  (`tts_model`), ersatzweise `gemini-3.8-flash-tts` (`tts_fallback`). Die zwischengespeicherten Sätze
  (Kontingent aufgebraucht, offline, openHAB weg, Fehler, Timer) entstehen einmalig ebenfalls mit diesen
  TTS-Modellen.
- Die Modelle stehen in den Abschnitten `gemini` und `voice` der Konfiguration (die Standardwerte passen; die
  Einstellungsseite nimmt nur den Schlüssel); [config.example.json](../config.example.json) zeigt sie.

## Messungen

Gemessen im Dezember 2026 mit einem kostenlosen API-Schlüssel. Die Modellnamen sind die der damaligen Zeit.

- **Machbarkeit:** Deutsche Sprache an Gemini als `audio/wav` plus Funktionsaufrufe funktioniert. Der
  gesprochene Satz „Schalte bitte das Licht im Wohnzimmer ein.“ ergab die wörtliche Abschrift und den
  passenden `send_command`-Aufruf.
- **Format der gesprochenen Antwort (TTS):** `audio/L16;codec=pcm;rate=24000`, rohes PCM s16le mono 24 kHz in
  `inlineData` (ohne WAV-Kopf). Manche TTS-Modelle liefern stattdessen `audio/wav`; der Show liest den
  MIME-Typ und kann beides.
- **Antwortzeiten** (ohne Streaming): Ton hinein plus Funktionsaufruf etwa 0,75 bis 1,1 s; die ganze
  Item-Liste eines großen Hauses (etwa 225 beschriftete Items, etwa 5500 Prompt-Tokens) 0,9 s. Ton kostet etwa 25
  Tokens pro Sekunde. `gemini-flash-latest` brauchte 26 s (Nachdenken) und ist für Sprache zu langsam.
- **Gestreamtes Vorlesen (TTS):** Mit `streamGenerateContent?alt=sse` spielt der Show das erste Stück, während
  der Rest noch kommt: vom Ende der Frage bis zum ersten Ton 2,0 bis 2,5 s (vorher: 8,9 s allein für das
  Vorlesen). Die Modelle lesen eine vorangestellte Anweisung mit vor, daher geht nur der nackte Satz
  hinaus.
- **Limits:** Im normalen Betrieb kamen keine Rate-Limit-Header; die Limits der kostenlosen Stufe oben
  stammen aus den Kontingent-Kennungen in 429-Antworten (`GenerateRequestsPerDayPerProjectPerModel-FreeTier`,
  `GenerateRequestsPerMinutePerProjectPerModel-FreeTier`).
