package codegen_test

// CATH-126: a callback interface that declares no operation is not a type.
// Each generator refuses it, so that neither writes a file naming a type the
// other does not declare.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

func TestCATH126_CallbackInterfaceWithoutOperations(t *testing.T) {
	for name, idl := range map[string]string{
		"empty":            `callback interface Foo { }; [Exposed=Window] interface User { undefined on(Foo cb); };`,
		"only a constant":  `callback interface Foo { const long A = 1; }; [Exposed=Window] interface User { undefined on(Foo cb); };`,
		"nothing names it": `callback interface Foo { }; [Exposed=Window] interface User { attribute long n; };`,
	} {
		_, diags := both(t, idl)
		const want = `error: callback interface "Foo" has no operations; skipping`
		for _, layer := range []string{"layer 1", "bindings"} {
			t.Run(name+"/"+layer, func(t *testing.T) { wantMessages(t, layer, diags[layer], want) })
		}
	}
}

// Each generator, run alone, fails and writes no file.
func TestCATH126_NeitherGeneratorWritesAFile(t *testing.T) {
	ir := mustIR(t, `callback interface Foo { }; [Exposed=Window] interface User { undefined on(Foo cb); };`)
	for file, generate := range map[string]func(*webidl.IR, codegen.Options) error{
		"generated.go": codegen.Generate,
		"bindings.go":  codegen.GenerateBindings,
	} {
		dir := t.TempDir()
		err := generate(ir, codegen.Options{OutputDir: dir, PackageName: "gen"})
		if err == nil || !strings.Contains(err.Error(), `callback interface "Foo" has no operations`) {
			t.Errorf("%s: got error %v, want one that names the callback interface", file, err)
		}
		if _, serr := os.Stat(filepath.Join(dir, file)); serr == nil {
			t.Errorf("%s is written", file)
		}
	}
}

// One that declares an operation is the type it was, and nothing is reported.
func TestCATH126_CallbackInterfaceWithAnOperation(t *testing.T) {
	out, diags := both(t, `callback interface Foo { undefined f(long x); }; [Exposed=Window] interface User { undefined on(Foo cb); };`)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, out, "type Foo interface {")
}
