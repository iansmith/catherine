package jsbinding_test

import (
	"errors"
	"fmt"
	"reflect"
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

// listenerCallbackOf is the Callback of the listener v converts to: what the
// bindings' type embeds, which a Go method that returns an error calls.
func listenerCallbackOf(ctx *jsbinding.Ctx, v goja.Value) *jsbinding.Callback {
	return &toListener(ctx, v).(*listenerCallback).Callback
}

// thrownName is the name of what a script was thrown, where err, the error
// of a call, is that: "" where it is no exception, or one with no name.
func thrownName(err error) string {
	var thrown *goja.Exception
	if !errors.As(err, &thrown) {
		return ""
	}
	obj, ok := thrown.Value().(*goja.Object)
	if !ok || obj.Get("name") == nil {
		return ""
	}
	return obj.Get("name").String()
}

// endless is a call of a function that calls itself without end, and so
// meets the call stack's limit.
const endless = `(function again() { return again() + 1 })()`

// interruptible gives the scripts of ctx a function, interrupt, that
// interrupts the runtime they run in.
func interruptible(t *testing.T, ctx *jsbinding.Ctx) {
	t.Helper()
	vm := ctx.VM()
	if err := vm.Set("interrupt", func() { vm.Interrupt("enough") }); err != nil {
		t.Fatal(err)
	}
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
		return listenerCallbackOf(ctx, evalJS(t, ctx, js))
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
		if name := thrownName(err); name != want {
			t.Errorf("TryInvoke of %s gave the error %v (a script was thrown a %q), want a %s a script would have been thrown", js, err, name, want)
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
	interruptible(t, ctx)
	// tryInvoke is TryInvoke of the object js makes, and what it panicked
	// with where it did.
	tryInvoke := func(js string) (err error, panicked any) {
		cb := listenerCallbackOf(ctx, evalJS(t, ctx, js))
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
		err, panicked := tryInvoke(object(`return ` + endless))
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
// method, or was there already when the engine made the call (a watchdog's,
// or the engine's own): then the method is not run at all. Only a script meets
// an interrupt, so where the call runs none, the object having no getter and
// no method, the engine is told what it is told with no interrupt, a
// TypeError, and the script that called it is stopped all the same
// (CATH-186).
func TestCallbackInterface_TryInvoke_AnInterruptInsideAScriptStopsTheScript(t *testing.T) {
	for where, c := range map[string]struct {
		object  string
		pending bool
		// told is the name of the exception the engine is told of, where it
		// is one and not the interrupt.
		told string
	}{
		"getter":                 {object: `({ get handleEvent() { interrupt(); for (;;) {} } })`},
		"method":                 {object: `({ handleEvent() { interrupt(); for (;;) {} } })`},
		"the call, of a method":  {object: `({ handleEvent() { globalThis.ran = true } })`, pending: true},
		"the call, of a getter":  {object: `({ get handleEvent() { globalThis.ran = true; return function () {} } })`, pending: true},
		"the call, of no method": {object: `({})`, pending: true, told: "TypeError"},
	} {
		ctx := newCtx()
		vm := ctx.VM()
		interruptible(t, ctx)
		var told error
		called := false
		if err := vm.Set("call", func(call goja.FunctionCall) goja.Value {
			cb := listenerCallbackOf(ctx, call.Argument(0))
			if c.pending {
				vm.Interrupt("enough")
			}
			_, told = cb.TryInvoke()
			called = true
			return goja.Undefined()
		}); err != nil {
			t.Fatal(err)
		}
		_, err := vm.RunString(`var after = false; call(` + c.object + `); after = true`)
		var interrupted *goja.InterruptedError
		switch {
		case !called:
			t.Errorf("%s: the engine's call did not return", where)
		case c.told != "":
			if name := thrownName(told); name != c.told {
				t.Errorf("%s: the engine was told %v (a %s), want a %s", where, told, name, c.told)
			}
		case !errors.As(told, &interrupted):
			t.Errorf("%s: the engine was told %v, want the interrupt", where, told)
		}
		if interrupted = nil; !errors.As(err, &interrupted) {
			t.Errorf("%s: the script that called the engine ended with %v, want the interrupt", where, err)
		}
		vm.ClearInterrupt()
		if after := vm.Get("after"); after == nil || after.ToBoolean() {
			t.Errorf("%s: the script went on after the call that was interrupted (after is %v)", where, after)
		}
		if ran := vm.Get("ran"); ran != nil {
			t.Errorf("%s: the object's script ran with the interrupt there already (ran is %v)", where, ran)
		}
	}
}

// What the method threw is the engine's error as the exception it was: the
// value the script threw, and the stack of where it threw it, which is what
// the same function called with nothing between gives (CATH-186). So it is of
// what reading the method throws. What is thrown need be no Error a script
// made: a number and a plain object have no stack of their own, nor has an
// Error that Go made with no script running, and the exception has the one
// they were thrown with.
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
	thrown = 6; throw thrown } };
var madeByGo = { handleEvent: function handle() {
	thrown = made; throw thrown } };`); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("made", vm.NewTypeError("pre")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ says, frame string }{
		"method":     {"RangeError: no\n", "at handle (listener.js:3:"},
		"getter":     {"RangeError: read\n", "at handleEvent (listener.js:5:"},
		"number":     {"5\n", "at handle (listener.js:7:"},
		"object":     {"[object Object]\n", "at handle (listener.js:9:"},
		"numberRead": {"6\n", "at handleEvent (listener.js:11:"},
		"madeByGo":   {"TypeError: pre\n", "at handle (listener.js:13:"},
	} {
		_, err := listenerCallbackOf(ctx, vm.Get(name)).TryInvoke()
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
	// interface's between, gives the same text, whatever it throws.
	for _, name := range []string{"method", "number", "object", "madeByGo"} {
		handle, _ := goja.AssertFunction(vm.Get(name).ToObject(vm).Get("handleEvent"))
		_, direct := ctx.TryInvoke(handle, vm.Get(name))
		_, through := listenerCallbackOf(ctx, vm.Get(name)).TryInvoke()
		if direct == nil || through == nil || direct.Error() != through.Error() {
			t.Errorf("%s: called through the callback interface the error is\n%v\nand called as a function\n%v", name, through, direct)
		}
	}
}

// A stack overflow inside a script's run is the engine's error too, and is
// spent by the call that met it, as an interrupt is not: the script that
// called the engine goes on.
func TestCallbackInterface_TryInvoke_AStackOverflowInsideAScriptIsTheEnginesError(t *testing.T) {
	for where, object := range map[string]string{
		"getter": `({ get handleEvent() { return ` + endless + ` } })`,
		"method": `({ handleEvent() { return ` + endless + ` } })`,
	} {
		ctx := newCtx()
		vm := ctx.VM()
		vm.SetMaxCallStackSize(200)
		var told error
		if err := vm.Set("call", func(call goja.FunctionCall) goja.Value {
			_, told = listenerCallbackOf(ctx, call.Argument(0)).TryInvoke()
			return goja.Undefined()
		}); err != nil {
			t.Fatal(err)
		}
		after, err := vm.RunString(`call(` + object + `); "after"`)
		var stopped *goja.StackOverflowError
		if !errors.As(told, &stopped) {
			t.Errorf("%s: the engine was told %v, want a stack overflow error", where, told)
		}
		if err != nil || after.String() != "after" {
			t.Errorf("%s: the script that called the engine gave %v, %v, want it to go on", where, after, err)
		}
	}
}

// Reading the operation and calling it are one run: a promise job the getter
// queued has not run when the method is called, and has when the call
// returns.
func TestCallbackInterface_ReadAndCallAreOneRun(t *testing.T) {
	ctx := newCtx()
	cb := listenerCallbackOf(ctx, evalJS(t, ctx, `({
		get handleEvent() {
			Promise.resolve().then(function () { globalThis.jobRan = true })
			return function () { return String(globalThis.jobRan === true) }
		}
	})`))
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
		cb := listenerCallbackOf(ctx, evalJS(t, ctx, `({
			get handleEvent() {
				Promise.resolve().then(function () { globalThis.jobRan = true })
				`+c.then+`
			}
		})`))
		_, err := cb.TryInvoke()
		if got := thrownName(err); got != c.want {
			t.Errorf("%s: TryInvoke gave the error %v (a script was thrown a %q), want a %s a script would have been thrown", name, err, got, c.want)
		}
		if ran := ctx.VM().GlobalObject().Get("jobRan"); ran == nil || !ran.ToBoolean() {
			t.Errorf("%s: the job the getter queued has not run when TryInvoke returned", name)
		}
	}
}

// A callback interface value the engine wrote itself is, to a script, what
// the runtime makes of the Go value (WrapAs), which is no callback, and given
// back to the engine it is never the engine's value again. What it is then
// goes by the Go value. (shape is an interface of another test's: a Go
// interface type, which a string does not convert to.)
type (
	structListener  struct{}
	nodeListener    struct{}
	exposedListener interface {
		listener
		InterfaceName() string
	}
	// known is the Go type of an exposed interface, Known, and knownListener
	// an object of it that does not say so: the engine returns it as a
	// known before it gives it as a listener. knownSlice is one Go cannot
	// compare, which no context remembers a wrapper of.
	known interface {
		listener
		Known()
	}
	knownListener   struct{}
	knownSlice      []string
	funcListener    func(string) string
	shapeListener   func(shape) string
	valueListener   struct{}
	sliceListener   []string
	mapListener     map[string]string
	entryListener   map[string]any
	keyedListener   map[int]string
	arrayListener   [2]string
	unknownListener struct{}
	uintptrListener uintptr
	intNodeListener int
	chanListener    chan int
	intListener     int
	floatListener   float64
	boolListener    bool
	stringListener  string
)

func (*structListener) HandleEvent(s string) string  { return "a struct's " + s }
func (*nodeListener) HandleEvent(s string) string    { return "a node's " + s }
func (*knownListener) HandleEvent(s string) string   { return "a known one's " + s }
func (*knownListener) Known()                        {}
func (knownSlice) HandleEvent(s string) string       { return "a known slice's " + s }
func (knownSlice) Known()                            {}
func (*nodeListener) InterfaceName() string          { return "Node" }
func (f funcListener) HandleEvent(s string) string   { return f(s) }
func (f shapeListener) HandleEvent(string) string    { return f(nil) }
func (valueListener) HandleEvent(s string) string    { return "a value's " + s }
func (sliceListener) HandleEvent(s string) string    { return "a slice's " + s }
func (mapListener) HandleEvent(s string) string      { return "a map's " + s }
func (entryListener) HandleEvent(s string) string    { return "the Go method's " + s }
func (keyedListener) HandleEvent(s string) string    { return "a keyed map's " + s }
func (arrayListener) HandleEvent(s string) string    { return "an array's " + s }
func (*unknownListener) HandleEvent(s string) string { return "an unknown listener's " + s }
func (uintptrListener) HandleEvent(s string) string  { return "a uintptr's " + s }
func (intNodeListener) HandleEvent(s string) string  { return "an integer node's " + s }
func (chanListener) HandleEvent(s string) string     { return "a chan's " + s }
func (intNodeListener) InterfaceName() string        { return "Node" }
func (*unknownListener) InterfaceName() string       { return "Nope" }
func (intListener) HandleEvent(s string) string      { return "an int's " + s }
func (floatListener) HandleEvent(s string) string    { return "a float's " + s }
func (boolListener) HandleEvent(s string) string     { return "a bool's " + s }
func (stringListener) HandleEvent(s string) string   { return "a string's " + s }

// An object that says it is of an interface the context has no binding for,
// nor for one it inherits from, is given to no script: wrapping it is a
// TypeError, as it is of any object.
func TestCallbackInterface_AValueOfTheEnginesOwn_OfNoInterfaceTheContextHas(t *testing.T) {
	ctx := newCtx()
	if err := ctx.VM().Set("wrap", func() goja.Value { return jsbinding.WrapAs[listener](ctx, &unknownListener{}) }); err != nil {
		t.Fatal(err)
	}
	if got := evalJS(t, ctx, `(function () { try { wrap() } catch (e) { return e.name + ": " + e.message } return "wrapped" })()`).String(); got != `TypeError: no binding for interface "Nope", nor for an interface it inherits from` {
		t.Errorf("wrapping it gave %q, want the TypeError of no binding", got)
	}
}

func TestCallbackInterface_AValueOfTheEnginesOwn(t *testing.T) {
	for name, c := range map[string]struct {
		engines listener
		// seen is what a script finds it to be: its type, and the types of
		// what it has under the Go method's name and the operation's.
		seen string
		// converts is whether the conversion takes it when it is given
		// back, and given what that and a call of the result then give.
		converts bool
		given    string
	}{
		// A pointer to a struct that is an object of no interface is an
		// object with the Go method's name and not the operation's: given
		// back it is a new value, which has no method to call.
		"a pointer to a struct": {&structListener{}, "object|function|undefined", true, "TypeError"},
		// So is a struct, and so are a slice and a map, which are the array
		// and the plain object of a sequence and a record, with neither
		// name.
		"a struct": {valueListener{}, "object|function|undefined", true, "TypeError"},
		"a slice":  {sliceListener{"a"}, "object|undefined|undefined", true, "TypeError"},
		"a map":    {mapListener{"a": "b"}, "object|undefined|undefined", true, "TypeError"},
		// A map whose keys are no strings is no record, and an array no
		// sequence: each is goja's object of it, as a struct is.
		"a map of other keys": {keyedListener{1: "a"}, "object|function|undefined", true, "TypeError"},
		"an array":            {arrayListener{"a", "b"}, "object|function|undefined", true, "TypeError"},
		// So is a uintptr, which is no integer the runtime gives as a
		// number.
		"a uintptr": {uintptrListener(3), "object|function|undefined", true, "TypeError"},
		"a chan":    {make(chanListener), "object|function|undefined", true, "TypeError"},
		// A pointer to what is no struct is what it points to.
		"a pointer to an integer": {new(intListener), "number|undefined|undefined", false, "TypeError"},
		// A map's entries are the properties, so one with an entry of the
		// operation's name that is a func is called: the entry, and not the
		// Go method.
		"a map with the entry": {entryListener{"handleEvent": func(s string) string { return "an entry's " + s }}, "object|undefined|function", true, `"new|an entry's x"`},
		// A nil pointer is null, which is no callback interface value.
		"a nil pointer": {(*structListener)(nil), "null|undefined|undefined", false, "TypeError"},
		// One that is an object of an interface is wrapped as that, and is
		// what any object of the interface is: called where the interface
		// has an operation of the name.
		"an object of an interface": {&nodeListener{}, "object|undefined|function", true, `"new|a node's x"`},
		// So is one that says nothing, which the context has wrapped as an
		// interface already: it is that wrapper from then on.
		"a pointer seen as an interface before": {&knownListener{}, "object|undefined|function", true, `"new|a known one's x"`},
		// The context remembers a wrapper by the Go value, and so only of a
		// value Go can compare: a slice it gave as an object of an
		// interface before is an array to the next script.
		"a slice seen as an interface before": {knownSlice{"a"}, "object|undefined|undefined", true, "TypeError"},
		// Whatever Go kind it is: an integer that says so is no number.
		"an integer of an interface": {intNodeListener(3), "object|undefined|function", true, `"new|an integer node's x"`},
		// A Go func is a function, which goja calls with each argument
		// converted to the func's parameter type: given back it is a new
		// value that calls it where the arguments convert, and is refused
		// by the call where one does not.
		"a func":                         {funcListener(func(s string) string { return "a func's " + s }), "function|undefined|undefined", true, `"new|a func's x"`},
		"a func of what a string is not": {shapeListener(func(shape) string { t.Error("called"); return "" }), "function|undefined|undefined", true, "TypeError"},
		// A number, a boolean or a string is given as that, and is refused
		// where it is converted.
		"an integer": {intListener(3), "number|undefined|undefined", false, "TypeError"},
		"a float":    {floatListener(1.5), "number|undefined|undefined", false, "TypeError"},
		"a boolean":  {boolListener(true), "boolean|undefined|undefined", false, "TypeError"},
		"a string":   {stringListener("s"), "string|undefined|undefined", false, "TypeError"},
	} {
		ctx := newCtx()
		ctx.Expose([]jsbinding.ExposedBinding{
			{Name: "Node", Type: reflect.TypeFor[exposedListener](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
				jsbinding.Operation(i, "handleEvent", 1, func(n exposedListener, call goja.FunctionCall) goja.Value {
					return c.VM().ToValue(n.HandleEvent(call.Argument(0).String()))
				})
			}},
			{Name: "Known", Type: reflect.TypeFor[known](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
				jsbinding.Operation(i, "handleEvent", 1, func(n known, call goja.FunctionCall) goja.Value {
					return c.VM().ToValue(n.HandleEvent(call.Argument(0).String()))
				})
			}},
		})
		// The engine has returned a known as that before, to this context's
		// scripts: it was an object of Known then, whatever it is now.
		if before, is := c.engines.(known); is {
			if err := ctx.VM().Set("before", jsbinding.WrapAs[known](ctx, before)); err != nil {
				t.Fatal(err)
			}
			if tag := evalJS(t, ctx, `Object.prototype.toString.call(before)`).String(); tag != "[object Known]" {
				t.Errorf("%s, given as a Known, is %s", name, tag)
			}
		}
		if err := ctx.VM().Set("engines", jsbinding.WrapAs[listener](ctx, c.engines)); err != nil {
			t.Fatal(err)
		}
		if seen := evalJS(t, ctx, `[engines === null ? "null" : typeof engines, typeof Object(engines).HandleEvent, typeof Object(engines).handleEvent].join("|")`).String(); seen != c.seen {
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
		if converted != c.converts {
			t.Errorf("%s given back: the conversion took it is %v, want %v", name, converted, c.converts)
		}
	}
}

// What a context remembers of a value is its own: one that another context
// gave a script as an object of an interface is, to this one, a value it has
// not seen.
func TestCallbackInterface_AValueOfTheEnginesOwn_SeenInAnotherContext(t *testing.T) {
	expose := func(ctx *jsbinding.Ctx) {
		ctx.Expose([]jsbinding.ExposedBinding{
			{Name: "Known", Type: reflect.TypeFor[known](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
		})
	}
	other, ctx := newCtx(), newCtx()
	expose(other)
	expose(ctx)
	engines := &knownListener{}
	if err := other.VM().Set("before", jsbinding.WrapAs[known](other, engines)); err != nil {
		t.Fatal(err)
	}
	if err := ctx.VM().Set("engines", jsbinding.WrapAs[listener](ctx, engines)); err != nil {
		t.Fatal(err)
	}
	if is := evalJS(t, ctx, `[Object.prototype.toString.call(engines), typeof engines.HandleEvent, typeof engines.handleEvent].join("|")`).String(); is != "[object Object]|function|undefined" {
		t.Errorf("a pointer another context gave as a Known is %s to this one's script, want goja's object of it", is)
	}
}

// The names a script finds on goja's object of a Go value are goja's, and a
// runtime the engine gave a field name mapper has them under the mapper's:
// under one that makes the Go method handleEvent the engine's value has the
// operation, and given back it is a new value that calls it.
func TestCallbackInterface_AValueOfTheEnginesOwn_UnderAFieldNameMapper(t *testing.T) {
	vm := goja.New()
	vm.SetFieldNameMapper(goja.UncapFieldNameMapper())
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	if err := vm.Set("engines", jsbinding.WrapAs[listener](ctx, &structListener{})); err != nil {
		t.Fatal(err)
	}
	if seen := evalJS(t, ctx, `[typeof engines, typeof engines.HandleEvent, typeof engines.handleEvent].join("|")`).String(); seen != "object|undefined|function" {
		t.Errorf("a pointer to a struct is %s to a script, want object|undefined|function", seen)
	}
	l := toListener(ctx, evalJS(t, ctx, `engines`))
	if _, made := l.(*listenerCallback); !made {
		t.Errorf("given back it is %T, want a new value", l)
	}
	if got := l.HandleEvent("x"); got != "a struct's x" {
		t.Errorf("the call of it gave %q, want the Go method's", got)
	}
}
