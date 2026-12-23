package jsbinding

import (
	"fmt"
	"reflect"

	"github.com/dop251/goja"
)

// A dictionary is converted as Web IDL converts one ("convert a JavaScript
// value to dictionary"): member by member, each read from the object by the
// name IDL gives it and converted as its type is. The generated package has
// the members: a method FromJS on each dictionary's struct, which reads its
// inherited dictionary's members and then its own, in the order of their
// names, with Member, MemberOr, MemberOrEmpty and RequiredMember.

// ToDictionary converts v to the dictionary T. null and undefined are the
// dictionary with nothing given: each member its default, or unset. Any other
// value that is no object is a TypeError, and so is a required member that is
// not there. What a getter throws while a member is read is thrown on to the
// script, and the members after it are not read.
func ToDictionary[T any, P interface {
	*T
	FromJS(*Ctx, *goja.Object)
}](c *Ctx, v goja.Value) T {
	var d T
	obj, isObject := v.(*goja.Object)
	if !isObject && !nullish(v) {
		ThrowType(c.vm, fmt.Sprintf("the value is not an object: it cannot be the dictionary %s", reflect.TypeFor[T]().Name()))
	}
	P(&d).FromJS(c, obj)
	return d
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

// Member is the member key of the dictionary obj, converted by convert: nil
// where the member is not there (it is undefined), which is how a member with
// no default is unset. A member that is null is there, and is converted.
func Member[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T) *T {
	v := member(obj, key)
	if v == nil {
		return nil
	}
	return new(convert(c, v))
}

// MemberOr is Member for a member that declares a default: otherwise, where
// the member is not there.
func MemberOr[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T, otherwise T) *T {
	if v := member(obj, key); v != nil {
		return new(convert(c, v))
	}
	return &otherwise
}

// MemberOrEmpty is Member for a member whose default is {}, the dictionary
// with nothing given: where the member is not there it is what convert makes
// of undefined, which for a dictionary is that one, its own members'
// defaults with it.
func MemberOrEmpty[T any](c *Ctx, obj *goja.Object, key string, convert func(*Ctx, goja.Value) T) *T {
	v := member(obj, key)
	if v == nil {
		v = goja.Undefined()
	}
	return new(convert(c, v))
}

// RequiredMember is the member key of the dictionary obj, which is the
// dictionary named: a TypeError where it is not there.
func RequiredMember[T any](c *Ctx, obj *goja.Object, dictionary, key string, convert func(*Ctx, goja.Value) T) T {
	v := member(obj, key)
	if v == nil {
		ThrowType(c.vm, fmt.Sprintf("the dictionary %s has no member %s, which is required", dictionary, key))
	}
	return convert(c, v)
}
