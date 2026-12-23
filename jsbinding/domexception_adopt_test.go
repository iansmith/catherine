package jsbinding_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-143: a DOMException no engine object was made into (a script's
// `new DOMException`, or one the runtime raised and a script caught) is a
// platform object all the same, and the engine is given an object for it: the
// one the entry of DOMException makes (Adopt). It reached the engine as nil.

// exception is the engine's Go interface for DOMException in these tests.
type exception interface{ Name() string }

// engineException is an exception the engine made, and adopted the engine's
// object for one it did not.
type (
	engineException struct{ name string }
	adopted         struct {
		name, message string
		code          uint16
	}
)

// unhashable is an exception that can be no map's key.
type unhashable struct{ names []string }

func (u unhashable) Name() string { return u.names[0] }

func (e *engineException) Name() string { return e.name }
func (e *adopted) Name() string         { return e.name }

// adopts is an entry's Adopt that makes an adopted.
func adopts(name, message string, code uint16) any { return &adopted{name, message, code} }

// exceptionCtx is a context that knows DOMException and Rock, with these in
// its runtime: engineMade, the wrapper of an exception the engine made, and
// raise, which raises one as engine code does. adopt is the Adopt of the
// entry of DOMException.
func exceptionCtx(adopt func(name, message string, code uint16) any) *jsbinding.Ctx {
	ctx := newCtx()
	entry := jsbinding.ExposedBinding{
		Name: jsbinding.DOMExceptionName,
		Type: reflect.TypeFor[exception](),
		New: func(c *jsbinding.Ctx, impl any) goja.Value {
			return jsbinding.NewDOMException(c.VM(), impl.(exception).Name(), "")
		},
	}
	entry.Adopt = adopt
	ctx.Expose([]jsbinding.ExposedBinding{entry, {Name: "Rock"}})
	vm := ctx.VM()
	vm.Set("engineMade", jsbinding.WrapAs[exception](ctx, &engineException{"NotFoundError"}))
	vm.Set("raise", func() { jsbinding.ThrowDOM(vm, "TimeoutError", "late") })
	return ctx
}

// whichException is what convert makes of a value: whose object it is and
// what that says.
func whichException(convert func(*jsbinding.Ctx, goja.Value) exception) func(*jsbinding.Ctx, goja.Value) string {
	return func(c *jsbinding.Ctx, v goja.Value) string {
		switch e := convert(c, v).(type) {
		case nil:
			return "nil"
		case *engineException:
			return "engine " + e.name
		case *adopted:
			return fmt.Sprintf("adopted %s:%s:%d", e.name, e.message, e.code)
		default:
			return fmt.Sprintf("%T", e)
		}
	}
}

func TestAdopt_AnExceptionNoEngineObjectWasMadeInto(t *testing.T) {
	toException := jsbinding.ToInterface[exception](jsbinding.DOMExceptionName)
	checkConversionIn(t, exceptionCtx(adopts), "a DOMException", whichException(toException),
		// One a script made: its name, its message, and the code Web IDL
		// gives the name.
		row{"new DOMException('m', 'AbortError')", `"adopted AbortError:m:20"`},
		row{"new DOMException('m', 'NotAName')", `"adopted NotAName:m:0"`},
		row{"new DOMException()", `"adopted Error::0"`},
		// One the runtime raised for the engine, caught.
		row{caught("raise()", "return e"), `"adopted TimeoutError:late:23"`},
		// One of a class that extends the interface is one.
		row{"new (class extends DOMException {})('x', 'SyntaxError')", `"adopted SyntaxError:x:12"`},
		// What it is asked is what the interface's accessors answer, not a
		// property a script gave the object.
		row{"(function () { var e = new DOMException('m', 'AbortError'); Object.defineProperty(e, 'name', { value: 'Other' }); return e })()", `"adopted AbortError:m:20"`},
		// One the engine made is the engine's object, as it was.
		row{"engineMade", `"engine NotFoundError"`},
		// What only looks like one is not one.
		row{"({ name: 'AbortError', message: 'm', code: 20 })", "TypeError"},
		row{"Object.create(DOMException.prototype)", "TypeError"},
		row{"new Proxy(new DOMException(), {})", "TypeError"},
		row{"(function () { var made = Proxy.revocable(new DOMException(), {}); made.revoke(); return made.proxy })()", "TypeError"},
		// Nor is another kind of object that has a class of its own.
		row{"[]", "TypeError"},
		row{"(function () {})", "TypeError"},
		row{"new Date(0)", "TypeError"},
		row{"new Error('m')", "TypeError"},
		row{"new TypeError('m')", "TypeError"},
		row{"DOMException", "TypeError"},
		row{"DOMException.prototype", "TypeError"},
		row{"'AbortError'", "TypeError"},
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
	)
	checkConversionIn(t, exceptionCtx(adopts), "a DOMException or null", whichException(jsbinding.Nilable(toException)),
		row{"null", `"nil"`},
		row{"new DOMException('m', 'AbortError')", `"adopted AbortError:m:20"`},
		row{"({})", "TypeError"},
	)
}

// The object the engine is given for an exception is the one object for it:
// given again it is the same, and returned to a script it is the exception
// the script passed.
func TestAdopt_OneObjectForOneException(t *testing.T) {
	ctx := exceptionCtx(adopts)
	made := evalJS(t, ctx, "new DOMException('m', 'AbortError')")
	// Called from Go, a TypeError here would be a panic.
	toException := jsbinding.ToInterface[exception](jsbinding.DOMExceptionName)
	first := toException(ctx, made)
	if first == nil {
		t.Fatal("the engine was given nil")
	}
	if again := toException(ctx, made); again != first {
		t.Errorf("given again, the engine's object is %p, want the first, %p", again, first)
	}
	if back := jsbinding.WrapAs(ctx, first); !back.SameAs(made) {
		t.Errorf("returned to the script, the engine's object is %v, want the exception it was made for", back)
	}
	// Whatever asks first what a new exception is, is given its object, and
	// the object is the one for it from then on.
	for what, ask := range map[string]func(*jsbinding.Ctx, goja.Value) any{
		"Unwrap":        (*jsbinding.Ctx).Unwrap,
		"Coerce":        func(c *jsbinding.Ctx, v goja.Value) any { return jsbinding.Coerce[exception](c, v) },
		"Coerce to any": jsbinding.Coerce[any],
		"Coerce to a list": func(c *jsbinding.Ctx, v goja.Value) any {
			return jsbinding.Coerce[[]exception](c, ctx.VM().NewArray(v))[0]
		},
		"Coerce to a record": func(c *jsbinding.Ctx, v goja.Value) any {
			return jsbinding.Coerce[map[string]exception](c, c.VM().ToValue(map[string]any{"a": v}))["a"]
		},
		"IsPlatformObject": func(c *jsbinding.Ctx, v goja.Value) any { c.IsPlatformObject(v); return c.Unwrap(v) },
		"Implements": func(c *jsbinding.Ctx, v goja.Value) any {
			jsbinding.Implements[exception](c, v, "Rock")
			return c.Unwrap(v)
		},
	} {
		fresh := evalJS(t, ctx, "new DOMException('f', 'SyntaxError')")
		got, isAdopted := ask(ctx, fresh).(*adopted)
		if !isAdopted || got.name != "SyntaxError" || got.message != "f" || got.code != 12 {
			t.Errorf("%s of a new exception: %v, want the object for it", what, got)
			continue
		}
		if again := toException(ctx, fresh); again != exception(got) {
			t.Errorf("%s of a new exception gave %p, and the engine is then given %p", what, got, again)
		}
	}
	if got := ctx.Unwrap(made); got != any(first) {
		t.Errorf("Unwrap: %v, want the engine's object", got)
	}
	if got := jsbinding.Coerce[exception](ctx, made); got != first {
		t.Errorf("Coerce: %v, want the engine's object", got)
	}
	if got := jsbinding.Coerce[any](ctx, made); got != any(first) {
		t.Errorf("Coerce to any: %v, want the engine's object", got)
	}
	if !ctx.IsPlatformObject(made) {
		t.Error("the exception is not a platform object")
	}
	if !jsbinding.Implements[exception](ctx, made, jsbinding.DOMExceptionName) {
		t.Error("the exception does not implement DOMException")
	}
	// It is of that interface and no other, whatever its Go type can do.
	if jsbinding.Implements[exception](ctx, made, "Rock") {
		t.Error("the exception implements Rock")
	}
}

// Before the engine is given one, an exception a script made is a platform
// object already: the question is not answered by whether it was asked before.
func TestAdopt_APlatformObjectBeforeItIsConverted(t *testing.T) {
	ctx := exceptionCtx(adopts)
	if !ctx.IsPlatformObject(evalJS(t, ctx, "new DOMException('m', 'AbortError')")) {
		t.Error("the exception is not a platform object")
	}
	// Asked from Go, with no script running, of what is no exception: a
	// revoked Proxy among them, which has nothing to be asked.
	for _, js := range []string{
		"({})",
		"new Error('m')",
		"new Proxy(new DOMException(), {})",
		"(function () { var made = Proxy.revocable(new DOMException(), {}); made.revoke(); return made.proxy })()",
	} {
		if ctx.IsPlatformObject(evalJS(t, ctx, js)) {
			t.Errorf("%s is a platform object", js)
		}
	}
}

// Where the entry of DOMException makes no object for one (Adopt is nil, or
// makes nil), or the context was told of no DOMException, there is nothing to
// give the engine: the exception is refused where the interface is required,
// and is not a platform object.
func TestAdopt_NothingAdopts(t *testing.T) {
	makesNil := func(name, message string, code uint16) any { return nil }
	// A nil pointer is no object either, nor is what can be no map's key.
	makesNilPointer := func(name, message string, code uint16) any { return (*adopted)(nil) }
	makesNoKey := func(name, message string, code uint16) any { return unhashable{names: []string{name}} }
	for _, adopt := range []func(name, message string, code uint16) any{nil, makesNil, makesNilPointer, makesNoKey} {
		checkConversionIn(t, exceptionCtx(adopt), "a DOMException", whichException(jsbinding.ToInterface[exception](jsbinding.DOMExceptionName)),
			row{"new DOMException('m', 'AbortError')", "TypeError"},
			row{"engineMade", `"engine NotFoundError"`},
		)
	}
	for what, ctx := range map[string]*jsbinding.Ctx{
		"no Adopt":                  exceptionCtx(nil),
		"Adopt makes nil":           exceptionCtx(makesNil),
		"Adopt makes a nil pointer": exceptionCtx(makesNilPointer),
		"Adopt makes no key":        exceptionCtx(makesNoKey),
		"no DOMException":           newCtx(),
	} {
		made := evalJS(t, ctx, "new DOMException('m', 'AbortError')")
		if got := ctx.Unwrap(made); got != nil {
			t.Errorf("%s: Unwrap gives %v, want nil", what, got)
		}
		if ctx.IsPlatformObject(made) {
			t.Errorf("%s: the exception is a platform object", what)
		}
	}
}
