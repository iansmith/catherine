package jsbinding_test

import (
	"errors"
	"runtime"
	"testing"
	"weak"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-155, CATH-168: the conversion to a callback function type. A callback
// function is a Go interface with the method Call, and the generated package
// has a type for each that is one calling a script's function: the runtime
// says what can be one, makes it, calls the function, and knows it again.

// echo is a callback function type as the generator declares one, and
// echoCallback the type the bindings file has that calls a function for it.
type (
	echo         interface{ Call(s string) string }
	echoCallback struct{ jsbinding.Callback }
)

func (f *echoCallback) Call(s string) string {
	return jsbinding.ToDOMString[string](f.Ctx(), f.Invoke(f.Ctx().VM().ToValue(s)))
}

// shout is another callback function type, of the same shape.
type (
	shout         interface{ Call(s string) string }
	shoutCallback struct{ jsbinding.Callback }
)

func (f *shoutCallback) Call(s string) string { return "!" }

// called is what the callback made of v says when it is called with "x":
// "nil" for a callback that is null.
func called(f echo) string {
	if f == nil {
		return "nil"
	}
	return f.Call("x")
}

func TestToCallback(t *testing.T) {
	checkConversion(t, "a callback function", func(c *jsbinding.Ctx, v goja.Value) string {
		return called(jsbinding.ToCallback[echo, echoCallback](c, v))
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
		return called(jsbinding.ToCallbackOrNull[echo, echoCallback](c, v))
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
func TestTryCallAs(t *testing.T) {
	ctx := newCtx()
	fn := evalJS(t, ctx, "(function (how) { if (how === 'throw') throw new RangeError('no'); return how === 'symbol' ? Symbol() : '7' })")
	cb := &jsbinding.ToCallback[echo, echoCallback](ctx, fn).(*echoCallback).Callback
	call := func(how string) (int32, error) {
		return jsbinding.TryCallAs(cb, jsbinding.ToInteger[int32], ctx.VM().ToValue(how))
	}
	if n, err := call("number"); n != 7 || err != nil {
		t.Errorf("TryCallAs gave %d, %v, want 7 and no error", n, err)
	}
	for _, how := range []string{"throw", "symbol"} {
		n, err := call(how)
		var thrown *goja.Exception
		if n != 0 || !errors.As(err, &thrown) {
			t.Errorf("TryCallAs of a function that is to %s gave %d, %v, want 0 and what was thrown", how, n, err)
		}
	}
	if _, err := cb.TryInvoke(ctx.VM().ToValue("throw")); err == nil {
		t.Error("TryInvoke of a function that throws gave no error")
	}
	// An object that cannot be called returns undefined, converted.
	none := &jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, evalJS(t, ctx, "({})")).(*echoCallback).Callback
	if n, err := jsbinding.TryCallAs(none, jsbinding.ToInteger[int32]); n != 0 || err != nil {
		t.Errorf("TryCallAs of no function gave %d, %v", n, err)
	}
}

// CATH-168: the same function is the same value each time it is converted to
// the same callback type, so the engine can find the listener it was given.
func TestToCallback_TheSameFunctionIsTheSameValue(t *testing.T) {
	ctx := newCtx()
	f := evalJS(t, ctx, "(function f(s) { return s })")
	g := evalJS(t, ctx, "(function g(s) { return s })")
	first := jsbinding.ToCallback[echo, echoCallback](ctx, f)
	if again := jsbinding.ToCallback[echo, echoCallback](ctx, f); again != first {
		t.Error("the same function converted twice is two values")
	}
	if other := jsbinding.ToCallback[echo, echoCallback](ctx, g); other == first {
		t.Error("two functions are one value")
	}
	// A value of it is a map's key.
	seen := map[echo]int{first: 1}
	seen[jsbinding.ToCallback[echo, echoCallback](ctx, f)]++
	seen[jsbinding.ToCallback[echo, echoCallback](ctx, g)]++
	if len(seen) != 2 || seen[first] != 2 {
		t.Errorf("the functions as keys gave %v", seen)
	}
	// The same function as another callback type is that type's own value.
	if as := jsbinding.ToCallback[shout, shoutCallback](ctx, f); any(as) == any(first) || as.Call("x") != "!" {
		t.Error("a function as two callback types is one value")
	}
	if again := jsbinding.ToCallback[echo, echoCallback](ctx, f); again != first {
		t.Error("the function is another value after it was another type's")
	}
	// The conversion that refuses nothing knows a function again, and an
	// object that cannot be called too; and the two conversions agree.
	if jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, f) != first {
		t.Error("the same function is another value where what is no object is null")
	}
	obj := evalJS(t, ctx, "({})")
	if jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, obj) != jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, obj) {
		t.Error("the same object converted twice is two values")
	}
	// Another context has its own.
	if jsbinding.ToCallback[echo, echoCallback](newCtx(), f) == first {
		t.Error("two contexts have one value for a function")
	}
}

// A callback the runtime made is, given back to a script, the value it was
// made from.
func TestWrap_ACallbackIsWhatItWasMadeFrom(t *testing.T) {
	ctx := newCtx()
	f := evalJS(t, ctx, "(function f(s) { return s })")
	obj := evalJS(t, ctx, "({})")
	fromF := jsbinding.ToCallback[echo, echoCallback](ctx, f)
	fromObj := jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, obj)
	for name, c := range map[string]struct{ got, want goja.Value }{
		"held as the callback":       {jsbinding.WrapAs(ctx, fromF), f},
		"held as nothing":            {ctx.WrapAny(fromF), f},
		"nullable":                   {jsbinding.WrapNullable(ctx, fromF), f},
		"an object that is no func":  {jsbinding.WrapAs(ctx, fromObj), obj},
		"no callback":                {jsbinding.WrapAs[echo](ctx, nil), goja.Null()},
		"an element of a sequence":   {evalWith(t, ctx, jsbinding.WrapAs(ctx, []echo{fromF}), "x[0]"), f},
		"a value of a record":        {evalWith(t, ctx, jsbinding.WrapAs(ctx, map[string]echo{"k": fromF}), "x.k"), f},
		"behind an optional pointer": {jsbinding.WrapAs(ctx, &fromF), f},
	} {
		if !c.got.SameAs(c.want) {
			t.Errorf("%s: the callback is %v to a script, want %v", name, c.got, c.want)
		}
	}
}

// engineEcho is a callback an engine wrote that embeds a pointer to a
// Callback and has none.
type engineEcho struct{ *jsbinding.Callback }

func (engineEcho) Call(s string) string { return s }

// A callback of the engine's own that has no script's value behind it is
// what goja makes of it, and no panic.
func TestWrap_ACallbackOfTheEnginesOwn(t *testing.T) {
	ctx := newCtx()
	for name, made := range map[string]goja.Value{
		"a nil Callback":  jsbinding.WrapAs[echo](ctx, &engineEcho{}),
		"a zero Callback": jsbinding.WrapAs[echo](ctx, &echoCallback{}),
	} {
		if got := evalWith(t, ctx, made, "typeof x"); got.String() != "object" {
			t.Errorf("%s is a %s to a script, want an object", name, got)
		}
	}
}

// The runtime knows a function again without keeping it, or the value made
// for it: one the engine has let go of can be collected, and the function is
// a new value the next time.
func TestToCallback_KeepsNothingAlive(t *testing.T) {
	ctx := newCtx()
	f := evalJS(t, ctx, "(function f(s) { return s })")
	held := weak.Make(jsbinding.ToCallback[echo, echoCallback](ctx, f).(*echoCallback))
	for range 5 {
		runtime.GC()
	}
	if held.Value() != nil {
		t.Fatal("the runtime keeps a callback the engine has let go of")
	}
	// The function is converted as before, and is one value while it is held.
	again := jsbinding.ToCallback[echo, echoCallback](ctx, f)
	runtime.GC()
	if jsbinding.ToCallback[echo, echoCallback](ctx, f) != again || again.Call("x") != "x" {
		t.Error("a function is not known again after its first value was collected")
	}
	runtime.KeepAlive(again)

	// Nor does it keep the function: with its callback let go of, nothing of
	// the runtime's holds it.
	fn := weak.Make(evalJS(t, ctx, "(function g() {})").(*goja.Object))
	jsbinding.ToCallback[echo, echoCallback](ctx, fn.Value())
	evalJS(t, ctx, "0")
	for range 5 {
		runtime.GC()
	}
	if fn.Value() != nil {
		t.Error("the runtime keeps a function whose callback the engine has let go of")
	}

	// However many functions come and go, what the runtime remembers of them
	// does not grow without end.
	for i := range 5000 {
		jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, "(function () {})"))
		if i%1000 == 999 {
			runtime.GC()
		}
	}
	runtime.GC()
	jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, "(function () {})"))
	if n := ctx.CallbacksRemembered(); n > 2500 {
		t.Errorf("the runtime remembers %d callbacks after 5000 came and went", n)
	}
}
