package jsbinding_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-156: the conversion to a callback interface type. A callback interface
// with one operation is a Go interface with that operation as its method, and
// the generated package has a type for each that is one calling a script's
// object: the object itself where it can be called, and otherwise the
// property of it that is named as the operation is, read at each call.

// listener is a callback interface type as the generator declares one, and
// listenerCallback the type the bindings file has that calls an object for it.
type (
	listener         interface{ HandleEvent(s string) string }
	listenerCallback struct{ jsbinding.Callback }
)

func (f *listenerCallback) HandleEvent(s string) string {
	return jsbinding.ToDOMString[string](f.Ctx(), f.Invoke(f.Ctx().VM().ToValue(s)))
}

// toListener is the conversion the bindings name for listener.
func toListener(c *jsbinding.Ctx, v goja.Value) listener {
	return jsbinding.ToCallbackInterface[listener, listenerCallback]("handleEvent")(c, v)
}

func TestToCallbackInterface(t *testing.T) {
	checkConversion(t, "a callback interface", func(c *jsbinding.Ctx, v goja.Value) string {
		return toListener(c, v).HandleEvent("x")
	},
		// An object that can be called is called, with no this value, and
		// whatever handleEvent it has is not asked for.
		row{"(function (s) { return s + '!' })", `"x!"`},
		row{"(function (s) { 'use strict'; return String(this) })", `"undefined"`},
		row{"((s) => s + s)", `"xx"`},
		row{"Object.assign(function () { return 'itself' }, { handleEvent() { return 'its method' } })", `"itself"`},
		row{"Object.defineProperty(function () { return 'itself' }, 'handleEvent', { get() { throw new RangeError('read') } })", `"itself"`},
		// Any other object: its handleEvent is called, on the object.
		row{"({ handleEvent(s) { return s + '?' } })", `"x?"`},
		row{"({ p: 'o', handleEvent(s) { 'use strict'; return this.p + s } })", `"ox"`},
		row{"Object.create({ handleEvent() { return 'inherited' } })", `"inherited"`},
		row{"({ get handleEvent() { return () => 'got' } })", `"got"`},
		row{"new Proxy({}, { get(t, k) { return k === 'handleEvent' ? () => 'trapped' : undefined } })", `"trapped"`},
		row{"Object.assign([], { handleEvent() { return 'an array' } })", `"an array"`},
		// What it throws is thrown, and so is what reading it throws.
		row{"({ handleEvent() { throw new RangeError('no') } })", "threw RangeError: no"},
		row{"({ get handleEvent() { throw new RangeError('read') } })", "threw RangeError: read"},
		row{"({ handleEvent() { return Symbol() } })", "TypeError"},
		// An object whose handleEvent cannot be called: calling it is refused.
		row{"({})", "TypeError"}, row{"[]", "TypeError"}, row{"new Date(0)", "TypeError"},
		row{"({ handleEvent: 5 })", "TypeError"}, row{"({ handleEvent: {} })", "TypeError"},
		row{"({ handleEvent: null })", "TypeError"}, row{"({ HandleEvent() {} })", "TypeError"},
		// What is no object is refused, null and undefined with it.
		row{"null", "TypeError"}, row{"undefined", "TypeError"},
		row{"5", "TypeError"}, row{"'handleEvent'", "TypeError"}, row{"true", "TypeError"},
		row{"Symbol()", "TypeError"}, row{"10n", "TypeError"},
	)
}

// Any object is taken: the conversion reads nothing of it, and refuses only
// what is no object. What the object can do is found out when it is called.
func TestToCallbackInterface_TakesAnyObjectAndReadsNothing(t *testing.T) {
	checkConversion(t, "a callback interface, not called", func(c *jsbinding.Ctx, v goja.Value) string {
		if toListener(c, v) == nil {
			return "nil"
		}
		return "taken"
	},
		row{"({})", `"taken"`}, row{"[]", `"taken"`}, row{"(function () {})", `"taken"`},
		row{"({ handleEvent: 5 })", `"taken"`}, row{"new Date(0)", `"taken"`},
		row{"({ get handleEvent() { throw new RangeError('read') } })", `"taken"`},
		row{"new Proxy({}, { get() { throw new RangeError('trap') }, has() { throw new RangeError('trap') } })", `"taken"`},
		row{"null", "TypeError"}, row{"undefined", "TypeError"}, row{"5", "TypeError"}, row{"'s'", "TypeError"},
	)
}

// The method is read when the callback is called, and each time: one that is
// replaced between two calls is the one called, and a getter is run once a
// call.
func TestCallbackInterface_ReadsItsMethodAtEachCall(t *testing.T) {
	ctx := newCtx()
	l := toListener(ctx, evalJS(t, ctx, "var o = { handleEvent() { return 'first' } }; o"))
	if got := l.HandleEvent("x"); got != "first" {
		t.Errorf("the first call gave %q", got)
	}
	evalJS(t, ctx, "o.handleEvent = function () { return 'second' }")
	if got := l.HandleEvent("x"); got != "second" {
		t.Errorf("the call after the method was replaced gave %q, want what the new one returns", got)
	}
	evalJS(t, ctx, "var read = 0; Object.defineProperty(o, 'handleEvent', { get() { read++; return () => 'got' } })")
	l.HandleEvent("x")
	l.HandleEvent("x")
	if read := evalJS(t, ctx, "read").ToInteger(); read != 2 {
		t.Errorf("two calls read the method %d times, want 2", read)
	}
	// An object that could not be called when it was converted and has the
	// method by the time it is called is called.
	late := toListener(ctx, evalJS(t, ctx, "var late = {}; late"))
	evalJS(t, ctx, "late.handleEvent = function (s) { return 'late ' + s }")
	if got := late.HandleEvent("x"); got != "late x" {
		t.Errorf("a method the object was given after it was converted gave %q", got)
	}
}

// With no script running, a callback whose Go method returns an error gives
// the engine what went wrong as that error: a method that cannot be called is
// a TypeError, and what reading the method throws is what was thrown.
func TestCallbackInterface_TryInvoke(t *testing.T) {
	ctx := newCtx()
	of := func(js string) *jsbinding.Callback {
		return &toListener(ctx, evalJS(t, ctx, js)).(*listenerCallback).Callback
	}
	if v, err := of("({ p: 1, handleEvent(a, b) { return a + b + this.p } })").TryInvoke(ctx.VM().ToValue("a"), ctx.VM().ToValue("b")); err != nil || v.String() != "ab1" {
		t.Errorf("TryInvoke gave %v, %v", v, err)
	}
	for js, want := range map[string]string{
		"({})":                 "TypeError",
		"({ handleEvent: 5 })": "TypeError",
		"({ get handleEvent() { throw new RangeError('read') } })": "RangeError",
		"({ handleEvent() { throw new RangeError('no') } })":       "RangeError",
	} {
		_, err := of(js).TryInvoke()
		var thrown *goja.Exception
		if !errors.As(err, &thrown) {
			t.Errorf("TryInvoke of %s gave the error %v, want what a script would have been thrown", js, err)
			continue
		}
		if name := thrown.Value().ToObject(ctx.VM()).Get("name").String(); name != want {
			t.Errorf("TryInvoke of %s gave a %s, want a %s", js, name, want)
		}
	}
	// And a result converted is one end with them.
	n, err := jsbinding.TryCallAs(of("({})"), jsbinding.ToInteger[int32])
	var thrown *goja.Exception
	if n != 0 || !errors.As(err, &thrown) {
		t.Errorf("TryCallAs of an object with no method gave %d, %v, want 0 and a TypeError", n, err)
	}
	if n, err := jsbinding.TryCallAs(of("({ handleEvent() { return '7' } })"), jsbinding.ToInteger[int32]); n != 7 || err != nil {
		t.Errorf("TryCallAs gave %d, %v, want 7 and no error", n, err)
	}
}

// The same object is the same value each time, so the engine can find the
// listener it was given; and it is the object again to a script.
func TestToCallbackInterface_TheSameObjectIsTheSameValue(t *testing.T) {
	ctx := newCtx()
	o := evalJS(t, ctx, "({ handleEvent(s) { return s } })")
	p := evalJS(t, ctx, "({ handleEvent(s) { return s } })")
	f := evalJS(t, ctx, "(function (s) { return s })")
	first := toListener(ctx, o)
	if toListener(ctx, o) != first {
		t.Error("the same object converted twice is two values")
	}
	if toListener(ctx, p) == first {
		t.Error("two objects are one value")
	}
	seen := map[listener]int{first: 1}
	seen[toListener(ctx, o)]++
	seen[toListener(ctx, p)]++
	seen[toListener(ctx, f)]++
	seen[toListener(ctx, f)]++
	if len(seen) != 3 || seen[first] != 2 {
		t.Errorf("the objects as keys gave %v", seen)
	}
	// A function as a callback function and as a callback interface is a
	// value of each, and the callback function still calls it.
	asFunction := jsbinding.ToCallback[echo, echoCallback](ctx, f)
	if any(asFunction) == any(toListener(ctx, f)) || asFunction.Call("x") != "x" {
		t.Error("a function as a callback function and as a callback interface is one value")
	}
	// An object that a callback function type took as one that calls nothing
	// is, as a callback interface, one that calls its method.
	asNothing := jsbinding.ToCallbackOrNull[echo, echoCallback](ctx, o)
	if got := asNothing.Call("x"); got != "undefined" {
		t.Errorf("an object that cannot be called, as a callback function, gave %q, want what undefined converts to", got)
	}
	if got := first.HandleEvent("x"); got != "x" {
		t.Errorf("the object as a callback interface gave %q after it was a callback function", got)
	}
	// To a script it is what it was made from.
	for name, c := range map[string]struct{ got, want goja.Value }{
		"an object":   {jsbinding.WrapAs(ctx, first), o},
		"a function":  {jsbinding.WrapAs(ctx, toListener(ctx, f)), f},
		"nullable":    {jsbinding.WrapNullable(ctx, first), o},
		"no listener": {jsbinding.WrapAs[listener](ctx, nil), goja.Null()},
	} {
		if !c.got.SameAs(c.want) {
			t.Errorf("%s: the callback is %v to a script, want %v", name, c.got, c.want)
		}
	}
}

// Reading the operation runs a script where the property is a getter, and what
// stops that which no script can catch is the error too, as it is of the call
// (CATH-169): it was a panic, from a call that returns an error.
func TestCallbackInterface_TryInvoke_WhatNoScriptCanCatch(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.SetMaxCallStackSize(200)
	if err := vm.Set("interrupt", func() { vm.Interrupt("enough") }); err != nil {
		t.Fatal(err)
	}
	// tryInvoke is TryInvoke of the object js makes, and what it panicked
	// with where it did.
	tryInvoke := func(js string) (err error, panicked any) {
		cb := &toListener(ctx, evalJS(t, ctx, js)).(*listenerCallback).Callback
		defer func() { panicked = recover() }()
		_, err = cb.TryInvoke()
		return err, nil
	}
	runsAfter := func(what string) {
		t.Helper()
		if v, err := vm.RunString(`1 + 1`); err != nil || v.ToInteger() != 2 {
			t.Errorf("the script run after %s gave %v, %v, want 2", what, v, err)
		}
	}

	// Each is met in the getter the operation is read by, and in the method
	// that is called (CATH-186).
	for where, body := range map[string]string{"getter": "get handleEvent() { %s }", "method": "handleEvent() { %s }"} {
		object := func(does string) string { return "({ " + fmt.Sprintf(body, does) + " })" }

		var stopped *goja.StackOverflowError
		err, panicked := tryInvoke(object(`return (function again() { return again() + 1 })()`))
		if panicked != nil || !errors.As(err, &stopped) {
			t.Errorf("TryInvoke of an object whose %s never ends: error %v, panic %v, want a stack overflow error", where, err, panicked)
		}
		runsAfter("a " + where + " that met the limit")

		var interrupted *goja.InterruptedError
		err, panicked = tryInvoke(object(`interrupt(); for (;;) {}`))
		if panicked != nil || !errors.As(err, &interrupted) {
			t.Errorf("TryInvoke of an object whose %s is interrupted: error %v, panic %v, want the interrupt", where, err, panicked)
		}
		// With no script running the interrupt is spent.
		runsAfter("a " + where + " that was interrupted")
	}
}

// Inside a script's run an interrupt is not spent by the call that met it:
// the engine is told of it as the error, and the script that called the
// engine is stopped by it too, whether it was met in the getter or in the
// method (CATH-186).
func TestCallbackInterface_TryInvoke_AnInterruptInsideAScriptStopsTheScript(t *testing.T) {
	for where, object := range map[string]string{
		"getter": `({ get handleEvent() { interrupt(); for (;;) {} } })`,
		"method": `({ handleEvent() { interrupt(); for (;;) {} } })`,
	} {
		ctx := newCtx()
		vm := ctx.VM()
		vm.Set("interrupt", func() { vm.Interrupt("enough") })
		var told error
		called := false
		vm.Set("call", func(call goja.FunctionCall) goja.Value {
			cb := &toListener(ctx, call.Argument(0)).(*listenerCallback).Callback
			_, told = cb.TryInvoke()
			called = true
			return goja.Undefined()
		})
		_, err := vm.RunString(`var after = false; call(` + object + `); after = true`)
		var interrupted *goja.InterruptedError
		if !called || !errors.As(told, &interrupted) {
			t.Errorf("%s: the engine was told %v (called: %v), want the interrupt", where, told, called)
		}
		if interrupted = nil; !errors.As(err, &interrupted) {
			t.Errorf("%s: the script that called the engine ended with %v, want the interrupt", where, err)
		}
		vm.ClearInterrupt()
		if after := vm.Get("after"); after == nil || after.ToBoolean() {
			t.Errorf("%s: the script went on after the call that was interrupted (after is %v)", where, after)
		}
	}
}

// What the method threw is the engine's error as the exception it was: the
// value the script threw, and the stack of where it threw it, which is what
// the same function called with nothing between gives (CATH-186). So it is of
// what reading the method throws. What is thrown need be no Error: a number
// and a plain object have no stack of their own, and the exception has the
// one they were thrown with.
func TestCallbackInterface_TryInvoke_GivesTheExceptionAsItWasThrown(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	if _, err := vm.RunScript("listener.js", `var thrown;
var method = { handleEvent: function handle() {
	thrown = new RangeError("no"); throw thrown } };
var getter = { get handleEvent() {
	thrown = new RangeError("read"); throw thrown } };
var number = { handleEvent: function handle() {
	thrown = 5; throw thrown } };
var object = { handleEvent: function handle() {
	thrown = { why: "no" }; throw thrown } };
var numberRead = { get handleEvent() {
	thrown = 6; throw thrown } };`); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ says, frame string }{
		"method":     {"RangeError: no\n", "at handle (listener.js:3:"},
		"getter":     {"RangeError: read\n", "at handleEvent (listener.js:5:"},
		"number":     {"5\n", "at handle (listener.js:7:"},
		"object":     {"[object Object]\n", "at handle (listener.js:9:"},
		"numberRead": {"6\n", "at handleEvent (listener.js:11:"},
	} {
		_, err := (&toListener(ctx, vm.Get(name)).(*listenerCallback).Callback).TryInvoke()
		var ex *goja.Exception
		if !errors.As(err, &ex) {
			t.Errorf("%s: TryInvoke gave the error %v, want the exception", name, err)
			continue
		}
		if !ex.Value().SameAs(vm.Get("thrown")) {
			t.Errorf("%s: the exception's value is %v, want what the script threw", name, ex.Value())
		}
		if !strings.HasPrefix(ex.String(), c.says) || !strings.Contains(ex.String(), c.frame) || strings.Count(ex.String(), "\n\tat ") != 1 {
			t.Errorf("%s: the exception is\n%s\nwant %q and one frame, %q", name, ex.String(), c.says, c.frame)
		}
	}
	// The method called as a function, with nothing of a callback
	// interface's between, gives the same text.
	handle, _ := goja.AssertFunction(vm.Get("method").ToObject(vm).Get("handleEvent"))
	_, direct := ctx.TryInvoke(handle, vm.Get("method"))
	_, through := (&toListener(ctx, vm.Get("method")).(*listenerCallback).Callback).TryInvoke()
	if direct == nil || through == nil || direct.Error() != through.Error() {
		t.Errorf("called through the callback interface the error is\n%v\nand called as a function\n%v", through, direct)
	}
}

// Reading the operation and calling it are one run: a promise job the getter
// queued has not run when the method is called, and has when the call
// returns.
func TestCallbackInterface_ReadAndCallAreOneRun(t *testing.T) {
	ctx := newCtx()
	cb := &toListener(ctx, evalJS(t, ctx, `({
		get handleEvent() {
			Promise.resolve().then(function () { globalThis.jobRan = true })
			return function () { return String(globalThis.jobRan === true) }
		}
	})`)).(*listenerCallback).Callback
	v, err := cb.TryInvoke()
	if err != nil || v.String() != "false" {
		t.Errorf("the method saw the getter's job as run: %v, %v; want it not run yet", v, err)
	}
	if ctx.VM().GlobalObject().Get("jobRan") == nil {
		t.Error("the job the getter queued has not run when TryInvoke returned")
	}
}

// And so it has where the getter does not give a method: a job it queued has
// run when TryInvoke returns the error of a getter that throws, or of one
// that gives what cannot be called (CATH-186).
func TestCallbackInterface_ReadAndCallAreOneRun_WhereTheReadFails(t *testing.T) {
	for name, c := range map[string]struct{ then, want string }{
		"a getter that throws":         {`throw new RangeError("read")`, "RangeError"},
		"a getter that gives a number": {`return 5`, "TypeError"},
	} {
		ctx := newCtx()
		cb := &toListener(ctx, evalJS(t, ctx, `({
			get handleEvent() {
				Promise.resolve().then(function () { globalThis.jobRan = true })
				`+c.then+`
			}
		})`)).(*listenerCallback).Callback
		_, err := cb.TryInvoke()
		var thrown *goja.Exception
		if !errors.As(err, &thrown) {
			t.Errorf("%s: TryInvoke gave the error %v, want what a script would have been thrown", name, err)
		} else if got := thrown.Value().ToObject(ctx.VM()).Get("name").String(); got != c.want {
			t.Errorf("%s: TryInvoke gave a %s, want a %s", name, got, c.want)
		}
		if ran := ctx.VM().GlobalObject().Get("jobRan"); ran == nil || !ran.ToBoolean() {
			t.Errorf("%s: the job the getter queued has not run when TryInvoke returned", name)
		}
	}
}

// A callback interface value the engine wrote itself is, to a script, what
// goja makes of the Go value, and given back to the engine it is never the
// engine's value again. What it is then goes by the kind of Go value.
type (
	structListener struct{}
	funcListener   func(string) string
	intListener    int
)

func (*structListener) HandleEvent(s string) string { return "a struct's " + s }
func (f funcListener) HandleEvent(s string) string  { return f(s) }
func (intListener) HandleEvent(s string) string     { return "an int's " + s }

func TestCallbackInterface_AValueOfTheEnginesOwn(t *testing.T) {
	for name, c := range map[string]struct {
		engines     listener
		seen, given string
	}{
		// A pointer to a struct is an object with the Go method's name and
		// not the operation's: given back it is a new value, which has no
		// method to call.
		"a pointer to a struct": {&structListener{}, "object|function|undefined", "TypeError"},
		// A Go func is a function: given back it is a new value that calls
		// it, and throws nothing.
		"a func": {funcListener(func(s string) string { return "a func's " + s }), "function|undefined|undefined", `"new|a func's x"`},
		// What goja makes no object of is refused where it is converted.
		"an integer": {intListener(3), "number|undefined|undefined", "TypeError"},
	} {
		ctx := newCtx()
		ctx.VM().Set("engines", jsbinding.WrapAs[listener](ctx, c.engines))
		if seen := evalJS(t, ctx, `[typeof engines, typeof engines.HandleEvent, typeof engines.handleEvent].join("|")`).String(); seen != c.seen {
			t.Errorf("%s is %s to a script, want %s", name, seen, c.seen)
		}
		converted := false
		checkConversionIn(t, ctx, name+" given back", func(ctx *jsbinding.Ctx, v goja.Value) string {
			l := toListener(ctx, v)
			converted = true
			is := "new"
			if _, made := l.(*listenerCallback); !made {
				is = "the engine's"
			}
			return is + "|" + l.HandleEvent("x")
		}, row{"engines", c.given})
		// The integer is refused by the conversion, and the struct by the
		// call.
		if wantConverted := name != "an integer"; converted != wantConverted {
			t.Errorf("%s given back: converted is %v, want %v", name, converted, wantConverted)
		}
	}
}
