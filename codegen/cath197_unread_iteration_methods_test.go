package codegen_test

import "testing"

// CATH-197: layer 1 does not ask the engine for iteration methods that no
// binding calls.

// A value iterable's entries, forEach, keys and values are Array.prototype's,
// which read length and the indices: the engine is asked for those alone.
func TestCATH197_AValueIterableAsksForNothing(t *testing.T) {
	t.Parallel()
	const idl = `[Exposed=Window] interface List {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  iterable<DOMString>;
};`
	layer1, diags := both(t, idl)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	wantSource(t, layer1, "LengthAttr() uint32", "Index(I uint32) string")
	wantCounts(t, layer1, map[string]int{"Entries(": 0, "ForEach(": 0, "Keys(": 0, "Values(": 0, "iter.": 0})
	src, _ := bindingsOf(t, idl)
	wantSource(t, definition(t, src, "List"), `i.ArrayIteration("values", "keys", "entries", "forEach")`)
}

// A member of the engine's Go name is no reason for the prototype to be
// without an iteration method: there is none of the iterable's to clash with.
func TestCATH197_AValueIterableClashesInJavaScriptAlone(t *testing.T) {
	t.Parallel()
	const idl = `[Exposed=Window] interface List {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  undefined Values();
  iterable<DOMString>;
};`
	_, diags := both(t, idl)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	src, _ := bindingsOf(t, idl)
	wantSource(t, definition(t, src, "List"), `i.ArrayIteration("values", "keys", "entries", "forEach")`)
}

// keys of a setlike is the function values is, so the engine is asked for its
// Keys only where the setlike's values is not on the prototype: a member the
// interface declares has the name.
func TestCATH197_ASetlikesKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, member string
		keys         int
	}{
		{"no member called values", "", 0},
		{"a static one, which is not on the prototype", "static undefined values();", 0},
		{"an operation", "undefined values();", 1},
		{"overloads", "undefined values(DOMString a); undefined values(DOMString a, long b);", 1},
		{"an attribute", "attribute long values;", 1},
		{"a constant, which gives way to the setlike's", "const long values = 1;", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			idl := `[Exposed=Window] interface S { ` + tc.member + ` setlike<DOMString>; };`
			layer1, _ := both(t, idl)
			wantCounts(t, layer1, map[string]int{"Keys() iter.Seq[string]": tc.keys})
			src, _ := bindingsOf(t, idl)
			def := definition(t, src, "S")
			wantCounts(t, def, map[string]int{"impl.Keys()": tc.keys, `i.SameAs("keys", "values")`: 1 - tc.keys})
			generateAndBuild(t, mustIR(t, idl))
		})
	}
}

// Where it is a Go name that keeps the setlike's values from the prototype,
// there is nothing for keys to be, and it says so.
func TestCATH197_ASetlikesKeysWithNothingToRead(t *testing.T) {
	t.Parallel()
	const idl = `[Exposed=Window] interface S { undefined Values(); setlike<DOMString>; };`
	src, diag := bindingsOf(t, idl)
	wantWarning(t, diag, `interface "S": binding "keys" skipped — the setlike's "values" is not there to be it`)
	wantCounts(t, definition(t, src, "S"), map[string]int{`"keys"`: 0})
	generateAndBuild(t, mustIR(t, idl))
}
