package jsbinding

import (
	"fmt"
	"reflect"
	"weak"

	"github.com/dop251/goja"
)

// A callback function type is a Go interface with one method, Call, and a
// value of one that the runtime makes is a script's function: calling it
// calls the function. The generated package has, for each callback function,
// a struct type that embeds Callback and has the method, which converts each
// argument as a result of its type is, calls the function (Invoke), and
// converts what it returns as an argument of the callback's return type is.
//
// A callback interface type with one operation is a Go interface too, its
// method the operation, and the generated type for it is the same but for the
// method's name. A value of it is a script's object, any object: calling it
// calls the object where that can be called, and otherwise the property of
// it that is named as the operation is, read at each call
// (ToCallbackInterface).
//
// The same function or object is the same value each time it is converted to
// the same type, so the engine can compare two callbacks, keep them as a
// map's keys, and find the listener it was given when a script asks for it to
// be removed. And the value is the function or the object again when the
// engine gives it back to a script (WrapAs).

// Callback is a script's function or object, as the value of a callback's Go
// interface holds it: the generated type for a callback embeds one.
type Callback struct {
	c *Ctx
	// obj is what the callback was made from, and what it is to a script.
	obj *goja.Object
	// fn calls obj: nil for an object that cannot be called, which
	// ToCallbackOrNull and ToCallbackInterface make a callback of.
	fn goja.Callable
	// operation is the name of the one operation of the callback interface
	// this is a value of, as a script names it: what is called of an object
	// that cannot be called itself. It is "" for a callback function, of
	// which such an object calls nothing.
	operation string
	// self is the value of the generated type that this is embedded in.
	self any
}

// Ctx is the context the callback was made in.
func (cb *Callback) Ctx() *Ctx { return cb.c }

// Invoke calls the callback with the arguments given, and is what it returns:
// see Ctx.Invoke for what it throws. A function is called with no this value.
// An object of a callback interface that cannot be called has its operation
// read, each time, and called on the object: one that cannot be called
// either is a TypeError.
func (cb *Callback) Invoke(args ...goja.Value) goja.Value {
	v, err := cb.TryInvoke(args...)
	must(err)
	return v
}

// TryInvoke is Invoke for a callback whose Go method returns an error: what
// the function throws is the error, and so is what reading the operation of
// an object throws, and the TypeError of one that cannot be called. What
// stops either that no script can catch is the error too (Ctx.TryInvoke).
// Reading the operation and calling it are one run of the engine's: with no
// script running, the promise jobs either queued run when the call has
// returned, and not between the two.
func (cb *Callback) TryInvoke(args ...goja.Value) (result goja.Value, err error) {
	if cb.fn != nil || cb.operation == "" {
		return cb.c.TryInvoke(cb.fn, goja.Undefined(), args...)
	}
	err = cb.c.try(func() {
		method := cb.c.Callback(cb.obj.Get(cb.operation))
		if method == nil {
			ThrowType(cb.c.vm, fmt.Sprintf("the object's %s is not a function: the object cannot be called as a callback interface", cb.operation))
		}
		// Thrown on, to the end of the run: it is the error there.
		called, err := cb.c.TryInvoke(method, cb.obj, args...)
		must(err)
		result = called
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// callback is the Callback embedded in a generated type: what says a value is
// one the runtime made, and how the runtime reaches it.
func (cb *Callback) callback() *Callback { return cb }

// scriptCallback is a value of a callback's Go interface that the runtime
// made of a script's value.
type scriptCallback interface{ callback() *Callback }

// callbackOn is the pointer to T, a generated type that embeds Callback: what
// the runtime makes a callback of the type by.
type callbackOn[T any] interface {
	*T
	scriptCallback
}

// callbackKey is what a callback the context has made is known by: the value
// it was made from, and the generated type it is of, since one function may
// be a callback of more than one type.
type callbackKey struct {
	obj weak.Pointer[goja.Object]
	typ reflect.Type
}

// ToCallback converts v to the callback function type I, as a value of T,
// the generated type that is an I calling a function: a TypeError unless v
// can be called, null and undefined included. The same function is the same
// value each time.
func ToCallback[I, T any, P callbackOn[T]](c *Ctx, v goja.Value) I {
	fn := c.Callback(v)
	if fn == nil {
		ThrowType(c.vm, fmt.Sprintf("the value is not a function: it cannot be the callback %s", reflect.TypeFor[I]().Name()))
	}
	return callbackOf[I, T, P](c, v.(*goja.Object), fn, "")
}

// ToCallbackInterface is the conversion to the callback interface type I,
// whose one operation a script names operation, as a value of T, the
// generated type that is an I calling an object: a TypeError unless the value
// is an object, null and undefined included. Any object is one, and nothing of
// it is read until it is called (Callback.Invoke). The same object is the
// same value each time.
func ToCallbackInterface[I, T any, P callbackOn[T]](operation string) func(*Ctx, goja.Value) I {
	return func(c *Ctx, v goja.Value) I {
		obj, isObject := v.(*goja.Object)
		if !isObject {
			ThrowType(c.vm, fmt.Sprintf("the value is not an object: it cannot be the callback interface %s", reflect.TypeFor[I]().Name()))
		}
		return callbackOf[I, T, P](c, obj, c.Callback(v), operation)
	}
}

// ToCallbackOrNull converts v, a value assigned to an attribute whose type is
// I, nullable, where I is declared [LegacyTreatNonObjectAsNull]: a value that
// is no object is null, the nil I, and nothing is refused. An object that
// cannot be called is a callback all the same, one that calls nothing and
// returns what undefined converts to. The rule is of such an attribute alone:
// anywhere else the callback is ToCallback's, however it is declared.
func ToCallbackOrNull[I, T any, P callbackOn[T]](c *Ctx, v goja.Value) I {
	obj, isObject := v.(*goja.Object)
	if !isObject {
		var null I
		return null
	}
	return callbackOf[I, T, P](c, obj, c.Callback(v), "")
}

// callbackOf is the callback of type T for obj, which fn calls, T being a
// callback interface with the operation named where one is: the one the
// context made of obj before, while the engine still holds it, or a new one.
//
// The context remembers each by weak pointers, to obj and to the callback, so
// that it keeps neither: a callback holds its function, and would keep it for
// as long as the context lives.
func callbackOf[I, T any, P callbackOn[T]](c *Ctx, obj *goja.Object, fn goja.Callable, operation string) I {
	key := callbackKey{weak.Make(obj), reflect.TypeFor[T]()}
	if known := c.callbacks[key].Value(); known != nil {
		return known.self.(I)
	}
	made := P(new(T))
	cb := made.callback()
	*cb = Callback{c: c, obj: obj, fn: fn, operation: operation, self: made}
	// The collected ones are swept when there are twice as many entries as
	// were left by the last sweep, so that the map is no larger than a few
	// times the callbacks that are held.
	if len(c.callbacks) >= c.callbacksSweep {
		for k, known := range c.callbacks {
			if known.Value() == nil {
				delete(c.callbacks, k)
			}
		}
		c.callbacksSweep = 2*len(c.callbacks) + 64
	}
	c.callbacks[key] = weak.Make(cb)
	return cb.self.(I)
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

// TryInvoke is Invoke for a callback whose Go method returns an error: what
// the function throws is the error, a *goja.Exception, the RangeError of the
// call stack limit (MaxCallStackSize) with the rest, and so is what stops it
// that no script can catch, a *goja.InterruptedError.
func (c *Ctx) TryInvoke(fn goja.Callable, this goja.Value, args ...goja.Value) (goja.Value, error) {
	if fn == nil {
		return goja.Undefined(), nil
	}
	return fn(this, args...)
}

// TryCallAs is TryInvoke for a callback that returns a value, converted by
// convert as an argument of the callback's return type is. A result that is no
// value of the type is the error too, as what the function throws is: Web IDL
// has one end for both. The conversion can run a script (a getter, a
// toString), and is a run of the engine's as the call is: called with no
// script running, the promise jobs it queued have run when this returns, or
// are dropped where it was stopped by what no script can catch. A job that is
// itself stopped so is the error of this call, as it is of TryInvoke, though
// the conversion gave a result.
func TryCallAs[T any](cb *Callback, convert func(*Ctx, goja.Value) T, args ...goja.Value) (T, error) {
	var result, none T
	v, err := cb.TryInvoke(args...)
	if err != nil {
		return none, err
	}
	if err := cb.c.try(func() { result = convert(cb.c, v) }); err != nil {
		return none, err
	}
	return result, nil
}

// try runs f and returns what stopped it, as goja does at a boundary of its
// own, a function called from Go: what a script threw, a *goja.Exception, and
// what no script can catch, an interrupt, or an error that wraps one. Any other
// panic is a panic still. f is run as a function of the runtime's, which is
// that boundary: the VM's Try throws on what no script can catch, and leaves an
// interrupt pending.
//
// So where no script is running f is a run of its own, as a callback called
// from Go is. When it ends the promise jobs it queued are run; where it was
// stopped by what no script can catch they are dropped, and an interrupt is
// spent, so the next script runs. Inside a script's run none of that happens:
// the jobs wait for that run to end, and an interrupt stops the script too.
func (c *Ctx) try(f func()) error {
	c.tried = f
	_, err := c.runTried(goja.Undefined())
	return err
}
