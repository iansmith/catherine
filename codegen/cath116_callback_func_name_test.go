package codegen_test

import "testing"

// CATH-116: a callback interface with one operation was declared as a func
// type named with a Func suffix, a name the generator made up, which gave way
// to a definition that had it. Since CATH-156 it is a Go interface under its
// own name, as one with more operations is: nothing is made up, so a
// definition named as the func type was is no clash, and every reference to
// the callback interface's type is to its name.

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

func TestCATH116_ACallbackInterfaceKeepsItsName(t *testing.T) {
	out, diags := both(t, cath116IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantCounts(t, out, map[string]int{
		"type Foo interface {":  1,
		"type FooFunc struct {": 1,
		"FooFunc_":              0,
		// Every reference is to the interface, by its name.
		"On(Cb Foo, Other *Foo)": 1,
		"HandlerAttr() Foo":      1,
		"SetHandlerAttr(V Foo)":  1,
		"Current() Foo":          1,
		"Cb *Foo `json":          1,
		"Cbs *[]Foo `json":       1,
		"type Handler = Foo":     1,
	})
	generateAndBuild(t, mustIR(t, cath116IDL))
}

// A callback interface with more than one operation is a Go interface under
// its own name too.
func TestCATH116_ACallbackInterfaceOfSeveralOperationsKeepsItsName(t *testing.T) {
	const idl = `callback interface Foo { undefined f(); undefined g(); }; dictionary FooFunc { long x; };`
	out, diags := both(t, idl)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantCounts(t, out, map[string]int{"type Foo interface {": 1, "type FooFunc struct {": 1})
}
