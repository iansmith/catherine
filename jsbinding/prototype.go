package jsbinding

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/dop251/goja"
)

// Interface is an exposed interface in one context, as Web IDL has one: its
// interface object, the function that is the global of its name, and its
// interface prototype object, which has its members. An object of the
// interface is an ordinary object with that prototype and nothing of its own
// but the members that are unforgeable (or, of an interface given Instances, a
// dynamic object with it; or, of one that inherits from the runtime's
// DOMException, an exception with it).
//
// A context makes one for each entry of the list it is told of that says how
// (ExposedBinding.Define), and Define gives it its members: Attribute,
// Operation, UnforgeableAttribute, UnforgeableOperation, Constructor,
// Instances. The DOMException the runtime provides is one too where an
// interface inherits from it, with the runtime's objects and no member of a
// list's (Ctx.exception).
type Interface struct {
	c *Ctx
	b *ExposedBinding
	// parent is the interface this one inherits its prototype from: nil if
	// there is none.
	parent            *Interface
	object, prototype *goja.Object
	// construct makes the engine object a call of the interface object is
	// for: nil for an interface with no constructor.
	construct func(goja.FunctionCall) any
	// handler is what an object of the interface answers for itself, where
	// the interface was given one (Instances): nil where it was not, and its
	// objects then answer as its parent's do (instance).
	handler func(impl any, own *OwnProperties) goja.DynamicObject
	// named is the interface's named property setter, where it was given
	// one (NamedSetter), for a this value that is an object of it.
	named func(this goja.Value, name string, val goja.Value)
	// iterators is its iterator prototype object, where it declares a pair
	// iterable (iteratorPrototype): nil until it is asked for.
	iterators *goja.Object
	// unforgeable is its unforgeable members, which are each object's
	// (UnforgeableAttribute, UnforgeableOperation): those of the interface it
	// inherits from, and then its own, in the order it was given them, as they
	// are listed on an object. Web IDL makes the interface's own first, and
	// the operations of each before its attributes.
	unforgeable []unforgeable
	// ownLength is whether a static member is the interface object's length
	// property, which the constructor then does not say.
	ownLength bool
}

// Property flags, as goja takes them.
const yes, no = goja.FLAG_TRUE, goja.FLAG_FALSE

// interfaceObjectProgram makes an interface object: a function that gives
// called its new.target and its arguments, and that the language refuses to
// call without new. A function of the runtime's that goja makes of a Go one
// cannot be it: called without new, goja constructs with it all the same, and
// it is not told new.target where that is the function itself. It is a class
// that extends, so that the language makes no object for it to throw away,
// and new.target's prototype is read once, by called.
var interfaceObjectProgram = goja.MustCompile("interface.js", `(function (called) {
	"use strict"
	return class extends null { constructor() { return called(new.target, arguments) } }
})`, false)

// function is fn as a function of the runtime's whose name is name and which
// says it takes length arguments. It is no constructor.
func (c *Ctx) function(name string, length int, fn func(goja.FunctionCall) goja.Value) *goja.Object {
	made := c.vm.ToValue(fn).(*goja.Object)
	c.named(made, name, length)
	return made
}

// named gives a function its name and its length: neither can be written or
// listed, and both can be defined again.
func (c *Ctx) named(fn *goja.Object, name string, length int) {
	must(fn.DefineDataProperty("name", c.vm.ToValue(name), no, yes, no))
	c.sized(fn, length)
}

// sized gives a function its length, as named does.
func (c *Ctx) sized(fn *goja.Object, length int) {
	must(fn.DefineDataProperty("length", c.vm.ToValue(length), no, yes, no))
}

// illegalConstructor is the TypeError of a call that constructs nothing: of
// an interface object that has no constructor, and of a callback interface's.
func (c *Ctx) illegalConstructor() {
	ThrowType(c.vm, "Illegal constructor")
}

// runtimesException reports whether b is the entry of the DOMException the
// runtime provides (intrinsics): the interface of that name, which nothing
// defines.
func runtimesException(b *ExposedBinding) bool {
	return b.Name == DOMExceptionName && b.Define == nil
}

// inheritable reports whether an interface can inherit from that of the
// entry b: it says how it is defined, or it is the runtime's DOMException.
func inheritable(b *ExposedBinding) bool {
	return (b.Define != nil && !b.Callback) || runtimesException(b)
}

// exception is the runtime's DOMException as the interface others inherit
// from, of the entry b (runtimesException): the interface object and the
// prototype the runtime made, whatever a script has made the global since,
// with no member of the list's. An object of an interface under it is an
// exception (instance), made by the first such entry the context was asked
// of. It is no interface a list has defined: a later list that defines
// DOMException (Define) defines it, as it does where nothing inherits from
// the runtime's.
func (c *Ctx) exception(b *ExposedBinding) *Interface {
	if c.underException == nil {
		object := intrinsics(c.vm).Get(DOMExceptionName).(*goja.Object)
		c.underException = &Interface{c: c, b: b, object: object, prototype: object.Get("prototype").(*goja.Object)}
	}
	return c.underException
}

// defined is the interface of the entry b, which says how it is defined
// (Define): made the first time it is asked for, after the interface it
// inherits from, whatever order the list has them in.
func (c *Ctx) defined(b *ExposedBinding) *Interface {
	if i := c.interfaces[b.Name]; i != nil {
		return i
	}
	i := &Interface{c: c, b: b}
	// Before its parent is asked for: an interface a list written by hand has
	// inherit from itself is then one with no parent.
	c.interfaces[b.Name] = i
	if b.Callback {
		return c.callbackInterface(i)
	}
	if parent := c.nearest(b.Parent, inheritable); parent != nil {
		p := c.exception
		if !runtimesException(parent) {
			p = c.defined
		}
		if p := p(parent); p.prototype != nil {
			i.parent = p
		}
	}

	// The class has the prototype object, which has it as its constructor.
	object, err := c.interfaceObject(goja.Undefined(), c.function(b.Name, 0, i.called))
	must(err)
	i.object = object.(*goja.Object)
	c.named(i.object, b.Name, 0)
	i.prototype = i.object.Get("prototype").(*goja.Object)
	if i.parent != nil {
		i.unforgeable = slices.Clip(i.parent.unforgeable)
		must(i.prototype.SetPrototype(i.parent.prototype))
		must(i.object.SetPrototype(i.parent.object))
	} else {
		must(i.prototype.SetPrototype(c.vm.NewObject().Prototype()))
	}
	must(c.vm.GlobalObject().DefineDataProperty(b.Name, i.object, yes, yes, no))
	// The prototype says what the interface is called, which is what
	// Object.prototype.toString says of an object of it: not written or
	// listed, and it can be defined again.
	must(i.prototype.DefineDataPropertySymbol(goja.SymToStringTag, c.vm.ToValue(b.Name), no, yes, no))
	// An interface with an indexed property getter is iterated as an Array
	// is. The prototype that has the iterator is that of the interface the
	// getter is first on.
	if _, callable := goja.AssertFunction(c.arrayIter); callable && b.Indexed && (i.parent == nil || !i.parent.b.Indexed) {
		must(i.prototype.DefineDataPropertySymbol(goja.SymIterator, c.arrayIter, yes, yes, no))
	}
	b.Define(c, i)
	return i
}

// callbackInterface makes i the interface of a callback interface that
// declares constants (ExposedBinding.Callback): its interface object, the
// global of its name, is a function that throws when it is called, with or
// without new, and has the constants. It has no prototype.
func (c *Ctx) callbackInterface(i *Interface) *Interface {
	i.object = c.function(i.b.Name, 0, func(goja.FunctionCall) goja.Value {
		c.illegalConstructor()
		return nil
	})
	must(c.vm.GlobalObject().DefineDataProperty(i.b.Name, i.object, yes, yes, no))
	i.b.Define(c, i)
	return i
}

// called is a call of the interface object with new, given new.target and
// the arguments: the object the constructor makes, and a TypeError where the
// interface has no constructor.
func (i *Interface) called(call goja.FunctionCall) goja.Value {
	c := i.c
	if i.construct == nil {
		c.illegalConstructor()
	}
	impl := i.construct(goja.FunctionCall{This: goja.Undefined(), Arguments: elements(call.Argument(1).(*goja.Object))})
	if isNil(impl) {
		ThrowType(c.vm, fmt.Sprintf("the engine made no object for the constructor of %s", i.b.Name))
	}
	if obj := c.wrapped(impl); obj != nil {
		return obj
	}
	newTarget := call.Argument(0).(*goja.Object)
	// A class of a script's that extends the interface is new.target, and
	// the object is of its prototype.
	proto, _ := newTarget.Get("prototype").(*goja.Object)
	return c.wrapper(i.b, impl, proto)
}

// Constructor gives the interface a constructor: construct makes the engine
// object for a call of the interface object with new, from the arguments of
// call (its this value is undefined), and length is how many arguments the
// interface object says it takes. The object a script is given is the wrapper
// of that engine object: a new one, whose prototype is that of new.target
// (the interface's own, or that of a class of a script's that extends it), or
// the wrapper the engine object has already, whatever its prototype. A
// constructor that makes nil has made nothing, which is a TypeError.
//
// A static member called length is the interface object's property of that
// name, whichever of the two the interface is given first: Web IDL defines
// the static members after the object's own length.
func (i *Interface) Constructor(length int, construct func(call goja.FunctionCall) any) {
	i.construct = construct
	if !i.ownLength {
		i.c.sized(i.object, length)
	}
}

// thisOf is the conversion of a member's this value: the engine object behind
// it where it is an object of the interface or of one that inherits from it,
// and a TypeError for anything else.
func thisOf[T any](i *Interface) func(goja.Value) T {
	convert := ToInterface[T](i.b.Name)
	return func(v goja.Value) T { return convert(i.c, v) }
}

// NamedSetter gives the interface its named property setter, its own or the
// one it inherits: set is given the engine object, a name and the value
// assigned to it as the script gave it. It is what an assignment to the name
// of an attribute does, on an object of the interface or of one that inherits
// from it and was given none of its own (Web IDL's [[Set]] for a legacy
// platform object, step 1.2, which gives the setter every name): goja asks
// the prototypes about such a name before the object, and finds the
// attribute's accessor, which asks the object's interface for this (Attribute).
// Any other name is for what answers for the object (Instances).
//
// It is to be given before the interface's attributes.
func NamedSetter[T any](i *Interface, set func(impl T, name string, val goja.Value)) {
	this := thisOf[T](i)
	i.named = func(v goja.Value, name string, val goja.Value) { set(this(v), name, val) }
}

// namedSetter is the named property setter of the interface, its own or the
// nearest it inherits: nil where it has none.
func (i *Interface) namedSetter() func(this goja.Value, name string, val goja.Value) {
	for at := i; at != nil; at = at.parent {
		if at.named != nil {
			return at.named
		}
	}
	return nil
}

// namedSetterOf is the named property setter of the interface v is an object
// of: nil where it has none, or v is no object of an interface.
func (c *Ctx) namedSetterOf(v goja.Value) func(this goja.Value, name string, val goja.Value) {
	if obj, ok := v.(*goja.Object); ok {
		if is := c.platformOf(obj); is != nil && c.interfaces[is.as] != nil {
			return c.interfaces[is.as].namedSetter()
		}
	}
	return nil
}

// Attribute gives the interface a regular attribute, whose Go type is the
// interface's own, T: an accessor property of the prototype that a script can
// list and define again. get is the getter. set is the setter, given the
// value assigned as the script gave it: nil for a read only attribute, which
// has none. Each is called only with the engine object of a this value that is
// an object of the interface; for any other this value the accessor throws a
// TypeError.
//
// Where the this value is an object of an interface with a named property
// setter (NamedSetter), the setter gives it the attribute's name and the
// value, and set is not called. An attribute of an interface that has one,
// its own or one it inherits, therefore has a setter whether or not it is
// read only, and its set is never called: nil will do. The setter cannot tell
// an assignment to the object, which Web IDL gives the named setter, from a
// call of the setter function, which Web IDL has set the attribute: it gives
// the named setter the name for both.
func Attribute[T any](i *Interface, name string, get func(impl T) goja.Value, set func(impl T, v goja.Value)) {
	this := thisOf[T](i)
	getter := i.c.function("get "+name, 0, func(call goja.FunctionCall) goja.Value {
		return get(this(call.This))
	})
	var setter goja.Value
	if set != nil || i.namedSetter() != nil {
		setter = i.c.function("set "+name, 1, func(call goja.FunctionCall) goja.Value {
			impl := this(call.This)
			if named := i.c.namedSetterOf(call.This); named != nil {
				named(call.This, name, call.Argument(0))
			} else if set != nil {
				set(impl, call.Argument(0))
			}
			return goja.Undefined()
		})
	}
	must(i.prototype.DefineAccessorProperty(name, getter, setter, yes, yes))
}

// unforgeable is a member that is [LegacyUnforgeable]: an attribute, which has
// a getter and the setter it has if any, or an operation, which has value.
type unforgeable struct {
	name           string
	getter, setter *goja.Object
	value          *goja.Object
}

// define gives obj the member, as Web IDL gives it to an object: a property
// that a script can list, and can neither define again nor delete, nor write
// where it is an operation.
func (u *unforgeable) define(obj *goja.Object) {
	if u.value != nil {
		must(obj.DefineDataProperty(u.name, u.value, no, no, yes))
		return
	}
	// A nil *goja.Object is no nil Value.
	var setter goja.Value
	if u.setter != nil {
		setter = u.setter
	}
	must(obj.DefineAccessorProperty(u.name, u.getter, setter, no, yes))
}

// UnforgeableAttribute gives the interface an attribute that is
// [LegacyUnforgeable]: an accessor property of each object of the interface,
// and of one that inherits from it, and of no prototype. The accessor is one
// for all of them, and is otherwise as Attribute has it, get and set too, but
// that no named property setter is given the attribute's name: Web IDL gives a
// named setter every name that is assigned, this one too, but none that is
// defined (Object.defineProperty), and goja does not say which of the two it is
// asking for.
//
// An object with indexed or named properties (Instances) can have no accessor
// of its own in goja. Its OwnProperties answer for the attribute.
func UnforgeableAttribute[T any](i *Interface, name string, get func(impl T) goja.Value, set func(impl T, v goja.Value)) {
	this := thisOf[T](i)
	member := unforgeable{name: name, getter: i.c.function("get "+name, 0, func(call goja.FunctionCall) goja.Value {
		return get(this(call.This))
	})}
	if set != nil {
		member.setter = i.c.function("set "+name, 1, func(call goja.FunctionCall) goja.Value {
			set(this(call.This), call.Argument(0))
			return goja.Undefined()
		})
	}
	i.unforgeable = append(i.unforgeable, member)
}

// UnforgeableOperation gives the interface an operation that is
// [LegacyUnforgeable]: a data property of each object, as UnforgeableAttribute
// has it, whose value is one function for all of them.
func UnforgeableOperation[T any](i *Interface, name string, length int, call func(impl T, call goja.FunctionCall) goja.Value) {
	i.unforgeable = append(i.unforgeable, unforgeable{name: name, value: operation(i, name, length, call)})
}

// operation is the function of an operation of the interface.
func operation[T any](i *Interface, name string, length int, call func(impl T, call goja.FunctionCall) goja.Value) *goja.Object {
	this := thisOf[T](i)
	return i.c.function(name, length, func(args goja.FunctionCall) goja.Value {
		return call(this(args.This), args)
	})
}

// Operation gives the interface a regular operation: one function, a data
// property of the prototype that a script can write, list and define again.
// length is how many arguments it says it takes: the fewest it requires. call
// is given the engine object of the this value, as an attribute's getter is,
// and the call.
func Operation[T any](i *Interface, name string, length int, call func(impl T, call goja.FunctionCall) goja.Value) {
	must(i.prototype.DefineDataProperty(name, operation(i, name, length, call), yes, yes, yes))
}

// Constant gives the interface a constant: a data property of the interface
// object and of the prototype, which a script can list and can neither write
// nor define again. On the prototype it hides a named property of its name,
// as every property of a prototype does (OwnProperties.Inherited). A callback
// interface has it on its interface object alone.
//
// The name is not to be name, length or prototype, each a property the
// interface object of a regular interface has already: Web IDL keeps them from
// a constant, and the generator leaves such a constant out. Nothing here
// refuses one. `prototype` cannot be defined again there, so Expose panics (a
// callback interface's object has none, and takes the constant), as it does
// where the interface is given a constructor after a constant called length;
// any other way the constant takes the place of the object's own property.
func (i *Interface) Constant(name string, value goja.Value) {
	must(i.object.DefineDataProperty(name, value, no, no, yes))
	if i.prototype == nil {
		return
	}
	must(i.prototype.DefineDataProperty(name, value, no, no, yes))
}

// StaticAttribute gives the interface a static attribute: an accessor
// property of the interface object that a script can list and define again.
// get is the getter and set the setter, nil for a read only attribute, which
// has none. Neither is told its this value: a static member has none to ask
// about.
//
// One called name or length is the interface object's property of that name.
// The name is not to be prototype, which Web IDL keeps from a static member
// and the generator leaves out: it cannot be defined, and Expose panics.
func (i *Interface) StaticAttribute(name string, get func() goja.Value, set func(v goja.Value)) {
	getter := i.c.function("get "+name, 0, func(goja.FunctionCall) goja.Value { return get() })
	var setter goja.Value
	if set != nil {
		setter = i.c.function("set "+name, 1, func(call goja.FunctionCall) goja.Value {
			set(call.Argument(0))
			return goja.Undefined()
		})
	}
	must(i.object.DefineAccessorProperty(name, getter, setter, yes, yes))
	i.ownLength = i.ownLength || name == "length"
}

// StaticOperation gives the interface a static operation: one function, a
// data property of the interface object that a script can write, list and
// define again. length is how many arguments it says it takes: the fewest it
// requires. call is given the call, whose this value it is not to look at.
// What StaticAttribute says of the names name, length and prototype is so of
// an operation too.
func (i *Interface) StaticOperation(name string, length int, call func(call goja.FunctionCall) goja.Value) {
	must(i.object.DefineDataProperty(name, i.c.function(name, length, call), yes, yes, yes))
	i.ownLength = i.ownLength || name == "length"
}

// Instances makes an object of the interface, and of each that inherits from
// it and is given none of its own, a dynamic object: handler makes what it
// answers for itself (its indices, its names, and the properties a script
// gives it, which own keeps), and the interface's prototype is its prototype,
// so every member is the prototype's still, but for one that is unforgeable,
// which own answers for.
func Instances[T any](i *Interface, handler func(impl T, own *OwnProperties) goja.DynamicObject) {
	i.handler = func(impl any, own *OwnProperties) goja.DynamicObject {
		is, ok := impl.(T)
		if !ok {
			ThrowType(i.c.vm, fmt.Sprintf("an object of the interface %s is not one: %T does not implement %s", i.b.Name, impl, reflect.TypeFor[T]()))
		}
		return handler(is, own)
	}
}

// instance is a new object of the interface for impl, whose prototype is
// proto: a dynamic object where the interface, or the nearest it inherits
// from that says, has indexed or named properties (Instances), and otherwise
// an exception where the interface inherits from the runtime's DOMException.
// That one is what the entry of DOMException makes of impl (New), which has
// the name and the message, or an exception told neither where the entry
// makes nothing: DOMException's accessors know it, and it is an Error. An
// impl that is not of the Go type that entry has is refused (mustBeOf).
//
// It has the interface's unforgeable members for properties of its own: from
// its OwnProperties where it is a dynamic object, which is given none.
func (i *Interface) instance(impl any, proto *goja.Object) *goja.Object {
	c := i.c
	members := i.unforgeable
	var obj *goja.Object
	for from := i; from != nil && obj == nil; from = from.parent {
		switch {
		case from.handler != nil:
			own := &OwnProperties{c: c}
			obj = c.vm.NewDynamicObject(from.handler(impl, own))
			own.obj, own.members, members = obj, members, nil
		case runtimesException(from.b) && from.b.New != nil:
			c.mustBeOf(i.b.Name, from.b, impl)
			obj = from.b.New(c, impl).ToObject(c.vm)
		case runtimesException(from.b):
			obj = construct(c.vm, DOMExceptionName)
		}
	}
	if obj == nil {
		obj = c.vm.CreateObject(proto)
	} else {
		must(obj.SetPrototype(proto))
	}
	for n := range members {
		members[n].define(obj)
	}
	return obj
}

// wrappable reports whether an object can be wrapped as the entry b: it has a
// binding (New) or says how its interface is defined (Define), and is no
// callback interface, which nothing is an object of.
func wrappable(b *ExposedBinding) bool { return (b.New != nil || b.Define != nil) && !b.Callback }

// wrapper is a new wrapper of impl as the interface of the entry b, which is
// wrappable, remembered as impl's. proto is its prototype where the interface
// is defined (Define): nil for the interface's own. An object that is not of
// the Go type the entry has is refused, by name.
func (c *Ctx) wrapper(b *ExposedBinding, impl any, proto *goja.Object) *goja.Object {
	c.mustBeOf(b.Name, b, impl)
	var obj *goja.Object
	if b.Define != nil {
		i := c.defined(b)
		if proto == nil {
			proto = i.prototype
		}
		obj = i.instance(impl, proto)
	} else {
		obj = b.New(c, impl).ToObject(c.vm)
	}
	c.remember(impl, obj, b.Name)
	return obj
}

// mustBeOf throws the TypeError of an object, impl, that is being made an
// object of the interface name and is not of the Go type the entry b has:
// that interface's own entry, or that of one it inherits from.
func (c *Ctx) mustBeOf(name string, b *ExposedBinding, impl any) {
	if b.Type == nil {
		return
	}
	t := reflect.TypeOf(impl)
	asked := implementation{t, b.Type}
	is, known := c.implements[asked]
	if !known {
		is = t.Implements(b.Type)
		c.implements[asked] = is
	}
	if !is {
		ThrowType(c.vm, fmt.Sprintf("an object that says it is interface %q is not one: %s does not implement %s", name, t, b.Type))
	}
}

// implementation is the question whether the Go type t implements as.
type implementation struct{ t, as reflect.Type }

// isNil reports whether impl is no object: nil, or a nil pointer.
func isNil(impl any) bool {
	if impl == nil {
		return true
	}
	rv := reflect.ValueOf(impl)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}
