package codegen_test

// CATH-87: generating from a spec set that is incomplete or inconsistent. A
// definition whose parent is missing, is a definition of another kind, or
// leads back to itself is generated with no parent.

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/webidl"
)

// mergeWithProblems parses and merges src, which must have merge problems:
// they are the point, and the caller generates from the IR anyway.
func mergeWithProblems(t *testing.T, src string, problems int) *webidl.IR {
	t.Helper()
	defs, err := webidl.Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ir, errs := webidl.Merge(defs)
	if len(errs) != problems {
		t.Fatalf("merge errors: got %d, want %d: %v", len(errs), problems, errs)
	}
	return ir
}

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
	out := generateAndBuild(t, mergeWithProblems(t, cath87IDL, 4))
	for _, missing := range []string{"MissingBase", "MissingOptions"} {
		if strings.Contains(out, missing) {
			t.Errorf("generated Go names %s, which nothing defines", missing)
		}
	}
	// A sound link below a broken one is kept, in both layers.
	wantSource(t, out, "type Leaf interface {\n\tOrphan\n", "parent *OrphanBinding\n")
	// The interface whose parent is a dictionary delegates to nothing.
	if strings.Contains(out, "parent *BodyBinding") {
		t.Errorf("Report delegates to a binding for the dictionary Body:\n%s", out)
	}
}

// wantSource fails the test for each fragment the generated source lacks.
func wantSource(t *testing.T, src string, fragments ...string) {
	t.Helper()
	for _, f := range fragments {
		if !strings.Contains(src, f) {
			t.Errorf("generated source lacks %q:\n%s", f, src)
		}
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
	out := generateAndBuild(t, mergeWithProblems(t, cath87CycleIDL, 4))
	// A sound link into the cycle is kept, in both layers.
	wantSource(t, out, "type Leaf interface {\n\tA\n", "parent *ABinding\n")
	// The links round the cycle are gone from the bindings too: two bindings
	// that point at each other compile, so only the text shows it.
	if strings.Contains(out, "parent *BBinding") || strings.Count(out, "parent *ABinding") != 1 {
		t.Errorf("a binding on the cycle still delegates to its parent:\n%s", out)
	}
}
