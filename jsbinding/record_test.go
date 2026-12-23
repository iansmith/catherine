package jsbinding_test

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-145: a record the engine returns, a Go map with string keys, is a plain
// JavaScript object whose values are converted as results of their own type
// are. It was whatever goja makes of a Go map: an object standing for the map,
// its values objects with the Go methods as properties.

// isTrueOf fails the test unless js is exactly true with x bound to v.
func isTrueOf(t *testing.T, ctx *jsbinding.Ctx, v goja.Value, js string) {
	t.Helper()
	if got := evalWith(t, ctx, v, js); got.Export() != true {
		t.Errorf("%s: got %v, want true", js, got)
	}
}

func TestWrap_RecordOfInterface(t *testing.T) {
	ctx := domCtx()
	a, b := &mute{id: 1}, &mute{id: 2}
	rec := jsbinding.WrapAs[map[string]element](ctx, map[string]element{"second": b, "first": a, "none": nil})

	// A plain object, with a property for each entry.
	isTrueOf(t, ctx, rec, "Object.getPrototypeOf(x) === Object.prototype")
	isTrueOf(t, ctx, rec, "Object.getOwnPropertyNames(x).length === 3")
	// Each value is wrapped as the type the record declares, and is the
	// wrapper the object has anywhere else.
	first := rec.ToObject(ctx.VM()).Get("first")
	if got := madeByOf(t, ctx, first); got != "Element" {
		t.Errorf("a value of a record of Element is wrapped by %q", got)
	}
	if !first.SameAs(jsbinding.WrapAs[element](ctx, a)) {
		t.Error("a value of a record is not the wrapper the object has elsewhere")
	}
	if !rec.ToObject(ctx.VM()).Get("second").SameAs(ctx.WrapAny(b)) {
		t.Error("a second value is not the wrapper the object has elsewhere")
	}
	isTrueOf(t, ctx, rec, "x.none === null && 'none' in x")
	// The same record returned again is another object with the same values.
	again := jsbinding.WrapAs[map[string]element](ctx, map[string]element{"first": a})
	if again.SameAs(rec) || !again.ToObject(ctx.VM()).Get("first").SameAs(first) {
		t.Error("a record returned again is not a new object holding the same wrapper")
	}
}

func TestWrap_RecordPropertiesAreDataProperties(t *testing.T) {
	ctx := newCtx()
	rec := jsbinding.WrapAs[map[string]string](ctx, map[string]string{"k": "v"})
	isTrueOf(t, ctx, rec, `(function () {
		var d = Object.getOwnPropertyDescriptor(x, 'k')
		return d.value === 'v' && d.writable && d.enumerable && d.configurable
	})()`)
	// A key that names something of Object.prototype is a property of the
	// record's own, and the prototype is left as it is.
	odd := jsbinding.WrapAs[map[string]string](ctx, map[string]string{"__proto__": "p", "toString": "t", "": "empty"})
	isTrueOf(t, ctx, odd, "Object.getPrototypeOf(x) === Object.prototype")
	isTrueOf(t, ctx, odd, "Object.prototype.hasOwnProperty.call(x, '__proto__') && Object.getOwnPropertyDescriptor(x, '__proto__').value === 'p'")
	isTrueOf(t, ctx, odd, "x.toString === 't' && x[''] === 'empty' && Object.keys(x).length === 3")
}

// A Go map has no order, so the properties are made in the order of the keys'
// bytes, which is one a script sees the same each time. (JavaScript itself
// lists keys that are array indices first.)
func TestWrap_RecordKeysAreSorted(t *testing.T) {
	ctx := newCtx()
	rec := jsbinding.WrapAs[map[string]int32](ctx, map[string]int32{"b": 2, "a": 1, "c": 3, "B": 0, "aa": 4, "10": 10, "9": 9})
	if got, want := evalWith(t, ctx, rec, "Object.keys(x).join()").String(), "9,10,B,a,aa,b,c"; got != want {
		t.Errorf("keys are %s, want %s", got, want)
	}
	// Bytes, not UTF-16 code units: U+FF61 is before U+10000, whose first
	// code unit, 0xD800, is the lesser.
	rec = jsbinding.WrapAs[map[string]int32](ctx, map[string]int32{"\U00010000": 1, "\uFF61": 2})
	isTrueOf(t, ctx, rec, `Object.keys(x)[0] === "\uFF61" && Object.keys(x)[1] === "\uD800\uDC00"`)
}

// A record reached again from inside itself, which only one held as nothing in
// particular can be, has no JavaScript value: the script gets a TypeError, and
// the program goes on.
func TestWrap_RecordThatHoldsItself(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	loop := map[string]any{"n": int32(1)}
	loop["self"] = loop
	far := map[string]any{"list": []any{map[string]any{"back": loop}}}
	loop["far"] = far
	if err := vm.Set("make", func(goja.FunctionCall) goja.Value { return ctx.WrapAny(loop) }); err != nil {
		t.Fatal(err)
	}
	isTrue(t, vm, "(function () { try { make() } catch (e) { return e instanceof TypeError } return false })()")
	// The same record twice, and not inside itself, is no loop.
	twice := map[string]any{"n": int32(2)}
	isTrueOf(t, ctx, ctx.WrapAny(map[string]any{"a": twice, "b": twice}), "x.a.n === 2 && x.b.n === 2 && x.a !== x.b")
	// And a record is converted as before after one was refused.
	isTrueOf(t, ctx, ctx.WrapAny(map[string]any{"n": int32(3)}), "x.n === 3")
}

// A value that is a nil pointer to a JavaScript value is null, as any nil
// pointer is.
func TestWrap_RecordOfNilJSValues(t *testing.T) {
	ctx := newCtx()
	rec := jsbinding.WrapAs[map[string]*goja.Object](ctx, map[string]*goja.Object{"n": nil, "o": ctx.VM().NewObject()})
	isTrueOf(t, ctx, rec, "x.n === null && String(x.n) === 'null' && typeof x.o === 'object' && x.o !== null")
	if got := jsbinding.WrapAs[*goja.Object](ctx, nil); !goja.IsNull(got) {
		t.Errorf("a nil *goja.Object is %v, want null", got)
	}
}

func TestWrap_RecordValuesConvertLikeResults(t *testing.T) {
	ctx := domCtx()
	a := &mute{id: 1}
	// An enum, as layer 1 declares one.
	type speed string
	for js, rec := range map[string]goja.Value{
		// A number, a string and an enum are the primitive, not an object
		// standing for a Go value.
		`typeof x.k === 'number' && x.k === 1.5`:           jsbinding.WrapAs[map[string]float64](ctx, map[string]float64{"k": 1.5}),
		`typeof x.k === 'string' && x.k === 'fast'`:        jsbinding.WrapAs[map[string]speed](ctx, map[string]speed{"k": "fast"}),
		`typeof x.k === 'boolean' && x.k === true`:         jsbinding.WrapAs[map[string]bool](ctx, map[string]bool{"k": true}),
		`x.k === null && x.j === 7`:                        jsbinding.WrapAs[map[string]*int32](ctx, map[string]*int32{"k": nil, "j": new(int32(7))}),
		`Array.isArray(x.k) && x.k.length === 2`:           jsbinding.WrapAs[map[string][]element](ctx, map[string][]element{"k": {a, a}}),
		`x.k[0] === x.k[1] && x.k[0].madeBy === 'Element'`: jsbinding.WrapAs[map[string][]element](ctx, map[string][]element{"k": {a, a}}),
		// A record inside a record, and inside a sequence.
		`JSON.stringify(x) === '{"in":{"a":1,"b":2}}'`:                                      jsbinding.WrapAs[map[string]map[string]int32](ctx, map[string]map[string]int32{"in": {"b": 2, "a": 1}}),
		`Array.isArray(x) && x[0].k.madeBy === 'Element'`:                                   jsbinding.WrapAs[[]map[string]element](ctx, []map[string]element{{"k": a}}),
		`x[1] !== null && Object.keys(x[1]).length === 0 && Object.keys(x[2]).length === 0`: jsbinding.WrapAs[[]map[string]element](ctx, []map[string]element{{"k": a}, nil, {}}),
		// Held as nothing in particular, a record is still a record, and a
		// value that says what it is is wrapped as that.
		`Object.getPrototypeOf(x) === Object.prototype && x.n === 5`: ctx.WrapAny(map[string]any{"n": int32(5)}),
		`x.e.madeBy === 'Element'`:                                   ctx.WrapAny(map[string]any{"e": &named{iface: "Element"}}),
	} {
		isTrueOf(t, ctx, rec, js)
	}
}

// A nil map is null as a result of a nullable record type, which is what the
// engine returns for one that is null (CATH-147: it was null whatever the
// type). A map with nothing in it is an object with no properties.
func TestWrap_RecordThatIsNil(t *testing.T) {
	ctx := newCtx()
	if got := jsbinding.WrapNullable[map[string]string](ctx, nil); !goja.IsNull(got) {
		t.Errorf("a nil record of a nullable type is %v, want null", got)
	}
	const noEntries = "x !== null && typeof x === 'object' && Object.keys(x).length === 0"
	isTrueOf(t, ctx, jsbinding.WrapAs[map[string]string](ctx, nil), noEntries)
	isTrueOf(t, ctx, ctx.WrapAny(map[string]any(nil)), noEntries)
	isTrueOf(t, ctx, jsbinding.WrapAs[map[string]string](ctx, map[string]string{}), noEntries)
}

// The object is the caller's own: what a script does to it does not reach the
// Go map.
func TestWrap_RecordIsACopy(t *testing.T) {
	ctx := newCtx()
	src := map[string]string{"a": "1"}
	isTrueOf(t, ctx, jsbinding.WrapAs[map[string]string](ctx, src), `x.a = 'changed'; x.b = 'new'; delete x.a; true`)
	if len(src) != 1 || src["a"] != "1" {
		t.Errorf("the Go map changed: %v", src)
	}
}

// A map whose keys are not strings is no record, and is left to goja as it
// was.
func TestWrap_MapThatIsNoRecord(t *testing.T) {
	ctx := newCtx()
	v := ctx.WrapAny(map[int]string{1: "one"})
	if goja.IsNull(v) || goja.IsUndefined(v) {
		t.Fatalf("a map with integer keys is %v", v)
	}
	if _, isMap := v.Export().(map[int]string); !isMap {
		t.Errorf("a map with integer keys exports as %T, want the map itself", v.Export())
	}
}
