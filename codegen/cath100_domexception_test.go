package codegen_test

import (
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/jsbinding"
)

// CATH-100: engine code raises a DOMException from inside a layer-1 method,
// whose signature says nothing of it. The object is the runtime's (jsbinding),
// so Register leaves the interface object DOMException to the runtime even
// when the IDL declares the interface, as webidl.idl does.

const cath100IDL = `
[Exposed=Window]
interface DOMException {
  constructor(optional DOMString message = "", optional DOMString name = "Error");
  readonly attribute DOMString name;
  readonly attribute DOMString message;
  readonly attribute unsigned short code;
  const unsigned short NOT_FOUND_ERR = 8;
};
[Exposed=Window]
interface Tree {
  undefined remove(DOMString id);
  readonly attribute DOMString root;
  attribute long depth;
  undefined crash();
};
`

func TestCATH100_RegisterLeavesDOMExceptionToTheRuntime(t *testing.T) {
	_, diags := both(t, cath100IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "DOMException": the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered`)
	wantCounts(t, bindingSource(t, cath100IDL), map[string]int{
		// Nothing of the generator's defines DOMException or constructs one:
		// its entry in the list has the runtime make the object.
		"OMExceptionInterface": 0, `Construct("DOMException"`: 0,
		`{Name: "DOMException", Globals: []string{"Window"}, Type: reflect.TypeFor[DOMException](), New: func(`: 1,
		// Any other interface is defined by the function its entry names.
		"func treeInterface(ctx *rt.Ctx, i *rt.Interface) {":                                                 1,
		`{Name: "Tree", Globals: []string{"Window"}, Type: reflect.TypeFor[Tree](), Define: treeInterface},`: 1,
	})
}

// The interface the generator leaves to the runtime is the one the runtime
// provides.
func TestCATH100_GeneratorAndRuntimeNameOneInterface(t *testing.T) {
	if codegen.RuntimeDOMException != jsbinding.DOMExceptionName {
		t.Errorf("the generator leaves %q to the runtime, which provides %q", codegen.RuntimeDOMException, jsbinding.DOMExceptionName)
	}
}

// Register is still there when DOMException is the only interface: it is what
// makes the context.
func TestCATH100_RegisterWhenDOMExceptionIsTheOnlyInterface(t *testing.T) {
	const idl = `
[Exposed=Window]
interface DOMException {
  constructor(optional DOMString message = "", optional DOMString name = "Error");
  readonly attribute DOMString name;
};
`
	wantCounts(t, bindingSource(t, idl), map[string]int{
		"func Register(vm *goja.Runtime, env rt.Env) *rt.Ctx {": 1,
		`vm.Set(`: 0,
	})
	generateAndBuild(t, mustIR(t, idl))
}

const cath100Runner = `package gen

import (
	"errors"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeTree is engine code: its methods raise, and their signatures do not say so.
type fakeTree struct{ vm *goja.Runtime }

var errEngineBug = errors.New("engine bug")

func (f *fakeTree) Remove(id string) { jsbinding.ThrowDOM(f.vm, "NotFoundError", "no node "+id) }
func (f *fakeTree) RootAttr() string {
	jsbinding.ThrowDOM(f.vm, "InvalidStateError", "no root")
	return ""
}
func (f *fakeTree) DepthAttr() int32     { return 0 }
func (f *fakeTree) SetDepthAttr(v int32) { jsbinding.ThrowRange(f.vm, "too deep") }
func (f *fakeTree) Crash()               { panic(errEngineBug) }

// thrown is a JavaScript expression that is what check, a function body with
// the exception as e, makes of what call throws: false if it throws nothing.
func thrown(call, check string) string {
	return "(function () { try { " + call + " } catch (e) { " + check + " } return false })()"
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	tree := &fakeTree{vm: vm}
	vm.Set("tree", jsbinding.WrapAs[Tree](ctx, tree))

	for _, js := range []string{
		thrown("tree.remove('x')", "return e instanceof DOMException && e instanceof Error && e.name === 'NotFoundError' && e.message === 'no node x' && e.code === 8 && e.code === DOMException.NOT_FOUND_ERR"),
		thrown("tree.root", "return e instanceof DOMException && e.name === 'InvalidStateError' && e.code === 11"),
		thrown("tree.depth = 99", "return e instanceof RangeError && e.message === 'too deep'"),
		// The interface object is the runtime's, though the IDL declares one.
		"new DOMException('m', 'AbortError').code === 20",
	} {
		holds(t, vm, js)
	}

	// A panic that is not a JavaScript value is not an exception: it comes
	// out as the Go panic it is.
	defer func() {
		if r := recover(); r != errEngineBug {
			t.Errorf("recovered %v, want the engine's own panic value", r)
		}
	}()
	v, err := vm.RunString("(function () { try { tree.crash() } catch (e) { return 'caught' } return 'returned' })()")
	t.Errorf("the script ran on: value %v, error %v", v, err)
}
` + "\n"

func TestCATH100_EngineRaisesEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath100IDL, cath100Runner)
}
