package jsbinding

import (
	"fmt"

	"github.com/dop251/goja"
)

// A dictionary is converted as Web IDL converts one ("convert a JavaScript
// value to dictionary"): member by member, each read from the object by the
// name IDL gives it and converted as its type is. The generated package has
// the members: a function for each dictionary, which asks what object the
// value is (DictionaryObject), has its inherited dictionary's function read
// that one's members, and then reads its own in the order of their names,
// with Member, MemberOr, MemberOrEmpty and RequiredMember.

// DictionaryObject is the object that v, a value to convert to the dictionary
// named, has the members of: nil for null and undefined, which are the
// dictionary with nothing given, each member its default or unset. Any other
// value that is no object is a TypeError.
//
// What a getter throws while a member is then read is thrown on to the
// script, and the members after it are not read.
func DictionaryObject(c *Ctx, v goja.Value, dictionary string) *goja.Object {
	obj, isObject := v.(*goja.Object)
	if !isObject && !nullish(v) {
		ThrowType(c.vm, fmt.Sprintf("the value is not an object: it cannot be the dictionary %s", dictionary))
	}
	return obj
}

// member is what obj has for the member key: nil where it is undefined, and
// where obj is nil, the dictionary being converted from null or undefined.
func member(obj *goja.Object, key string) goja.Value {
	if obj == nil {
		return nil
	}
	if v := obj.Get(key); v != nil && !goja.IsUndefined(v) {
		return v
	}
	return nil
}

// maxDictionaryDepth is how deep one dictionary's member may be inside
// another's while a script's value is converted. A dictionary that can hold
// another of itself is converted for as deep as the script's object goes, and
// one that holds itself, or gives a new object each time it is asked, goes on
// without end: past this depth the conversion gives up, where it would have
// run the program out of stack, which nothing recovers from. No dictionary a
// script means is so deep.
const maxDictionaryDepth = 1000

// converted is v, the value of a member, converted by convert: a RangeError,
// as a browser gives a script that calls itself without end, for a member
// nested too deeply (maxDictionaryDepth).
func converted[T any](c *Ctx, v goja.Value, convert func(*Ctx, goja.Value) T) T {
	if c.memberDepth >= maxDictionaryDepth {
		ThrowRange(c.vm, "a dictionary is nested too deeply to convert")
	}
	c.memberDepth++
	defer func() { c.memberDepth-- }()
	return convert(c, v)
}

// Member is the member key of the dictionary obj, converted by convert: nil
// where the member is not there (it is undefined), which is how a member with
// no default is unset. A member that is null is there, and is converted.
func Member[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T) *T {
	v := member(obj, key)
	if v == nil {
		return nil
	}
	return new(converted(c, v, convert))
}

// MemberOr is Member for a member that declares a default: otherwise, where
// the member is not there.
func MemberOr[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T, otherwise T) *T {
	v := member(obj, key)
	if v == nil {
		return new(otherwise)
	}
	return new(converted(c, v, convert))
}

// MemberOrEmpty is Member for a member whose default is {}, the dictionary
// with nothing given: where the member is not there it is what convert makes
// of undefined, which for a dictionary is that one, its own members' defaults
// with it.
func MemberOrEmpty[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T) *T {
	v := member(obj, key)
	if v == nil {
		v = goja.Undefined()
	}
	return new(converted(c, v, convert))
}

// RequiredMember is the member key of the dictionary obj, which is the
// dictionary named: a TypeError where it is not there.
func RequiredMember[T any](c *Ctx, obj *goja.Object, dictionary, key string, convert func(*Ctx, goja.Value) T) T {
	v := member(obj, key)
	if v == nil {
		ThrowType(c.vm, fmt.Sprintf("the dictionary %s has no member %s, which is required", dictionary, key))
	}
	return converted(c, v, convert)
}
