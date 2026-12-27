package jsbinding_test

import (
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// madeAfter makes a context in a runtime a script has run in, and gives what
// NewCtx panicked with: nil where it made one.
func madeAfter(t *testing.T, script string) (panicked any) {
	t.Helper()
	vm := goja.New()
	if _, err := vm.RunString(script); err != nil {
		t.Fatalf("%s: %v", script, err)
	}
	defer func() { panicked = recover() }()
	if jsbinding.NewCtx(vm, fakeEnv{}) == nil {
		t.Errorf("%s: NewCtx gave nil", script)
	}
	return nil
}

// CATH-201: a context is made before any script runs. Where one that ran took
// away a built-in NewCtx cannot do without, it panics with an error of Go's
// that says so and names the built-in, not with the script's own error.
func TestNewCtx_AfterAScriptTookABuiltInAway(t *testing.T) {
	for _, tc := range []struct{ script, missing string }{
		{`delete Array.prototype.forEach`, "Array.prototype.forEach"},
		{`Array.prototype.forEach = 7`, "Array.prototype.forEach"},
		{`delete globalThis.Int8Array`, "Int8Array"},
		{`delete globalThis.DataView`, "DataView"},
		{`delete globalThis.ArrayBuffer`, "ArrayBuffer"},
		{`delete Object.getPrototypeOf`, "Object.getPrototypeOf"},
		{`delete globalThis.WeakMap`, "WeakMap"},
		{`delete globalThis.Object`, "Object"},
		{`delete globalThis.Reflect`, "Reflect"},
		{`delete globalThis.Error`, "Error"},
		{`delete globalThis.TypeError`, "TypeError"},
		{`delete globalThis.Symbol`, "Symbol"},
		{`delete Object.getOwnPropertyDescriptor`, "Object.getOwnPropertyDescriptor"},
		{`delete Object.defineProperty`, "Object.defineProperty"},
		{`delete Object.keys`, "Object.keys"},
		// Reading it throws: it is as good as gone.
		{`Object.defineProperty(globalThis, "WeakMap", {get: function () { throw new Error("no") }})`, "WeakMap"},
	} {
		err, ok := madeAfter(t, tc.script).(error)
		if !ok {
			t.Errorf("%s: NewCtx did not panic with an error", tc.script)
			continue
		}
		if _, bare := err.(*goja.Exception); bare {
			t.Errorf("%s: NewCtx panicked with the script's own error: %v", tc.script, err)
		}
		if want := "before any script runs, and one took " + tc.missing + " away: "; !strings.Contains(err.Error(), want) {
			t.Errorf("%s: NewCtx panicked with %q, want it to say %q", tc.script, err, want)
		}
	}
}

// One that is there and does not do what the language says is not named, and
// what it did is said.
func TestNewCtx_AfterAScriptBrokeABuiltIn(t *testing.T) {
	err, ok := madeAfter(t, `WeakMap = function () { throw new Error("no more") }`).(error)
	if !ok {
		t.Fatal("NewCtx did not panic with an error")
	}
	if _, bare := err.(*goja.Exception); bare {
		t.Errorf("NewCtx panicked with the script's own error: %v", err)
	}
	for _, want := range []string{"before any script runs", "no more"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewCtx panicked with %q, want it to say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "away") {
		t.Errorf("NewCtx panicked with %q, and nothing was taken away", err)
	}
}

// What NewCtx does without is not asked for.
func TestNewCtx_AfterAScriptTookAwayWhatItDoesWithout(t *testing.T) {
	for _, script := range []string{
		`delete globalThis.Map`, `delete globalThis.Proxy`, `delete globalThis.Array`, `delete globalThis.Uint8Array`,
		`delete globalThis.Promise`, `delete globalThis.JSON`, `delete Function.prototype.call`,
		`delete Array.prototype.push`, `delete Array.isArray`, `delete ArrayBuffer.isView`,
	} {
		if panicked := madeAfter(t, script); panicked != nil {
			t.Errorf("%s: NewCtx panicked: %v", script, panicked)
		}
	}
}
