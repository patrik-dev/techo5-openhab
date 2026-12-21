package hyph

import (
	_ "embed"
	"sync"
)

// hyph-de-1996.tex: hyph-utf8's German patterns for the reformed spelling (MIT, see NOTICE).
//
//go:embed hyph-de-1996.tex
var germanTeX string

var german = sync.OnceValue(func() *Hyphenator { return Parse(germanTeX, 2, 2) }) // hyphenmins 2/2

// German is the hyphenator for German (reformed spelling), parsed once on first use.
func German() *Hyphenator { return german() }
