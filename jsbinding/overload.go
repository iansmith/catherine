package jsbinding

import (
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"

	"github.com/dop251/goja"
)

// What Web IDL's overload resolution algorithm asks of the value of the
// argument that tells a call's overloads apart. The generated dispatcher asks
// them in the algorithm's order, and only those an overload has a type for.

var (
	arrayBufferType = reflect.TypeFor[goja.ArrayBuffer]()
	proxyType       = reflect.TypeFor[goja.Proxy]()
	bigIntType      = reflect.TypeFor[*big.Int]()
)

// viewsProgram gives what the runtime asks of a buffer source, taken when the
// context is made, so that what a script does to the globals, to a prototype
// or to an object after that changes nothing:
//
//   - what tells a typed array and a DataView from any other object:
//     %TypedArray%.prototype's @@toStringTag getter, which is a typed array's
//     name and undefined of anything else, and ArrayBuffer.isView
//   - where a view's bytes are: the getters of buffer, byteOffset and
//     byteLength, of a typed array and of a DataView
//   - what makes a view of a buffer: each constructor the runtime has, by
//     its name. The names are listed here, the runtime having no part of the
//     parser to ask (webidl.BufferSourceTypes), and they are not looked for
//     among the global's properties: goja can list only a script's own
//     names, where a var or a function at the top level was the first thing
//     declared on the global, and reading every property runs every getter
//     a host or a script has put there
var viewsProgram = goja.MustCompile("views.js", `(function () {
	var typed = Object.getPrototypeOf(Int8Array.prototype);
	var getter = function (of, key) { return Object.getOwnPropertyDescriptor(of, key).get };
	var part = function (of) { return [getter(of, "buffer"), getter(of, "byteOffset"), getter(of, "byteLength")] };
	var makers = {};
	["Int8Array", "Int16Array", "Int32Array", "Uint8Array", "Uint16Array", "Uint32Array", "Uint8ClampedArray",
		"BigInt64Array", "BigUint64Array", "Float16Array", "Float32Array", "Float64Array", "DataView"].forEach(function (name) {
		if (typeof globalThis[name] === "function") { makers[name] = globalThis[name] }
	});
	return [getter(typed, Symbol.toStringTag), ArrayBuffer.isView, part(typed), part(DataView.prototype), makers];
})()`, true)

// views is what viewsProgram gives, as NewCtx keeps it.
type views struct {
	typedArrayName, isView goja.Callable
	// The getters of the buffer a view is over, its offset there and its
	// length in bytes: a typed array's, and a DataView's.
	arrayPart, dataPart [3]goja.Callable
	// makers is the constructor of each type of view, by the type's name.
	makers map[string]*goja.Object
}

func newViews(vm *goja.Runtime) views {
	v, err := vm.RunProgram(viewsProgram)
	must(err)
	given := v.ToObject(vm)
	callable := func(of *goja.Object, key string) goja.Callable {
		fn, _ := goja.AssertFunction(of.Get(key))
		return fn
	}
	part := func(key string) (getters [3]goja.Callable) {
		of := given.Get(key).ToObject(vm)
		for i := range getters {
			getters[i] = callable(of, strconv.Itoa(i))
		}
		return getters
	}
	made := views{
		typedArrayName: callable(given, "0"), isView: callable(given, "1"),
		arrayPart: part("2"), dataPart: part("3"),
		makers: map[string]*goja.Object{},
	}
	makers := given.Get("4").ToObject(vm)
	for _, name := range makers.Keys() {
		made.makers[name] = makers.Get(name).ToObject(vm)
	}
	return made
}

// platformObject is what v has as a platform object, nil where it is none: it
// is a wrapper this context made, or an exception of the runtime's that the
// engine is given an object for (adopt).
func (c *Ctx) platformObject(v goja.Value) *platform {
	obj, isObject := v.(*goja.Object)
	if !isObject {
		return nil
	}
	if is := c.platformOf(obj); is != nil {
		return is
	}
	return c.adopt(obj)
}

// platformOf is what obj has as a platform object: nil where it is none, or
// one that nothing was adopted for (adopt).
func (c *Ctx) platformOf(obj *goja.Object) *platform {
	is, _ := c.states.of(obj).(*platform)
	return is
}

// adopt makes obj a platform object, with an object of the engine's behind it,
// where obj is a DOMException that no engine object was made into: a script
// made it, or ThrowDOM did. The entry of DOMException makes the object from
// what the exception says of itself (Adopt), and it is remembered as the
// object behind any wrapper is: the exception is that one object each time the
// engine is given it, and the object is that exception when the engine returns
// it. It is nil for anything else, and where nothing adopts.
func (c *Ctx) adopt(obj *goja.Object) *platform {
	b := c.byName[DOMExceptionName]
	if b == nil || b.Adopt == nil {
		return nil
	}
	// The constructor is asked only of what can be one of its exceptions.
	// Each is made by new Error, which goja's class of an object says and
	// no script can change. A Proxy is none, and is told apart first: one
	// that was revoked has no class to give, and asking it for one throws.
	if obj.ExportType() == proxyType || obj.ClassName() != "Error" {
		return nil
	}
	read, err := c.readException(goja.Undefined(), obj)
	must(err)
	parts, is := read.(*goja.Object)
	if !is {
		return nil
	}
	// What cannot be remembered is no object for the exception: nil, a nil
	// pointer, which would be the wrapper of every nil, and a value that can
	// be no map's key.
	impl := b.Adopt(domString(parts.Get("0")), domString(parts.Get("1")), uint16(parts.Get("2").ToInteger()))
	if rv := reflect.ValueOf(impl); impl == nil || !rv.Comparable() || rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	return c.remember(impl, obj, DOMExceptionName)
}

// IsPlatformObject reports whether v is a platform object, whatever interface
// it is of: the wrapper of an engine object, or an exception the engine is
// given an object for (ExposedBinding.Adopt).
func (c *Ctx) IsPlatformObject(v goja.Value) bool {
	return c.platformObject(v) != nil
}

// Implements reports whether v is a platform object that implements the
// interface name, whose Go type is T. The object is of one interface, and
// implements that one and those it inherits from, whatever its Go type can do:
// the interface it says it is (ScriptWrappable), or else the one its wrapper
// was made as, by the list's entry. Every wrapper is made as an entry's, so
// the Go type is never what decides: a Go interface is satisfied by what a
// type has, and would make an object of every interface whose members are
// among its own.
func Implements[T any](c *Ctx, v goja.Value, name string) bool {
	_, does := c.implementer(v, name)
	return does
}

// implementer is what Implements reports of v, and the engine object behind
// v where it is a platform object. That object need not be of the Go type the
// interface has: an object is of the interface it says it is, whatever its Go
// type.
func (c *Ctx) implementer(v goja.Value, name string) (impl any, does bool) {
	platform := c.platformObject(v)
	if platform == nil {
		return nil, false
	}
	// What the object says now, where the context was told of it; else what
	// its wrapper was made as, which the context was told of.
	is := platform.as
	if w, says := platform.impl.(ScriptWrappable); says && c.byName[w.InterfaceName()] != nil {
		is = w.InterfaceName()
	}
	// The parent is asked too: name may be one the context was not told of.
	return platform.impl, c.nearest(is, func(b *ExposedBinding) bool { return b.Name == name || b.Parent == name }) != nil
}

// ToInterface is the conversion to the interface name, whose Go type is T: the
// engine object behind a platform object that implements the interface
// (Implements), and a TypeError for every other value, null and undefined
// among them. A nullable interface type is Nilable of it.
//
// It is a TypeError too where the object is of the interface and its engine
// object is not a T: the engine made a wrapper as one thing around another,
// and there is no value of the Go type to pass on.
func ToInterface[T any](name string) func(*Ctx, goja.Value) T {
	return func(c *Ctx, v goja.Value) T {
		impl, does := c.implementer(v, name)
		is, ok := impl.(T)
		if !does || !ok {
			ThrowType(c.vm, fmt.Sprintf("the value is not an object of the interface %s", name))
		}
		return is
	}
}

// bufferSource is the name of the buffer source type v is an object of:
// "ArrayBuffer", "DataView" or a typed array's ("Uint8Array"). "" if it is
// none.
func (c *Ctx) bufferSource(v goja.Value) string {
	obj, isObject := v.(*goja.Object)
	if !isObject {
		return ""
	}
	if obj.ExportType() == arrayBufferType {
		return "ArrayBuffer"
	}
	name, err := c.views.typedArrayName(obj)
	must(err)
	if !goja.IsUndefined(name) {
		return name.String()
	}
	isView, err := c.views.isView(goja.Undefined(), obj)
	must(err)
	if isView.ToBoolean() {
		return "DataView"
	}
	return ""
}

// IsBufferSource reports whether v is an object of one of the buffer source
// types named: "ArrayBuffer", "DataView", a typed array's name. With none
// named, whether it is one of any. Nothing is of the type "SharedArrayBuffer",
// goja having no shared buffer: where Web IDL sends an ArrayBuffer to an
// overload that takes that type, the generated binding names both.
func (c *Ctx) IsBufferSource(v goja.Value, types ...string) bool {
	return c.bufferSourceOf(v, types) != ""
}

// bufferSourceOf is bufferSource of v where that is one of the types named,
// or any where none is named: "" otherwise.
func (c *Ctx) bufferSourceOf(v goja.Value, types []string) string {
	name := c.bufferSource(v)
	if len(types) > 0 && !slices.Contains(types, name) {
		return ""
	}
	return name
}

// IsCallable reports whether v is an object that can be called.
func IsCallable(v goja.Value) bool {
	_, ok := goja.AssertFunction(v)
	return ok
}

// IsIterable reports whether v is an object with a Symbol.iterator method: one
// a sequence is made from. A string is not, being no object.
func IsIterable(v goja.Value) bool {
	obj, isObject := v.(*goja.Object)
	return isObject && !nullish(obj.GetSymbol(goja.SymIterator))
}
