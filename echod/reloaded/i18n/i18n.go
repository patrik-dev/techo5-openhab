// Package i18n holds the texts people see and hear in other languages. The German text in the code is the
// key: T looks it up. English is built in (en.json); any other language is translated once by Gemini
// (Translator) and kept on the device. What a language lacks is English, and German where that lacks it too.
//
// What only the model reads (instructions, tool descriptions and results) stays German; it is told in which
// language to answer.
package i18n

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync/atomic"
)

// German is the language of the keys.
const German = "de"

// Language is one that can be chosen. Name is its own name for itself, German what the model is told, English
// what the translation is asked for. Every one is written in letters the panel's font has.
type Language struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	German  string `json:"-"`
	English string `json:"-"`
}

// Languages are the ones offered, the built-in ones first.
var Languages = []Language{
	{"de", "Deutsch", "Deutsch", "German"},
	{"en", "English", "Englisch", "English"},
	{"cs", "Čeština", "Tschechisch", "Czech"},
	{"da", "Dansk", "Dänisch", "Danish"},
	{"es", "Español", "Spanisch", "Spanish"},
	{"fr", "Français", "Französisch", "French"},
	{"hr", "Hrvatski", "Kroatisch", "Croatian"},
	{"it", "Italiano", "Italienisch", "Italian"},
	{"hu", "Magyar", "Ungarisch", "Hungarian"},
	{"nl", "Nederlands", "Niederländisch", "Dutch"},
	{"nb", "Norsk", "Norwegisch", "Norwegian Bokmål"},
	{"pl", "Polski", "Polnisch", "Polish"},
	{"pt", "Português", "Portugiesisch", "Portuguese"},
	{"ro", "Română", "Rumänisch", "Romanian"},
	{"fi", "Suomi", "Finnisch", "Finnish"},
	{"sv", "Svenska", "Schwedisch", "Swedish"},
	{"tr", "Türkçe", "Türkisch", "Turkish"},
	{"uk", "Українська", "Ukrainisch", "Ukrainian"},
}

// BuiltIn reports whether code needs no translation by Gemini.
func BuiltIn(code string) bool { return code == "" || code == German || code == "en" }

// Find is the language called code; "" is German.
func Find(code string) (Language, bool) {
	if code == "" {
		code = German
	}
	for _, l := range Languages {
		if l.Code == code {
			return l, true
		}
	}
	return Language{}, false
}

//go:embed en.json
var enJSON []byte

var english = func() map[string]string {
	m := map[string]string{}
	if err := json.Unmarshal(enJSON, &m); err != nil {
		panic("i18n: en.json: " + err.Error())
	}
	return m
}()

// catalog is the language in use: its texts are looked up first, then english's. It is never changed, only
// replaced.
type catalog struct {
	lang  Language
	texts map[string]string
	help  map[string]string // the help pages by name; nil: none
}

var current atomic.Pointer[catalog]

func init() { current.Store(&catalog{lang: Languages[0]}) }

// set makes lang the language in use with these texts and help pages of its own.
func set(lang Language, texts, help map[string]string) {
	current.Store(&catalog{lang: lang, texts: texts, help: help})
}

// Use makes the language called code the one in use, with what dir keeps of its translation. An unknown one
// is German.
func Use(code, dir string) {
	l, ok := Find(code)
	if !ok {
		slog.Warn("i18n: unknown language, using German", "language", code)
		l = Languages[0]
	}
	if BuiltIn(l.Code) {
		set(l, nil, nil)
		return
	}
	s := load(dir, l.Code)
	set(l, s.texts(), s.helpPages())
}

// Current is the language in use.
func Current() Language { return current.Load().lang }

// T is the German text s in the language in use.
func T(s string) string {
	c := current.Load()
	if c.lang.Code == German {
		return s
	}
	if t, ok := c.texts[s]; ok {
		return t
	}
	if t, ok := english[s]; ok {
		return t
	}
	return s
}

// F is T of a format with its arguments filled in.
func F(format string, a ...any) string { return fmt.Sprintf(T(format), a...) }

// N marks a text that is translated where it is used, for the test that looks for missing ones.
func N(s string) string { return s }

// Decimal is the decimal sign.
func Decimal() string {
	if Current().Code == "en" {
		return "."
	}
	return ","
}

// Texts are all texts of the language in use by their German ones (none for German).
func Texts() map[string]string {
	c := current.Load()
	if c.lang.Code == German {
		return map[string]string{}
	}
	m := maps.Clone(english)
	maps.Copy(m, c.texts)
	return m
}

// Help is the help page of the language in use, false if it has none of its own.
func Help(page string) (string, bool) {
	h, ok := current.Load().help[page]
	return h, ok
}

// hasLetters reports whether s has anything to translate: a date layout ("02.01.") has not.
func hasLetters(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r > 0xbf && r != 0x2013 })
}
