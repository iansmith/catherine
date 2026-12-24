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
	// A sound link below a broken one is kept, in both layers: the Go
	// interface embeds its parent's, and the list of bindings says what the
	// interface inherits from. A broken one is in neither.
	wantSource(t, out, "type Leaf interface {\n\tOrphan\n",
		`{Name: "Leaf", Parent: "Orphan", Globals: `,
		`{Name: "Orphan", Globals: `,
		`{Name: "Report", Globals: `,
	)
}

// The same where the objects have indexed properties, and so a type that
// answers for them, with the getter of an ancestor where the interface
// inherits one (CATH-178; it sent what it did not know to its parent's type):
// a sound link is kept there, and one to a dictionary would name a type that
// does not exist, which the compile proves is gone.
func TestCATH87_BrokenParentsOfIndexedInterfaces(t *testing.T) {
	const indexed = ` getter DOMString (unsigned long index); `
	idl := strings.NewReplacer("attribute DOMString a;", "attribute DOMString a;"+indexed, "attribute DOMString b;", "attribute DOMString b;"+indexed).Replace(cath87IDL)
	out := generateAndBuild(t, mergeWithProblems(t, idl, 4))
	wantSource(t, out, "Orphan(impl).Index(i)", "type ReportBinding struct {", "type OrphanBinding struct {")
	if n := strings.Count(out, "(impl).Index(i)"); n != 1 {
		t.Errorf("%d bindings have an ancestor's getter, want Leaf's alone:\n%s", n, out)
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
	wantSource(t, out, "type Leaf interface {\n\tA\n", `{Name: "Leaf", Parent: "A", Globals: `)
	// The links round the cycle are gone from the bindings too: a list whose
	// entries inherit from each other compiles, so only the text shows it.
	if strings.Contains(out, `Parent: "B"`) || strings.Count(out, `Parent: "A"`) != 1 {
		t.Errorf("an interface on the cycle still inherits from its parent:\n%s", out)
	}

	// And from the types of interfaces whose objects have indexed properties:
	// one on the cycle has nothing of the other's.
	indexed := strings.NewReplacer("attribute DOMString a;", "attribute DOMString a; getter DOMString (unsigned long index);",
		"attribute DOMString b;", "attribute DOMString b; getter DOMString (unsigned long index);").Replace(cath87CycleIDL)
	out = generateAndBuild(t, mergeWithProblems(t, indexed, 4))
	wantSource(t, out, "A(impl).Index(i)")
	if strings.Contains(out, "B(impl).") || strings.Count(out, "A(impl).Index(i)") != 1 {
		t.Errorf("a binding on the cycle still has its parent's getter:\n%s", out)
	}
}
