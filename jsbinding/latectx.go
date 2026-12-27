package jsbinding

import (
	"fmt"

	"github.com/dop251/goja"
)

// A context is made before any script runs (NewCtx). What is here says so,
// and what a script took away, where one ran first and NewCtx cannot do
// without it.

// typedArrayPrototype is the JavaScript for %TypedArray%.prototype, which no
// global names.
const typedArrayPrototype = "Object.getPrototypeOf(Int8Array.prototype)"

// builtinsToSetUp is each built-in the programs NewCtx runs cannot do without,
// the ones they call or make something of there and then, by what it is called
// and the JavaScript that gives an object where it is there. One that is only
// taken for later is not among them. What is read through another comes after
// it.
var builtinsToSetUp = []struct{ name, js string }{
	{"globalThis", "globalThis"},
	{"Object", "Object"},
	{"Object.getPrototypeOf", "Object.getPrototypeOf"},
	{"Object.getOwnPropertyDescriptor", "Object.getOwnPropertyDescriptor"},
	{"Object.defineProperty", "Object.defineProperty"},
	{"Object.keys", "Object.keys"},
	{"Reflect", "Reflect"},
	{"Symbol", "Symbol"},
	{"Error", "Error"},
	// Only taken for later, but by its name: it has to be declared.
	{"TypeError", "Object(TypeError)"},
	{"WeakMap", "WeakMap"},
	// Not by way of Array, which nothing needs.
	{"Array.prototype.forEach", "[].forEach"},
	{"ArrayBuffer", "ArrayBuffer"},
	{"Int8Array", "Int8Array"},
	{"%TypedArray%.prototype[Symbol.toStringTag]", property(typedArrayPrototype, "Symbol.toStringTag")},
	{"%TypedArray%.prototype.buffer", property(typedArrayPrototype, `"buffer"`)},
	{"%TypedArray%.prototype.byteOffset", property(typedArrayPrototype, `"byteOffset"`)},
	{"%TypedArray%.prototype.byteLength", property(typedArrayPrototype, `"byteLength"`)},
	{"DataView", "DataView"},
	{"DataView.prototype.buffer", property("DataView.prototype", `"buffer"`)},
	{"DataView.prototype.byteOffset", property("DataView.prototype", `"byteOffset"`)},
	{"DataView.prototype.byteLength", property("DataView.prototype", `"byteLength"`)},
}

// property is the JavaScript for the descriptor of an object's own property:
// a getter of a prototype cannot be read there.
func property(of, key string) string {
	return "Object.getOwnPropertyDescriptor(" + of + ", " + key + ")"
}

// lateContext, deferred by NewCtx, makes of a script's error that NewCtx
// panicked with an error that says what is wrong: that a script ran before the
// context was made, and which built-in is not as it was (takenAway), where one
// is not. Any other panic goes on as it is.
func lateContext(vm *goja.Runtime) {
	switch thrown := recover().(type) {
	case nil:
	case *goja.Exception:
		what := ""
		if name := takenAway(vm); name != "" {
			what = ", and " + name + " is not as it was"
		}
		panic(fmt.Errorf("jsbinding: a context is made before any script runs%s: %w", what, thrown))
	default:
		panic(thrown)
	}
}

// takenAway is the name of the first of builtinsToSetUp that is not there: its
// JavaScript gives no object, or throws. "" where each is.
func takenAway(vm *goja.Runtime) string {
	for _, builtin := range builtinsToSetUp {
		v, err := vm.RunString(builtin.js)
		if _, threw := err.(*goja.Exception); !threw {
			must(err)
		}
		if _, there := v.(*goja.Object); !there {
			return builtin.name
		}
	}
	return ""
}
