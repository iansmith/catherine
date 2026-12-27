package jsbinding

import (
	"reflect"

	"github.com/dop251/goja"
)

// WrapperCache is where an engine object keeps its wrapper: an engine type
// embeds one.
//
//	type Element struct {
//		jsbinding.WrapperCache
//		…
//	}
//
// The wrapper and what a script put on it are then the engine object's, as
// they are in a browser (Gecko's nsWrapperCache, Blink's ScriptWrappable):
// they live while the engine or a script holds either of the two, and are
// collected together when nothing does, the [SameObject] results of the
// object with them. An object of a type that embeds none is kept by the
// context, with its wrapper, for as long as the context lives.
//
// It is for a type whose objects are pointers. The object holds what it keeps
// for every context that wrapped it: one that outlives a context keeps that
// context, and its runtime, from being collected. Like the rest of the
// object, it is not to be used from two goroutines at once, so an object is
// not to be given to two runtimes that run at the same time.
type WrapperCache struct {
	kept *keeping
}

// keeping is what an object keeps for a context: its wrapper there, nil while
// it has none, and its [SameObject] results by attribute. next is what it
// keeps for another context. It says whose it is, since a WrapperCache can be
// more than one object's: a struct that embeds a pointer to an engine object
// has that one's, and a copy of a struct has what the struct had.
type keeping struct {
	c    *Ctx
	impl any
	obj  *goja.Object
	same map[string]goja.Value
	next *keeping
}

func (w *WrapperCache) wrapperCache() *WrapperCache { return w }

// wrapperCached is what an engine type that embeds a WrapperCache has.
type wrapperCached interface{ wrapperCache() *WrapperCache }

// keepingOf is what impl keeps for the context, making it where there is none
// if orMake is true: nil where there is none, or impl, which is no nil
// pointer, can be the key of no map. An object with no WrapperCache has it
// kept by the context.
func (c *Ctx) keepingOf(impl any, orMake bool) *keeping {
	if !reflect.ValueOf(impl).Comparable() {
		return nil
	}
	var cache *WrapperCache
	if cached, ok := impl.(wrapperCached); ok {
		cache = cached.wrapperCache()
	}
	if cache == nil {
		k := c.kept[impl]
		if k == nil && orMake {
			k = &keeping{c: c, impl: impl}
			c.kept[impl] = k
		}
		return k
	}
	for k := cache.kept; k != nil; k = k.next {
		if k.c == c && k.impl == impl {
			return k
		}
	}
	if !orMake {
		return nil
	}
	cache.kept = &keeping{c: c, impl: impl, next: cache.kept}
	return cache.kept
}

// platform is what a platform object has (states): the engine object behind
// it, and the interface it was made as, the entry of the list that made it.
type platform struct {
	goja.Value
	impl any
	as   string
}

// remember makes obj a platform object of the interface called name, with
// impl behind it, and the wrapper of impl. What cannot be a map key (a slice,
// or a struct holding one) cannot be looked up, and so gets a new wrapper each
// time it is seen, which unwraps to it all the same.
func (c *Ctx) remember(impl any, obj *goja.Object, name string) *platform {
	is := &platform{goja.Undefined(), impl, name}
	c.states.keep(obj, is)
	if k := c.keepingOf(impl, true); k != nil {
		k.obj = obj
	}
	return is
}

// wrapped is the wrapper impl has in the context, nil where it has none.
func (c *Ctx) wrapped(impl any) *goja.Object {
	if k := c.keepingOf(impl, false); k != nil {
		return k.obj
	}
	return nil
}

// SameObject memoizes an attribute's object so repeated reads are === (CATH-65),
// by (owner, attribute name), for as long as the owner's wrapper is kept.
// compute runs at most once for each, but for an owner that can be the key of
// no map, of which nothing is kept.
func (c *Ctx) SameObject(owner any, key string, compute func() goja.Value) goja.Value {
	k := c.keepingOf(owner, true)
	if k == nil {
		return compute()
	}
	if v, ok := k.same[key]; ok {
		return v
	}
	v := compute()
	if k.same == nil {
		k.same = map[string]goja.Value{}
	}
	k.same[key] = v
	return v
}
