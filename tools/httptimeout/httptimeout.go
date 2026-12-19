// Package httptimeout reports outbound HTTP clients that can wait forever.
//
// It flags http.Client values built without a Timeout, http.DefaultClient,
// and the package-level helpers (http.Get, http.Head, http.Post, http.PostForm)
// that use it. Test files are skipped.
package httptimeout

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

var Analyzer = &analysis.Analyzer{
	Name:     "httptimeout",
	Doc:      "reports outbound HTTP clients without a timeout",
	URL:      "https://github.com/Miguel-Herrero/recadia/blob/main/docs/architecture/principles.md#resilience-defaults",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

var defaultClientHelpers = map[string]bool{"Get": true, "Head": true, "Post": true, "PostForm": true}

func run(pass *analysis.Pass) (any, error) {
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	nodes := []ast.Node{(*ast.CompositeLit)(nil), (*ast.SelectorExpr)(nil), (*ast.CallExpr)(nil)}

	insp.Preorder(nodes, func(n ast.Node) {
		if strings.HasSuffix(pass.Fset.Position(n.Pos()).Filename, "_test.go") {
			return
		}
		switch n := n.(type) {
		case *ast.CompositeLit:
			if isHTTPClient(pass.TypesInfo.TypeOf(n)) && !hasField(n, "Timeout") {
				pass.Reportf(n.Pos(), "http.Client without Timeout: set Timeout so calls cannot hang forever")
			}
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "new" && len(n.Args) == 1 {
				if isHTTPClient(pass.TypesInfo.TypeOf(n.Args[0])) {
					pass.Reportf(n.Pos(), "new(http.Client) has no Timeout: use a literal with Timeout")
				}
			}
		case *ast.SelectorExpr:
			obj := pass.TypesInfo.Uses[n.Sel]
			if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != "net/http" {
				return
			}
			switch o := obj.(type) {
			case *types.Var:
				if o.Name() == "DefaultClient" {
					pass.Reportf(n.Pos(), "http.DefaultClient has no Timeout: use a client with Timeout")
				}
			case *types.Func:
				if sig, ok := o.Type().(*types.Signature); ok && sig.Recv() == nil && defaultClientHelpers[o.Name()] {
					pass.Reportf(n.Pos(), "http.%s uses http.DefaultClient, which has no Timeout", o.Name())
				}
			}
		}
	})
	return nil, nil
}

func isHTTPClient(t types.Type) bool {
	if t == nil {
		return false
	}
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == "net/http" && obj.Name() == "Client"
}

func hasField(lit *ast.CompositeLit, name string) bool {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == name {
				return true
			}
		}
	}
	return false
}
