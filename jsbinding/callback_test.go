package jsbinding_test

import (
	"errors"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-155: the conversion to a callback function type. The generated
// package gives each such type the method that makes it call a function; the
// runtime says what can be one, and calls it.

// echo is a callback function type as the generator declares one, with the
// method the bindings file gives it.
type echo func(string) string

func (f *echo) FromJS(c *jsbinding.Ctx, fn goja.Callable) {
	*f = func(s string) string {
		return jsbinding.ToDOMString[string](c, c.Invoke(fn, goja.Undefined(), c.VM().ToValue(s)))
	}
}

// called is what the callback made of v says when it is called with "x":
// "nil" for a callback that is null.
func called(f echo) string {
	if f == nil {
		return "nil"
	}
	return f("x")
}

func TestToCallback(t *testing.T) {
	checkConversion(t, "a callback function", func(c *jsbinding.Ctx, v goja.Value) string {
		return called(jsbinding.ToCallback[echo](c, v))
	},
		row{"(function (s) { return s + '!' })", `"x!"`},
		row{"(function (s) { 'use strict'; return String(this) })", `"undefined"`},
		row{"((s) => s + s)", `"xx"`},
		row{"(function (s) { return this.p + s }).bind({ p: 'b' })", `"bx"`},
		row{"new Proxy(function (s) { return s }, {})", `"x"`},
		row{"(function () {})", `"undefined"`},
		row{"(function () { throw new RangeError('no') })", "threw RangeError: no"},
		row{"(function () { return Symbol() })", "TypeError"},
		// What cannot be called is refused, null and undefined with it.
		row{"null", "TypeError"}, row{"undefined", "TypeError"},
		row{"5", "TypeError"}, row{"'f'", "TypeError"}, row{"true", "TypeError"},
		row{"({})", "TypeError"}, row{"[]", "TypeError"}, row{"({ call() {} })", "TypeError"},
		row{"Symbol()", "TypeError"},
	)
}

// A callback function with [LegacyTreatNonObjectAsNull]: what is no object is
// null, and an object that cannot be called is a callback that does nothing
// and returns undefined.
func TestToCallbackOrNull(t *testing.T) {
	checkConversion(t, "a callback function that treats what is no object as null", func(c *jsbinding.Ctx, v goja.Value) string {
		return called(jsbinding.ToCallbackOrNull[echo](c, v))
	},
		row{"(function (s) { return s + '!' })", `"x!"`},
		row{"null", `"nil"`}, row{"undefined", `"nil"`},
		row{"5", `"nil"`}, row{"'f'", `"nil"`}, row{"true", `"nil"`}, row{"Symbol()", `"nil"`},
		row{"({})", `"undefined"`}, row{"[]", `"undefined"`},
		row{"(function () { throw new RangeError('no') })", "threw RangeError: no"},
	)
}

// TryInvoke gives what the function throws back to the engine, for a callback
// whose Go type returns an error.
func TestTryInvoke(t *testing.T) {
	ctx := newCtx()
	fn := ctx.Callback(evalJS(t, ctx, "(function (a, b) { if (a === 'throw') throw new RangeError('no'); return a + b + (this === undefined) })"))
	v, err := ctx.TryInvoke(fn, goja.Undefined(), ctx.VM().ToValue("a"), ctx.VM().ToValue("b"))
	if err != nil || v.String() != "abfalse" {
		t.Errorf("TryInvoke gave %v, %v", v, err)
	}
	if _, err := ctx.TryInvoke(fn, goja.Undefined(), ctx.VM().ToValue("throw")); err == nil {
		t.Error("TryInvoke of a function that throws gave no error")
	}
	// No function is an object that cannot be called: nothing happens.
	if v, err := ctx.TryInvoke(nil, goja.Undefined()); err != nil || !goja.IsUndefined(v) {
		t.Errorf("TryInvoke of no function gave %v, %v", v, err)
	}
	if v := ctx.Invoke(nil, goja.Undefined()); !goja.IsUndefined(v) {
		t.Errorf("Invoke of no function gave %v", v)
	}
}

// A callback whose Go type returns an error and a value: what the function
// throws is the error, and so is a result that is no value of the type.
func TestTryInvokeAs(t *testing.T) {
	ctx := newCtx()
	fn := ctx.Callback(evalJS(t, ctx, "(function (how) { if (how === 'throw') throw new RangeError('no'); return how === 'symbol' ? Symbol() : '7' })"))
	call := func(how string) (int32, error) {
		return jsbinding.TryInvokeAs(ctx, jsbinding.ToInteger[int32], fn, goja.Undefined(), ctx.VM().ToValue(how))
	}
	if n, err := call("number"); n != 7 || err != nil {
		t.Errorf("TryInvokeAs gave %d, %v, want 7 and no error", n, err)
	}
	for _, how := range []string{"throw", "symbol"} {
		n, err := call(how)
		var thrown *goja.Exception
		if n != 0 || !errors.As(err, &thrown) {
			t.Errorf("TryInvokeAs of a function that is to %s gave %d, %v, want 0 and what was thrown", how, n, err)
		}
	}
	// No function returns undefined, converted.
	if n, err := jsbinding.TryInvokeAs(ctx, jsbinding.ToInteger[int32], nil, goja.Undefined()); n != 0 || err != nil {
		t.Errorf("TryInvokeAs of no function gave %d, %v", n, err)
	}
}
