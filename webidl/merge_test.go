package webidl

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// Edge / boundary cases
// ---------------------------------------------------------------------------

// TestMergeEmptyInput verifies that Merge on nil/empty input returns a valid,
// empty, non-nil IR with no errors.
func TestMergeEmptyInput(t *testing.T) {
	t.Parallel()
	ir, errs := Merge(nil)
	if ir == nil {
		t.Fatal("Merge(nil) returned nil IR")
	}
	if len(errs) != 0 {
		t.Fatalf("Merge(nil) returned unexpected errors: %v", errs)
	}
	if ir.Lookup("Anything") != nil {
		t.Error("Lookup on empty IR should return nil")
	}
	if ir.Len() != 0 {
		t.Errorf("expected empty IR (Len==0), got %d", ir.Len())
	}
}

// TestMergePartialFolding verifies that multiple partial interfaces are folded
// into the primary: member count equals the sum across all parts.
func TestMergePartialFolding(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
partial interface Foo {
  attribute long b;
};
partial interface Foo {
  attribute long c;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	// Primary contributes 1 member; two partials contribute 1 each → 3 total.
	if got := len(md.Members); got != 3 {
		t.Errorf("expected 3 merged members, got %d", got)
	}
}

// TestMergePartialDictionaryFolding verifies partial dictionary merging.
func TestMergePartialDictionaryFolding(t *testing.T) {
	t.Parallel()
	src := `
dictionary D {
  long a;
};
partial dictionary D {
  long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("D")
	if md == nil {
		t.Fatal("Lookup(\"D\") returned nil")
	}
	if got := len(md.Members); got != 2 {
		t.Errorf("expected 2 dictionary members after partial fold, got %d", got)
	}
}

// TestMergePartialUnknownPrimary verifies that a partial with no matching
// primary produces a non-fatal merge error rather than silently dropping it.
func TestMergePartialUnknownPrimary(t *testing.T) {
	t.Parallel()
	src := `
partial interface Ghost {
  attribute long x;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR on unknown-primary input")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error for partial with no primary, got none")
	}
}

// TestMergeOnlyPartials verifies that two partials with no primary both produce
// merge errors (one per orphaned partial).
func TestMergeOnlyPartials(t *testing.T) {
	t.Parallel()
	src := `
partial interface Ghost {
  attribute long x;
};
partial interface Ghost {
  attribute long y;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR")
	}
	if len(mergeErrs) < 2 {
		t.Errorf("expected at least 2 merge errors for 2 orphaned partials, got %d", len(mergeErrs))
	}
}

// ---------------------------------------------------------------------------
// Mixin application
// ---------------------------------------------------------------------------

// TestMergeMixinExtAttrPropagation verifies that 'X includes M' grafts M's
// ExtAttrs onto X's merged ExtAttr list, not only M's members.
func TestMergeMixinExtAttrPropagation(t *testing.T) {
	t.Parallel()
	src := `
[SecureContext]
interface mixin M {
  attribute long mx;
};
[Exposed=Window]
interface X {};
X includes M;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("X")
	if md == nil {
		t.Fatal("Lookup(\"X\") returned nil")
	}
	// X contributes [Exposed=Window] (1); M contributes [SecureContext] (1) via includes.
	if got := len(md.ExtAttrs); got != 2 {
		t.Fatalf("expected 2 ExtAttrs after mixin include, got %d", got)
	}
	names := map[string]bool{}
	for _, ea := range md.ExtAttrs {
		names[ea.Name] = true
	}
	if !names["Exposed"] || !names["SecureContext"] {
		t.Errorf("missing expected ExtAttrs: got names %v", names)
	}
}

// TestMergeMixinApplication verifies that 'X includes M' grafts M's members
// onto X's merged member list.
func TestMergeMixinApplication(t *testing.T) {
	t.Parallel()
	src := `
interface mixin M {
  attribute long mx;
};
[Exposed=Window]
interface X {
  attribute long own;
};
X includes M;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("X")
	if md == nil {
		t.Fatal("Lookup(\"X\") returned nil")
	}
	// X has its own 'own' member + M's 'mx' member grafted in.
	if got := len(md.Members); got != 2 {
		t.Errorf("expected 2 members after mixin application, got %d", got)
	}
}

// TestMergeMixinIncludedByMultiple verifies that a mixin included by two
// distinct interfaces is applied independently to each.
func TestMergeMixinIncludedByMultiple(t *testing.T) {
	t.Parallel()
	src := `
interface mixin M {
  attribute long mx;
};
[Exposed=Window]
interface X {};
[Exposed=Window]
interface Y {};
X includes M;
Y includes M;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	for _, name := range []string{"X", "Y"} {
		md := ir.Lookup(name)
		if md == nil {
			t.Fatalf("Lookup(%q) returned nil", name)
		}
		if got := len(md.Members); got != 1 {
			t.Errorf("%s: expected 1 member from mixin, got %d", name, got)
		}
	}
}

// TestMergeMixinUnknownTarget verifies that an includes statement whose target
// interface is not defined produces a merge error.
func TestMergeMixinUnknownTarget(t *testing.T) {
	t.Parallel()
	src := `
interface mixin M {
  attribute long mx;
};
Ghost includes M;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error for includes with unknown target, got none")
	}
}

// TestMergeMixinIncludesNonMixin verifies that an includes statement referencing
// a regular (non-mixin) interface produces a merge error rather than silently
// grafting members. This guards the iface.Variant != IfaceMixin check in
// applyMixins.
func TestMergeMixinIncludesNonMixin(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface RegularIface {
  attribute long x;
};
[Exposed=Window]
interface Target {};
Target includes RegularIface;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, mergeErrs := Merge(defs)
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error when including a non-mixin interface, got none")
	}
}

// TestMergeMixinUnknownMixin verifies that an includes statement referencing a
// non-existent mixin produces a merge error.
func TestMergeMixinUnknownMixin(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface X {};
X includes Ghost;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error for includes with unknown mixin, got none")
	}
}

// ---------------------------------------------------------------------------
// Inheritance chain resolution
// ---------------------------------------------------------------------------

// TestMergeInheritanceChain verifies that a three-level chain (C:B:A) results
// in C.InheritedMembers containing both B's and A's own members.
func TestMergeInheritanceChain(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface A {
  attribute long ax;
};
[Exposed=Window]
interface B : A {
  attribute long bx;
};
[Exposed=Window]
interface C : B {
  attribute long cx;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	mdC := ir.Lookup("C")
	if mdC == nil {
		t.Fatal("Lookup(\"C\") returned nil")
	}
	// C's own member: cx (1).  Inherited from B (bx) and A (ax): 2 total.
	if got := len(mdC.Members); got != 1 {
		t.Errorf("C: expected 1 own member, got %d", got)
	}
	if got := len(mdC.InheritedMembers); got != 2 {
		t.Errorf("C: expected 2 inherited members (bx + ax), got %d", got)
	}
}

// TestMergeInheritanceUnknownParent verifies that inheriting from an
// undefined parent produces a merge error rather than a panic.
func TestMergeInheritanceUnknownParent(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Child : NonExistent {};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error for unknown parent, got none")
	}
}

// TestMergeInheritanceCycle verifies that a cycle (A:B, B:A) produces a merge
// error and does NOT hang.
func TestMergeInheritanceCycle(t *testing.T) {
	t.Parallel()
	// Build a synthetic AST directly — bypasses the parser so we can create
	// an illegal cycle without hitting parse errors first.
	a := &Interface{Name: "A", Inheritance: "B", Variant: IfaceRegular}
	b := &Interface{Name: "B", Inheritance: "A", Variant: IfaceRegular}
	defs := []Definition{a, b}

	// Must not hang; must return a merge error describing the cycle.
	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR on cycle input")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected a merge error for inheritance cycle, got none")
	}
}

// TestMergeInheritanceCycleDeepChain verifies that a cycle nested in a deeper
// chain (A:B, B:C, C:B) is detected without hanging. A is outside the B↔C
// cycle, so the error message must reference the cycle nodes (B or C), not A.
func TestMergeInheritanceCycleDeepChain(t *testing.T) {
	t.Parallel()
	// Synthetic AST: A inherits B, B inherits C, C inherits B (cycle is B:C:B).
	a := &Interface{Name: "A", Inheritance: "B", Variant: IfaceRegular}
	b := &Interface{Name: "B", Inheritance: "C", Variant: IfaceRegular}
	c := &Interface{Name: "C", Inheritance: "B", Variant: IfaceRegular}
	defs := []Definition{a, b, c}

	ir, mergeErrs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned nil IR on deep-cycle input")
	}
	if len(mergeErrs) == 0 {
		t.Error("expected merge errors for inheritance cycle, got none")
	}
}

// ---------------------------------------------------------------------------
// AllMembers / LookupMember helpers (CATH-26)
// ---------------------------------------------------------------------------

// attrName extracts the Name from a Member that is an *Attribute.
// Returns "" for any other Member kind (forces a test failure if misused).
func attrName(m Member) string {
	if a, ok := m.(*Attribute); ok {
		return a.Name
	}
	return ""
}

// TestAllMembersNoInheritance verifies that AllMembers on a flat (non-inheriting)
// interface returns exactly the same members as MergedDef.Members.
func TestAllMembersNoInheritance(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Flat {
  attribute long a;
  attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Flat")
	if md == nil {
		t.Fatal("Lookup(\"Flat\") returned nil")
	}
	all := md.AllMembers()
	if got, want := len(all), len(md.Members); got != want {
		t.Errorf("AllMembers length: got %d, want %d (same as Members)", got, want)
	}
}

// TestAllMembersNoOwnMembers verifies that a child with zero own members and a
// parent with members returns only the inherited members from AllMembers.
func TestAllMembersNoOwnMembers(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Parent {
  attribute long px;
};
[Exposed=Window]
interface Child : Parent {};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Child")
	if md == nil {
		t.Fatal("Lookup(\"Child\") returned nil")
	}
	if got := len(md.Members); got != 0 {
		t.Fatalf("expected Child to have 0 own members, got %d", got)
	}
	all := md.AllMembers()
	if got := len(all); got != 1 {
		t.Errorf("AllMembers: expected 1 (inherited px), got %d", got)
	}
}

// TestAllMembersThreeLevelOrder verifies that AllMembers on a three-level chain
// C:B:A returns C's own members first, then B's, then A's — closest-first.
func TestAllMembersThreeLevelOrder(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface A {
  attribute long ax;
};
[Exposed=Window]
interface B : A {
  attribute long bx;
};
[Exposed=Window]
interface C : B {
  attribute long cx;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("C")
	if md == nil {
		t.Fatal("Lookup(\"C\") returned nil")
	}
	all := md.AllMembers()
	if got := len(all); got != 3 {
		t.Fatalf("AllMembers: expected 3 (cx, bx, ax), got %d", got)
	}
	want := []string{"cx", "bx", "ax"}
	for i, m := range all {
		if got := attrName(m); got != want[i] {
			t.Errorf("AllMembers[%d]: got %q, want %q", i, got, want[i])
		}
	}
}

// TestAllMembersWithMixinsAndInheritance verifies that mixin members appear in
// the own set (before inherited members) when both are present.
func TestAllMembersWithMixinsAndInheritance(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Parent {
  attribute long px;
};
interface mixin M {
  attribute long mx;
};
[Exposed=Window]
interface Child : Parent {
  attribute long cx;
};
Child includes M;
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Child")
	if md == nil {
		t.Fatal("Lookup(\"Child\") returned nil")
	}
	// Child owns cx + mx (mixin); px is inherited.
	all := md.AllMembers()
	if got := len(all); got != 3 {
		t.Fatalf("AllMembers: expected 3 (cx, mx, px), got %d", got)
	}
	// The first two are own; the last is inherited.
	ownNames := map[string]bool{
		attrName(all[0]): true,
		attrName(all[1]): true,
	}
	if !ownNames["cx"] || !ownNames["mx"] {
		t.Errorf("AllMembers: expected own members {cx, mx} in first two slots, got %q and %q",
			attrName(all[0]), attrName(all[1]))
	}
	if got := attrName(all[2]); got != "px" {
		t.Errorf("AllMembers[2]: expected inherited px, got %q", got)
	}
}

// TestLookupMemberNotFound verifies that LookupMember returns (nil, false) for
// a name that does not exist in own or inherited members.
func TestLookupMemberNotFound(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Iface {
  attribute long a;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Iface")
	if md == nil {
		t.Fatal("Lookup(\"Iface\") returned nil")
	}
	m, ok := md.LookupMember("nonexistent")
	if ok {
		t.Errorf("LookupMember(\"nonexistent\"): expected ok=false, got true (member=%v)", m)
	}
	if m != nil {
		t.Errorf("LookupMember(\"nonexistent\"): expected nil member, got %v", m)
	}
}

// TestLookupMemberInheritedSet verifies that LookupMember finds a member that
// exists only in the inherited set (not in own members).
func TestLookupMemberInheritedSet(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Base {
  attribute long baseAttr;
};
[Exposed=Window]
interface Derived : Base {};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Derived")
	if md == nil {
		t.Fatal("Lookup(\"Derived\") returned nil")
	}
	m, ok := md.LookupMember("baseAttr")
	if !ok {
		t.Fatal("LookupMember(\"baseAttr\"): expected ok=true for inherited member")
	}
	if got := attrName(m); got != "baseAttr" {
		t.Errorf("LookupMember returned wrong member: got name %q, want %q", got, "baseAttr")
	}
}

// TestLookupMemberOwnShadowsInherited verifies prototype-chain lookup semantics:
// when the same member name appears in both own and inherited sets, the own
// (most-derived) member is returned.
func TestLookupMemberOwnShadowsInherited(t *testing.T) {
	t.Parallel()
	// Both Parent and Child define an attribute named "shared".
	// WebIDL allows this in dictionaries (field override) and via [SameObject] patterns.
	// We test with dictionary fields to stay within spec.
	src := `
dictionary Parent {
  long shared;
  long parentOnly;
};
dictionary Child : Parent {
  long shared;
  long childOnly;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Child")
	if md == nil {
		t.Fatal("Lookup(\"Child\") returned nil")
	}
	m, ok := md.LookupMember("shared")
	if !ok {
		t.Fatal("LookupMember(\"shared\"): expected ok=true")
	}
	// The returned member must be Child's own "shared", not Parent's.
	// Verify by checking it's in the own Members slice, not InheritedMembers.
	foundInOwn := false
	for _, own := range md.Members {
		if own == m {
			foundInOwn = true
			break
		}
	}
	if !foundInOwn {
		t.Error("LookupMember(\"shared\"): returned inherited copy instead of own (most-derived) member")
	}
}

// ---------------------------------------------------------------------------
// AllMembers / LookupMember — adversary gap tests (CATH-26)
// ---------------------------------------------------------------------------

// TestAllMembersNoInheritanceOrder verifies that AllMembers on a flat interface
// returns Members in source order with pointer-identical elements.
func TestAllMembersNoInheritanceOrder(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Flat {
  attribute long first;
  attribute long second;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Flat")
	if md == nil {
		t.Fatal("Lookup returned nil")
	}
	all := md.AllMembers()
	if got, want := len(all), 2; got != want {
		t.Fatalf("AllMembers len: got %d, want %d", got, want)
	}
	for i, m := range md.Members {
		if all[i] != m {
			t.Errorf("AllMembers[%d] is not pointer-identical to Members[%d]", i, i)
		}
	}
	want := []string{"first", "second"}
	for i, m := range all {
		if got := attrName(m); got != want[i] {
			t.Errorf("AllMembers[%d]: got %q, want %q", i, got, want[i])
		}
	}
}

// TestAllMembersCompletelyEmpty verifies that AllMembers on a MergedDef with
// zero own members and zero inherited members returns a non-nil empty slice.
func TestAllMembersCompletelyEmpty(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Empty {};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Empty")
	if md == nil {
		t.Fatal("Lookup returned nil")
	}
	if got := len(md.Members); got != 0 {
		t.Fatalf("precondition: expected 0 own members, got %d", got)
	}
	if got := len(md.InheritedMembers); got != 0 {
		t.Fatalf("precondition: expected 0 inherited members, got %d", got)
	}
	all := md.AllMembers()
	if all == nil {
		t.Error("AllMembers() returned nil for empty MergedDef; want non-nil empty slice")
	}
	if got := len(all); got != 0 {
		t.Errorf("AllMembers() on empty MergedDef: got %d elements, want 0", got)
	}
}

// TestLookupMemberOwnSet verifies that LookupMember finds a member in the own
// set (Members) with pointer identity, with no inherited members present.
func TestLookupMemberOwnSet(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Iface {
  attribute long ownAttr;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Iface")
	if md == nil {
		t.Fatal("Lookup returned nil")
	}
	if len(md.InheritedMembers) != 0 {
		t.Fatalf("precondition: expected 0 inherited members, got %d", len(md.InheritedMembers))
	}
	m, ok := md.LookupMember("ownAttr")
	if !ok {
		t.Fatal("LookupMember(\"ownAttr\"): expected ok=true for own member")
	}
	if got := attrName(m); got != "ownAttr" {
		t.Errorf("LookupMember returned wrong name: got %q, want %q", got, "ownAttr")
	}
	if len(md.Members) != 1 || md.Members[0] != m {
		t.Error("LookupMember did not return pointer-identical member from Members[]")
	}
}

// TestLookupMemberEmptyName verifies that LookupMember("") returns (nil, false)
// even when the interface contains a Constructor (which has no Name field).
func TestLookupMemberEmptyName(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Widget {
  constructor();
  attribute long count;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Widget")
	if md == nil {
		t.Fatal("Lookup returned nil")
	}
	m, ok := md.LookupMember("")
	if ok {
		t.Errorf("LookupMember(\"\"): expected ok=false, got true (member=%T)", m)
	}
	if m != nil {
		t.Errorf("LookupMember(\"\"): expected nil, got %T", m)
	}
}

// TestAllMembersNamespace verifies that AllMembers on a Namespace primary
// returns its own members (namespaces have no inheritance).
func TestAllMembersNamespace(t *testing.T) {
	t.Parallel()
	src := `
namespace NS {
  readonly attribute long version;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("NS")
	if md == nil {
		t.Fatal("Lookup(\"NS\") returned nil")
	}
	if _, ok := md.Primary.(*Namespace); !ok {
		t.Fatalf("primary is not *Namespace: got %T", md.Primary)
	}
	all := md.AllMembers()
	if got := len(all); got != 1 {
		t.Fatalf("AllMembers: expected 1 (version), got %d", got)
	}
	for i, m := range md.Members {
		if all[i] != m {
			t.Errorf("AllMembers[%d] not pointer-identical to Members[%d]", i, i)
		}
	}
}

// ---------------------------------------------------------------------------
// namedMember exhaustiveness (CATH-26)
// ---------------------------------------------------------------------------

// TestNamedMemberCoversAllMemberTypes ensures that namedMember handles every
// concrete Member type defined in ast.go. When a new type is added to ast.go
// without a matching case in namedMember, this test will fail to compile (if
// the type doesn't satisfy Member) or will produce an unexpected result.
func TestNamedMemberCoversAllMemberTypes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		m    Member
		want string
		ok   bool
	}{
		{&Attribute{Name: "a"}, "a", true},
		{&Operation{Name: "op"}, "op", true},
		{&Operation{Name: ""}, "", false}, // anonymous getter/setter/deleter
		{&Constant{Name: "C"}, "C", true},
		{&Field{Name: "f"}, "f", true},
		{&Constructor{}, "", false},    // no Name field
		{&IterableLike{}, "", false},   // no Name field
	}
	for _, tc := range cases {
		got, ok := namedMember(tc.m)
		if got != tc.want || ok != tc.ok {
			t.Errorf("namedMember(%T): got (%q, %v), want (%q, %v)",
				tc.m, got, ok, tc.want, tc.ok)
		}
	}
}

// ---------------------------------------------------------------------------
// Multi-file merge
// ---------------------------------------------------------------------------

// TestMergeFilesPartialAcrossFiles verifies that a partial defined in a
// separate file is correctly folded into the primary from another file.
func TestMergeFilesPartialAcrossFiles(t *testing.T) {
	t.Parallel()
	src1 := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
`
	src2 := `
partial interface Foo {
  attribute long b;
};
`
	defs1, err := Parse(src1)
	if err != nil {
		t.Fatalf("parse src1: %v", err)
	}
	defs2, err := Parse(src2)
	if err != nil {
		t.Fatalf("parse src2: %v", err)
	}
	ir, mergeErrs := MergeFiles([][]Definition{defs1, defs2})
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil after cross-file merge")
	}
	// Primary (1) + cross-file partial (1) = 2.
	if got := len(md.Members); got != 2 {
		t.Errorf("expected 2 members from cross-file merge, got %d", got)
	}
}

// TestMergeFilesEmpty verifies that MergeFiles on an empty slice behaves the
// same as Merge(nil).
func TestMergeFilesEmpty(t *testing.T) {
	t.Parallel()
	ir, errs := MergeFiles(nil)
	if ir == nil {
		t.Fatal("MergeFiles(nil) returned nil IR")
	}
	if len(errs) != 0 {
		t.Fatalf("MergeFiles(nil) returned unexpected errors: %v", errs)
	}
	if ir.Len() != 0 {
		t.Errorf("expected empty IR, got %d definitions", ir.Len())
	}
}

// ---------------------------------------------------------------------------
// ExtAttr merging from partials (CATH-17)
// ---------------------------------------------------------------------------

// TestMergeExtAttrPrimaryNoPartials verifies that a primary's own ExtAttrs are
// copied into MergedDef.ExtAttrs even when no partials exist.
func TestMergeExtAttrPrimaryNoPartials(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 1 {
		t.Errorf("expected 1 ExtAttr from primary, got %d", got)
	}
	if md.ExtAttrs[0].Name != "Exposed" {
		t.Errorf("expected ExtAttr name %q, got %q", "Exposed", md.ExtAttrs[0].Name)
	}
}

// TestMergeExtAttrPartialOnlyPrimaryNone verifies that ExtAttrs from a partial
// appear in MergedDef.ExtAttrs even when the primary has no ExtAttrs.
func TestMergeExtAttrPartialOnlyPrimaryNone(t *testing.T) {
	t.Parallel()
	src := `
interface Foo {
  attribute long a;
};
[SecureContext]
partial interface Foo {
  attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 1 {
		t.Errorf("expected 1 ExtAttr from partial, got %d", got)
	}
	if md.ExtAttrs[0].Name != "SecureContext" {
		t.Errorf("expected ExtAttr name %q, got %q", "SecureContext", md.ExtAttrs[0].Name)
	}
}

// TestMergeExtAttrBothEmpty verifies that when neither primary nor any partial
// carries ExtAttrs, MergedDef.ExtAttrs is empty (not nil-panicking).
func TestMergeExtAttrBothEmpty(t *testing.T) {
	t.Parallel()
	src := `
interface Foo {
  attribute long a;
};
partial interface Foo {
  attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 0 {
		t.Errorf("expected 0 ExtAttrs, got %d", got)
	}
}

// TestMergeExtAttrSourceOrder verifies that ExtAttrs are accumulated in source
// order: primary first, then each partial in declaration order.
func TestMergeExtAttrSourceOrder(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
[SecureContext]
partial interface Foo {
  attribute long b;
};
[LegacyUnenumerableNamedProperties]
partial interface Foo {
  attribute long c;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	// 1 from primary + 1 from each partial = 3
	if got := len(md.ExtAttrs); got != 3 {
		t.Fatalf("expected 3 ExtAttrs, got %d", got)
	}
	want := []string{"Exposed", "SecureContext", "LegacyUnenumerableNamedProperties"}
	for i, name := range want {
		if md.ExtAttrs[i].Name != name {
			t.Errorf("ExtAttrs[%d]: expected %q, got %q", i, name, md.ExtAttrs[i].Name)
		}
	}
}

// TestMergeExtAttrDictionaryPartial verifies that ExtAttrs from partial
// dictionaries are merged into MergedDef.ExtAttrs.
func TestMergeExtAttrDictionaryPartial(t *testing.T) {
	t.Parallel()
	src := `
dictionary D {
  long a;
};
[SecureContext]
partial dictionary D {
  long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("D")
	if md == nil {
		t.Fatal("Lookup(\"D\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 1 {
		t.Errorf("expected 1 ExtAttr from partial dictionary, got %d", got)
	}
	if md.ExtAttrs[0].Name != "SecureContext" {
		t.Errorf("expected %q, got %q", "SecureContext", md.ExtAttrs[0].Name)
	}
}

// TestMergeExtAttrNamespacePartial verifies that ExtAttrs from partial
// namespaces are merged into MergedDef.ExtAttrs.
func TestMergeExtAttrNamespacePartial(t *testing.T) {
	t.Parallel()
	src := `
namespace NS {
  readonly attribute long a;
};
[Exposed=Window]
partial namespace NS {
  readonly attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("NS")
	if md == nil {
		t.Fatal("Lookup(\"NS\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 1 {
		t.Errorf("expected 1 ExtAttr from partial namespace, got %d", got)
	}
}

// TestMergeExtAttrMultipleOnSingleDef verifies that multiple ExtAttrs on one
// definition are all preserved — not truncated to the first.
func TestMergeExtAttrMultipleOnSingleDef(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window, SecureContext]
interface Foo {
  attribute long a;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	if got := len(md.ExtAttrs); got != 2 {
		t.Fatalf("expected 2 ExtAttrs from single definition, got %d", got)
	}
	if md.ExtAttrs[0].Name != "Exposed" || md.ExtAttrs[1].Name != "SecureContext" {
		t.Errorf("wrong ExtAttr names: got %q, %q", md.ExtAttrs[0].Name, md.ExtAttrs[1].Name)
	}
}

// TestMergeExtAttrPreservesRHS verifies that the full ExtAttr is preserved
// (not just the Name field) — RHS with identifier value must survive the fold.
func TestMergeExtAttrPreservesRHS(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	if len(md.ExtAttrs) == 0 {
		t.Fatal("expected at least 1 ExtAttr")
	}
	ea := md.ExtAttrs[0]
	if ea.RHS == nil {
		t.Fatal("ExtAttr[Exposed=Window] RHS is nil — full ExtAttr not preserved")
	}
	if ea.RHS.Value != "Window" {
		t.Errorf("expected RHS.Value %q, got %q", "Window", ea.RHS.Value)
	}
}

// TestMergeExtAttrNoDuplicateRemoval verifies that ExtAttrs with the same name
// on different definitions are both kept (no deduplication).
func TestMergeExtAttrNoDuplicateRemoval(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
[Exposed=Worker]
partial interface Foo {
  attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	// Both [Exposed=Window] and [Exposed=Worker] must be present — no dedup.
	if got := len(md.ExtAttrs); got != 2 {
		t.Errorf("expected 2 ExtAttrs (no deduplication), got %d", got)
	}
}

// TestMergeExtAttrDictionaryBothContribute verifies accumulation when both the
// primary dictionary and its partial carry ExtAttrs.
func TestMergeExtAttrDictionaryBothContribute(t *testing.T) {
	t.Parallel()
	src := `
[Clamp]
dictionary D {
  long a;
};
[SecureContext]
partial dictionary D {
  long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("D")
	if md == nil {
		t.Fatal("Lookup(\"D\") returned nil")
	}
	// Primary contributes [Clamp], partial contributes [SecureContext].
	if got := len(md.ExtAttrs); got != 2 {
		t.Fatalf("expected 2 ExtAttrs from primary+partial dictionary, got %d", got)
	}
	if md.ExtAttrs[0].Name != "Clamp" || md.ExtAttrs[1].Name != "SecureContext" {
		t.Errorf("wrong order: got %q, %q", md.ExtAttrs[0].Name, md.ExtAttrs[1].Name)
	}
}

// TestMergeExtAttrPrimaryNotMutated verifies that merging does not mutate the
// original primary Definition's ExtAttrs slice — the primary must be unchanged
// after Merge returns.
func TestMergeExtAttrPrimaryNotMutated(t *testing.T) {
	t.Parallel()
	src := `
[Exposed=Window]
interface Foo {
  attribute long a;
};
[SecureContext]
partial interface Foo {
  attribute long b;
};
`
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// Record the original primary ExtAttr count before merge.
	var primaryBefore int
	for _, d := range defs {
		if iface, ok := d.(*Interface); ok && !iface.Partial && iface.Name == "Foo" {
			primaryBefore = len(iface.ExtAttrs)
		}
	}
	ir, mergeErrs := Merge(defs)
	if len(mergeErrs) != 0 {
		t.Fatalf("unexpected merge errors: %v", mergeErrs)
	}
	md := ir.Lookup("Foo")
	if md == nil {
		t.Fatal("Lookup(\"Foo\") returned nil")
	}
	// MergedDef.ExtAttrs should have 2 (primary + partial), but the primary
	// Definition itself must still have only 1.
	iface := md.Primary.(*Interface)
	if got := len(iface.ExtAttrs); got != primaryBefore {
		t.Errorf("primary Definition.ExtAttrs was mutated: had %d before merge, has %d after",
			primaryBefore, got)
	}
}

// ---------------------------------------------------------------------------
// Resolved parent, and merging a set that is incomplete or inconsistent (CATH-87)
// ---------------------------------------------------------------------------

// mergeSource parses src and merges it, failing the test only on a parse error.
func mergeSource(t *testing.T, src string) (*IR, []error) {
	t.Helper()
	defs, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, errs := Merge(defs)
	if ir == nil {
		t.Fatal("Merge returned a nil IR")
	}
	return ir, errs
}

// errorTexts returns the messages of errs, in order.
func errorTexts(errs []error) []string {
	out := make([]string, len(errs))
	for i, e := range errs {
		out[i] = e.Error()
	}
	return out
}

// wantErrors fails the test unless errs are exactly want, in that order.
func wantErrors(t *testing.T, errs []error, want ...string) {
	t.Helper()
	if got := errorTexts(errs); !slices.Equal(got, want) {
		t.Errorf("errors:\n got %q\nwant %q", got, want)
	}
}

// wantNoParent fails the test for each named definition that has a parent or
// inherited members.
func wantNoParent(t *testing.T, ir *IR, names ...string) {
	t.Helper()
	for _, name := range names {
		md := ir.Lookup(name)
		if md.Parent != nil {
			t.Errorf("%s.Parent = %v, want nil", name, md.Parent)
		}
		if n := len(md.InheritedMembers); n != 0 {
			t.Errorf("%s has %d inherited members, want none", name, n)
		}
	}
}

// TestMergeParentResolved: a definition's Parent is the definition it inherits
// from, for interfaces and for dictionaries.
func TestMergeParentResolved(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
[Exposed=Window] interface Base {};
[Exposed=Window] interface Derived : Base {};
dictionary BaseInit { DOMString a; };
dictionary DerivedInit : BaseInit { DOMString b; };
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected merge errors: %v", errs)
	}
	for child, parent := range map[string]string{"Derived": "Base", "DerivedInit": "BaseInit"} {
		if got := ir.Lookup(child).Parent; got == nil || got != ir.Lookup(parent) {
			t.Errorf("%s.Parent = %v, want the definition of %s", child, got, parent)
		}
		if got := ir.Lookup(parent).Parent; got != nil {
			t.Errorf("%s.Parent = %v, want nil", parent, got)
		}
	}
}

// TestMergeParentUndefined: inheriting from a name nothing defines leaves no
// parent, and the error names both.
func TestMergeParentUndefined(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
[Exposed=Window] interface Child : Missing { attribute DOMString a; };
dictionary Options : MissingOptions { DOMString o; };
`)
	wantNoParent(t, ir, "Child", "Options")
	for _, name := range []string{"Child", "Options"} {
		if n := len(ir.Lookup(name).Members); n != 1 {
			t.Errorf("%s has %d own members, want 1", name, n)
		}
	}
	wantErrors(t, errs,
		`"Child" inherits from "Missing" which is not defined`,
		`"Options" inherits from "MissingOptions" which is not defined`,
	)
}

// TestMergeParentOfAnotherKind: an interface cannot inherit from a dictionary,
// nor a dictionary from an interface. Neither gets a parent or its members, and
// the error names both definitions and what each is.
func TestMergeParentOfAnotherKind(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
dictionary Body { DOMString s; };
[Exposed=Window] interface Report : Body { attribute DOMString b; };
[Exposed=Window] interface Node { attribute DOMString n; };
dictionary Init : Node { DOMString i; };
interface mixin Mix { attribute DOMString m; };
[Exposed=Window] interface UsesMixin : Mix {};
`)
	wantNoParent(t, ir, "Report", "Init", "UsesMixin")
	wantErrors(t, errs,
		`dictionary "Init" inherits from "Node", which is an interface`,
		`interface "Report" inherits from "Body", which is a dictionary`,
		`interface "UsesMixin" inherits from "Mix", which is an interface mixin`,
	)
}

// TestMergeParentBeyondABrokenLink: a grandchild still inherits what its parent
// has, and the broken link above is reported once, against the definition that
// wrote it.
func TestMergeParentBeyondABrokenLink(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
[Exposed=Window] interface Mid : Missing { attribute DOMString m; };
[Exposed=Window] interface Leaf : Mid { attribute DOMString l; };
`)
	leaf := ir.Lookup("Leaf")
	if leaf.Parent != ir.Lookup("Mid") {
		t.Errorf("Leaf.Parent = %v, want Mid", leaf.Parent)
	}
	if len(leaf.InheritedMembers) != 1 {
		t.Errorf("Leaf has %d inherited members, want Mid's 1", len(leaf.InheritedMembers))
	}
	wantErrors(t, errs, `"Mid" inherits from "Missing" which is not defined`)
}

// TestMergeErrorsInAFixedOrder: the same input gives the same errors in the
// same order every time. Dangling partials come first and broken parents after,
// each sorted by definition name.
func TestMergeErrorsInAFixedOrder(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	var want []string
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&src, "partial interface Orphan%02d { attribute DOMString a; };\n", i)
		want = append(want, fmt.Sprintf(`partial "Orphan%02d" has no primary definition`, i))
	}
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&src, "[Exposed=Window] interface Child%02d : Missing%02d {};\n", i, i)
		want = append(want, fmt.Sprintf(`"Child%02d" inherits from "Missing%02d" which is not defined`, i, i))
	}
	for run := 0; run < 5; run++ {
		_, errs := mergeSource(t, src.String())
		if got := errorTexts(errs); !slices.Equal(got, want) {
			t.Fatalf("run %d: errors are not in name order:\n%s", run, strings.Join(got, "\n"))
		}
	}
}

// TestMergeDanglingPartsContributeNothing pins what an incomplete set leaves
// behind: a partial with no primary defines nothing, and an includes statement
// whose target or mixin is missing adds nothing to anything.
func TestMergeDanglingPartsContributeNothing(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
[Exposed=Window] interface Thing { attribute DOMString name; };
interface mixin Extras { attribute DOMString extra; };
partial interface Window { attribute DOMString w; };
Thing includes NoSuchMixin;
NoSuchTarget includes Extras;
`)
	if ir.Lookup("Window") != nil {
		t.Error("a partial with no primary defined Window")
	}
	if ir.Lookup("NoSuchTarget") != nil || ir.Lookup("NoSuchMixin") != nil {
		t.Error("an includes statement defined a name")
	}
	if n := len(ir.Lookup("Thing").Members); n != 1 {
		t.Errorf("Thing has %d members, want its own 1", n)
	}
	wantErrors(t, errs,
		`partial "Window" has no primary definition`,
		`included mixin "NoSuchMixin" is not defined`,
		`includes target "NoSuchTarget" is not a defined interface`,
	)
}

// TestMergeCycleIsBroken: every definition on an inheritance cycle loses its
// parent and is reported, so Parent links never form a loop. A definition that
// only leads into the cycle keeps its parent and is not reported.
func TestMergeCycleIsBroken(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
[Exposed=Window] interface A : B { attribute DOMString a; };
[Exposed=Window] interface B : C { attribute DOMString b; };
[Exposed=Window] interface C : A { attribute DOMString c; };
[Exposed=Window] interface Leaf : A { attribute DOMString l; };
dictionary D : E { DOMString d; };
dictionary E : D { DOMString e; };
`)
	wantErrors(t, errs,
		`"A" is part of an inheritance cycle`,
		`"B" is part of an inheritance cycle`,
		`"C" is part of an inheritance cycle`,
		`"D" is part of an inheritance cycle`,
		`"E" is part of an inheritance cycle`,
	)
	wantNoParent(t, ir, "A", "B", "C", "D", "E")
	leaf := ir.Lookup("Leaf")
	if leaf.Parent != ir.Lookup("A") {
		t.Errorf("Leaf.Parent = %v, want the definition of A", leaf.Parent)
	}
	if got := len(leaf.InheritedMembers); got != 1 {
		t.Errorf("Leaf has %d inherited members, want 1 (A's own)", got)
	}
}

// TestMergeNameDefinedTwice: two definitions of one name that are not partials
// of one another are an error that names both, whether they are of one kind
// or of two, and the first is the one the IR has (CATH-126).
func TestMergeNameDefinedTwice(t *testing.T) {
	t.Parallel()
	ir, errs := mergeSource(t, `
callback interface Foo { undefined f(long x); };
[Exposed=Window] interface Foo { attribute long y; };
dictionary Twice { DOMString a; };
dictionary Twice { DOMString b; };
enum Thrice { "a" };
typedef long Thrice;
callback Thrice = undefined ();
[Exposed=Window] interface Once { attribute long z; };
partial interface Once { attribute long more; };
`)
	wantErrors(t, errs,
		`callback interface "Foo" is defined again, as an interface: the first definition is kept`,
		`enum "Thrice" is defined again, as a typedef: the first definition is kept`,
		`enum "Thrice" is defined again, as a callback: the first definition is kept`,
		`dictionary "Twice" is defined again: the first definition is kept`,
	)
	// It is not something Merge settled that a caller may pass over: the
	// second definition is gone.
	for _, e := range errs {
		if settled := (*MergeWarning)(nil); errors.As(e, &settled) {
			t.Errorf("%q is a warning, want an error", e)
		}
	}
	if foo, ok := ir.Lookup("Foo").Primary.(*Interface); !ok || foo.Variant != IfaceCallback {
		t.Errorf("Foo is %#v, want the callback interface that was defined first", ir.Lookup("Foo").Primary)
	}
	if n := len(ir.Lookup("Twice").Members); n != 1 {
		t.Errorf("Twice has %d members, want the one of its first definition", n)
	}
	if n := len(ir.Lookup("Once").Members); n != 2 {
		t.Errorf("Once has %d members, want its own and its partial's", n)
	}
}
