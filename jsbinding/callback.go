package jsbinding

import (
	"fmt"
	"reflect"

	"github.com/dop251/goja"
)

// A callback function type is a Go func type, and a value of one is a func
// that calls the JavaScript function it was converted from. The generated
// package has the func: a method FromJS on each callback function's type,
// which makes it one that calls the function given with each argument
// converted as a result of its type is, and converts what the function
// returns as an argument of the callback's return type is (Invoke).

// ToCallback converts v to the callback function type T: a TypeError unless
// v can be called, null and undefined included.
func ToCallback[T any, P interface {
	*T
	FromJS(*Ctx, goja.Callable)
}](c *Ctx, v goja.Value) T {
	fn := c.Callback(v)
	if fn == nil {
		ThrowType(c.vm, fmt.Sprintf("the value is not a function: it cannot be the callback %s", reflect.TypeFor[T]().Name()))
	}
	var f T
	P(&f).FromJS(c, fn)
	return f
}

// ToCallbackOrNull converts v, a value assigned to an attribute whose type is
// T, nullable, where T is declared [LegacyTreatNonObjectAsNull]: a value that
// is no object is null, the nil func, and nothing is refused. An object that
// cannot be called is a callback all the same, one that calls nothing and
// returns what undefined converts to. The rule is of such an attribute alone:
// anywhere else the callback is ToCallback's, however it is declared.
func ToCallbackOrNull[T any, P interface {
	*T
	FromJS(*Ctx, goja.Callable)
}](c *Ctx, v goja.Value) T {
	var f T
	if _, isObject := v.(*goja.Object); isObject {
		P(&f).FromJS(c, c.Callback(v))
	}
	return f
}

// Invoke calls fn with the this value and the arguments given, and is what it
// returns. What the function throws is thrown on, as goja throws: by a Go
// panic, which is an exception to the script when the engine's call is inside
// one from JavaScript, and the engine's to recover when it is not (the VM's
// Try runs a func and gives back what it threw). No function (nil) is
// undefined: the object that cannot be called of ToCallbackOrNull.
func (c *Ctx) Invoke(fn goja.Callable, this goja.Value, args ...goja.Value) goja.Value {
	v, err := c.TryInvoke(fn, this, args...)
	must(err)
	return v
}

// TryInvoke is Invoke for a callback whose Go type returns an error: what the
// function throws is the error, a *goja.Exception.
func (c *Ctx) TryInvoke(fn goja.Callable, this goja.Value, args ...goja.Value) (goja.Value, error) {
	if fn == nil {
		return goja.Undefined(), nil
	}
	return fn(this, args...)
}

// TryInvokeAs is TryInvoke for a callback that returns a value, converted by
// convert as an argument of the callback's return type is. A result that is no
// value of the type is the error too, as what the function throws is: Web IDL
// has one end for both.
func TryInvokeAs[T any](c *Ctx, convert func(*Ctx, goja.Value) T, fn goja.Callable, this goja.Value, args ...goja.Value) (T, error) {
	var result, none T
	v, err := c.TryInvoke(fn, this, args...)
	if err != nil {
		return none, err
	}
	if thrown := c.vm.Try(func() { result = convert(c, v) }); thrown != nil {
		return none, thrown
	}
	return result, nil
}
