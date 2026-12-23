package jsbinding

import (
	"math/big"
	"reflect"
	"slices"

	"github.com/dop251/goja"
)

// What Web IDL's overload resolution algorithm asks of the value of the
// argument that tells a call's overloads apart. The generated dispatcher asks
// them in the algorithm's order, and only those an overload has a type for.

var (
	arrayBufferType = reflect.TypeFor[goja.ArrayBuffer]()
	bigIntType      = reflect.TypeFor[*big.Int]()
)

// viewsProgram gives what tells a typed array and a DataView from any other
// object: %TypedArray%.prototype's @@toStringTag getter, which is a typed
// array's name and undefined of anything else, and ArrayBuffer.isView. They are
// taken when the context is made, so what a script does to the globals after
// that changes nothing.
var viewsProgram = goja.MustCompile("views.js",
	"[Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Int8Array.prototype), Symbol.toStringTag).get, ArrayBuffer.isView]", true)

// views is what viewsProgram gives, as NewCtx keeps it.
type views struct{ typedArrayName, isView goja.Callable }

func newViews(vm *goja.Runtime) views {
	v, err := vm.RunProgram(viewsProgram)
	must(err)
	pair := v.ToObject(vm)
	name, _ := goja.AssertFunction(pair.Get("0"))
	isView, _ := goja.AssertFunction(pair.Get("1"))
	return views{name, isView}
}

// platformObject is the engine object v is the wrapper of, if it is one this
// context made.
func (c *Ctx) platformObject(v goja.Value) (impl any, ok bool) {
	obj, isObject := v.(*goja.Object)
	if !isObject {
		return nil, false
	}
	impl, ok = c.rev[obj]
	return impl, ok
}

// IsPlatformObject reports whether v is the wrapper of an engine object,
// whatever interface it is of.
func (c *Ctx) IsPlatformObject(v goja.Value) bool {
	_, ok := c.platformObject(v)
	return ok
}

// Implements reports whether v is a platform object that implements the
// interface name, whose Go type is T. One that says which interface it is
// (ScriptWrappable), where that is one the context was told of, implements
// that one and those it inherits from, whatever its Go type can do. Any other
// implements what its Go type does.
func Implements[T any](c *Ctx, v goja.Value, name string) bool {
	impl, ok := c.platformObject(v)
	if !ok {
		return false
	}
	if w, says := impl.(ScriptWrappable); says {
		if b := c.byName[w.InterfaceName()]; b != nil {
			// No further than there are interfaces: a list written by hand
			// can have one inherit from itself.
			for hops := 0; b != nil && hops < len(c.byName); hops++ {
				if b.Name == name || b.Parent == name {
					return true
				}
				b = c.byName[b.Parent]
			}
			return false
		}
	}
	_, is := impl.(T)
	return is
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
// named, whether it is one of any.
func (c *Ctx) IsBufferSource(v goja.Value, types ...string) bool {
	name := c.bufferSource(v)
	return name != "" && (len(types) == 0 || slices.Contains(types, name))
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
