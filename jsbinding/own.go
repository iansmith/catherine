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
type OwnProperties struct {
	c *Ctx
	// obj is the object: set when it is made, which is after what it answers.
	obj  *goja.Object
	vals map[string]goja.Value
	// keys is the keys of vals, in the order the properties were made.
	keys []string
}

// Get is the value of the object's own property key: nil where it has none,
// which is what a dynamic object says of a key it has no property under.
func (o *OwnProperties) Get(key string) goja.Value { return o.vals[key] }

// Has reports whether the object has an own property key.
func (o *OwnProperties) Has(key string) bool {
	_, has := o.vals[key]
	return has
}

// Set makes val the value of the object's own property key, which is made if
// the object does not have it, after the ones it has. It is never refused.
func (o *OwnProperties) Set(key string, val goja.Value) bool {
	if val == nil {
		// A property defined with no value.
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

// Delete removes the object's own property key, if it has one. It is never
// refused: a property kept here can be deleted, and one that is not there is
// deleted already.
func (o *OwnProperties) Delete(key string) bool {
	if o.Has(key) {
		delete(o.vals, key)
		// In a list of their own: one that Keys gave out stays as it was.
		o.keys = slices.DeleteFunc(slices.Clone(o.keys), func(k string) bool { return k == key })
	}
	return true
}

// Keys is the keys of the object's own properties, in the order they were
// made. It is not to be changed, and what is made or deleted after does not
// change it.
func (o *OwnProperties) Keys() []string { return o.keys }

// Inherited reports whether an object the object inherits from has a property
// key: the prototypes it has now, and what they have now. A named property is
// hidden by one (Web IDL's named property visibility algorithm). No getter is
// called to find out.
func (o *OwnProperties) Inherited(key string) bool {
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

// hasPropertyProgram makes the function a Ctx asks an object with whether it
// or an object it inherits from has a property: the in operator, which a
// script cannot replace.
var hasPropertyProgram = goja.MustCompile("hasproperty.js", `(function (obj, key) { return key in obj })`, true)
