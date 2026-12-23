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

// reentrant is a script that calls back into the engine without end, by what
// it does it through. take converts its argument as a dictionary with one
// member, and name as a DOMString.
var reentrant = map[string]string{
	"a member's getter": `var o = { get not() { return take(o) } }; take(o)`,
	"toString":          `var o = { toString: function () { return name(o) } }; name(o)`,
	"forEach":           `function again() { [1].forEach(again) } again()`,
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

// wantOverflow fails t unless js ends with a stack overflow error.
func wantOverflow(t *testing.T, ctx *jsbinding.Ctx, js string) {
	t.Helper()
	_, err := ctx.VM().RunString(js)
	var stopped *goja.StackOverflowError
	if !errors.As(err, &stopped) {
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
		// And nothing is left half done: the same context converts again.
		after, afterErr := ctx.VM().RunString(`take({ not: "a" }); name("b")`)
		fmt.Printf("stopped: %T, after: %v %v\n", err, after, afterErr)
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
			const want = "stopped: *goja.StackOverflowError, after: b <nil>\n"
			if err != nil || !strings.HasPrefix(string(out), want) {
				t.Errorf("the process ended with %v and wrote %.400s\nwant it to live and write %q", err, out, want)
			}
		})
	}
}

// The limit is the one the package names, and it is deeper than V8 lets a
// small function call itself (near 7,900 in Node 22): a script is not stopped
// here that a browser runs.
func TestCallStack_TheLimitIsDeepEnough(t *testing.T) {
	if jsbinding.MaxCallStackSize < 10_000 {
		t.Errorf("MaxCallStackSize is %d, less than 10,000, and V8 lets a small function call itself nearly 8,000 deep", jsbinding.MaxCallStackSize)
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
	var stopped *goja.StackOverflowError

	_, err := callback(`(function again() { return again() + 1 })`).TryInvoke()
	if !errors.As(err, &stopped) {
		t.Errorf("TryInvoke of a function that never ends: %v, want a stack overflow error", err)
	}

	endless := callback(`(function () { var o = { toString: function () { return String(o) } }; return o })`)
	_, err = jsbinding.TryCallAs(endless, jsbinding.ToDOMString[string])
	if !errors.As(err, &stopped) {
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
	if err := vm.Set("interrupt", func() { vm.Interrupt("enough") }); err != nil {
		t.Fatal(err)
	}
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

	// An error that wraps a stack overflow is one.
	t.Run("an error that wraps a stack overflow", func(t *testing.T) {
		var stopped *goja.StackOverflowError
		_, err := jsbinding.TryCallAs(nothing, func(*jsbinding.Ctx, goja.Value) string {
			panic(fmt.Errorf("converting: %w", &goja.StackOverflowError{}))
		})
		if !errors.As(err, &stopped) {
			t.Errorf("TryCallAs of a conversion stopped by an error that wraps a stack overflow: %v, want it as the error", err)
		}
	})
}
