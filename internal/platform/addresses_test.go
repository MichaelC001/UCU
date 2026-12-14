//go:build darwin

package platform

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An address made into a number is no longer an address to Go: the variable may move (a
// goroutine's stack moves as it grows) or be freed, and Windows then writes where it was.
// That ended the background program once (2026-12-12, opening a page in Chrome), and
// otherwise changes other data unseen. It holds only for a conversion written as an argument
// of a call to a function marked go:uintptrescapes, so nothing else is accepted: not a
// function of ours without the mark, nor a number kept in a variable for later. The source
// is read from the source checkout on macOS, including the files for Windows.
func TestAddressesReachTheSystemWhole(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	marked := map[string]bool{}   // functions and methods marked go:uintptrescapes, by name
	unmarked := map[string]bool{} // others of the same names
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), "unsafe") {
				return err
			}
			f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
			if err != nil {
				return err
			}
			files[path] = f
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					if escapes(fn) {
						marked[fn.Name.Name] = true
					} else {
						unmarked[fn.Name.Name] = true
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	safe := func(call *ast.CallExpr) bool {
		switch fn := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return marked[fn.Name] && !unmarked[fn.Name]
		case *ast.SelectorExpr:
			// Call of a LazyProc or Proc, and syscall.SyscallN, are marked in their packages.
			if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Name == "syscall" {
				return strings.HasPrefix(fn.Sel.Name, "Syscall")
			}
			return fn.Sel.Name == "Call" || marked[fn.Sel.Name] && !unmarked[fn.Sel.Name]
		}
		return false
	}
	found := 0
	for _, f := range files {
		var path []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				path = path[:len(path)-1]
				return true
			}
			path = append(path, n)
			if !addressAsNumber(n) {
				return true
			}
			found++
			ok := false
			for i := len(path) - 2; i >= 0 && !ok; i-- {
				if call, is := path[i].(*ast.CallExpr); is && n.Pos() > call.Lparen {
					ok = safe(call)
					break
				}
				if _, is := path[i].(ast.Expr); !is {
					break
				}
			}
			if !ok {
				t.Errorf("%s: this address may be stale when it is used; convert it in the arguments of a function marked go:uintptrescapes", fset.Position(n.Pos()))
			}
			return true
		})
	}
	if found < 100 {
		t.Errorf("only %d addresses found: does this test still read the sources?", found)
	}
}

func escapes(fn *ast.FuncDecl) bool {
	if fn.Doc != nil {
		for _, c := range fn.Doc.List {
			if c.Text == "//go:uintptrescapes" {
				return true
			}
		}
	}
	return false
}

// addressAsNumber reports whether n is uintptr(unsafe.Pointer(...)).
func addressAsNumber(n ast.Node) bool {
	outer, ok := n.(*ast.CallExpr)
	if !ok || len(outer.Args) != 1 {
		return false
	}
	if id, ok := outer.Fun.(*ast.Ident); !ok || id.Name != "uintptr" {
		return false
	}
	inner, ok := ast.Unparen(outer.Args[0]).(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Pointer"
}
