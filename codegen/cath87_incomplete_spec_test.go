package codegen_test

// CATH-87: generating from a spec set that is incomplete or inconsistent. A
// definition whose parent is missing, or is a definition of another kind, is
// generated with no parent.

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

// cath87IDL has four broken parents: two that nothing defines, an interface
// inheriting from a dictionary, and a dictionary inheriting from an interface.
const cath87IDL = `
[Exposed=Window] interface Orphan : MissingBase { attribute DOMString a; };
dictionary Options : MissingOptions { DOMString o; };

dictionary Body { DOMString s; };
[Exposed=Window] interface Report : Body { attribute DOMString b; };
dictionary Init : Orphan { DOMString i; };

[Exposed=Window] interface Leaf : Orphan { attribute DOMString l; };
`

func TestCATH87_BrokenParentsGenerateAndCompile(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping compile")
	}
	defs, err := webidl.Parse(cath87IDL)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// The merge problems are the point: generate from the IR anyway.
	ir, errs := webidl.Merge(defs)
	if len(errs) != 4 {
		t.Fatalf("merge errors: got %d, want 4: %v", len(errs), errs)
	}

	dir := t.TempDir()
	opts := codegen.Options{OutputDir: dir, PackageName: "gen"}
	if err := codegen.Generate(ir, opts); err != nil {
		t.Fatalf("Generate (layer-1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, opts); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}

	out := readDir(t, dir)
	for _, missing := range []string{"MissingBase", "MissingOptions"} {
		if strings.Contains(out, missing) {
			t.Errorf("generated Go names %s, which nothing defines", missing)
		}
	}
	// A sound link below a broken one is kept.
	if !strings.Contains(out, "LeafBinding") || !strings.Contains(out, "*OrphanBinding") {
		t.Errorf("Leaf should still delegate to its parent Orphan")
	}

	writeTempModule(t, dir)
	if out, err := tempModuleCmd(goBin, dir, "build", "./...").CombinedOutput(); err != nil {
		t.Fatalf("generated output does not compile:\n%s", out)
	}
}

// cath87CycleIDL has an interface cycle, a dictionary cycle, and an interface
// that inherits from a member of the cycle.
const cath87CycleIDL = `
[Exposed=Window] interface A : B { attribute DOMString a; };
[Exposed=Window] interface B : A { attribute DOMString b; };
[Exposed=Window] interface Leaf : A { attribute DOMString l; };
dictionary D : E { DOMString d; };
dictionary E : D { DOMString e; };
`

// A cycle embedded as written would be an invalid recursive Go type.
func TestCATH87_InheritanceCycleGeneratesAndCompiles(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping compile")
	}
	defs, err := webidl.Parse(cath87CycleIDL)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ir, errs := webidl.Merge(defs)
	if len(errs) == 0 {
		t.Fatal("Merge reported no cycle")
	}

	dir := t.TempDir()
	opts := codegen.Options{OutputDir: dir, PackageName: "gen"}
	if err := codegen.Generate(ir, opts); err != nil {
		t.Fatalf("Generate (layer-1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, opts); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	writeTempModule(t, dir)
	if out, err := tempModuleCmd(goBin, dir, "build", "./...").CombinedOutput(); err != nil {
		t.Fatalf("generated output does not compile:\n%s", out)
	}
}
