package jsbinding_test

import (
	"errors"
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
		if want := "before any script runs, and " + tc.missing + " is not as it was: "; !strings.Contains(err.Error(), want) {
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
	for _, want := range []string{"before any script runs", "no more"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewCtx panicked with %q, want it to say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "is not as it was") {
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

// Whatever one built-in is gone, NewCtx makes a context or names it. Each
// property a script can delete, of the global object, of what it holds and of
// what that holds, and of %TypedArray%.prototype, is deleted in a runtime of
// its own.
func TestNewCtx_NamesWhateverItCannotDoWithout(t *testing.T) {
	v, err := goja.New().RunString(`(function () {
		var seen = new Set(), found = [];
		(function walk(of, path, depth) {
			if (seen.has(of)) return;
			seen.add(of);
			Reflect.ownKeys(of).forEach(function (key) {
				var name = String(key);
				var at = typeof key === "symbol" ? "[" + name.slice(7, -1) + "]" : "[" + JSON.stringify(name) + "]";
				var d = Reflect.getOwnPropertyDescriptor(of, key);
				if (d.configurable) found.push("delete " + path + at);
				if (depth && Object(d.value) === d.value) walk(d.value, path + at, depth - 1);
			});
		})(globalThis, "globalThis", 2);
		var typed = Object.getPrototypeOf(Int8Array);
		Reflect.ownKeys(typed.prototype).forEach(function (key) {
			var at = typeof key === "symbol" ? "[" + String(key).slice(7, -1) + "]" : "." + key;
			found.push("delete Object.getPrototypeOf(Int8Array.prototype)" + at);
		});
		return found;
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	var scripts []string
	if err := goja.New().ExportTo(v, &scripts); err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, script := range scripts {
		switch panicked := madeAfter(t, script).(type) {
		case nil:
		case error:
			// The key is the last there is in the script: ["key"], .key or
			// [Symbol.key].
			named++
			parts := strings.FieldsFunc(script, func(r rune) bool { return strings.ContainsRune(`."[]`, r) })
			if !strings.Contains(panicked.Error(), parts[len(parts)-1]+" is not as it was: ") &&
				!strings.Contains(panicked.Error(), parts[len(parts)-1]+"] is not as it was: ") {
				t.Errorf("%s: NewCtx does not say what is gone: %v", script, panicked)
			}
		default:
			t.Errorf("%s: NewCtx panicked with %v", script, panicked)
		}
	}
	if len(scripts) < 500 || named < 20 {
		t.Errorf("%d properties deleted, %d of them named: the walk does not reach the built-ins", len(scripts), named)
	}
}

// What NewCtx does without is not blamed where another is the cause.
func TestNewCtx_BlamesNothingItDoesWithout(t *testing.T) {
	for script, want := range map[string]string{
		`delete globalThis.Array; delete globalThis.Int8Array`:                          ", and Int8Array is not as it was: ",
		`delete globalThis.Array; WeakMap = function () { throw new Error("no more") }`: "before any script runs: ",
		`TypeError = undefined; WeakMap = function () { throw new Error("no more") }`:   "before any script runs: ",
	} {
		if err, _ := madeAfter(t, script).(error); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: NewCtx panicked with %v, want it to say %q", script, err, want)
		}
	}
}

// The script's error is there to be found, and a panic that is no script's
// error is as it was.
func TestNewCtx_KeepsWhatItPanickedWith(t *testing.T) {
	err, _ := madeAfter(t, `delete globalThis.WeakMap`).(error)
	var thrown *goja.Exception
	if !errors.As(err, &thrown) {
		t.Errorf("NewCtx panicked with %v, which holds no error of the script's", err)
	}

	vm := goja.New()
	vm.Interrupt("stop")
	defer func() {
		if panicked, ok := recover().(*goja.InterruptedError); !ok || panicked.Value() != "stop" {
			t.Errorf("NewCtx in a runtime that was interrupted panicked with %v", panicked)
		}
	}()
	jsbinding.NewCtx(vm, fakeEnv{})
}
