package jsbinding_test

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// A value's kind is what the language says its type is: an object is an
// object, whatever it holds.
func TestArgKind_AsTheLanguageHasIt(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	for js, want := range map[string]jsbinding.Kind{
		"undefined":           jsbinding.KindUndefined,
		"null":                jsbinding.KindNull,
		"true":                jsbinding.KindBoolean,
		"5":                   jsbinding.KindNumber,
		"5.5":                 jsbinding.KindNumber,
		"NaN":                 jsbinding.KindNumber,
		"'s'":                 jsbinding.KindString,
		"10n":                 jsbinding.KindBigInt,
		"Symbol('s')":         jsbinding.KindSymbol,
		"({})":                jsbinding.KindObject,
		"[1]":                 jsbinding.KindObject,
		"(function () {})":    jsbinding.KindObject,
		"new Number(5)":       jsbinding.KindObject,
		"new String('s')":     jsbinding.KindObject,
		"new Boolean(true)":   jsbinding.KindObject,
		"Object(10n)":         jsbinding.KindObject,
		"Object(Symbol('s'))": jsbinding.KindObject,
		"new Date(0)":         jsbinding.KindObject,
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		if got := ctx.ArgKind(v); got != want {
			t.Errorf("ArgKind(%s) = %d, want %d", js, got, want)
		}
	}
}

// What the overload resolution algorithm asks of an object.
func TestOverloadValueTests(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	for _, c := range []struct {
		js                 string
		buffer             string // the buffer source type it is one of
		callable, iterable bool
	}{
		{js: "new ArrayBuffer(4)", buffer: "ArrayBuffer"},
		{js: "new DataView(new ArrayBuffer(4))", buffer: "DataView"},
		{js: "new Uint8Array(4)", buffer: "Uint8Array", iterable: true},
		{js: "new Uint8ClampedArray(4)", buffer: "Uint8ClampedArray", iterable: true},
		{js: "new Float64Array(4)", buffer: "Float64Array", iterable: true},
		// What it says it is, is not what it is.
		{js: "({[Symbol.toStringTag]: 'Uint8Array'})"},
		// It has the prototype's iterator method, and is no typed array.
		{js: "Object.create(Uint8Array.prototype)", iterable: true},
		{js: "[1, 2]", iterable: true},
		{js: "new Set([1])", iterable: true},
		{js: "new String('s')", iterable: true},
		{js: "({[Symbol.iterator]: function () {}})", iterable: true},
		{js: "({[Symbol.iterator]: undefined})"},
		{js: "({[Symbol.iterator]: null})"},
		{js: "({})"},
		{js: "(function () {})", callable: true},
		{js: "(() => 1)", callable: true},
		{js: "(class {})", callable: true},
		{js: "new Proxy(function () {}, {})", callable: true},
		{js: "new Proxy({}, {})"},
		// No object, whatever it can do.
		{js: "'s'"},
		{js: "5"},
		{js: "null"},
		{js: "undefined"},
	} {
		v, err := vm.RunString(c.js)
		if err != nil {
			t.Fatalf("%s: %v", c.js, err)
		}
		for _, name := range []string{"ArrayBuffer", "DataView", "Uint8Array", "Uint8ClampedArray", "Float64Array", "Int8Array"} {
			if got, want := ctx.IsBufferSource(v, name), name == c.buffer; got != want {
				t.Errorf("IsBufferSource(%s, %q) = %v, want %v", c.js, name, got, want)
			}
		}
		if got, want := ctx.IsBufferSource(v), c.buffer != ""; got != want {
			t.Errorf("IsBufferSource(%s) = %v, want %v", c.js, got, want)
		}
		if got, want := ctx.IsBufferSource(v, "Int8Array", "DataView", "Uint8Array"), c.buffer == "DataView" || c.buffer == "Uint8Array"; got != want {
			t.Errorf("IsBufferSource(%s, several) = %v, want %v", c.js, got, want)
		}
		if got := jsbinding.IsCallable(v); got != c.callable {
			t.Errorf("IsCallable(%s) = %v, want %v", c.js, got, c.callable)
		}
		if got := jsbinding.IsIterable(v); got != c.iterable {
			t.Errorf("IsIterable(%s) = %v, want %v", c.js, got, c.iterable)
		}
		if ctx.IsPlatformObject(v) {
			t.Errorf("IsPlatformObject(%s) = true: the context made no wrapper of it", c.js)
		}
	}
}

// What a script does to the globals after the context is made changes none of
// the answers.
func TestOverloadValueTests_AfterAScriptHasBeenAtTheGlobals(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	v, err := vm.RunString(`
		var bytes = new Uint8Array(2), view = new DataView(new ArrayBuffer(2));
		ArrayBuffer.isView = function () { return false };
		Object.defineProperty(Object.getPrototypeOf(Int8Array.prototype), Symbol.toStringTag, {get: function () { return "Nothing" }});
		Function.prototype.call = function () { throw new Error("call") };
		[bytes, view]`)
	if err != nil {
		t.Fatal(err)
	}
	pair := v.ToObject(vm)
	if !ctx.IsBufferSource(pair.Get("0"), "Uint8Array") {
		t.Error("a Uint8Array is not one after a script redefined the name's getter")
	}
	if !ctx.IsBufferSource(pair.Get("1"), "DataView") {
		t.Error("a DataView is not one after a script replaced ArrayBuffer.isView")
	}
}

// A getter that throws is the script's exception, not a panic of ours.
func TestIsIterable_AGetterThatThrows(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.Set("iterable", func(call goja.FunctionCall) goja.Value { return vm.ToValue(jsbinding.IsIterable(call.Argument(0))) })
	v, err := vm.RunString(`
		(function () {
			try { iterable({get [Symbol.iterator]() { throw new RangeError("mine") }}) } catch (e) { return e instanceof RangeError && e.message }
		})()`)
	if err != nil {
		t.Fatal(err)
	}
	if v.String() != "mine" {
		t.Errorf("got %v, want the getter's own exception", v)
	}
}

type legged struct{}

func (*legged) Legs() int { return 4 }

type heavy struct{}

func (*heavy) Weight() float64 { return 1 }

// both can do what either does, and says which it is.
type both struct {
	legged
	heavy
	iface string
}

func (b *both) InterfaceName() string { return b.iface }

type (
	hasLegs   interface{ Legs() int }
	hasWeight interface{ Weight() float64 }
)

// A platform object implements the interface it says it is and those that one
// inherits from; one that says nothing, what its Go type does.
func TestImplements(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Animal"},
		{Name: "Dog", Parent: "Animal"},
		{Name: "Puppy", Parent: "Dog"},
		{Name: "Rock"},
	})
	wrap := func(impl any) goja.Value {
		return ctx.Wrap(impl, func() goja.DynamicObject { return fakeDyn{} })
	}
	animal, rock := wrap(&legged{}), wrap(&heavy{})
	puppy, stone := wrap(&both{iface: "Puppy"}), wrap(&both{iface: "Rock"})
	silent, stranger := wrap(&both{}), wrap(&both{iface: "Unheard"})

	for _, c := range []struct {
		what         string
		v            goja.Value
		animal, rock bool
	}{
		{"an object with legs that says nothing", animal, true, false},
		{"an object with weight that says nothing", rock, false, true},
		{"one that says it is a Puppy", puppy, true, false},
		{"one that says it is a Rock", stone, false, true},
		{"one that can do both and says nothing", silent, true, true},
		{"one that names an interface the context was not told of", stranger, true, true},
		{"an object the context did not wrap", vm.NewObject(), false, false},
		{"null", goja.Null(), false, false},
		{"a string", vm.ToValue("Animal"), false, false},
	} {
		if got := jsbinding.Implements[hasLegs](ctx, c.v, "Animal"); got != c.animal {
			t.Errorf("%s: implements Animal = %v, want %v", c.what, got, c.animal)
		}
		if got := jsbinding.Implements[hasWeight](ctx, c.v, "Rock"); got != c.rock {
			t.Errorf("%s: implements Rock = %v, want %v", c.what, got, c.rock)
		}
	}
	if !jsbinding.Implements[hasLegs](ctx, puppy, "Dog") || jsbinding.Implements[hasLegs](ctx, wrap(&both{iface: "Dog"}), "Puppy") {
		t.Error("a Puppy is a Dog, and a Dog is not a Puppy")
	}
	// An interface that is inherited from and is not itself in the list.
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Pebble", Parent: "Mineral"}})
	pebble := wrap(&both{iface: "Pebble"})
	if !jsbinding.Implements[hasWeight](ctx, pebble, "Mineral") || jsbinding.Implements[hasLegs](ctx, pebble, "Animal") {
		t.Error("a Pebble is a Mineral, which the list does not have, and no Animal")
	}
	for _, v := range []goja.Value{animal, rock, puppy, stone, silent, stranger} {
		if !ctx.IsPlatformObject(v) {
			t.Errorf("%v is a platform object", ctx.Unwrap(v))
		}
	}
}

// sayingDyn is a binding that says which interface it is the binding of, as a
// generated one does.
type sayingDyn struct {
	fakeDyn
	iface string
}

func (d sayingDyn) InterfaceName() string { return d.iface }

// An object that does not say which interface it is, is of the interface its
// wrapper was made as, and of no other, whatever else its Go type can do. Go
// interfaces are satisfied by what a type has: an object of an interface with
// more members has every method of one with fewer, and every object has those
// of an interface with none.
func TestImplements_AWrapperIsOfTheInterfaceItWasMadeAs(t *testing.T) {
	type nothing interface{}
	ctx := newCtx()
	plain := func(name, parent string, typ reflect.Type) jsbinding.ExposedBinding {
		return jsbinding.ExposedBinding{Name: name, Parent: parent, Type: typ, New: func(c *jsbinding.Ctx, impl any) goja.Value {
			return c.VM().NewDynamicObject(fakeDyn{})
		}}
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		plain("Animal", "", reflect.TypeFor[hasLegs]()),
		plain("Rock", "", reflect.TypeFor[hasWeight]()),
		plain("Thing", "", reflect.TypeFor[nothing]()),
		{Name: "Dog", Parent: "Animal"},
	})
	is := func(v goja.Value) [3]bool {
		return [3]bool{
			jsbinding.Implements[hasLegs](ctx, v, "Animal"),
			jsbinding.Implements[hasWeight](ctx, v, "Rock"),
			jsbinding.Implements[nothing](ctx, v, "Thing"),
		}
	}
	says := func(impl any, iface string) goja.Value {
		return ctx.Wrap(impl, func() goja.DynamicObject { return sayingDyn{iface: iface} })
	}
	for what, c := range map[string]struct {
		v    goja.Value
		want [3]bool // an Animal, a Rock, a Thing
	}{
		// Wrapped as the type it is held as, by the list's own entry.
		"wrapped as a Rock":    {jsbinding.WrapAs[hasWeight](ctx, &both{}), [3]bool{false, true, false}},
		"wrapped as an Animal": {jsbinding.WrapAs[hasLegs](ctx, &both{}), [3]bool{true, false, false}},
		"wrapped as a Thing":   {jsbinding.WrapAs[nothing](ctx, any(&heavy{})), [3]bool{false, false, true}},
		// Wrapped by a binding that says which interface it is of.
		"a Rock's binding": {says(&both{}, "Rock"), [3]bool{false, true, false}},
		"a Dog's binding":  {says(&both{}, "Dog"), [3]bool{true, false, false}},
		// What the object says of itself comes first.
		"a Dog's binding for what says it is a Rock": {says(&both{iface: "Rock"}, "Dog"), [3]bool{false, true, false}},
		// It names an interface the context was not told of, and so does
		// the binding: all there is to go by is the Go type.
		"a binding of an interface not in the list": {says(&both{}, "Unheard"), [3]bool{true, true, true}},
	} {
		if got := is(c.v); got != c.want {
			t.Errorf("%s: an Animal, a Rock, a Thing = %v, want %v", what, got, c.want)
		}
	}
}

// Each buffer source type is asked for by its own name. A shared buffer is
// not an ArrayBuffer, and goja has none, so nothing is of that type by itself:
// where Web IDL has one question for the two buffer types the generator names
// both.
func TestIsBufferSource_EachTypeByItsOwnName(t *testing.T) {
	ctx := newCtx()
	buf, err := ctx.VM().RunString("[new ArrayBuffer(1), new Uint8Array(1), new DataView(new ArrayBuffer(1))]")
	if err != nil {
		t.Fatal(err)
	}
	items := buf.ToObject(ctx.VM())
	for i, what := range []string{"an ArrayBuffer", "a typed array", "a DataView"} {
		if ctx.IsBufferSource(items.Get(strconv.Itoa(i)), "SharedArrayBuffer") {
			t.Errorf("%s is taken by the SharedArrayBuffer type", what)
		}
	}
	if !ctx.IsBufferSource(items.Get("0"), "SharedArrayBuffer", "ArrayBuffer") {
		t.Error("an ArrayBuffer is not taken by the two buffer types together")
	}
	if ctx.IsBufferSource(items.Get("1"), "SharedArrayBuffer", "ArrayBuffer") {
		t.Error("a typed array is taken by the two buffer types")
	}
}
