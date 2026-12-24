// Package jsbinding is the hand-written runtime shim that catherine's generated
// goja binding code (CATH-64/65 accessors + CATH-66 Register) depends on. It owns
// the goja seam: the per-runtime context + identity cache (wrap/unwrap), argument
// coercion, the [Reflect] attribute-store bridge, overload arg-kind classification,
// and the JS error helper.
//
// Design: CATH-66. The generated code references these symbols qualified (alias
// `rt`). The engine (louis14) supplies an Env and impls satisfying the layer-1
// interfaces + AttrStore; this is louis14's only catherine runtime dependency.
package jsbinding

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unsafe"
	"weak"

	"github.com/dop251/goja"
)

// Env is the engine-supplied runtime environment.
type Env interface {
	// Root returns the impl backing the global (Window-like) object whose members
	// are installed as globals by the generated Register. nil → no root.
	Root() any
	// Construct builds an impl for a constructible interface from coerced JS args.
	// For an interface that declares several constructors, the args are those
	// of the one the call matched: an Env that is to be told which is an
	// OverloadEnv as well.
	Construct(name string, args []any) any
}

// OverloadEnv is an Env that is told which constructor a call chose, for an
// interface that declares several. An Env need not be one.
type OverloadEnv interface {
	Env
	// ConstructOverload is called in place of Construct for such an interface.
	// overload is the constructor the call matched, counted from 0 in the order
	// the interface declares them, and args are converted for that one.
	ConstructOverload(name string, overload int, args []any) any
}

// StaticEnv is an Env that has the static members of interfaces: the engine's
// side of each static operation and static attribute the generated code
// defines on an interface object (Interface.StaticOperation,
// Interface.StaticAttribute). An Env need not be one: a static member that
// asks the engine is then a TypeError where a script uses it.
//
// Each is told the member by the names the IDL has for the interface and the
// member. What it returns is a value of the Go type layer 1 has for the
// member's type (the type of the function FooBar it declares for a static
// operation bar of Foo), or nil for that type's zero value: see StaticResult.
type StaticEnv interface {
	Env
	// CallStatic calls a static operation. overload is the operation of that
	// name the call matched, counted from 0 in the order the interface
	// declares them (0 where there is one), and args are converted for that
	// one, as an operation's are for a method of layer 1: one value for each
	// argument the overload declares, a variadic one's being one slice.
	CallStatic(iface, name string, overload int, args []any) any
	// GetStatic reads a static attribute.
	GetStatic(iface, name string) any
	// SetStatic writes one, with the value converted to the attribute's type.
	SetStatic(iface, name string, value any)
}

// AttrStore is the content-attribute interface a reflected impl must satisfy
// (CATH-65 [Reflect] passes the impl here). louis14's *html.Node satisfies it.
type AttrStore interface {
	GetAttribute(name string) (string, bool)
	SetAttribute(name, value string)
	RemoveAttribute(name string)
	HasAttribute(name string) bool
}

// Kind is what the language says a JS value's type is, which generated
// overload dispatch asks (Ctx.ArgKind).
type Kind int

const (
	KindUndefined Kind = iota
	KindNull
	KindBoolean
	KindNumber
	KindString
	KindObject
	KindBigInt
	KindSymbol
)

// ScriptWrappable is an engine object that says which IDL interface it is: the
// most derived one, "HTMLImageElement" for an <img> whatever type it is held
// as. A context wraps it as that interface (Ctx.Expose). One that says "" says
// nothing, and is wrapped as the type it is held as.
type ScriptWrappable interface {
	InterfaceName() string
}

// ExposedBinding is one entry of the generated exposure registry (CATH-65): an
// interface, what it inherits from, and how an object of it is wrapped.
type ExposedBinding struct {
	Name    string
	Parent  string // the interface it inherits from; "" if it inherits from none
	Globals []string
	// Indexed is whether the interface has an indexed property getter, its
	// own or one it inherits. An object of one is iterated as an Array is, by
	// its length and its indices, and so is a sequence: the Symbol.iterator
	// of its interface's prototype is %Array.prototype.values%. The prototype
	// is that of an interface defined by Define. An entry with New and no
	// Define has none, and its wrapper is iterable only if New makes it so.
	Indexed bool
	// Type is the Go interface an object of this interface satisfies, as the
	// generated package declares it. nil for an interface with no binding
	// here: one with neither New nor Define. An entry with either needs it,
	// for an object that does not say what it is (ScriptWrappable) to be
	// wrapped as the interface it is held as; but for a callback interface's
	// (Callback), which nothing is an object of.
	Type reflect.Type
	// New makes a wrapper for impl. nil for an interface defined by Define,
	// and for one that has no binding here (it is not exposed to this
	// global): an object of that one is wrapped as the nearest interface it
	// inherits from that has New or Define. The entry of DOMException has
	// it, and it is asked of an object of an interface that inherits from
	// DOMException too, which is to be of DOMException's Go type as well
	// (the generated Go interface of one has its methods): what it makes is
	// that object's wrapper, given the prototype of the object's own
	// interface.
	New func(c *Ctx, impl any) goja.Value
	// Define says how the interface is defined, where it is one with an
	// interface object and an interface prototype object (Interface): it
	// gives i, the interface in the context c, its members. A context calls it
	// once, when it is told of the list (Expose), and wraps an object of the
	// interface as an object with that prototype. New is not used then.
	Define func(c *Ctx, i *Interface)
	// Callback is whether the interface is a callback interface, which is in
	// the list only where it declares constants. Its interface object is a
	// function that throws when it is called, with the constants Define gives
	// it (Interface.Constant) and no prototype: nothing is an object of the
	// interface, and nothing inherits from it. Define gives it constants and
	// nothing else: it has no prototype for a regular member to be on.
	Callback bool
	// Adopt makes the engine's object for a DOMException that no engine
	// object was made into: one a script made, or one the runtime raised
	// (ThrowDOM). It is given what the exception says of itself, and makes a
	// new object each time it is called, one that can be a map's key (a
	// pointer): the context remembers it as the exception's. Only the entry
	// of DOMException has one, and it may have none. Where there is none, or
	// it makes nil or what cannot be a key, such an exception is no object
	// the engine can be given (see Ctx.platformObject).
	Adopt func(name, message string, code uint16) any
}

// sameKey identifies a [SameObject] memoization slot.
type sameKey struct {
	owner any
	key   string
}

// Ctx is the per-runtime context + bidirectional identity cache.
type Ctx struct {
	vm   *goja.Runtime
	env  Env
	fwd  map[any]*goja.Object   // impl → wrapped object
	rev  map[*goja.Object]any   // wrapped object → impl
	same map[sameKey]goja.Value // [SameObject] memo
	// madeAs is the interface each wrapper was made as: the entry of the list
	// that made it.
	madeAs map[*goja.Object]string
	// wrapping is the values being made JavaScript values of that can hold
	// themselves (entering).
	wrapping map[visit]bool
	// memberDepth is how many members of dictionaries are being converted
	// from a script's value, one inside another (converted).
	memberDepth int
	// callbacks is the callbacks made of scripts' values that the engine may
	// still hold (callbackOf), and callbacksSweep how many there are to be
	// before the collected ones are looked for.
	callbacks      map[callbackKey]weak.Pointer[Callback]
	callbacksSweep int
	// The interfaces it was told of (Expose), by name and by Go type; the
	// second has only those an object can be wrapped as (wrappable).
	byName map[string]*ExposedBinding
	byType map[reflect.Type]*ExposedBinding
	// interfaces is the interface made for each entry that says how it is
	// defined (defined), by name, and interfaceObject makes the interface
	// object of one.
	interfaces      map[string]*Interface
	interfaceObject goja.Callable
	// underException is the DOMException the runtime provides, as the
	// interface others inherit from (exception): nil until one does. It is
	// not among interfaces, which has what a list defines.
	underException *Interface
	// arrayIter is Array.prototype[Symbol.iterator] as it was when the Ctx was
	// made: an Array that still has it is read by index, without iterating.
	// arrayIterNext is the next of the iterators it makes, which they have from
	// arrayIterProto: a sequence is read by index only where that is as it was
	// too (yielded).
	arrayIter      goja.Value
	arrayIterProto *goja.Object
	arrayIterNext  goja.Value
	// eachOwn walks the own enumerable properties of an object (eachProperty).
	eachOwn goja.Callable
	// toString is ToString of a value, as the language does it (ToDOMString),
	// and toNumeric is ToNumeric of one (ToNumeric).
	toString, toNumeric goja.Callable
	// views tells a typed array and a DataView from any other object.
	views views
	// readException gives what a DOMException of the runtime's says of
	// itself: its name, its message and its code, or undefined of anything
	// else.
	readException goja.Callable
	// tried is what try is to run, until it is running, and runTried the
	// function of the runtime's that runs it.
	tried    func()
	runTried goja.Callable
}

// MaxCallStackSize is how deep a script's calls may nest in a runtime a
// context was made for: NewCtx sets it. goja sets no limit of its own, and a
// script that re-enters the engine without end (a getter that calls the
// operation reading it, a toString that does, a function passed to forEach
// that calls forEach) then runs the program out of stack, which nothing
// recovers from. At the limit the script is stopped with a
// *goja.StackOverflowError, which no script can catch. The host is given it
// as it is given what a script throws: by RunString and the like as the
// error, by a callback's Invoke as a panic, and by TryInvoke and TryCallAs as
// the error.
//
// The runtime is as usable afterwards, but for the promise jobs the stopped
// run had queued: goja drops them, and they never run.
//
// Ten thousand is about what V8 allows a small function, and no more: Node 22
// stops one near 7,900 deep before it has optimised it and near 13,000 after
// (near 3,200 where each call re-enters through forEach). A script that calls
// deeper than the limit is stopped here though V8 might run it. A higher
// limit costs time: goja takes seconds to stop some scripts at this one, and
// the time grows with the square of the depth. The ways of re-entering that
// are tested meet the limit in 64 MB of Go's stack
// (TestCallStack_AScriptThatReentersWithoutEndIsStopped): a stack grows by
// doubling, to 512 MB at most where pointers are 64 bits and 128 MB where
// they are 32. A host that wants another limit calls
// vm.SetMaxCallStackSize once the last context is made: each NewCtx sets this
// one.
//
// The limit counts the calls of functions and nothing else. goja recurses on
// Go's stack where it counts nothing too, and a script that does that without
// end runs the program out of stack with the limit set: a generator that
// delegates to itself with yield*, a proxy that is its own target's
// prototype, flat(Infinity) of an array that holds itself, a function that
// calls itself through a thousand binds (CATH-173).
const MaxCallStackSize = 10_000

// NewCtx returns a Ctx bound to vm and env with empty caches, and sets the
// global DOMException. Make it before any script runs in vm: it notes the
// built-in array iterator, RangeError, what Reflect lists an object's
// properties with and the constructors of the typed arrays and DataView, which
// a script can replace. A Ctx made after a script replaced the iterator takes
// the replacement for the built-in one, and reads by index an array that
// should have been iterated; one made after a script replaced Uint8Array makes
// a Uint8Array result with the replacement.
func NewCtx(vm *goja.Runtime, env Env) *Ctx {
	vm.SetMaxCallStackSize(MaxCallStackSize)
	readException, _ := goja.AssertFunction(intrinsics(vm).Get(exceptionReader))
	run := func(program *goja.Program) goja.Callable {
		made, err := vm.RunProgram(program)
		must(err)
		fn, _ := goja.AssertFunction(made)
		return fn
	}
	c := &Ctx{
		vm:        vm,
		env:       env,
		fwd:       map[any]*goja.Object{},
		rev:       map[*goja.Object]any{},
		madeAs:    map[*goja.Object]string{},
		same:      map[sameKey]goja.Value{},
		wrapping:  map[visit]bool{},
		callbacks: map[callbackKey]weak.Pointer[Callback]{},
		byName:    map[string]*ExposedBinding{},
		byType:    map[reflect.Type]*ExposedBinding{},
		arrayIter: vm.NewArray().GetSymbol(goja.SymIterator),

		interfaces:      map[string]*Interface{},
		interfaceObject: run(interfaceObjectProgram),
		toString:        run(toStringProgram),
		toNumeric:       run(toNumericProgram),
		eachOwn:         run(eachOwnProgram),
		views:           newViews(vm),

		readException: readException,
	}
	c.runTried, _ = goja.AssertFunction(vm.ToValue(func(goja.FunctionCall) goja.Value {
		f := c.tried
		c.tried = nil
		f()
		return goja.Undefined()
	}))
	// A script that ran first may have left Arrays with no iterator at all.
	if iterate, ok := goja.AssertFunction(c.arrayIter); ok {
		if made, err := iterate(vm.NewArray()); err == nil {
			if iterator, ok := made.(*goja.Object); ok && iterator.Prototype() != nil {
				c.arrayIterProto = iterator.Prototype()
				c.arrayIterNext = c.arrayIterProto.Get("next")
			}
		}
	}
	return c
}

// VM exposes the runtime. Generated code in the consumer's package reaches the
// runtime through this accessor (the vm field is unexported).
func (c *Ctx) VM() *goja.Runtime { return c.vm }

// Environment exposes the engine environment.
func (c *Ctx) Environment() Env { return c.env }

// ConstructOverload has the engine build an impl for name, an interface that
// declares several constructors, from args, which are converted for the
// constructor the call matched: overload, counted from 0 in the order they are
// declared. The engine is told which that is if it is an OverloadEnv; if not,
// it is asked as for an interface with one constructor.
func (c *Ctx) ConstructOverload(name string, overload int, args []any) any {
	if env, ok := c.env.(OverloadEnv); ok {
		return env.ConstructOverload(name, overload, args)
	}
	return c.env.Construct(name, args)
}

// static is the engine as one that has static members, for the member a
// script used: a TypeError that names it where the engine is none.
func (c *Ctx) static(iface, name string) StaticEnv {
	env, ok := c.env.(StaticEnv)
	if !ok {
		ThrowType(c.vm, fmt.Sprintf("%s.%s: the engine has no static members (it is no StaticEnv)", iface, name))
	}
	return env
}

// CallStatic has the engine carry out the static operation name of the
// interface iface: see StaticEnv.CallStatic. It is a TypeError where the
// engine is no StaticEnv.
func (c *Ctx) CallStatic(iface, name string, overload int, args []any) any {
	return c.static(iface, name).CallStatic(iface, name, overload, args)
}

// GetStatic has the engine read the static attribute name of the interface
// iface, and SetStatic write it: see StaticEnv. Each is a TypeError where the
// engine is no StaticEnv.
func (c *Ctx) GetStatic(iface, name string) any {
	return c.static(iface, name).GetStatic(iface, name)
}

func (c *Ctx) SetStatic(iface, name string, value any) {
	c.static(iface, name).SetStatic(iface, name, value)
}

// StaticResult is v, what the engine returned for the static member called
// member ("Foo.bar"), as a value of the Go type T the member has. nil is T's
// zero value: no object, an empty string, nothing in a sequence. A value that
// is no T is a TypeError that names the member: the engine returned what the
// member cannot be.
func StaticResult[T any](c *Ctx, v any, member string) T {
	var zero T
	if v == nil {
		return zero
	}
	is, ok := v.(T)
	if !ok {
		ThrowType(c.vm, fmt.Sprintf("the engine's %s returned a %T, which is no %s", member, v, reflect.TypeFor[T]()))
	}
	return is
}

// Expose tells the context the interfaces of a generated package (its
// ExposedBindings), so that it can wrap an object it has not seen before: see
// WrapAs. The generated Register calls it. For each entry that says how its
// interface is defined (Define) it makes the interface: the interface object,
// which it sets as the global of the interface's name, and the prototype with
// its members. The entries of a list may be in any order: an interface is
// made after the one it inherits from. That is the nearest one with Define,
// among those the context has been told of by then: a parent with New and no
// Define is passed over, and one that a later list has is not inherited from.
// The entry of DOMException, which has no Define, is not passed over: an
// interface under it inherits from the DOMException the runtime provides
// (its prototype from DOMException.prototype, its interface object from
// DOMException), and an object of it is an exception of the runtime's.
// One made already, for a name an earlier list had, is not made again.
//
// Such a list is to be exposed before any script runs, as a context is to be
// made: where the global has a property of an interface's name that cannot be
// defined again (a script's var or function), this panics, and the context
// is not to be used.
func (c *Ctx) Expose(bindings []ExposedBinding) {
	for i := range bindings {
		b := &bindings[i]
		c.byName[b.Name] = b
		if wrappable(b) && b.Type != nil {
			c.byType[b.Type] = b
		}
	}
	for i := range bindings {
		if b := &bindings[i]; b.Define != nil {
			c.defined(b)
		}
	}
}

// made notes that obj is a wrapper of the interface called name. One of an
// interface with an indexed property getter (Indexed) is iterable by its
// interface's prototype, which has the iterator (defined).
func (c *Ctx) made(obj *goja.Object, name string) {
	c.madeAs[obj] = name
}

// remember makes obj the wrapper of impl, in both directions.
func (c *Ctx) remember(impl any, obj *goja.Object) *goja.Object {
	c.fwd[impl] = obj
	c.rev[obj] = impl
	return obj
}

// nullish reports whether v is the absent JS value: a nil goja.Value, null, or
// undefined. Coercion and Unwrap collapse all three to the Go zero value.
func nullish(v goja.Value) bool {
	return v == nil || goja.IsNull(v) || goja.IsUndefined(v)
}

// Unwrap returns the engine object behind a platform object (a wrapper, or an
// exception the engine is given an object for: see Adopt), or nil for
// null/undefined and any other value.
func (c *Ctx) Unwrap(v goja.Value) any {
	_, impl, _ := c.platformObject(v)
	return impl
}

// WrapAs converts a result that is not a plain string, boolean or number, and
// whose Go type is T, into its JS value.
//
// An object the context has wrapped already is that wrapper, so JS === holds.
// One it has not is wrapped, and remembered, as:
//
//   - the interface it says it is (ScriptWrappable), or the nearest interface
//     that one inherits from which has a binding. If there is none, that is a
//     TypeError: the object said what it is, so T is not used in its place.
//   - if it says nothing, the interface T is, where T is a generated interface
//     with a binding. T is the type the object is held as: what an attribute
//     or operation is declared to return, or the element of a sequence.
//   - if T is no such interface either (it is `any`, say), the Go value itself,
//     as goja shows one, since nothing says which binding to make. That is
//     unless the value is a dictionary's struct, below.
//
// A primitive, or a value of a type declared from one, becomes that JS
// primitive. A nullable primitive (a Go pointer to one) becomes the primitive,
// or null for a nil pointer. A sequence (a Go slice) becomes a new JS array of
// its elements, each converted the same way as a value of the slice's element
// type. A record (a Go map with string keys) becomes a new plain object
// with a property for each entry, its value converted the same way as a value
// of the map's value type; the properties are made in the order of the keys'
// bytes, a Go map having none of its own, and a script sees them in that
// order after those whose keys are array indices, which JavaScript lists
// first. A dictionary (a Go struct with no methods whose fields are tagged
// with its members' names, or a pointer to one) becomes a new plain object
// with a property for each member that is set: see dictShape. nil → null.
//
// A nil slice is an array with no elements and a nil map an object with no
// properties, here and inside another value: the Go type is the same whether
// or not the IDL type is nullable, and a type that is not has no null. A
// result whose type is nullable is WrapNullable's.
//
// An object that says nothing is the interface it is first seen as: wrapped as
// a Node, it is that wrapper from then on, and does not gain what an Element
// has when it is later returned as one. Returned first as nothing in
// particular it is not wrapped at all, nor remembered. An engine whose objects
// are of more than one interface has them say which (ScriptWrappable).
//
// The TypeError is thrown as goja throws: by a Go panic, which is an exception
// to the script when the call is made from one, as generated code's are, and
// a panic to a Go caller that is not inside a call from JavaScript.
func WrapAs[T any](c *Ctx, v T) goja.Value {
	return c.wrap(reflect.TypeFor[T](), v)
}

// WrapNullable is WrapAs for a result whose IDL type is a nullable sequence or
// record: a nil slice or map is null, which is how the engine returns the
// null of such a type. Anything else is what WrapAs makes of it, a sequence or
// a record with nothing in it included.
func WrapNullable[T any](c *Ctx, v T) goja.Value {
	if rv := reflect.ValueOf(v); (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map) && rv.IsNil() {
		return goja.Null()
	}
	return WrapAs(c, v)
}

// WrapAny is WrapAs for a result held as nothing in particular: a Go `any`,
// which is what a union, `any`, `object` and a name with no Go type map to.
func (c *Ctx) WrapAny(impl any) goja.Value { return WrapAs[any](c, impl) }

// wrap is WrapAs, of a value held as the Go type static.
func (c *Ctx) wrap(static reflect.Type, impl any) goja.Value {
	// A nil pointer is null, one to a JS value included: goja has no value
	// for it, and what it does with one is a Go panic.
	if isNil(impl) {
		return goja.Null()
	}
	rv := reflect.ValueOf(impl)
	// Already a JS value. (goja holds some strings as slices; they are not
	// sequences.)
	if v, ok := impl.(goja.Value); ok {
		return v
	}
	// A callback the runtime made of a script's value is that value again.
	// One of the engine's own that embeds a Callback has none behind it.
	if made, ok := impl.(scriptCallback); ok {
		if cb := made.callback(); cb != nil && cb.obj != nil {
			return cb.obj
		}
	}
	if obj, ok := c.wrapped(impl); ok {
		return obj
	}
	if b := c.bindingOf(static, impl); b != nil {
		return c.wrapper(b, impl, nil)
	}
	switch rv.Kind() {
	case reflect.Pointer:
		// A pointer to a struct that is no dictionary is an impl nothing says
		// how to wrap. A pointer to anything else is a nullable value.
		elem := rv.Type().Elem()
		if elem.Kind() != reflect.Struct {
			defer c.entering(rv)()
			return c.wrap(elem, rv.Elem().Interface())
		}
		if isBuffer(elem) {
			return c.wrapBuffer(rv.Elem(), "")
		}
		if shape := dictShapeOf(elem); shape != nil {
			defer c.entering(rv)()
			return c.wrapDictionary(rv.Elem(), shape)
		}
	case reflect.Struct:
		// A buffer source is what its kind says: nothing here declares its
		// type (WrapBufferAs is for a result whose type is declared).
		if isBuffer(rv.Type()) {
			return c.wrapBuffer(rv, "")
		}
		if shape := dictShapeOf(rv.Type()); shape != nil {
			return c.wrapDictionary(rv, shape)
		}
	case reflect.Slice:
		defer c.entering(rv)()
		elem := rv.Type().Elem()
		items := make([]any, rv.Len())
		for i := range items {
			items[i] = c.wrap(elem, rv.Index(i).Interface())
		}
		return c.vm.NewArray(items...)
	case reflect.Map:
		// A map that is no record is not Web IDL's, and is left to goja.
		if isRecord(rv.Type()) {
			return c.wrapRecord(rv)
		}
	// A type declared from a primitive (a generated enum is a string type) is
	// that primitive in JS; goja would hand out an object standing for it.
	case reflect.String:
		return c.vm.ToValue(rv.String())
	case reflect.Bool:
		return c.vm.ToValue(rv.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return c.vm.ToValue(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return c.vm.ToValue(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return c.vm.ToValue(rv.Float())
	}
	return c.vm.ToValue(impl)
}

// isRecord reports whether t is the Go type of a record: a map whose keys are
// strings.
func isRecord(t reflect.Type) bool {
	return t.Kind() == reflect.Map && t.Key().Kind() == reflect.String
}

// wrapRecord is wrap, of a record: a new object with a property for each
// entry, its value wrapped as a value of the map's value type. A nil map has
// no entries.
func (c *Ctx) wrapRecord(rv reflect.Value) goja.Value {
	defer c.entering(rv)()
	// A Go map has no order: the keys go in the order of their bytes, so that
	// a script sees the same one each time.
	elem := rv.Type().Elem()
	keys := rv.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	obj := c.vm.NewObject()
	for _, key := range keys {
		// Defined, not set: a key such as "__proto__" is a property of the
		// record's own.
		defineOwn(obj, key.String(), c.wrap(elem, rv.MapIndex(key).Interface()))
	}
	return obj
}

// defineOwn gives obj the data property name, which a script can write, list
// and remove. Defined, not set: a name such as "__proto__" is a property of
// the object's own.
func defineOwn(obj *goja.Object, name string, v goja.Value) {
	must(obj.DefineDataProperty(name, v, yes, yes, yes))
}

// visit is a value that is being made a JavaScript value of and can hold
// itself: a pointer, a slice or a map. It is known by where it is, and by its
// type, since a struct is at the address its first field is at. A slice is
// known by its length too: a part of one (s[:1]) begins where the whole does
// and is not the whole, which can hold it and come to an end.
type visit struct {
	typ reflect.Type
	ptr unsafe.Pointer
	n   int // of a slice, its length
}

// entering marks rv, a pointer, a slice or a map, as being made a JavaScript
// value of, and gives back what unmarks it. One reached again from inside
// itself (a map or a slice held as nothing in particular, a dictionary
// through the pointer an optional member is) has no end and no JavaScript
// value: it is refused where it comes round again. One whose elements can hold
// nothing (a nullable number, a sequence of strings) is not marked: nothing
// in it leads back to it.
func (c *Ctx) entering(rv reflect.Value) (leave func()) {
	if !holdsValues(rv.Type().Elem()) {
		return func() {}
	}
	v := visit{typ: rv.Type(), ptr: rv.UnsafePointer()}
	if rv.Kind() == reflect.Slice {
		v.n = rv.Len()
	}
	if c.wrapping[v] {
		ThrowType(c.vm, "a value that holds itself has no JavaScript value")
	}
	c.wrapping[v] = true
	return func() { delete(c.wrapping, v) }
}

// holdsValues reports whether a value of type t can hold another: every type
// but a primitive's, and one declared from a primitive (an enum).
func holdsValues(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return false
	}
	return true
}

// bindingOf is the entry to wrap impl with, held as the Go type static: nil if
// nothing says. An object that names an interface with no binding, its own or
// inherited, is a TypeError.
func (c *Ctx) bindingOf(static reflect.Type, impl any) *ExposedBinding {
	name := ""
	if w, ok := impl.(ScriptWrappable); ok {
		name = w.InterfaceName()
	}
	if name == "" {
		return c.byType[static]
	}
	if b := c.nearest(name, wrappable); b != nil {
		return b
	}
	ThrowType(c.vm, fmt.Sprintf("no binding for interface %q, nor for an interface it inherits from", name))
	return nil
}

// nearest is the first entry is holds of, among the interface name's and
// those of the interfaces it inherits from, nearest first: nil if there is
// none, as when name is not an interface the context was told of.
func (c *Ctx) nearest(name string, is func(*ExposedBinding) bool) *ExposedBinding {
	// No further than there are interfaces: a list written by hand can have
	// one inherit from itself.
	b := c.byName[name]
	for hops := 0; b != nil && hops < len(c.byName); hops++ {
		if is(b) {
			return b
		}
		b = c.byName[b.Parent]
	}
	return nil
}

// Coerce converts a JS value to the Go type T: a primitive, a nullable
// primitive (pointer), a sequence (slice), a record (map), or any nesting of
// those. null/undefined yield the zero value of T (nil for pointer/slice T).
// Where T is or holds a Go interface — a generated interface, or `any` — a
// wrapped object arrives as the impl behind it, if the impl is of that
// interface. An argument whose own type is `any` uses Unwrap instead (the
// generator chooses per argument type).
func Coerce[T any](c *Ctx, v goja.Value) T {
	var out T
	if nullish(v) {
		return out
	}
	// goja converts a value with no list and no object in it in one step.
	if needsWalk(reflect.TypeFor[T]()) {
		c.coerceInto(reflect.ValueOf(&out).Elem(), v)
	} else {
		c.export(v, &out)
	}
	return out
}

// export has goja convert v into what ptr points at, and reports whether it
// could. What a script throws on the way is thrown on to the script.
func (c *Ctx) export(v goja.Value, ptr any) bool {
	err := c.vm.ExportTo(v, ptr)
	var thrown *goja.Exception
	if errors.As(err, &thrown) {
		panic(thrown)
	}
	return err == nil
}

// asArray returns v as an object if it is an Array.
func asArray(v goja.Value) (*goja.Object, bool) {
	obj, ok := v.(*goja.Object)
	return obj, ok && obj.ClassName() == "Array"
}

// needsWalk reports whether a value of type t has to be converted by
// coerceInto: t is, or has inside a pointer, slice or record, a slice (an Array
// is read by listValues, not by goja) or an interface (which takes the impl
// behind a wrapper). The choice is made by type alone, so the same value
// converts the same way whatever it happens to hold.
func needsWalk(t reflect.Type) bool {
	for {
		switch t.Kind() {
		case reflect.Slice, reflect.Interface:
			return true
		case reflect.Pointer:
			t = t.Elem()
		case reflect.Map:
			if !isRecord(t) {
				return false
			}
			t = t.Elem()
		default:
			return false
		}
	}
}

// coerceInto sets dst, which must be settable, from v. It walks pointers,
// slices and records itself, so that every interface value inside them gets
// the impl behind a wrapped object and every list is read by listValues.
// goja's ExportTo does the rest.
func (c *Ctx) coerceInto(dst reflect.Value, v goja.Value) {
	if nullish(v) {
		return
	}
	switch dst.Kind() {
	case reflect.Interface:
		if _, impl, ok := c.platformObject(v); ok {
			// dst is `any` or a generated interface. One the impl does not
			// satisfy stays nil.
			if rv := reflect.ValueOf(impl); rv.Type().AssignableTo(dst.Type()) {
				dst.Set(rv)
			}
			return
		}
		// Only `any` takes a value that is not a wrapped object. A generated
		// interface with no methods would hold whatever goja exported.
		if dst.Type() != reflect.TypeFor[any]() {
			return
		}
	case reflect.Pointer:
		p := reflect.New(dst.Type().Elem())
		c.coerceInto(p.Elem(), v)
		dst.Set(p)
		return
	case reflect.Slice:
		// Only an Array has to be kept from goja (see listValues). Any other
		// list of plain values goja converts in one step.
		if _, isArray := asArray(v); !isArray && !needsWalk(dst.Type().Elem()) {
			break
		}
		values, ok := c.listValues(v)
		if !ok {
			return
		}
		s := reflect.MakeSlice(dst.Type(), len(values), len(values))
		for i, value := range values {
			c.coerceInto(s.Index(i), value)
		}
		dst.Set(s)
		return
	case reflect.Map:
		// A record: each own enumerable property, its value converted in turn.
		// (A Map object has none, so it is an empty record, as in Web IDL.)
		if obj, ok := v.(*goja.Object); ok && needsWalk(dst.Type()) {
			m := reflect.MakeMap(dst.Type())
			for _, key := range obj.Keys() {
				elem := reflect.New(dst.Type().Elem()).Elem()
				c.coerceInto(elem, obj.Get(key))
				m.SetMapIndex(reflect.ValueOf(key).Convert(dst.Type().Key()), elem)
			}
			dst.Set(m)
			return
		}
	}
	c.export(v, dst.Addr().Interface())
}

// listValues returns what v holds as a list: the elements of an array-like,
// or what an iterable yields. ok is false if v is neither. What an iterator
// throws is thrown on to the script.
//
// An Array never reaches goja as it is. goja reads one whose iterator is the
// built-in one, or missing, straight from its backing store, where a hole
// (`[1, , 3]`, or an element that was deleted) is a nil Value that it
// dereferences: a Go panic no JS try/catch can guard. So the Array's iterator
// is asked for here, once, and that answer decides: none means the elements
// by index, and any other is iterate's to run.
func (c *Ctx) listValues(v goja.Value) (values []goja.Value, ok bool) {
	if obj, isArray := asArray(v); isArray {
		iter := obj.GetSymbol(goja.SymIterator)
		if nullish(iter) || iter.SameAs(c.arrayIter) {
			return elements(obj), true
		}
		return c.iterate(obj, iter)
	}
	return values, c.export(v, &values)
}

// yielded returns what obj yields when it is iterated by iter, the value of
// its Symbol.iterator, as a script would see it iterated: it is what a
// sequence is made from. An Array is read by index, where a hole is undefined,
// only while its iteration is the built-in one: iter is the built-in iterator,
// and the next of the iterators it makes is the built-in one too. Its length
// is read once there, so an element's getter that changes the length is the
// one thing a script can tell it by.
func (c *Ctx) yielded(obj *goja.Object, iter goja.Value) (values []goja.Value, ok bool) {
	if _, isArray := asArray(obj); isArray && iter.SameAs(c.arrayIter) && c.arrayIterProto != nil {
		if next := c.arrayIterProto.Get("next"); next != nil && next.SameAs(c.arrayIterNext) {
			return elements(obj), true
		}
	}
	return c.iterate(obj, iter)
}

// iterate returns what obj yields when it is iterated by iter, the value of
// its Symbol.iterator, which the caller has read. What the iterator throws is
// thrown on to the script, and so is the TypeError goja throws where iter
// cannot be called or what it returns is no iterator. ok is false only where
// goja could not make a list of it and threw nothing.
//
// obj is not asked for its iterator again, so that it cannot answer something
// else: iter is run on obj through a stand-in object, which is what goja is
// given to iterate. So an Array is never goja's to read, whatever iter is.
func (c *Ctx) iterate(obj *goja.Object, iter goja.Value) (values []goja.Value, ok bool) {
	standIn := c.vm.NewObject()
	if run, callable := goja.AssertFunction(iter); callable {
		iter = c.vm.ToValue(func(goja.FunctionCall) goja.Value {
			it, err := run(obj)
			if err != nil {
				panic(err)
			}
			return it
		})
	}
	// What cannot be called is left for goja to refuse.
	_ = standIn.SetSymbol(goja.SymIterator, iter)
	return values, c.export(standIn, &values)
}

// eachOwnProgram makes the function a Ctx walks an object's properties with,
// in the steps Web IDL converts a record by: the keys are listed, and then
// each is asked about (is it there, and enumerable), given to key, read, and
// what it holds given to value. It is done in JavaScript because a property is
// read there by its key, a Symbol or a string a Go string cannot hold. What it
// calls is what Reflect and Object.prototype had when the Ctx was made; the
// second asks the one question, of the property itself, where a descriptor
// made into an object could be answered for by Object.prototype.
var eachOwnProgram = goja.MustCompile("eachown.js", `(function () {
	var ownKeys = Reflect.ownKeys, apply = Reflect.apply, isEnumerable = Object.prototype.propertyIsEnumerable;
	return function (obj, key, value) {
		var keys = ownKeys(obj);
		for (var i = 0; i < keys.length; i++) {
			if (apply(isEnumerable, obj, [keys[i]])) {
				key(keys[i]);
				value(obj[keys[i]]);
			}
		}
	};
})()`, true)

// eachProperty calls key with the key of each own enumerable property of obj,
// a string or a Symbol, and then value with what the property holds. What
// either throws, and what the object does, is thrown on to the script.
func (c *Ctx) eachProperty(obj *goja.Object, key, value func(goja.Value)) {
	asFunction := func(fn func(goja.Value)) goja.Value {
		return c.vm.ToValue(func(call goja.FunctionCall) goja.Value {
			fn(call.Argument(0))
			return goja.Undefined()
		})
	}
	if _, err := c.eachOwn(goja.Undefined(), obj, asFunction(key), asFunction(value)); err != nil {
		panic(err)
	}
}

// elements is the elements of the Array obj, by index; a hole is undefined.
func elements(obj *goja.Object) []goja.Value {
	values := make([]goja.Value, obj.Get("length").ToInteger())
	for i := range values {
		if values[i] = obj.Get(strconv.Itoa(i)); values[i] == nil {
			values[i] = goja.Undefined()
		}
	}
	return values
}

// CoerceArgs coerces the trailing JS call arguments (from index `from` onward)
// into a []T, one Coerce[T] per argument. Used to spread a variadic WebIDL
// operation's arguments into a Go variadic parameter. Returns nil when there
// are no arguments at or after `from`.
//
// Bindings generated today call ConvertArgs themselves, with the conversion
// of the argument's IDL type. This and UnwrapArgs are what bindings generated
// before that call.
func CoerceArgs[T any](c *Ctx, call goja.FunctionCall, from int) []T {
	return ConvertArgs(c, call.Arguments, from, Coerce[T])
}

// UnwrapArgs is the object-typed counterpart of CoerceArgs: it Unwraps each
// trailing JS call argument (from index `from` onward) to its impl, for a
// variadic operation whose element type is an interface. Returns nil when there
// are no arguments at or after `from`.
func (c *Ctx) UnwrapArgs(call goja.FunctionCall, from int) []any {
	return ConvertArgs(c, call.Arguments, from, (*Ctx).Unwrap)
}

// AsArrayIndex reports whether key is a canonical array index ("0", "42", … but
// not "01", "-1", "", or an overflow). The largest is 2^32 - 2: 2^32 - 1 is the
// length of the longest array, and as a key it is a name.
func AsArrayIndex(key string) (uint32, bool) {
	// Most keys are names: one that does not begin with a digit is settled
	// without parsing it.
	if key == "" || key[0] < '0' || key[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseUint(key, 10, 32)
	if err != nil || n == math.MaxUint32 {
		return 0, false
	}
	if strconv.FormatUint(n, 10) != key { // reject non-canonical forms (leading zeros)
		return 0, false
	}
	return uint32(n), true
}

// IsArrayIndex reports whether key is a canonical array index (AsArrayIndex).
func IsArrayIndex(key string) bool {
	_, ok := AsArrayIndex(key)
	return ok
}

// IndexKeys returns the property keys of n indexed properties: "0" to n-1.
func IndexKeys(n uint32) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	return keys
}

// HasName reports whether name is one of names, the names an object with
// named properties has.
func HasName(names []string, name string) bool { return slices.Contains(names, name) }

// MergeKeys appends to keys each of more that is not in the result yet, in
// order, and returns the result: an object's own keys followed by those of
// its ancestors that it has not listed itself.
func MergeKeys(keys, more []string) []string {
	if len(more) == 0 {
		return keys
	}
	seen := make(map[string]struct{}, len(keys)+len(more))
	for _, k := range keys {
		seen[k] = struct{}{}
	}
	for _, k := range more {
		if _, dup := seen[k]; !dup {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	return keys
}

// ArgKind is the kind of a JS value, as overload resolution asks it: what the
// language says the value's type is. An object is an object whatever it holds,
// a Number or a String object among them.
func (c *Ctx) ArgKind(v goja.Value) Kind {
	switch {
	case v == nil || goja.IsUndefined(v):
		return KindUndefined
	case goja.IsNull(v):
		return KindNull
	}
	switch v.(type) {
	case *goja.Object:
		return KindObject
	case *goja.Symbol:
		return KindSymbol
	}
	// What is left is a primitive, and what it exports as says which.
	switch t := v.ExportType(); {
	case t == bigIntType:
		return KindBigInt
	case t.Kind() == reflect.Bool:
		return KindBoolean
	case t.Kind() == reflect.String:
		return KindString
	}
	return KindNumber
}

// SameObject memoizes an attribute's object so repeated reads are === (CATH-65),
// keyed by (owner, attribute name). compute runs at most once per slot.
func (c *Ctx) SameObject(owner any, key string, compute func() goja.Value) goja.Value {
	k := sameKey{owner, key}
	if v, ok := c.same[k]; ok {
		return v
	}
	v := compute()
	c.same[k] = v
	return v
}

// WrapSeq materializes an iter.Seq[T] or an iter.Seq2[K, V] (passed as any)
// into a JS array (CATH-64 iteration): of what the first yields, and of a
// [key, value] array for each two the second yields, which is what entries()
// gives. Lazy iterator-protocol wrapping is a future refinement; an array
// satisfies for…of, which is what the generated values()/keys()/entries() need.
// A nil sequence, which an engine method with nothing to give may return, is an
// empty array.
func (c *Ctx) WrapSeq(seq any) goja.Value {
	rv := reflect.ValueOf(seq)
	if rv.Kind() != reflect.Func || rv.Type().NumIn() != 1 {
		return goja.Undefined()
	}
	if rv.IsNil() && rv.Type().In(0).Kind() == reflect.Func {
		return c.vm.NewArray()
	}
	var items []any // each a goja.Value already
	// What is yielded is held as the type the sequence declares.
	one := func(v reflect.Value) goja.Value { return c.wrap(v.Type(), v.Interface()) }
	yield := reflect.MakeFunc(rv.Type().In(0), func(args []reflect.Value) []reflect.Value {
		switch len(args) {
		case 1:
			items = append(items, one(args[0]))
		case 2:
			items = append(items, c.vm.NewArray(one(args[0]), one(args[1])))
		}
		return []reflect.Value{reflect.ValueOf(true)}
	})
	rv.Call([]reflect.Value{yield})
	return c.vm.NewArray(items...)
}

// Callback extracts the callable from a JS value for callback-typed args
// (CATH-63/64). Returns nil if v is not callable.
func (c *Ctx) Callback(v goja.Value) goja.Callable {
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return nil
	}
	return fn
}

// Reflected content-attribute accessors (CATH-65). impl must satisfy AttrStore;
// a non-AttrStore impl degrades to zero/no-op rather than panicking.

func (c *Ctx) ReflectGetString(impl any, name string) string {
	if s, ok := impl.(AttrStore); ok {
		v, _ := s.GetAttribute(name)
		return v
	}
	return ""
}

func (c *Ctx) ReflectSetString(impl any, name, v string) {
	if s, ok := impl.(AttrStore); ok {
		s.SetAttribute(name, v)
	}
}

// Boolean reflection is presence-based: true ⇔ the attribute is present.
func (c *Ctx) ReflectGetBool(impl any, name string) bool {
	if s, ok := impl.(AttrStore); ok {
		return s.HasAttribute(name)
	}
	return false
}

func (c *Ctx) ReflectSetBool(impl any, name string, v bool) {
	s, ok := impl.(AttrStore)
	if !ok {
		return
	}
	if v {
		s.SetAttribute(name, "")
	} else {
		s.RemoveAttribute(name)
	}
}

func (c *Ctx) ReflectGetInt32(impl any, name string) int32 {
	if s, ok := impl.(AttrStore); ok {
		if raw, present := s.GetAttribute(name); present {
			if n, err := strconv.ParseInt(raw, 10, 32); err == nil {
				return int32(n)
			}
		}
	}
	return 0 // default when absent or unparseable
}

func (c *Ctx) ReflectSetInt32(impl any, name string, v int32) {
	if s, ok := impl.(AttrStore); ok {
		s.SetAttribute(name, strconv.FormatInt(int64(v), 10))
	}
}

func (c *Ctx) ReflectGetUint32(impl any, name string) uint32 {
	if s, ok := impl.(AttrStore); ok {
		if raw, present := s.GetAttribute(name); present {
			if n, err := strconv.ParseUint(raw, 10, 32); err == nil {
				return uint32(n)
			}
		}
	}
	return 0
}

func (c *Ctx) ReflectSetUint32(impl any, name string, v uint32) {
	if s, ok := impl.(AttrStore); ok {
		s.SetAttribute(name, strconv.FormatUint(uint64(v), 10))
	}
}

// ThrowType panics with a JS TypeError. Called from inside generated accessor /
// constructor closures (i.e. within a goja call), where goja converts the panic
// into a catchable JS exception. msg is the exception's message as it stands:
// a % in it is not a format verb.
func ThrowType(vm *goja.Runtime, msg string) {
	panic(vm.NewTypeError("%s", msg))
}
