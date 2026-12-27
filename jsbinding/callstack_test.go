package jsbinding_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// reentrant is a script that calls back into the engine without end, or 100,000
// deep, by what it does it through. take converts its argument as a dictionary with one
// member, and name as a DOMString.
var reentrant = map[string]string{
	"a member's getter": `var o = { get not() { return take(o) } }; take(o)`,
	"toString":          `var o = { toString: function () { return name(o) } }; name(o)`,
	"forEach":           `function again() { [1].forEach(again) } again()`,
	"a built-in":        `var a = []; a.join = Array.prototype.toString; a.toString()`,
	"next":              `var it = { next: Iterator.prototype.toArray }; it.next()`,
	"a proxy's target":  `var t = {}, p = new Proxy(t, {}); Object.setPrototypeOf(t, p); p.x`,
	"a proxy's handler": `var h = {}, q = new Proxy({}, h); Object.setPrototypeOf(h, q); q.x`,
	"a proxy's trap":    `var r = {}, u = new Proxy(function () {}, r); r.apply = u; u()`,
	"a constructor":     `var C = class extends Object {}; Object.setPrototypeOf(C, new Proxy(C, {})); new C`,
	"flat":              `var f = []; f[0] = f; f.flat(Infinity)`,
	"nested arrays":     `var n = []; for (var i = 0; i < 100000; i++) n = [n]; String(n)`,
	"a reviver":         `JSON.parse("[".repeat(100000) + "]".repeat(100000), function (k, v) { return v })`,
	"stringify":         `var s = {}; for (var i = 0; i < 100000; i++) s = {s}; JSON.stringify(s)`,
	"binds":             `var b; function bound() { return b() } b = bound; for (var i = 0; i < 1000; i++) b = b.bind(null); bound()`,
	"a name's getter":   `Object.defineProperty(Array.prototype.forEach, "name", { get() { throw 1 }, configurable: true }); function named() { [1].forEach(named) } named()`,
	"yield*":            `function* again() { yield* again() } again().next()`,
	"a plain function":  `function again() { return again() + 1 } again()`,
}

// reentrantCtx is a context whose global has take and name.
func reentrantCtx(t testing.TB) *jsbinding.Ctx {
	ctx := newCtx()
	for name, fn := range map[string]func(goja.FunctionCall) goja.Value{
		"take": func(call goja.FunctionCall) goja.Value {
			obj := jsbinding.DictionaryObject(ctx, call.Argument(0), "Opts")
			jsbinding.Member(ctx, obj, "not", jsbinding.ToDOMString[string])
			return goja.Undefined()
		},
		"name": func(call goja.FunctionCall) goja.Value {
			return ctx.VM().ToValue(jsbinding.ToDOMString[string](ctx, call.Argument(0)))
		},
	} {
		if err := ctx.VM().Set(name, fn); err != nil {
			t.Fatal(err)
		}
	}
	return ctx
}

// reentrantRow names the row of reentrant a child process is to run.
const reentrantRow = "CATH169_REENTRANT_ROW"

// leastStack is the stack a child process has. Go's stack grows by doubling,
// under a limit of a gigabyte where pointers are 64 bits and a quarter of that
// where they are 32: 512 MB to use in the one and 128 MB in the other. A limit
// met in this is met in both.
const leastStack = 64 << 20

// depthJS declares depth(n), which calls itself n deep.
const depthJS = `function depth(n) { return n === 0 ? 0 : 1 + depth(n - 1) }`

// isOverflow is whether err is what a script that calls too deep throws, the
// RangeError of a browser.
func isOverflow(err error) bool {
	var thrown *goja.Exception
	return errors.As(err, &thrown) && thrown.Value().String() == "RangeError: Maximum call stack size exceeded"
}

// wantOverflow fails t unless js ends with a stack overflow error.
func wantOverflow(t *testing.T, ctx *jsbinding.Ctx, js string) {
	t.Helper()
	_, err := ctx.VM().RunString(js)
	if !isOverflow(err) {
		t.Errorf("%s ended with %v, want a stack overflow error", js, err)
	}
}

// A script that re-enters the engine without end is stopped by the limit a
// context sets, and the host is given an error. Without the limit the program
// runs out of stack, which nothing recovers from, or (the plain function,
// whose calls are not on Go's stack) runs until memory is gone. So each row
// runs in a process of its own, for no more than a minute: one that dies or
// is killed fails this test and no other.
func TestCallStack_AScriptThatReentersWithoutEndIsStopped(t *testing.T) {
	if row := os.Getenv(reentrantRow); row != "" {
		debug.SetMaxStack(leastStack)
		ctx := reentrantCtx(t)
		_, err := ctx.VM().RunString(reentrant[row])
		// And no conversion is left half done: the same context converts
		// again. (The promise jobs of the run are another matter:
		// TestCallStack_PromiseJobs.)
		after, afterErr := ctx.VM().RunString(`take({ not: "a" }); name("b")`)
		// And the script itself can catch it, and goes on.
		caught, caughtErr := ctx.VM().RunString(`
			globalThis.ended = [];
			try { try { ` + reentrant[row] + ` } finally { ended.push("finally") } } catch (e) { ended.push(e instanceof RangeError) }
			ended.join()`)
		fmt.Printf("stopped: %v, after: %v %v, caught: %v %v\n", isOverflow(err), after, afterErr, caught, caughtErr)
		return
	}
	this := "-test.run=^" + t.Name() + "$"
	for row := range reentrant {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			within, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			// The child's own bound too: one whose parent is gone (a run
			// with a shorter -timeout) would never end by itself.
			child := exec.CommandContext(within, os.Args[0], this, "-test.timeout=1m")
			child.Env = append(os.Environ(), reentrantRow+"="+row)
			out, err := child.CombinedOutput()
			const want = "stopped: true, after: b <nil>, caught: finally,true <nil>\n"
			if err != nil || !strings.HasPrefix(string(out), want) {
				t.Errorf("the process ended with %v and wrote %.400s\nwant it to live and write %q", err, out, want)
			}
		})
	}
}

// The limit is the one the package names, and no lower than 10,000. V8 stops
// a small function between about 7,900 deep and 13,000, as it has optimised it
// or not (Node 22): a recursion 9,000 deep is one a script may well make.
func TestCallStack_TheLimitIsDeepEnough(t *testing.T) {
	if jsbinding.MaxCallStackSize < 10_000 {
		t.Errorf("MaxCallStackSize is %d, less than 10,000: V8 lets a small function call itself nearly 7,900 deep at the least", jsbinding.MaxCallStackSize)
	}
	ctx := newCtx()
	evalJS(t, ctx, depthJS)
	if got := evalJS(t, ctx, `depth(9000)`).ToInteger(); got != 9000 {
		t.Errorf("depth(9000) = %d", got)
	}
	wantOverflow(t, ctx, fmt.Sprintf(`depth(%d)`, jsbinding.MaxCallStackSize+1))
}

// A host that wants another limit sets it once the context is made, and that
// is the one that holds. One it set before is not kept: making a context
// sets the limit, the first time and each time after.
func TestCallStack_TheLimitSetLastHolds(t *testing.T) {
	vm := goja.New()
	vm.SetMaxCallStackSize(50)
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	evalJS(t, ctx, depthJS)
	if got := evalJS(t, ctx, `depth(60)`).ToInteger(); got != 60 {
		t.Errorf("depth(60) = %d under a limit of 50 set before the context was made", got)
	}

	vm.SetMaxCallStackSize(50)
	if got := evalJS(t, ctx, `depth(40)`).ToInteger(); got != 40 {
		t.Errorf("depth(40) = %d", got)
	}
	wantOverflow(t, ctx, `depth(60)`)

	jsbinding.NewCtx(vm, fakeEnv{})
	if got := evalJS(t, ctx, `depth(60)`).ToInteger(); got != 60 {
		t.Errorf("depth(60) = %d once a second context was made for the runtime", got)
	}
}

// A callback the engine calls from Go, with no script running, that meets the
// limit is the error of a call that returns one: in the function itself, and
// in the conversion of what it returned, which can run a script too.
func TestCallStack_ACallbackCalledFromGoReturnsTheError(t *testing.T) {
	ctx := newCtx()
	ctx.VM().SetMaxCallStackSize(200)
	callback := func(js string) *jsbinding.Callback {
		return &jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, js)).(*echoCallback).Callback
	}

	_, err := callback(`(function again() { return again() + 1 })`).TryInvoke()
	if !isOverflow(err) {
		t.Errorf("TryInvoke of a function that never ends: %v, want a stack overflow error", err)
	}

	circular := callback(`(function () { var o = { toString: function () { return String(o) } }; return o })`)
	_, err = jsbinding.TryCallAs(circular, jsbinding.ToDOMString[string])
	if !isOverflow(err) {
		t.Errorf("TryCallAs of a result whose conversion never ends: %v, want a stack overflow error", err)
	}

	// What a script throws in the conversion is the error still.
	throws := callback(`(function () { return { toString: function () { throw new RangeError("no") } } })`)
	var thrown *goja.Exception
	if _, err = jsbinding.TryCallAs(throws, jsbinding.ToDOMString[string]); !errors.As(err, &thrown) {
		t.Errorf("TryCallAs of a result whose conversion throws: %v, want the exception", err)
	}
}

// What stops the conversion of a callback's result is the error where goja
// would make it one at a boundary of its own, and a panic where it would not.
func TestTryCallAs_WhatNoScriptCanCatch(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	interruptible(t, ctx)
	callback := func(js string) *jsbinding.Callback {
		return &jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, js)).(*echoCallback).Callback
	}
	runsAfter := func(t *testing.T, what string) {
		t.Helper()
		if v, err := vm.RunString(`1 + 1`); err != nil || v.ToInteger() != 2 {
			t.Errorf("the script run after %s gave %v, %v, want 2", what, v, err)
		}
	}
	nothing := callback(`(function () {})`)

	// An interrupt is the error, and with no script running it is spent, as
	// one met in the function is: the next script runs.
	t.Run("an interrupt", func(t *testing.T) {
		var interrupted *goja.InterruptedError
		_, err := callback(`(function () { interrupt(); for (;;) {} })`).TryInvoke()
		if !errors.As(err, &interrupted) {
			t.Errorf("TryInvoke of a function that is interrupted: %v, want the interrupt", err)
		}
		runsAfter(t, "an interrupt in the function")

		// In the conversion it is met by a getter the conversion reads, which
		// no boundary of goja's is around, and by a toString, which one is.
		for what, js := range map[string]string{
			"a member's getter": `(function () { return { get not() { interrupt(); for (;;) {} } } })`,
			"toString":          `(function () { return { not: { toString: function () { interrupt(); for (;;) {} } } } })`,
		} {
			_, err = jsbinding.TryCallAs(callback(js), func(c *jsbinding.Ctx, v goja.Value) *string {
				return jsbinding.Member(c, jsbinding.DictionaryObject(c, v, "Opts"), "not", jsbinding.ToDOMString[string])
			})
			if !errors.As(err, &interrupted) {
				t.Errorf("TryCallAs of a result whose conversion is interrupted in %s: %v, want the interrupt", what, err)
			}
			runsAfter(t, "an interrupt in the conversion, in "+what)
		}
	})

	// A Go panic that is neither is a panic still, and the runtime is as
	// usable as before.
	t.Run("a panic of the engine's own", func(t *testing.T) {
		defer func() {
			if got := recover(); got != "the engine's own" {
				t.Errorf("TryCallAs of a conversion that panics recovered %v, want the panic", got)
			}
			runsAfter(t, "a panic in the conversion")
		}()
		_, err := jsbinding.TryCallAs(nothing, func(*jsbinding.Ctx, goja.Value) string { panic("the engine's own") })
		t.Errorf("TryCallAs of a conversion that panics returned %v", err)
	})

	// An error that wraps an interrupt is one.
	t.Run("an error that wraps an interrupt", func(t *testing.T) {
		defer func() {
			if x := recover(); x != nil {
				t.Errorf("TryCallAs of a conversion stopped by an error that wraps an interrupt panicked: %v", x)
			}
			runsAfter(t, "an error that wraps an interrupt")
		}()
		var interrupted *goja.InterruptedError
		_, err := jsbinding.TryCallAs(nothing, func(*jsbinding.Ctx, goja.Value) string {
			panic(fmt.Errorf("converting: %w", &goja.InterruptedError{}))
		})
		if !errors.As(err, &interrupted) {
			t.Errorf("TryCallAs of a conversion stopped by an error that wraps an interrupt: %v, want it as the error", err)
		}
	})
}

// A conversion that runs while a script is running is inside that script's
// run. An interrupt met in it is the error and is not spent: it stops the
// script that is running, and the one after runs. A stack overflow met in it
// is the error too, as what a script throws is, and the script goes on if the
// engine lets it.
func TestTryCallAs_WhileAScriptIsRunning(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.SetMaxCallStackSize(200)
	var got error
	interruptible(t, ctx)
	// What an operation of the engine's does with a callback it is given:
	// it calls it, converts what it returned, and keeps the error.
	if err := vm.Set("convert", func(call goja.FunctionCall) goja.Value {
		callback := &jsbinding.ToCallback[echo, echoCallback](ctx, call.Argument(0)).(*echoCallback).Callback
		_, got = jsbinding.TryCallAs(callback, func(c *jsbinding.Ctx, v goja.Value) *string {
			return jsbinding.Member(c, jsbinding.DictionaryObject(c, v, "Opts"), "not", jsbinding.ToDOMString[string])
		})
		return goja.Undefined()
	}); err != nil {
		t.Fatal(err)
	}
	wentOn := func() bool { return vm.GlobalObject().Get("wentOn") != nil }

	var interrupted *goja.InterruptedError
	_, err := vm.RunString(`convert(function () { return { get not() { interrupt(); for (;;) {} } } }); globalThis.wentOn = true`)
	if !errors.As(got, &interrupted) {
		t.Errorf("TryCallAs of a conversion that is interrupted, inside a script: %v, want the interrupt", got)
	}
	if !errors.As(err, &interrupted) || wentOn() {
		t.Errorf("the script whose conversion was interrupted ended with %v (went on: %v), want it stopped by the interrupt", err, wentOn())
	}
	if v, err := vm.RunString(`1 + 1`); err != nil || v.ToInteger() != 2 {
		t.Errorf("the script run after gave %v, %v, want 2", v, err)
	}

	_, err = vm.RunString(`convert(function () { var o = { toString: function () { return String(o) } }; return { not: o } }); globalThis.wentOn = true`)
	if !isOverflow(got) {
		t.Errorf("TryCallAs of a conversion that never ends, inside a script: %v, want a stack overflow error", got)
	}
	if err != nil || !wentOn() {
		t.Errorf("the script whose conversion met the limit ended with %v (went on: %v), want it to go on: the engine kept the error", err, wentOn())
	}
}

// The promise jobs a script queues are run when the run they were queued in
// ends, as goja does it: a conversion run from Go with no script running is
// such a run. One that ends by meeting the call stack limit is no different:
// that is an exception like another. A run that ends with what no script can
// catch, an interrupt, drops the jobs it queued, which never run. That is
// goja's doing, for a script, a callback and a conversion alike.
//
// A conversion runs a script two ways: through a toString, which goja calls
// at a boundary of its own that runs or drops the jobs whatever Ctx.try
// does, and through a member's getter, which only the runtime's boundary is
// around. The second is the one that holds the runtime to this.
func TestCallStack_PromiseJobs(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.SetMaxCallStackSize(200)
	interruptible(t, ctx)
	callback := func(js string) *jsbinding.Callback {
		return &jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, js)).(*echoCallback).Callback
	}
	ran := func(name string) bool { return vm.GlobalObject().Get(name) != nil }
	runsAfter := func(what string) {
		t.Helper()
		if v, err := vm.RunString(`1 + 1`); err != nil || v.ToInteger() != 2 {
			t.Errorf("the script run after %s gave %v, %v, want 2", what, v, err)
		}
	}
	const queue = `Promise.resolve().then(function () { globalThis.%s = true });`
	member := func(c *jsbinding.Ctx, v goja.Value) *string {
		return jsbinding.Member(c, jsbinding.DictionaryObject(c, v, "Opts"), "not", jsbinding.ToDOMString[string])
	}

	// Queued in a conversion that ends: run by the time the call returns.
	_, err := jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { toString: function () { `+queue+` return "x" } } })`, "inTime")), jsbinding.ToDOMString[string])
	if err != nil || !ran("inTime") {
		t.Errorf("TryCallAs returned %v, and the job its conversion queued in a toString ran: %v, want it run", err, ran("inTime"))
	}
	_, err = jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { get not() { `+queue+` return "x" } } })`, "inTimeToo")), member)
	if err != nil || !ran("inTimeToo") {
		t.Errorf("TryCallAs returned %v, and the job its conversion queued in a getter ran: %v, want it run", err, ran("inTimeToo"))
	}

	// Queued in a run that meets the limit: run.
	for name, run := range map[string]func(name string) error{
		"aScript": func(name string) error {
			_, err := vm.RunString(fmt.Sprintf(queue+endless, name))
			return err
		},
		"aCallback": func(name string) error {
			_, err := callback(fmt.Sprintf(`(function () { `+queue+endless+` })`, name)).TryInvoke()
			return err
		},
		"aToString": func(name string) error {
			_, err := jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { var o = { toString: function () { `+queue+` return String(o) } }; return o })`, name)), jsbinding.ToDOMString[string])
			return err
		},
		"aGetter": func(name string) error {
			_, err := jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { get not() { `+queue+` return `+endless+` } } })`, name)), member)
			return err
		},
	} {
		if err := run(name); !isOverflow(err) {
			t.Errorf("%s: %v, want a stack overflow error", name, err)
		}
		runsAfter(name)
		if !ran(name) {
			t.Errorf("the job queued in %s, which met the limit, never ran", name)
		}
	}

	// Queued in a conversion that is interrupted: dropped.
	var interrupted *goja.InterruptedError
	_, err = jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { get not() { `+queue+` interrupt(); for (;;) {} } } })`, "anInterrupt")), member)
	if !errors.As(err, &interrupted) {
		t.Errorf("a conversion interrupted in a getter: %v, want the interrupt", err)
	}
	runsAfter("anInterrupt")
	if ran("anInterrupt") {
		t.Error("the job queued in a conversion that was interrupted ran: it was kept")
	}

	// Queued in a conversion that ends by throwing what a script can catch:
	// run, since that is an end like any other.
	var thrown *goja.Exception
	for name, js := range map[string]string{
		"aGetterThatThrows": `(function () { return { get not() { ` + queue + ` throw new RangeError("no") } } })`,
		"aValueOfNoType":    `(function () { return { get not() { ` + queue + ` return Symbol("s") } } })`,
	} {
		_, err := jsbinding.TryCallAs(callback(fmt.Sprintf(js, name)), member)
		if !errors.As(err, &thrown) {
			t.Errorf("%s: %v, want what was thrown", name, err)
		}
		if !ran(name) {
			t.Errorf("the job queued in %s had not run when TryCallAs returned", name)
		}
	}

	// A job that is itself stopped by what no script can catch is the error
	// of the call whose run it was queued in, though the function returned
	// and the conversion gave a result.
	const (
		job       = `Promise.resolve().then(function () { %s });`
		neverEnds = `interrupt(); for (;;) {}`
	)
	got, err := jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { get not() { `+job+` return "x" } } })`, neverEnds)), member)
	if !errors.As(err, &interrupted) || got != nil {
		t.Errorf("TryCallAs whose conversion queued a job that is interrupted gave %v, %v, want no result and what stopped the job", got, err)
	}
	runsAfter("a job that is interrupted, queued in a conversion")
	if _, err := callback(fmt.Sprintf(`(function () { `+job+` return 7 })`, neverEnds)).TryInvoke(); !errors.As(err, &interrupted) {
		t.Errorf("TryInvoke of a function that queued a job that is interrupted: %v, want what stopped the job", err)
	}
	runsAfter("a job that is interrupted, queued in a function")
	// What a job throws that a script can catch is nobody's error: it rejects
	// the job's promise.
	for name, throws := range map[string]string{
		"a job that throws":          `throw new RangeError("in a job")`,
		"a job that meets the limit": endless,
	} {
		got, err := jsbinding.TryCallAs(callback(fmt.Sprintf(`(function () { return { get not() { `+job+` return "x" } } })`, throws)), member)
		if err != nil || got == nil || *got != "x" {
			t.Errorf("TryCallAs whose conversion queued %s gave %v, %v, want x and no error", name, got, err)
		}
		runsAfter(name)
	}
}

// A conversion that calls a callback and converts its result is one
// conversion inside another, and each ends as its own.
func TestTryCallAs_AConversionThatConvertsAnother(t *testing.T) {
	ctx := newCtx()
	callback := func(js string) *jsbinding.Callback {
		return &jsbinding.ToCallback[echo, echoCallback](ctx, evalJS(t, ctx, js)).(*echoCallback).Callback
	}
	inner, outer := callback(`(function () { return "inner" })`), callback(`(function () { return "outer" })`)
	throws := callback(`(function () { return { toString: function () { throw new RangeError("no") } } })`)
	var innerErr error
	got, err := jsbinding.TryCallAs(outer, func(c *jsbinding.Ctx, v goja.Value) string {
		_, innerErr = jsbinding.TryCallAs(throws, jsbinding.ToDOMString[string])
		in, _ := jsbinding.TryCallAs(inner, jsbinding.ToDOMString[string])
		return jsbinding.ToDOMString[string](c, v) + " " + in
	})
	var thrown *goja.Exception
	if err != nil || got != "outer inner" || !errors.As(innerErr, &thrown) {
		t.Errorf("a conversion inside another gave %q, %v, and the one that throws %v; want \"outer inner\", no error, and the exception", got, err, innerErr)
	}
}
