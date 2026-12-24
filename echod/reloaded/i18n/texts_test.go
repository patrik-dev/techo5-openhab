package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Every text people see must have its English one, and en.json must not keep what is gone. The texts are
// read from the source: what goes through T, F, N and the functions that translate their argument.

// textArg is which argument of a function is a German text (counted from 0).
var textArg = map[string]int{"T": 0, "F": 0, "N": 0, "fail": 2, "refuse": 2, "fieldErr": 1, "phrase": 0}

// dynamic are the constants and the lists whose texts are translated where they are shown, by package.
var dynamic = map[string]*regexp.Regexp{
	"airplay":  regexp.MustCompile(`^msg[A-Z]`),
	"api":      regexp.MustCompile(`^(msg[A-Z].*|noScreenLogin)$`),
	"camera":   regexp.MustCompile(`^labels$`),
	"display":  regexp.MustCompile(`^(toast[A-Z].*|shortDays|weekdays|months|settingsLabels)$`),
	"i18n":     regexp.MustCompile(`^msg[A-Z]`),
	"panel":    regexp.MustCompile(`^Toast[A-Z]`),
	"update":   regexp.MustCompile(`^msg[A-Z]`),
	"timetree": regexp.MustCompile(`^ErrText[A-Z]`),
	"turn":     regexp.MustCompile(`^phrases$`),
}

type source struct {
	texts   map[string]string // text → where
	unknown []string          // arguments that are no constant
}

func (s *source) add(text, where string) {
	if hasLetters(text) || regexp.MustCompile(`^0[12]\.`).MatchString(text) {
		s.texts[text] = where
	}
}

func collectGo(t *testing.T, root string) *source {
	s := &source{texts: map[string]string{}}
	fset := token.NewFileSet()
	dirs := map[string][]*ast.File{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err == nil {
			dirs[filepath.Dir(p)] = append(dirs[filepath.Dir(p)], f)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// The constants and variables of every package that hold a text, also by package name ("panel.ToastX").
	named := map[string]map[string]string{}
	var eval func(e ast.Expr, pkg string) (string, bool)
	eval = func(e ast.Expr, pkg string) (string, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind != token.STRING {
				return "", false
			}
			v, err := strconv.Unquote(e.Value)
			return v, err == nil
		case *ast.BinaryExpr:
			a, ok1 := eval(e.X, pkg)
			b, ok2 := eval(e.Y, pkg)
			return a + b, ok1 && ok2 && e.Op == token.ADD
		case *ast.ParenExpr:
			return eval(e.X, pkg)
		case *ast.CallExpr:
			if len(e.Args) == 1 && callee(e) == "N" {
				return eval(e.Args[0], pkg)
			}
		case *ast.Ident:
			v, ok := named[pkg][e.Name]
			return v, ok
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok {
				v, ok := named[x.Name][e.Sel.Name]
				return v, ok
			}
		}
		return "", false
	}
	for range 3 { // constants made of others
		for _, files := range dirs {
			for _, f := range files {
				pkg := f.Name.Name
				if named[pkg] == nil {
					named[pkg] = map[string]string{}
				}
				for _, d := range f.Decls {
					g, ok := d.(*ast.GenDecl)
					if !ok {
						continue
					}
					for _, sp := range g.Specs {
						v, ok := sp.(*ast.ValueSpec)
						if !ok || len(v.Names) != len(v.Values) {
							continue
						}
						for i, n := range v.Names {
							if text, ok := eval(v.Values[i], pkg); ok {
								named[pkg][n.Name] = text
							}
						}
					}
				}
			}
		}
	}
	for pkg, re := range dynamic {
		n := len(s.texts)
		for name, text := range named[pkg] {
			if re.MatchString(name) {
				s.add(text, pkg+"."+name)
			}
		}
		for _, files := range dirs {
			for _, f := range files {
				if f.Name.Name != pkg {
					continue
				}
				ast.Inspect(f, func(x ast.Node) bool {
					v, ok := x.(*ast.ValueSpec)
					if !ok || len(v.Names) != 1 || len(v.Values) != 1 || !re.MatchString(v.Names[0].Name) {
						return true
					}
					if l, ok := v.Values[0].(*ast.CompositeLit); ok {
						for _, e := range l.Elts {
							if kv, ok := e.(*ast.KeyValueExpr); ok {
								e = kv.Value
							}
							if text, ok := eval(e, pkg); ok {
								s.add(text, pkg+"."+v.Names[0].Name)
							}
						}
					}
					return false
				})
			}
		}
		if len(s.texts) == n && pkg != "api" {
			t.Errorf("nothing found in %s for %s", pkg, re)
		}
	}
	for _, files := range dirs {
		for _, f := range files {
			pkg := f.Name.Name
			ast.Inspect(f, func(n ast.Node) bool {
				at := func(n ast.Node) string { return fset.Position(n.Pos()).String() }
				switch n := n.(type) {
				case *ast.CallExpr:
					i, ok := textArg[callee(n)]
					if !ok || len(n.Args) <= i {
						return true
					}
					if text, ok := eval(n.Args[i], pkg); ok {
						s.add(text, at(n))
					} else if pkg != "i18n" {
						s.unknown = append(s.unknown, at(n))
					}
				case *ast.CompositeLit:
					if id := typeName(n.Type); id == "FieldError" || id == "MATestResult" {
						for _, e := range n.Elts {
							if kv, ok := e.(*ast.KeyValueExpr); ok {
								if k, _ := kv.Key.(*ast.Ident); k != nil && (k.Name == "Text" || k.Name == "Sentence") {
									if text, ok := eval(kv.Value, pkg); ok {
										s.add(text, at(kv))
									}
								}
							}
						}
					}
				}
				return true
			})
		}
	}
	return s
}

func callee(c *ast.CallExpr) string { return typeName(c.Fun) }

func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

var (
	jsCall   = regexp.MustCompile(`\bt\(\s*((?:'(?:[^'\\]|\\.)*'))`)
	jsErr    = regexp.MustCompile(`\berrText\([a-z]+, ('(?:[^'\\]|\\.)*')\)`)
	jsTern   = regexp.MustCompile(`\bt\([^'()]*(?:'[^']*')?[^'()]*\? ('(?:[^'\\]|\\.)*') : ('(?:[^'\\]|\\.)*')\)`)
	htmlText = regexp.MustCompile(`>([^<>]+)<`)
	htmlAttr = regexp.MustCompile(`\b(?:placeholder|aria-label|title)="([^"]+)"`)
	comment  = regexp.MustCompile(`(?s)<!--.*?-->`)
)

func collectPage(t *testing.T, s *source, dir string) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	js := read("app.js")
	for _, re := range []*regexp.Regexp{jsCall, jsErr, jsTern} {
		for _, m := range re.FindAllStringSubmatch(js, -1) {
			for _, lit := range m[1:] {
				s.add(strings.NewReplacer(`\'`, `'`, `\\`, `\`, `\n`, "\n", `\u00a0`, "\u00a0").Replace(strings.Trim(lit, "'")), "app.js")
			}
		}
	}
	page := comment.ReplaceAllString(read("index.html"), "")
	for _, re := range []*regexp.Regexp{htmlText, htmlAttr} {
		for _, m := range re.FindAllStringSubmatch(page, -1) {
			k := strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(html.UnescapeString(m[1]), " "))
			if rest, ok := strings.CutPrefix(k, "Hilfe: "); ok {
				k = rest
			}
			s.add(k, "index.html")
		}
	}
}

func TestEnglishComplete(t *testing.T) {
	s := collectGo(t, "..")
	collectPage(t, s, "../api/web")
	if out := os.Getenv("TEXTS_OUT"); out != "" { // the texts still to be translated, for whoever does it
		var b strings.Builder
		for _, k := range sortedKeys(s.texts) {
			if _, ok := english[k]; !ok {
				b.WriteString(strconv.Quote(k) + "\t" + s.texts[k] + "\n")
			}
		}
		b.WriteString("\n" + strings.Join(s.unknown, "\n") + "\n")
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range sortedKeys(s.texts) {
		if english[k] == "" {
			t.Errorf("no English for %q (%s)", k, s.texts[k])
		}
	}
	for k, v := range english {
		if s.texts[k] == "" {
			t.Errorf("en.json has %q, which is nowhere used", k)
		}
		if !sameMarks(k, v) {
			t.Errorf("placeholders differ: %q, %q", k, v)
		}
	}
}
