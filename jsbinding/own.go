package jsbinding

import (
	"slices"

	"github.com/dop251/goja"
)

// OwnProperties is the part of a legacy platform object that is no index and
// no name of its interface's: the ordinary properties a script gives the
// object, and what the object's prototypes have. An object with indexed or
// named properties is a dynamic object (Instances), which has nowhere of its
// own to keep a property and does not say what its prototypes are; what such
// an object answers for itself is given the OwnProperties of the object, and
// answers from it where Web IDL has the object answer as an ordinary one.
//
// A property kept here is a data property a script can write, list and define
// again, as a dynamic object says every property is, and its key is a string.
//
// It has the unforgeable members of the object's interface too
// (UnforgeableAttribute), which a script can neither delete nor put another
// property in the place of. Each is reported as a data property like the rest,
// whose value is what the attribute is when it is read, and an assignment to
// it calls the attribute's setter, or is refused where there is none.
type OwnProperties struct {
	c *Ctx
	// members is the unforgeable members.
	members []unforgeable
	// obj is the object: set when it is made, which is after what it answers.
	obj  *goja.Object
	vals map[string]goja.Value
	// keys is the keys of vals, in the order the properties were made.
	keys []string
}

// Get is the value of the object's own property key: nil where it has none,
// which is what a dynamic object says of a key it has no property under.
func (o *OwnProperties) Get(key string) goja.Value {
	if m := o.member(key); m != nil {
		if m.value != nil {
			return m.value
		}
		return o.call(m.getter)
	}
	return o.vals[key]
}

// member is the unforgeable member key: nil where there is none, and while
// there is no object yet for it to be a member of (Inherited).
func (o *OwnProperties) member(key string) *unforgeable {
	if o.obj == nil {
		return nil
	}
	for n := range o.members {
		if o.members[n].name == key {
			return &o.members[n]
		}
	}
	return nil
}

// Unforgeable reports whether key is an unforgeable member of the object's
// interface.
func (o *OwnProperties) Unforgeable(key string) bool { return o.member(key) != nil }

// call calls an accessor of the object's, and throws on what it throws.
func (o *OwnProperties) call(accessor *goja.Object, args ...goja.Value) goja.Value {
	fn, _ := goja.AssertFunction(accessor)
	v, err := fn(o.obj, args...)
	if err != nil {
		panic(err)
	}
	return v
}

// Has reports whether the object has an own property key.
func (o *OwnProperties) Has(key string) bool {
	_, has := o.vals[key]
	return has || o.Unforgeable(key)
}

// Set makes val the value of the object's own property key, which is made if
// the object does not have it, after the ones it has. It is refused for an
// unforgeable member that is not an attribute with a setter, and for any
// where there is no val, and for nothing else.
// A nil val is no value, which is what goja gives of a property defined with
// none: one the object has keeps the value it has, and one it is given is
// undefined.
func (o *OwnProperties) Set(key string, val goja.Value) bool {
	if m := o.member(key); m != nil {
		if m.setter == nil || val == nil {
			return false
		}
		o.call(m.setter, val)
		return true
	}
	if val == nil {
		if o.Has(key) {
			return true
		}
		val = goja.Undefined()
	}
	if !o.Has(key) {
		if o.vals == nil {
			o.vals = map[string]goja.Value{}
		}
		o.keys = append(o.keys, key)
	}
	o.vals[key] = val
	return true
}

// Delete removes the object's own property key, if it has one. It is refused
// for an unforgeable member and for nothing else: a property kept here can be
// deleted, and one that is not there is deleted already.
func (o *OwnProperties) Delete(key string) bool {
	if o.Unforgeable(key) {
		return false
	}
	if o.Has(key) {
		delete(o.vals, key)
		// In a list of their own: one that Keys gave out stays as it was.
		o.keys = slices.DeleteFunc(slices.Clone(o.keys), func(k string) bool { return k == key })
	}
	return true
}

// Keys is the keys of the object's own properties: the unforgeable members,
// and then the others in the order they were made. It is not to be changed, and what is made or deleted after does not
// change it.
func (o *OwnProperties) Keys() []string {
	if len(o.members) == 0 || o.obj == nil {
		return o.keys
	}
	keys := make([]string, 0, len(o.members)+len(o.keys))
	for _, m := range o.members {
		keys = append(keys, m.name)
	}
	return append(keys, o.keys...)
}

// Inherited reports whether an object the object inherits from has a property
// key: the prototypes it has now, and what they have now. A named property is
// hidden by one (Web IDL's named property visibility algorithm). No getter is
// called to find out. It is asked with the in operator, so a prototype a
// script made of a Proxy answers with its has trap.
//
// Inherited and SetInherited are for the OwnProperties of an object that has
// been made: while what answers for the object is being made (Instances)
// there is no object yet, and it inherits nothing.
func (o *OwnProperties) Inherited(key string) bool {
	if o.obj == nil {
		return false
	}
	proto := o.obj.Prototype()
	if proto == nil {
		return false
	}
	has, err := o.c.hasProperty(goja.Undefined(), proto, o.c.vm.ToValue(key))
	if err != nil {
		// A prototype a script made of a Proxy may throw.
		panic(err)
	}
	return has.ToBoolean()
}

// SetInherited is what an assignment of val to key does that finds no
// property on the object and so goes to the objects it inherits from, as an
// ordinary object's [[Set]] does: where the nearest property they have under
// the key is an accessor with a setter, the setter is called with val, for
// the object, and it reports true. It reports false where there is no such
// setter, whatever they have under the key or nothing: the assignment is
// then one that makes or writes a property of the object's own, which is for
// what answers for the object to do or to refuse.
//
// Each object on the way is asked for its own property and for its
// prototype, and none is assigned to. So a Proxy among them is not as an
// ordinary [[Set]] has it: its getOwnPropertyDescriptor and getPrototypeOf
// traps are called, and its set trap is not.
//
// A runtime that says the object has a property the prototypes are to be
// asked about all the same is never asked by goja to do this: a visible named
// property of an interface that is [LegacyOverrideBuiltIns] is one.
func (o *OwnProperties) SetInherited(key string, val goja.Value) bool {
	if o.obj == nil {
		return false
	}
	set, err := o.c.setInherited(goja.Undefined(), o.obj, o.c.vm.ToValue(key), val)
	if err != nil {
		// What the setter threw, or a prototype a script made of a Proxy.
		panic(err)
	}
	return set.ToBoolean()
}

// setInheritedProgram makes the function a Ctx calls an inherited setter
// with (SetInherited), with what it asks an object for its prototype and its
// properties as they were when the Ctx was made.
var setInheritedProgram = goja.MustCompile("setinherited.js", `(function () {
	var prototypeOf = Object.getPrototypeOf, describe = Object.getOwnPropertyDescriptor,
		apply = Reflect.apply, hasOwn = Object.prototype.hasOwnProperty
	return function (obj, key, value) {
		for (var from = prototypeOf(obj); from !== null; from = prototypeOf(from)) {
			var property = describe(from, key)
			if (property !== undefined) {
				if (!apply(hasOwn, property, ["set"]) || property.set === undefined) {
					return false
				}
				apply(property.set, obj, [value])
				return true
			}
		}
		return false
	}
})()`, true)

// hasPropertyProgram makes the function a Ctx asks an object with whether it
// or an object it inherits from has a property: the in operator, which a
// script cannot replace.
var hasPropertyProgram = goja.MustCompile("hasproperty.js", `(function (obj, key) { return key in obj })`, true)
