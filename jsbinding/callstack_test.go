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

// leastStack is the stack a child process has. Go gives a program a gigabyte
// where pointers are 64 bits and a quarter of that where they are 32, so a
// limit met in this is met in both with room to spare.
const leastStack = 64 << 20

// A script that re-enters the engine without end is stopped by the limit a
// context sets, and the host is given an error. Without the limit the program
// runs out of stack, which nothing recovers from, or (the plain function,
// whose calls are not on Go's stack) never ends. So each row runs in a process
// of its own, for no more than a minute: one that dies or is killed fails this
// test and no other.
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
	for row := range reentrant {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			within, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			child := exec.CommandContext(within, os.Args[0], "-test.run=^"+t.Name()[:strings.Index(t.Name(), "/")]+"$")
			child.Env = append(os.Environ(), reentrantRow+"="+row)
			out, err := child.CombinedOutput()
			const want = "stopped: *goja.StackOverflowError, after: b <nil>\n"
			if err != nil || !strings.HasPrefix(string(out), want) {
				t.Errorf("the process ended with %v and wrote %.400s\nwant it to live and write %q", err, out, want)
			}
		})
	}
}

// The limit is the one the package names, and it is deep enough for a script
// that recurses as far as the browsers let one.
func TestCallStack_TheLimitIsDeepEnough(t *testing.T) {
	if jsbinding.MaxCallStackSize < 10_000 {
		t.Errorf("MaxCallStackSize is %d, less than the 10,000 calls the shallowest browser allows", jsbinding.MaxCallStackSize)
	}
	ctx := newCtx()
	const depth = `function depth(n) { return n === 0 ? 0 : 1 + depth(n - 1) }`
	evalJS(t, ctx, depth)
	if got := evalJS(t, ctx, `depth(9000)`).ToInteger(); got != 9000 {
		t.Errorf("depth(9000) = %d", got)
	}
	_, err := ctx.VM().RunString(fmt.Sprintf(`depth(%d)`, jsbinding.MaxCallStackSize+1))
	var stopped *goja.StackOverflowError
	if !errors.As(err, &stopped) {
		t.Errorf("a recursion deeper than MaxCallStackSize ended with %v, want a stack overflow error", err)
	}
}

// A host that wants another limit sets it once the context is made, and that
// is the one that holds.
func TestCallStack_AHostsOwnLimitSetAfterwardsHolds(t *testing.T) {
	ctx := newCtx()
	ctx.VM().SetMaxCallStackSize(50)
	evalJS(t, ctx, `function depth(n) { return n === 0 ? 0 : 1 + depth(n - 1) }`)
	if got := evalJS(t, ctx, `depth(40)`).ToInteger(); got != 40 {
		t.Errorf("depth(40) = %d", got)
	}
	_, err := ctx.VM().RunString(`depth(60)`)
	var stopped *goja.StackOverflowError
	if !errors.As(err, &stopped) {
		t.Errorf("depth(60) under a limit of 50 ended with %v, want a stack overflow error", err)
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
