package jsbinding_test

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// The strings of these tests, as a script writes them, and as Go holds them: a
// surrogate that is not half of a pair as the three bytes that UTF-8 would
// give its number, if it gave it any.
var unpairedSurrogates = map[string]string{
	`"a\uD800b"`:                         "a\xED\xA0\x80b",
	`"\uDC00"`:                           "\xED\xB0\x80",
	`"\uDFFF\uD83D"`:                     "\xED\xBF\xBF\xED\xA0\xBD",
	`"\uD83D\uD83D\uDE00"`:               "\xED\xA0\xBD\U0001F600",
	`"\uFFFD\uD800"`:                     "\uFFFD\xED\xA0\x80",
	`"\uD83D\uDE00"`:                     "\U0001F600",
	`"\uFFFD"`:                           "\uFFFD",
	`"caf\u00e9"`:                        "café",
	`""`:                                 "",
	`new String("x\uD800")`:              "x\xED\xA0\x80",
	`({toString() { return "\uD800" }})`: "\xED\xA0\x80",
}

func TestToDOMString_KeepsAnUnpairedSurrogate(t *testing.T) {
	ctx := newCtx()
	for js, want := range unpairedSurrogates {
		v, err := ctx.VM().RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsbinding.ToDOMString[string](ctx, v); got != want {
			t.Errorf("DOMString of %s is %q, want %q", js, got, want)
		}
	}
}

// A string goes back to the script as it came, wherever in a value it is.
func TestWrap_AnUnpairedSurrogateGoesBackToTheScript(t *testing.T) {
	type name string
	ctx := newCtx()
	vm := ctx.VM()
	for js := range unpairedSurrogates {
		same := func(where, read string, wrap func(s string) goja.Value) {
			t.Helper()
			vm.Set("wrap", func(call goja.FunctionCall) goja.Value {
				return wrap(jsbinding.ToDOMString[string](ctx, call.Argument(0)))
			})
			got, err := vm.RunString(`(function () { var v = wrap(` + js + `); return ` + read + ` === String(` + js + `) })()`)
			if err != nil {
				t.Errorf("%s, %s: %v", js, where, err)
			} else if !got.ToBoolean() {
				t.Errorf("%s is another string in %s", js, where)
			}
		}
		same("a string", "v", func(s string) goja.Value { return ctx.WrapString(s) })
		same("a string of a named type", "v", func(s string) goja.Value { return jsbinding.WrapAs[name](ctx, name(s)) })
		same("any", "v", func(s string) goja.Value { return ctx.WrapAny(s) })
		same("a nullable string", "v", func(s string) goja.Value { return jsbinding.WrapAs[*string](ctx, &s) })
		same("a sequence", "v[0]", func(s string) goja.Value { return jsbinding.WrapAs[[]string](ctx, []string{s}) })
		same("the value of a record", "v.k", func(s string) goja.Value {
			return jsbinding.WrapAs[map[string]string](ctx, map[string]string{"k": s})
		})
		same("the key of a record", "Object.keys(v)[0]", func(s string) goja.Value {
			return jsbinding.WrapAs[map[string]string](ctx, map[string]string{s: ""})
		})
	}
	// Two halves a Go program puts together are the character.
	if got := ctx.WrapString("\xED\xA0\xBD\xED\xB8\x80").String(); got != "\U0001F600" {
		t.Errorf("the two halves of a pair are %q", got)
	}
	// Bytes that are no string of a script's are U+FFFD, as they are to goja.
	for _, s := range []string{"a\xFFb", "\xED\xA0", "\xC0\x80", "\xE2\x82"} {
		if got, want := ctx.WrapString(s), vm.ToValue(s); !got.StrictEquals(want) {
			t.Errorf("%q is %q, want %q", s, got, want)
		}
	}
}

// The message of an exception is a string as any other.
func TestThrow_AnUnpairedSurrogateInTheMessage(t *testing.T) {
	vm := newCtx().VM()
	vm.Set("throwDOM", func(goja.FunctionCall) goja.Value { jsbinding.ThrowDOM(vm, "SyntaxError", "a\xED\xA0\x80"); return nil })
	vm.Set("throwRange", func(goja.FunctionCall) goja.Value { jsbinding.ThrowRange(vm, "a\xED\xA0\x80"); return nil })
	vm.Set("throwType", func(goja.FunctionCall) goja.Value { jsbinding.ThrowType(vm, "a\xED\xA0\x80"); return nil })
	got, err := vm.RunString(`[throwDOM, throwRange, throwType].map(function (f) {
		try { f() } catch (e) { return e.name + " " + (e.message === "a\uD800") + " " + Object.keys(e).length }
	}).join()`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "SyntaxError true 0,RangeError true 0,TypeError true 0"; got.String() != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestUSVString(t *testing.T) {
	for s, want := range map[string]string{
		"a\xED\xA0\x80\xED\xA0\x80b": "a\uFFFD\uFFFDb",
		"\xED\xA0\xBD\xED\xB8\x80":   "\U0001F600",
		"café\uFFFD":                 "café\uFFFD",
	} {
		if got := jsbinding.USVString(s); got != want {
			t.Errorf("USVString(%q) is %q, want %q", s, got, want)
		}
	}
}

// What a script does to the built-ins has no part in the key of a record.
func TestWrapRecord_AKeyWithAnUnpairedSurrogateIsDefined(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.Set("wrap", func(goja.FunctionCall) goja.Value {
		return jsbinding.WrapAs[map[string]int32](ctx, map[string]int32{"\xED\xA0\x80": 1, "\xED\xA0\x81": 2})
	})
	got, err := vm.RunString(`
		Object.defineProperty = Reflect.defineProperty = function () { throw new Error("called") }
		Object.prototype.get = function () {}
		var v = wrap(), d = Object.getOwnPropertyDescriptor(v, "\uD800")
		;[Object.keys(v).length, v["\uD800"], v["\uD801"], d.writable, d.enumerable, d.configurable].join()`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "2,1,2,true,true,true"; got.String() != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
