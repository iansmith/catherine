package codegen_test

import "testing"

// CATH-116: a callback interface with one operation is declared as a func
// type named with a Func suffix. That name is one the generator makes up, so
// where a definition has it the definition keeps it, the func type has an
// underscore after it, and every reference to the callback interface's type
// follows.

const cath116IDL = `
callback interface Foo { undefined f(long x); };
dictionary FooFunc { long x; };
typedef Foo Handler;
dictionary Opts { Foo cb; sequence<Foo> cbs; Handler h; };
[Exposed=Window]
interface User {
  undefined on(Foo cb, optional Foo? other);
  attribute Foo? handler;
  Foo current();
};
`

func TestCATH116_FuncTypeGivesWayToADefinition(t *testing.T) {
	out, diags := both(t, cath116IDL)
	wantMessages(t, "layer 1", diags["layer 1"],
		`warning: callback interface "Foo": func type is named "FooFunc_" in Go — "FooFunc" is dictionary "FooFunc"`)
	// The bindings file declares neither: it has nothing to say.
	wantMessages(t, "bindings", diags["bindings"])
	wantCounts(t, out, map[string]int{
		"type FooFunc_ func(X int32)": 1,
		"type FooFunc struct {":       1,
		// Every reference is to the func type, by the name it has.
		"On(Cb FooFunc_, Other FooFunc_)": 1,
		"HandlerAttr() FooFunc_":          1,
		"SetHandlerAttr(v FooFunc_)":      1,
		"Current() FooFunc_":              1,
		"Cb FooFunc_ `json":               1,
		"Cbs []FooFunc_ `json":            1,
		"type Handler = FooFunc_":         1,
	})
	generateAndBuild(t, mustIR(t, cath116IDL))
}

// A callback interface with more than one operation is a Go interface under
// its own name, a definition's name like any other: nothing is made up.
func TestCATH116_ACallbackInterfaceOfSeveralOperationsKeepsItsName(t *testing.T) {
	const idl = `callback interface Foo { undefined f(); undefined g(); }; dictionary FooFunc { long x; };`
	out, diags := both(t, idl)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantCounts(t, out, map[string]int{"type Foo interface {": 1, "type FooFunc struct {": 1})
}
