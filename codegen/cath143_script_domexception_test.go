package codegen_test

import "testing"

// CATH-143: a DOMException a script made (`new DOMException("m", "AbortError")`),
// or one the runtime raised for the engine and a script caught, passed where
// the IDL type is DOMException, reaches the engine as an object of the layer-1
// interface that has the exception's name, message and code. It reached the
// engine as nil, with no error: no engine object was made into it, and the
// conversion was by the Go type alone.

const cath143IDL = domExceptionIDL + `
[Exposed=Window]
interface Signal {
  boolean isAbort(DOMException e);
  DOMString describe(DOMException? e);
  DOMException same(DOMException e);
  DOMString all(sequence<DOMException> es);
  DOMString either((DOMException or DOMString) v);
  DOMString reason(any v);
  undefined raise();
  readonly attribute DOMException? last;
};
`

// The generated package declares the engine's object for an exception no
// engine object was made into, which is of the interface or the package does
// not compile, and the entry of DOMException makes one.
func TestCATH143_TheListAdoptsAScriptsException(t *testing.T) {
	src, diag := bindingsOf(t, cath143IDL)
	wantMessages(t, "bindings", diag,
		`warning: interface "DOMException": the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered`)
	wantSource(t, src, `
type scriptDOMException struct {
	name, message string
	code          uint16
}

var _ DOMException = (*scriptDOMException)(nil)

func (e *scriptDOMException) NameAttr() string    { return e.name }
func (e *scriptDOMException) MessageAttr() string { return e.message }
func (e *scriptDOMException) CodeAttr() uint16    { return e.code }
`)
	wantCounts(t, src, map[string]int{
		"Adopt: func(name, message string, code uint16) any { return &scriptDOMException{name, message, code} }": 1,
		// The conversion is the one every interface type has, the union's
		// member with the rest (CATH-158).
		`rt.ToInterface[DOMException]("DOMException")`:             5,
		`rt.Nilable(rt.ToInterface[DOMException]("DOMException"))`: 1,
		"rt.Coerce[DOMException]":                                  0,
	})
	generateAndBuild(t, mustIR(t, cath143IDL))
}

// The object has a method for each of name, message and code that the
// declaration has as an attribute, and the code is of the type it declares.
func TestCATH143_TheAttributesTheDeclarationHas(t *testing.T) {
	const idl = `
[Exposed=Window]
interface DOMException {
  readonly attribute unsigned long code;
  readonly attribute DOMString name;
};
[Exposed=Window]
interface Signal {
  boolean isAbort(DOMException e);
};
`
	src := bindingSource(t, idl)
	wantCounts(t, src, map[string]int{
		"func (e *scriptDOMException) NameAttr() string { return e.name }":         1,
		"func (e *scriptDOMException) CodeAttr() uint32 { return uint32(e.code) }": 1,
		"func (e *scriptDOMException) MessageAttr()":                               0,
		"Adopt: func(name, message string, code uint16) any {":                     1,
	})
	generateAndBuild(t, mustIR(t, idl))

	// None of them: the object is still one, and says nothing.
	const empty = `
[Exposed=Window]
interface DOMException {
};
[Exposed=Window]
interface Signal {
  boolean isAbort(DOMException e);
};
`
	wantCounts(t, bindingSource(t, empty), map[string]int{
		"func (e *scriptDOMException)":                         0,
		"Adopt: func(name, message string, code uint16) any {": 1,
	})
	generateAndBuild(t, mustIR(t, empty))
}

// A declaration whose Go interface has a method an exception has nothing to
// answer with (a member that is not one of the three attributes, one of them
// of another type, or what an inherited interface has) gets no such object:
// a warning says which method, and a script's exception is refused.
func TestCATH143_ADeclarationAnExceptionCannotAnswer(t *testing.T) {
	const provided = `warning: interface "DOMException": the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered`
	// left is what the runtime's DOMException does not have, or has
	// otherwise, which the generator says is in no binding (CATH-180).
	for _, c := range []struct{ members, parent, method, left string }{
		{"readonly attribute DOMString name; undefined message();", "", "Message", "message()"},
		{"readonly attribute long name;", "", "NameAttr", ""},
		{"attribute DOMString name;", "", "SetNameAttr", "setter of name"},
		{"readonly attribute DOMString? message;", "", "MessageAttr", ""},
		{"readonly attribute DOMString code;", "", "CodeAttr", ""},
		{"readonly attribute DOMString name; readonly attribute DOMString stack;", "", "StackAttr", "stack"},
		{"readonly attribute DOMString name;", " : Base", "KindAttr", ""},
	} {
		idl := `
[Exposed=Window]
interface Base {
  readonly attribute DOMString kind;
};
[Exposed=Window]
interface DOMException` + c.parent + ` {
  ` + c.members + `
};
[Exposed=Window]
interface Signal {
  boolean isAbort(DOMException e);
};
`
		src, diag := bindingsOf(t, idl)
		want := []string{provided}
		if c.left != "" {
			want = append(want, `warning: interface "DOMException": the runtime provides it, and has no `+c.left+` — what the IDL declares under those names is in no binding`)
		}
		wantMessages(t, c.members+c.parent, diag, append(want,
			`warning: interface "DOMException": an exception a script made has nothing to answer the method `+c.method+` with — one passed to the engine is a TypeError`)...)
		wantCounts(t, src, map[string]int{
			"scriptDOMException": 0,
			"Adopt:":             0,
			// The engine's own exceptions are converted as before.
			`rt.ToInterface[DOMException]("DOMException")`: 1,
		})
		generateAndBuild(t, mustIR(t, idl))
	}
}

const cath143Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)
` + fakeExceptionSrc + `
// show is whose object the engine was given for an exception, and what the
// object says of itself.
func show(e DOMException) string {
	if e == nil {
		return "nil"
	}
	whose := "script"
	if _, engine := e.(*fakeException); engine {
		whose = "engine"
	}
	return fmt.Sprintf("%s %s:%s:%d", whose, e.NameAttr(), e.MessageAttr(), e.CodeAttr())
}

// showAny is show of a value held as nothing in particular.
func showAny(v any) string {
	switch v := v.(type) {
	case DOMException:
		return show(v)
	case string:
		return "string " + v
	default:
		return fmt.Sprintf("%T", v)
	}
}

type fakeSignal struct {
	vm    *goja.Runtime
	ctx   *jsbinding.Ctx
	last  *fakeException
	given []DOMException
}

func (s *fakeSignal) IsAbort(e DOMException) bool   { return e.NameAttr() == "AbortError" }
func (s *fakeSignal) Describe(e DOMException) string { return show(e) }
func (s *fakeSignal) Same(e DOMException) DOMException {
	s.given = append(s.given, e)
	return e
}
func (s *fakeSignal) All(es []DOMException) string {
	each := make([]string, len(es))
	for i, e := range es {
		each[i] = show(e)
	}
	return strings.Join(each, ", ")
}
func (s *fakeSignal) Either(v any) string  { return showAny(v) }
func (s *fakeSignal) Reason(v any) string  { return showAny(s.ctx.Unwrap(v.(goja.Value))) }
func (s *fakeSignal) Raise()               { jsbinding.ThrowDOM(s.vm, "TimeoutError", "late") }
func (s *fakeSignal) LastAttr() DOMException { return s.last }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	sig := &fakeSignal{vm: vm, ctx: ctx, last: &fakeException{"NotFoundError", "gone"}}
	vm.Set("sig", jsbinding.WrapAs[Signal](ctx, sig))

	for _, js := range []string{
		// The engine reads the name, the message and the code of an
		// exception a script made.
		"sig.isAbort(new DOMException('m', 'AbortError')) === true",
		"sig.isAbort(new DOMException('m', 'NotFoundError')) === false",
		"sig.describe(new DOMException('m', 'AbortError')) === 'script AbortError:m:20'",
		"sig.describe(new DOMException('m', 'NotAName')) === 'script NotAName:m:0'",
		"sig.describe(new DOMException()) === 'script Error::0'",
		"sig.describe(new (class extends DOMException {})('x', 'SyntaxError')) === 'script SyntaxError:x:12'",
		"sig.describe(null) === 'nil'",
		"sig.describe(undefined) === 'nil'",
		// One the runtime raised for the engine, caught and passed back.
		"(function () { try { sig.raise() } catch (e) { return sig.describe(e) } })() === 'script TimeoutError:late:23'",
		// Returned again, it is the object the script passed.
		"(function () { var e = new DOMException('m', 'AbortError'); return sig.same(e) === e && sig.same(e) === e })()",
		// An exception the engine made is the engine's own object, as it was.
		"sig.describe(sig.last) === 'engine NotFoundError:gone:0'",
		"sig.same(sig.last) === sig.last",
		// In a sequence, in a union, and of type any, which the engine unwraps.
		"sig.all([new DOMException('a', 'AbortError'), sig.last]) === 'script AbortError:a:20, engine NotFoundError:gone:0'",
		"sig.either(new DOMException('m', 'AbortError')) === 'script AbortError:m:20'",
		"sig.either(sig.last) === 'engine NotFoundError:gone:0'",
		"sig.either('x') === 'string x'",
		"sig.either({}) === 'string [object Object]'",
		"sig.reason(new DOMException('m', 'AbortError')) === 'script AbortError:m:20'",
		"sig.reason(sig.last) === 'engine NotFoundError:gone:0'",
	} {
		holds(t, vm, js)
	}
	// The engine was given one object for the one exception, both times.
	if len(sig.given) != 3 || sig.given[0] == nil || sig.given[0] != sig.given[1] {
		t.Errorf("the engine was given %v, want one object twice and then its own", sig.given)
	}
	if len(sig.given) == 3 && sig.given[2] != DOMException(sig.last) {
		t.Errorf("the engine was given %v for its own exception, want the exception", sig.given[2])
	}

	// What is not a DOMException is refused, as for any interface type.
	for _, js := range []string{
		"sig.isAbort({ name: 'AbortError', message: 'm', code: 20 })",
		"sig.isAbort(Object.create(DOMException.prototype))",
		"sig.isAbort(new Error('m'))",
		"sig.isAbort('AbortError')",
		"sig.isAbort(sig)",
		"sig.isAbort(null)",
		"sig.isAbort(undefined)",
		"sig.describe({})",
		"sig.all([new DOMException(), {}])",
	} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

func TestCATH143_AScriptsExceptionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath143IDL, cath143Runner)
}
