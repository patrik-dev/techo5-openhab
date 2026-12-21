package hyph

import "testing"

// Liang's example patterns (The TeXbook, appendix H) hyphenate "hyphenation" as hy-phen-ation.
func TestParseLiangExample(t *testing.T) {
	h := Parse(`% comment
\patterns{ % more comment
hy3ph he2n hena4 hen5at 1na n2at 1tio 2io o2n
}
\hyphenation{ta-ble}`, 2, 3)
	for word, want := range map[string]string{"hyphenation": "hy-phen-ation", "Table": "Ta-ble", "a": "a", "x1y": "x1y"} {
		if got := h.Hyphenate(word); got != want {
			t.Errorf("Hyphenate(%q) = %q, want %q", word, got, want)
		}
	}
}

// BenchmarkParseGerman parses the German patterns as German() does once at the first long name.
func BenchmarkParseGerman(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if Parse(germanTeX, 2, 2) == nil {
			b.Fatal("nil")
		}
	}
}
