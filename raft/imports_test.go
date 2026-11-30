package raft

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// -seeds: PROJE kuralı `go test ./raft ./sim -seeds=200`; raft'ta şimdilik kullanılmaz,
// ama bayrak tanımlı olmazsa go test "flag provided but not defined" ile düşer.
var _ = flag.Int("seeds", 20, "simülasyon tohum sayısı (raft'ta şimdilik kullanılmaz)")

var forbiddenExact = map[string]bool{
	"time": true, "net": true, "os": true, "syscall": true, "unsafe": true,
	"runtime": true, "sync": true, "sync/atomic": true, "context": true,
	"math/rand": true, "math/rand/v2": true, "crypto/rand": true,
	"hash/maphash": true, "log": true, "embed": true, "plugin": true,
	"io/ioutil": true, "io/fs": true,
	"C": true, // cgo
}

var forbiddenPrefix = []string{"net/", "os/", "runtime/", "log/", "time/"}

// isFmtStdout stdout'a yazan fmt işlevleridir. Fprint* serbesttir: çekirdekte os
// import edilemediğinden elde stdout/stderr yazıcısı yoktur; yalnızca çağıranın verdiği
// io.Writer'a yazılabilir.
func isFmtStdout(name string) bool {
	return name == "Print" || name == "Printf" || name == "Println"
}

// nonGoSourceExts go derleyicisinin pakete katabileceği Go dışı kaynak uzantılarıdır.
var nonGoSourceExts = map[string]bool{".s": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".syso": true, ".m": true}

// findNonGoSources verilen yol listesinden Go dışı derlenebilir kaynakları süzer.
func findNonGoSources(paths []string) []string {
	var bad []string
	for _, p := range paths {
		if nonGoSourceExts[strings.ToLower(filepath.Ext(p))] {
			bad = append(bad, p)
		}
	}
	return bad
}

// auditSource kaynağı ayrıştırır ve çekirdek kurallarını ihlal edenleri döner:
// yasak import, go ifadesi, fmt.Print* çağrısı, print/println yerleşikleri.
func auditSource(filename string, src any) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var bad []string
	report := func(p token.Pos, msg string) {
		bad = append(bad, fset.Position(p).String()+": "+msg)
	}
	fmtNames := map[string]bool{} // fmt'nin bu dosyadaki yerel adları (gerçek import yoluna göre)
	fmtDot := false
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if path == "fmt" {
			switch {
			case imp.Name == nil:
				fmtNames["fmt"] = true
			case imp.Name.Name == ".":
				fmtDot = true
			case imp.Name.Name != "_":
				fmtNames[imp.Name.Name] = true
			}
		}
		forbidden := forbiddenExact[path]
		for _, p := range forbiddenPrefix {
			if strings.HasPrefix(path, p) {
				forbidden = true
			}
		}
		if forbidden {
			report(imp.Pos(), "forbidden import "+path)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GoStmt:
			report(x.Pos(), "go statement")
		case *ast.CallExpr:
			switch fn := x.Fun.(type) {
			case *ast.SelectorExpr:
				if id, ok := fn.X.(*ast.Ident); ok && fmtNames[id.Name] && isFmtStdout(fn.Sel.Name) {
					report(x.Pos(), "fmt."+fn.Sel.Name+" call")
				}
			case *ast.Ident:
				if fn.Name == "print" || fn.Name == "println" {
					report(x.Pos(), "builtin "+fn.Name)
				}
				if fmtDot && isFmtStdout(fn.Name) {
					report(x.Pos(), "fmt."+fn.Name+" call (dot import)")
				}
			}
		}
		return true
	})
	sort.Strings(bad)
	return bad, nil
}

func TestCoreImportsAndStatements(t *testing.T) {
	scanned := 0
	var all []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		all = append(all, p)
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		scanned++
		bad, err := auditSource(p, nil)
		if err != nil {
			return err
		}
		for _, b := range bad {
			t.Error(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range findNonGoSources(all) {
		t.Errorf("%s: non-Go compilable source in raft/", b)
	}
	if scanned < 2 {
		t.Fatalf("only %d files scanned; wrong directory?", scanned)
	}
}

func TestAuditDetects(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"time import", "package x\nimport \"time\"\nvar _ = time.Now\n", 1},
		{"net subpackage", "package x\nimport _ \"net/http\"\n", 1},
		{"math/rand/v2", "package x\nimport _ \"math/rand/v2\"\n", 1},
		{"sync", "package x\nimport _ \"sync\"\n", 1},
		{"go stmt", "package x\nfunc f() {}\nfunc g() { go f() }\n", 1},
		{"fmt.Println", "package x\nimport \"fmt\"\nfunc g() { fmt.Println() }\n", 1},
		{"cgo", "package x\nimport \"C\"\n", 1},
		{"fmt alias", "package x\nimport f \"fmt\"\nfunc g() { f.Println() }\n", 1},
		{"fmt dot", "package x\nimport . \"fmt\"\nfunc g() { Println() }\n", 1},
		{"fmt Printf", "package x\nimport \"fmt\"\nfunc g() { fmt.Printf(\"\") }\n", 1},
		{"fmt Fprintf free", "package x\nimport (\"fmt\"; \"io\")\nfunc g(w io.Writer) { fmt.Fprintf(w, \"\") }\n", 0},
		{"other pkg named fmt", "package x\nimport fmt \"errors\"\nfunc g() { fmt.Println() }\n", 0},
		{"println builtin", "package x\nfunc g() { println() }\n", 1},
		{"clean", "package x\nimport (\"errors\"; \"sort\"; \"fmt\")\nvar _ = errors.New\nvar _ = sort.Ints\nvar _ = fmt.Sprintf\n", 0},
	}
	for _, tc := range cases {
		bad, err := auditSource("x.go", tc.src)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(bad) != tc.want {
			t.Errorf("%s: got %d violations %v, want %d", tc.name, len(bad), bad, tc.want)
		}
	}
}

func TestFindNonGoSources(t *testing.T) {
	got := findNonGoSources([]string{"a.go", "x.s", "y.C", "z.syso", "h.h", "m.m", "c.cc", "p.cpp", "q.c", "README.md"})
	if len(got) != 8 {
		t.Fatalf("got %v, want 8 non-Go sources", got)
	}
	if len(findNonGoSources([]string{"a.go", "b_test.go", "doc.md"})) != 0 {
		t.Fatal("false positive")
	}
}
