package codegen_test

import "testing"

// CATH-119: a DOMException engine code hands over as a value (the result of
// an attribute or an operation) is the same kind of object as one it raises:
// the runtime's, made by the interface object DOMException. It was a
// DOMExceptionBinding, a dynamic object with a name, a message and a code that
// was not `instanceof DOMException` nor `instanceof Error`.

// domExceptionIDL is DOMException as a fixture declares it, and
// fakeExceptionSrc the engine's exception for a runner: it satisfies the
// layer-1 interface DOMException and says nothing of what interface it is.
const (
	domExceptionIDL = `
[Exposed=Window]
interface DOMException {
  constructor(optional DOMString message = "", optional DOMString name = "Error");
  readonly attribute DOMString name;
  readonly attribute DOMString message;
  readonly attribute unsigned short code;
};
`
	fakeExceptionSrc = `
type fakeException struct{ name, message string }

func (e *fakeException) NameAttr() string    { return e.name }
func (e *fakeException) MessageAttr() string { return e.message }
func (e *fakeException) CodeAttr() uint16    { return 0 }
`
)

const cath119IDL = domExceptionIDL + `
[Exposed=Window]
interface Request {
  readonly attribute DOMException? error;
  readonly attribute DOMException? none;
  readonly attribute any reason;
  readonly attribute any hidden;
  DOMException fail(DOMString name);
  boolean isError(DOMException e);
};
[Exposed=Worker]
interface HiddenError : DOMException {
};
`

// The entry of DOMException in the list of exposed bindings makes the
// runtime's object from what the engine's says of itself.
func TestCATH119_TheListMakesTheRuntimesException(t *testing.T) {
	src := bindingSource(t, cath119IDL)
	wantCounts(t, src, map[string]int{
		"return rt.NewDOMException(ctx.VM(), impl.(DOMException).NameAttr(), impl.(DOMException).MessageAttr())": 1,
		// Not an interface the generator defines, or has a binding for.
		"OMExceptionInterface": 0, "DOMExceptionBinding": 0,
		`{Name: "DOMException", Globals: []string{"Window"}, Type: reflect.TypeFor[DOMException](), New: func(ctx *rt.Ctx, impl any) goja.Value {`: 1,
		// Any other interface is defined as every one is, and the runtime
		// makes its objects.
		`{Name: "Request", Globals: []string{"Window"}, Type: reflect.TypeFor[Request](), Define: requestInterface},`: 1,
		"New: func(": 1,
	})
}

// An IDL declaration of DOMException that has no name or no message, or has
// one that is not an attribute or not a string, still makes an exception: with
// the name and the message the constructor gives one that is told neither.
func TestCATH119_ADeclarationWithoutNameOrMessage(t *testing.T) {
	const idl = `
[Exposed=Window]
interface DOMException {
  readonly attribute DOMString name;
  undefined message();
};
[Exposed=Window]
interface Request {
  readonly attribute DOMException? error;
};
`
	wantCounts(t, bindingSource(t, idl), map[string]int{
		`return rt.NewDOMException(ctx.VM(), impl.(DOMException).NameAttr(), "")`: 1,
	})
	generateAndBuild(t, mustIR(t, idl))

	const none = `
[Exposed=Window]
interface DOMException {
  readonly attribute long name;
  static readonly attribute DOMString message;
};
[Exposed=Window]
interface Request {
  readonly attribute DOMException? error;
};
`
	wantCounts(t, bindingSource(t, none), map[string]int{
		`return rt.NewDOMException(ctx.VM(), "Error", "")`: 1,
		// Nothing is asked of the engine's object.
		"impl.(DOMException)": 0,
	})
	generateAndBuild(t, mustIR(t, none))
}

const cath119Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)
` + fakeExceptionSrc + `
// namedException says which interface it is, as an engine object held as
// nothing in particular has to.
type namedException struct {
	fakeException
	iface string
}

func (e *namedException) InterfaceName() string { return e.iface }

type fakeRequest struct {
	err    *fakeException
	reason *namedException
	hidden *namedException
	given  DOMException
}

func (r *fakeRequest) ErrorAttr() DOMException {
	// Not a nil pointer in an interface: the engine has no error.
	if r.err == nil {
		return nil
	}
	return r.err
}
func (r *fakeRequest) NoneAttr() DOMException       { return nil }
func (r *fakeRequest) ReasonAttr() any              { return r.reason }
func (r *fakeRequest) HiddenAttr() any              { return r.hidden }
func (r *fakeRequest) Fail(name string) DOMException { return &fakeException{name, "failed"} }
func (r *fakeRequest) IsError(e DOMException) bool {
	r.given = e
	return e == DOMException(r.err)
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	req := &fakeRequest{
		err:    &fakeException{"NotFoundError", "gone"},
		reason: &namedException{fakeException{"AbortError", "stopped"}, "DOMException"},
		hidden: &namedException{fakeException{"DataCloneError", "no"}, "HiddenError"},
	}
	vm.Set("req", jsbinding.WrapAs[Request](ctx, req))

	for _, js := range []string{
		// The object the engine returns is the runtime's exception.
		"req.error instanceof DOMException && req.error instanceof Error",
		"req.error.name === 'NotFoundError' && req.error.message === 'gone'",
		// The code is the one Web IDL gives the name.
		"req.error.code === 8 && req.error.code === DOMException.NOT_FOUND_ERR",
		"Object.getPrototypeOf(req.error) === DOMException.prototype",
		"Object.prototype.toString.call(req.error) === '[object DOMException]'",
		"String(req.error) === 'NotFoundError: gone'",
		// Not something that only looks like one: the accessors of the
		// interface know it, as they know one a script made.
		"Object.getOwnPropertyDescriptor(DOMException.prototype, 'name').get.call(req.error) === 'NotFoundError'",
		"!req.error.hasOwnProperty('name') && !req.error.hasOwnProperty('code')",
		// The same engine object is the same JavaScript object.
		"req.error === req.error",
		"req.none === null",
		// The result of an operation, each time a new one.
		"(function () { var e = req.fail('AbortError'); return e instanceof DOMException && e.name === 'AbortError' && e.message === 'failed' && e.code === 20 })()",
		"req.fail('AbortError') !== req.fail('AbortError')",
		// Held as nothing in particular, the object says what it is.
		"req.reason instanceof DOMException && req.reason.name === 'AbortError' && req.reason === req.reason",
		// An interface that inherits from DOMException and has no binding
		// here is wrapped as DOMException, as any such interface is wrapped
		// as the one it inherits from.
		"req.hidden instanceof DOMException && req.hidden.name === 'DataCloneError' && req.hidden.code === 25",
		// Passed back, it is the engine's object again.
		"req.isError(req.error) === true",
		"req.isError(req.reason) === false",
	} {
		holds(t, vm, js)
	}
	if req.given != DOMException(req.reason) {
		t.Errorf("the engine was given %v, want the object it returned as reason", req.given)
	}
}
` + "\n"

func TestCATH119_AnExceptionTheEngineReturnsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath119IDL, cath119Runner)
}

// The name and the message an exception gets where the engine's object is not
// asked for one are the ones the runtime's constructor gives an exception
// that is told neither: the generator writes them, and this holds the two
// together.
func TestCATH119_WhatIsNotAskedIsWhatTheConstructorGives(t *testing.T) {
	const idl = `
[Exposed=Window]
interface DOMException {
};
[Exposed=Window]
interface Request {
  readonly attribute DOMException? error;
};
`
	runGeneratedJS(t, idl, `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeRequest struct{ err *struct{} }

func (r *fakeRequest) ErrorAttr() DOMException { return r.err }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	req := &fakeRequest{err: &struct{}{}}
	vm.Set("req", jsbinding.WrapAs[Request](ctx, req))
	holds(t, vm, "req.error instanceof DOMException")
	holds(t, vm, "req.error.name === new DOMException().name && req.error.message === new DOMException().message")
}
`+"\n")
}

// From the review: the count of what an indexed getter reads is the nearest
// declaration of length, as any member is. Where that one is not a number
// there is no count, and what is generated compiles: the declaration used to
// be passed over for a number further up, and its method was then called for
// one.
func TestCATH119_LengthIsItsNearestDeclaration(t *testing.T) {
	const idl = `
[Exposed=Window]
interface Parent {
  readonly attribute unsigned long length;
};
[Exposed=Window]
interface Child : Parent {
  stringifier attribute DOMString length;
  getter long (unsigned long i);
};
[Exposed=Window]
interface Counted : Parent {
  getter long (unsigned long i);
};
`
	src := generateAndBuild(t, mustIR(t, idl))
	wantCounts(t, src, map[string]int{
		// Counted lists its indices by the count it inherits.
		"rt.IndexKeys(uint32(impl.LengthAttr()))": 1,
		// Child's own length is a string, and is not asked for a count.
		"uint32(impl.ChildLengthAttr())": 0,
	})
}
