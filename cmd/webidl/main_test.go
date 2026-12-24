package main

// CATH-79 Phase 0: red tests — the `webidl codegen` CLI must be able to emit the
// goja bindings (layer-2), not just the layer-1 interfaces, via a -bindings flag,
// with -rt threading the runtime import path through to Options.RuntimeImportPath.
//
// Black-box: these exec the real CLI (`go run .`) exactly as a user would. They
// fail on current code because -bindings / -rt are undefined flags, so the CLI
// exits non-zero and writes no bindings.go.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const cath79ThingIDL = `[Exposed=Window]
interface Thing {
  constructor(DOMString name);
  attribute DOMString name;
  boolean check(DOMString x);
};
`

// runCLI execs the CLI (`go run .` in this package dir) with the given args and
// returns combined output + the process error (non-nil on non-zero exit).
func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found; skipping CLI exec")
	}
	cmd := exec.Command("go", append([]string{"run", "."}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// writeIDL drops the fixture into a temp dir and returns (dir, idlPath). The dir
// doubles as the -o output dir (Generate requires it to already exist).
func writeIDL(t *testing.T, idl string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "thing.idl")
	if err := os.WriteFile(p, []byte(idl), 0o644); err != nil {
		t.Fatalf("write idl: %v", err)
	}
	return dir, p
}

// TestCodegenCLI_Default_NoBindings is a regression guard: without -bindings the
// CLI still writes only layer-1 generated.go — no bindings.go, no behavior change.
func TestCodegenCLI_Default_NoBindings(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	out, err := runCLI(t, "codegen", "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("CLI codegen (default) failed: %v\n%s", err, out)
	}
	if _, rerr := os.ReadFile(filepath.Join(dir, "generated.go")); rerr != nil {
		t.Fatalf("layer-1 generated.go must be written: %v", rerr)
	}
	if _, rerr := os.ReadFile(filepath.Join(dir, "bindings.go")); rerr == nil {
		t.Fatalf("default (no -bindings) must NOT write bindings.go")
	}
}

// TestCodegenCLI_Bindings_EmitsBindingsFile asserts `-bindings` makes the CLI
// also emit bindings.go with the function that defines the interface and a
// Register entrypoint.
func TestCodegenCLI_Bindings_EmitsBindingsFile(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	out, err := runCLI(t, "codegen", "-bindings", "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("CLI codegen -bindings failed: %v\n%s", err, out)
	}
	b, rerr := os.ReadFile(filepath.Join(dir, "bindings.go"))
	if rerr != nil {
		t.Fatalf("bindings.go was not written: %v\noutput:\n%s", rerr, out)
	}
	src := string(b)
	if !strings.Contains(src, "func thingInterface(") {
		t.Fatalf("bindings.go missing the generated thingInterface:\n%s", src)
	}
	if !strings.Contains(src, "func Register(") {
		t.Fatalf("bindings.go missing Register entrypoint:\n%s", src)
	}
}

// TestCodegenCLI_Bindings_RuntimeImportPath asserts `-rt` threads through to
// Options.RuntimeImportPath, changing the runtime import the bindings reference.
func TestCodegenCLI_Bindings_RuntimeImportPath(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	const rtPath = "example.com/custom/shim"
	out, err := runCLI(t, "codegen", "-bindings", "-rt", rtPath, "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("CLI codegen -bindings -rt failed: %v\n%s", err, out)
	}
	b, rerr := os.ReadFile(filepath.Join(dir, "bindings.go"))
	if rerr != nil {
		t.Fatalf("bindings.go was not written: %v\noutput:\n%s", rerr, out)
	}
	if !strings.Contains(string(b), rtPath) {
		t.Fatalf("-rt %q not threaded into bindings.go runtime import:\n%s", rtPath, b)
	}
}

// TestCodegenCLI_Bindings_ExposedFilters asserts `-exposed` threads to
// Options.ExposureGlobal: a Window-only interface built with -exposed Worker is
// not exposed, so no thingInterface is emitted.
func TestCodegenCLI_Bindings_ExposedFilters(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	out, err := runCLI(t, "codegen", "-bindings", "-exposed", "Worker", "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("CLI codegen -bindings -exposed failed: %v\n%s", err, out)
	}
	// bindings.go may or may not be written when nothing is exposed; either way
	// it must NOT contain a binding for the Window-only Thing.
	if b, rerr := os.ReadFile(filepath.Join(dir, "bindings.go")); rerr == nil {
		if strings.Contains(string(b), "thingInterface") {
			t.Fatalf("-exposed Worker must exclude the Window-only Thing, but thingInterface was emitted:\n%s", b)
		}
	}
}

// TestCodegenCLI_ExposedWithoutBindings_WarnsNotErrors asserts the binding-only
// flags are tolerated (warn, don't error) when -bindings is absent: layer-1 is
// still generated and the CLI exits 0.
func TestCodegenCLI_ExposedWithoutBindings_WarnsNotErrors(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	out, err := runCLI(t, "codegen", "-exposed", "Worker", "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("-exposed without -bindings must warn, not error: %v\n%s", err, out)
	}
	if _, rerr := os.ReadFile(filepath.Join(dir, "generated.go")); rerr != nil {
		t.Fatalf("layer-1 generated.go must still be written: %v\noutput:\n%s", rerr, out)
	}
}

// --- CATH-87: a spec set that is incomplete -----------------------------------

// cath87DanglingIDL is a file that is fine on its own terms but adds to an
// interface another file would define, as dom.idl does to Window.
const cath87DanglingIDL = `[Exposed=Window]
interface Thing {
  attribute DOMString name;
};
partial interface Window {
  attribute DOMString extra;
};
`

const cath87DanglingProblem = `partial "Window" has no primary definition`

// TestCodegenCLI_MergeProblemIsAWarning: a merge problem is printed as a
// warning and generation goes on.
func TestCodegenCLI_MergeProblemIsAWarning(t *testing.T) {
	dir, idl := writeIDL(t, cath87DanglingIDL)
	out, err := runCLI(t, "codegen", "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("codegen over an incomplete set must succeed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "warning: "+cath87DanglingProblem) {
		t.Errorf("output does not warn about the dangling partial:\n%s", out)
	}
	src, rerr := os.ReadFile(filepath.Join(dir, "generated.go"))
	if rerr != nil {
		t.Fatalf("generated.go must be written: %v", rerr)
	}
	if !strings.Contains(string(src), "type Thing interface") {
		t.Errorf("generated.go does not declare Thing:\n%s", src)
	}
}

// TestCodegenCLI_StrictRefusesMergeProblems: with -strict a merge problem is
// printed, nothing is written, and the command fails.
func TestCodegenCLI_StrictRefusesMergeProblems(t *testing.T) {
	dir, idl := writeIDL(t, cath87DanglingIDL)
	out, err := runCLI(t, "codegen", "-strict", "-pkg", "gen", "-o", dir, idl)
	if err == nil {
		t.Fatalf("codegen -strict over an incomplete set must fail:\n%s", out)
	}
	if !strings.Contains(out, "merge: "+cath87DanglingProblem) || strings.Contains(out, "warning: ") {
		t.Errorf("output does not report the problem as a merge failure:\n%s", out)
	}
	if _, rerr := os.Stat(filepath.Join(dir, "generated.go")); rerr == nil {
		t.Errorf("-strict must not write generated.go")
	}
}

// TestCodegenCLI_StrictRefusesANameDefinedTwice: one name defined as two kinds
// of thing is a merge problem, not something to generate half of (CATH-126).
func TestCodegenCLI_StrictRefusesANameDefinedTwice(t *testing.T) {
	const idl = `callback interface Foo { undefined f(long x); };
[Exposed=Window] interface Foo { attribute long y; };
`
	const problem = `callback interface "Foo" is defined again, as an interface: the first definition is kept`
	dir, path := writeIDL(t, idl)
	out, err := runCLI(t, "codegen", "-strict", "-pkg", "gen", "-o", dir, path)
	if err == nil {
		t.Fatalf("codegen -strict over a name defined twice must fail:\n%s", out)
	}
	if !strings.Contains(out, "merge: "+problem) {
		t.Errorf("output does not report the second definition as a merge failure:\n%s", out)
	}
	if _, rerr := os.Stat(filepath.Join(dir, "generated.go")); rerr == nil {
		t.Errorf("-strict must not write generated.go")
	}
	// Without -strict it is said, and what the first definition gives is written.
	out, err = runCLI(t, "codegen", "-pkg", "gen", "-o", dir, path)
	if err != nil {
		t.Fatalf("codegen over a name defined twice must succeed without -strict: %v\n%s", err, out)
	}
	if !strings.Contains(out, "warning: "+problem) {
		t.Errorf("output does not warn about the second definition:\n%s", out)
	}
	src, rerr := os.ReadFile(filepath.Join(dir, "generated.go"))
	if rerr != nil {
		t.Fatalf("generated.go is not written without -strict: %v", rerr)
	}
	if !strings.Contains(string(src), "type Foo interface {\n\tF(X int32)\n}") || strings.Contains(string(src), "YAttr") {
		t.Errorf("generated.go is not what the first definition gives:\n%s", src)
	}
}

// TestCodegenCLI_StrictAcceptsACleanSet: -strict changes nothing for a set
// with no merge problems.
func TestCodegenCLI_StrictAcceptsACleanSet(t *testing.T) {
	dir, idl := writeIDL(t, cath79ThingIDL)
	if out, err := runCLI(t, "codegen", "-strict", "-pkg", "gen", "-o", dir, idl); err != nil {
		t.Fatalf("codegen -strict over a clean set failed: %v\n%s", err, out)
	}
	if _, rerr := os.Stat(filepath.Join(dir, "generated.go")); rerr != nil {
		t.Fatalf("generated.go must be written: %v", rerr)
	}
}

// cath88HiddenParentIDL makes the binding generator, and only it, warn: Child
// is exposed where its parent is not.
const cath88HiddenParentIDL = `
[Exposed=Worker] interface Base {};
[Exposed=Window] interface Child : Base {};
`

// TestCodegenCLI_BindingWarningsArePrinted: a warning the binding generator
// raises reaches the user, as the layer-1 generator's warnings do.
func TestCodegenCLI_BindingWarningsArePrinted(t *testing.T) {
	dir, idl := writeIDL(t, cath88HiddenParentIDL)
	out, err := runCLI(t, "codegen", "-pkg", "gen", "-o", dir, "-bindings", idl)
	if err != nil {
		t.Fatalf("codegen -bindings failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, `parent "Base" is not exposed to "Window"`) {
		t.Errorf("the binding generator's warning was not printed:\n%s", out)
	}
}

// TestCodegenCLI_AMemberDeclaredAgainIsAWarning: a member declared again is
// something Merge settles and warns about. It is not a problem with the set, so
// it is printed as a warning with -strict as without, and the command
// generates.
func TestCodegenCLI_AMemberDeclaredAgainIsAWarning(t *testing.T) {
	for _, strict := range []string{"-strict", "-strict=false"} {
		testMemberDeclaredAgain(t, strict)
	}
}

func testMemberDeclaredAgain(t *testing.T, strict string) {
	dir, idl := writeIDL(t, `
[Exposed=Window] interface Thing { readonly attribute long x; };
partial interface Thing { readonly attribute double x; };`)
	out, err := runCLI(t, "codegen", strict, "-pkg", "gen", "-o", dir, idl)
	if err != nil {
		t.Fatalf("codegen %s must accept a member declared again: %v\n%s", strict, err, out)
	}
	if n := strings.Count(out, `warning: interface "Thing": attribute "x" is declared again`); n != 1 || strings.Contains(out, "merge: ") {
		t.Errorf("%s: want the replacement reported once, as a warning:\n%s", strict, out)
	}
	src, rerr := os.ReadFile(filepath.Join(dir, "generated.go"))
	if rerr != nil {
		t.Fatalf("generated.go must be written: %v", rerr)
	}
	if !strings.Contains(string(src), "XAttr() float64") {
		t.Errorf("the getter does not have the later declaration's type:\n%s", src)
	}
}
