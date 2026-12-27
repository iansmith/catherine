package codegen_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-219: each file the generators write says it is generated, by the line
// Go tools look for (go help generate), and the line is not taken for the
// package's documentation.
func TestCATH219_GeneratedFilesSayTheyAreGenerated(t *testing.T) {
	const idl = `[Exposed=Window] interface Node { attribute long n; };`
	layer1, _ := codegen.BuildGenerated(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	bindings, _ := codegen.BuildBindings(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	for name, file := range map[string]*codegen.File{"generated.go": layer1, "bindings.go": bindings} {
		src, err := file.Render()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !ast.IsGenerated(parsed) {
			t.Errorf("%s does not say it is generated:\n%.200s", name, src)
		}
		if parsed.Doc != nil {
			t.Errorf("%s documents the package: %q", name, parsed.Doc.Text())
		}
	}
}
