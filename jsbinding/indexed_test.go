package jsbinding_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-140: an interface with an indexed property getter is iterated as an
// Array is, by its length and its indices (Web IDL, "define the iteration
// methods"). So a wrapper of one is a sequence, as a NodeList is a
// sequence<Node>.

// listed is an engine object with indexed properties, which says which
// interface it is where it is told one, and listBinding what a wrapper of it
// answers for itself, as a generated one answers: its length and its indices.
type listed struct {
	items []string
	iface string
}

type lister interface{ Items() []string }

func (l *listed) Items() []string       { return l.items }
func (l *listed) InterfaceName() string { return l.iface }

type listBinding struct {
	vm   *goja.Runtime
	impl lister
}

func (b listBinding) Get(key string) goja.Value {
	items := b.impl.Items()
	if key == "length" {
		return b.vm.ToValue(len(items))
	}
	if i, ok := jsbinding.AsArrayIndex(key); ok && int(i) < len(items) {
		return b.vm.ToValue(items[i])
	}
	return nil
}
func (listBinding) Set(string, goja.Value) bool { return false }
func (b listBinding) Has(key string) bool       { return b.Get(key) != nil }
func (listBinding) Delete(string) bool          { return false }
func (b listBinding) Keys() []string {
	return jsbinding.IndexKeys(uint32(len(b.impl.Items())))
}

// listCtx is a context that knows List, which has an indexed getter, and Bag,
// which has none: an object of either answers for itself the same here. An
// object that does not say which it is, is a List.
func listCtx() *jsbinding.Ctx {
	ctx := newCtx()
	define := func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		jsbinding.Instances(i, func(impl lister, _ *jsbinding.OwnProperties) goja.DynamicObject { return listBinding{c.VM(), impl} })
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "List", Indexed: true, Type: reflect.TypeFor[lister](), Define: define},
		{Name: "Bag", Define: define},
	})
	return ctx
}

// wrapList is the wrapper of a new object of the interface iface.
func wrapList(ctx *jsbinding.Ctx, iface string, items ...string) goja.Value {
	return jsbinding.WrapAs[lister](ctx, &listed{items: items, iface: iface})
}

func TestWrap_AnIndexedInterfaceIsIterable(t *testing.T) {
	ctx := listCtx()
	// The intrinsic is the one the context saw, whatever a script does later.
	if _, err := ctx.VM().RunString(`var values = Array.prototype.values`); err != nil {
		t.Fatal(err)
	}
	list := wrapList(ctx, "List", "a", "b")
	for _, js := range []string{
		`x[Symbol.iterator] === values`,
		`[...x].join() === "a,b"`,
		`Array.from(x).length === 2`,
		`(function () { var s = ""; for (var e of x) s += e; return s })() === "ab"`,
		// It is not a property of the object's own, and the names are as they were.
		`Object.keys(x).join() === "0,1"`,
		`!Object.getOwnPropertySymbols(x).length`,
		`x.length === 2 && x[1] === "b" && x.nothing === undefined`,
		// What Object.prototype has is the object's still, and says what the
		// interface is called (CATH-177).
		`x.toString() === "[object List]"`,
	} {
		isTrueOf(t, ctx, list, js)
	}
	if !jsbinding.IsIterable(list) {
		t.Error("IsIterable is false of a wrapper of an interface with an indexed getter")
	}
	if got := fmt.Sprint(jsbinding.Sequence(jsbinding.ToDOMString[string])(ctx, list)); got != "[a b]" {
		t.Errorf("the sequence of the wrapper is %s, want [a b]", got)
	}
}

// An object the context wraps by its list (WrapAs) is made the same.
func TestWrapAs_AnIndexedInterfaceIsIterable(t *testing.T) {
	ctx := listCtx()
	list := jsbinding.WrapAs[lister](ctx, &listed{items: []string{"a", "b"}})
	isTrueOf(t, ctx, list, `[...x].join() === "a,b"`)
}

// The elements are read when the wrapper is iterated: it is a view of the
// engine's object, as the wrapper is.
func TestWrap_AnIndexedInterfaceIsIteratedLive(t *testing.T) {
	ctx := listCtx()
	impl := &listed{items: []string{"a"}, iface: "List"}
	list := jsbinding.WrapAs[lister](ctx, impl)
	isTrueOf(t, ctx, list, `[...x].join() === "a"`)
	impl.items = []string{"p", "q", "r"}
	isTrueOf(t, ctx, list, `[...x].join() === "p,q,r"`)
}

// An interface with no indexed getter is not iterable, whatever an object of
// it answers for itself, and so is no sequence.
func TestWrap_WhatHasNoIndexedGetterIsNotIterable(t *testing.T) {
	ctx := listCtx()
	bag := wrapList(ctx, "Bag", "a", "b")
	isTrueOf(t, ctx, bag, `x[Symbol.iterator] === undefined && x.length === 2`)
	if jsbinding.IsIterable(bag) {
		t.Error("IsIterable is true of a wrapper of an interface with no indexed getter")
	}
	vm := ctx.VM()
	vm.Set("convert", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(len(jsbinding.Sequence(jsbinding.ToDOMString[string])(ctx, call.Argument(0))))
	})
	isTrueOf(t, ctx, bag, `(function () { try { convert(x); return false } catch (e) { return e instanceof TypeError } })()`)
}

// A script that replaces the Array's iterator after the context was made does
// not change how a wrapper is iterated: Web IDL names the intrinsic.
func TestWrap_AnIndexedInterfaceKeepsTheIntrinsicIterator(t *testing.T) {
	ctx := listCtx()
	if _, err := ctx.VM().RunString(`var values = Array.prototype.values; Array.prototype.values = Array.prototype[Symbol.iterator] = function () { throw new RangeError("replaced") }`); err != nil {
		t.Fatal(err)
	}
	list := wrapList(ctx, "List", "a", "b")
	isTrueOf(t, ctx, list, `x[Symbol.iterator] === values && [...x].join() === "a,b"`)
	if got := fmt.Sprint(jsbinding.Sequence(jsbinding.ToDOMString[string])(ctx, list)); got != "[a b]" {
		t.Errorf("the sequence of the wrapper is %s, want [a b]", got)
	}
}

// Web IDL converts a record a key at a time: it asks whether the property is
// there and enumerable, converts the key, reads the property, converts what it
// holds. A property is read by its key as the script has it, which a Go string
// cannot always hold.
func TestRecord_APropertyIsReadByItsOwnKey(t *testing.T) {
	// An unpaired surrogate in a USVString key is replaced, and the property
	// it names is still the one read. (WPT
	// url/urlsearchparams-constructor.any.js, "2 unpaired surrogates".)
	checkConversion(t, "record<USVString, USVString>", jsbinding.Record(jsbinding.ToUSVString[string], jsbinding.ToUSVString[string]),
		row{`({ "\uD835x": "1", "xx": "2", "\uD83Dx": "3" })`, fmt.Sprint(map[string]string{"xx": "2", "\uFFFDx": "3"})},
	)
	checkConversion(t, "record<USVString, long>", jsbinding.Record(jsbinding.ToUSVString[string], jsbinding.ToInteger[int32]),
		row{`({ "\uD800": 5 })`, fmt.Sprint(map[string]int32{"\uFFFD": 5})},
		// Two keys that are one in Go: the later is the entry.
		row{`({ "\uFFFD": 6, "\uD800": 5 })`, fmt.Sprint(map[string]int32{"\uFFFD": 5})},
		row{`({ "\uD800": 5, "\uFFFD": 6 })`, fmt.Sprint(map[string]int32{"\uFFFD": 6})},
	)
	// To a DOMString they are two.
	record := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32])
	checkConversion(t, "record<DOMString, long>", func(c *jsbinding.Ctx, v goja.Value) string {
		return fmt.Sprintf("%q", record(c, v))
	},
		row{`({ "\uFFFD": 6, "\uD800": 5 })`, fmt.Sprintf("%q", map[string]int32{"\uFFFD": 6, "\xED\xA0\x80": 5})},
	)
}

func TestRecord_EachPropertyIsAskedForInItsTurn(t *testing.T) {
	checkConversion(t, "record<DOMString, long>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32]),
		// What reading one property removes, or hides, is no entry.
		row{`({ get a() { delete this.b; return 1 }, b: 2 })`, "map[a:1]"},
		row{`({ get a() { Object.defineProperty(this, "b", { enumerable: false }); return 1 }, b: 2 })`, "map[a:1]"},
		// What it adds is none either: the keys were listed first.
		row{`({ get a() { this.c = 3; return 1 }, b: 2 })`, "map[a:1 b:2]"},
		// What converting one value removes is no entry.
		row{`(function () { var o = { a: { valueOf() { delete o.b; return 1 } }, b: 2 }; return o })()`, "map[a:1]"},
		// A key that is a Symbol is refused before its property is read.
		row{`({ get [Symbol("s")]() { throw new RangeError("read") } })`, "TypeError"},
		// A property that cannot be listed is not asked about.
		row{`Object.defineProperty({ a: 1 }, Symbol("s"), { get() { throw new RangeError("read") }, enumerable: false })`, "map[a:1]"},
	)
	checkConversion(t, "record<ByteString, long>", jsbinding.Record(jsbinding.ToByteString[string], jsbinding.ToInteger[int32]),
		// A key its type refuses is refused before its property is read.
		row{`({ get "\u0100"() { throw new RangeError("read") } })`, "TypeError"},
	)
}

// The order of what a script can see: the keys, then for each the question
// whether it is there, and the reading of it. (WPT fetch/api/headers/
// headers-record.any.js asks for this order of a Proxy.)
func TestRecord_WhatAProxySees(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	proxy, err := vm.RunString(`var log = []; new Proxy({ a: 1, hidden: 0, b: 2 }, {
		ownKeys(t) { log.push("keys"); return Reflect.ownKeys(t) },
		getOwnPropertyDescriptor(t, k) { log.push("has " + k); var d = Reflect.getOwnPropertyDescriptor(t, k); if (k === "hidden") d.enumerable = false; return d },
		get(t, k) { log.push("get " + k); return t[k] },
	})`)
	if err != nil {
		t.Fatal(err)
	}
	got := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32])(ctx, proxy)
	if fmt.Sprint(got) != "map[a:1 b:2]" {
		t.Errorf("the record is %v, want map[a:1 b:2]", got)
	}
	if log := vm.Get("log").String(); log != "keys,has a,get a,has hidden,has b,get b" {
		t.Errorf("the proxy saw %s", log)
	}
}

// A record's keys are not found by what a script can replace.
func TestRecord_DoesNotGoByWhatAScriptReplaced(t *testing.T) {
	ctx := newCtx()
	v, err := ctx.VM().RunString(`Reflect.ownKeys = Object.keys = Reflect.getOwnPropertyDescriptor = Object.getOwnPropertyDescriptor = function () { throw new RangeError("replaced") }; ({ a: 1 })`)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32])(ctx, v); fmt.Sprint(got) != "map[a:1]" {
		t.Errorf("the record is %v, want map[a:1]", got)
	}
}

// An Array's elements are what its iterator yields, and the iterator of an
// Array that has the built-in one is still a script's to change: by the next
// of the iterators' prototype. (WPT webidl/ecmascript-binding/
// sequence-conversion.html, "an overridden %ArrayIterator%.prototype.next".)
func TestSequence_AReplacedNextOfTheArrayIterator(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	convert := jsbinding.Sequence(jsbinding.ToInteger[int32])
	run := func(js string) goja.Value {
		t.Helper()
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	run(`var calls = 0, proto = Object.getPrototypeOf([][Symbol.iterator]()), real = proto.next;
		proto.next = function () { calls++; var r = real.call(this); return r.done ? r : { done: false, value: r.value + 7 } }`)
	if got := fmt.Sprint(convert(ctx, run(`[1, 2]`))); got != "[8 9]" {
		t.Errorf("the sequence is %s, want [8 9]", got)
	}
	if calls := vm.Get("calls").ToInteger(); calls != 3 {
		t.Errorf("next was called %d times, want 3", calls)
	}
	// A hole is undefined to it, as to any iterator.
	if got := fmt.Sprint(convert(ctx, run(`[1, , 3]`))); got != "[8 0 10]" {
		t.Errorf("the sequence of an array with a hole is %s, want [8 0 10]", got)
	}
	// Put back, the elements are the array's own again.
	run(`proto.next = real`)
	if got := fmt.Sprint(convert(ctx, run(`[1, , 3]`))); got != "[1 0 3]" {
		t.Errorf("with next put back the sequence is %s, want [1 0 3]", got)
	}
}

// The iterator of an indexed interface is a method as Web IDL defines one:
// writable and configurable, and not enumerable.
func TestWrap_TheIteratorOfAnIndexedInterfaceIsAMethod(t *testing.T) {
	ctx := listCtx()
	list := wrapList(ctx, "List", "a")
	isTrueOf(t, ctx, list, `(function () {
		var d = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(x), Symbol.iterator)
		return d.writable && d.configurable && !d.enumerable
	})()`)
}

// A context made after a script left Arrays with an iterator that makes
// something with no prototype is still made.
func TestNewCtx_AnArrayIteratorThatMakesNoIterator(t *testing.T) {
	for _, js := range []string{
		`Array.prototype[Symbol.iterator] = function () { return Object.create(null) }`,
		`Array.prototype[Symbol.iterator] = function () { return 5 }`,
		`Array.prototype[Symbol.iterator] = function () { throw new RangeError("no") }`,
	} {
		vm := goja.New()
		if _, err := vm.RunString(js); err != nil {
			t.Fatal(err)
		}
		ctx := jsbinding.NewCtx(vm, fakeEnv{})
		v, err := vm.RunString(`({ [Symbol.iterator]: function* () { yield 1 } })`)
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(jsbinding.Sequence(jsbinding.ToInteger[int32])(ctx, v)); got != "[1]" {
			t.Errorf("after %s the sequence is %s, want [1]", js, got)
		}
	}
}

// Whether a property is enumerable is the property's to say, not something a
// script can answer for it from Object.prototype.
func TestRecord_EnumerableIsThePropertysOwn(t *testing.T) {
	ctx := newCtx()
	v, err := ctx.VM().RunString(`Object.defineProperty(Object.prototype, "enumerable", { get() { return true }, configurable: true });
		Object.defineProperty({ a: 1 }, "hid", { value: 2, enumerable: false })`)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32])(ctx, v); fmt.Sprint(got) != "map[a:1]" {
		t.Errorf("the record is %v, want map[a:1]", got)
	}
}
