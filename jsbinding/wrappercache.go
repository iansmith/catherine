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
	kept []*wrapping
}

// wrapping is what an object keeps for a context: its wrapper there, nil
// while it has none, and its [SameObject] results by attribute. It says whose
// it is, since a WrapperCache can be more than one object's: a struct that
// embeds a pointer to an engine object has that one's, and a copy of a struct
// has what the struct had.
type wrapping struct {
	c    *Ctx
	impl any
	obj  *goja.Object
	same map[string]goja.Value
}

func (w *WrapperCache) wrapperCache() *WrapperCache { return w }

// wrapperCached is what an engine type that embeds a WrapperCache has.
type wrapperCached interface{ wrapperCache() *WrapperCache }

// wrappingOf is what impl keeps for the context, making it where there is
// none if make is true: nil where there is none, or impl, which is no nil
// pointer, can be the key of no map. An object with no WrapperCache has it
// kept by the context.
func (c *Ctx) wrappingOf(impl any, make bool) *wrapping {
	if !reflect.ValueOf(impl).Comparable() {
		return nil
	}
	if cached, ok := impl.(wrapperCached); ok {
		if cache := cached.wrapperCache(); cache != nil {
			for _, w := range cache.kept {
				if w.c == c && w.impl == impl {
					return w
				}
			}
			if !make {
				return nil
			}
			w := &wrapping{c: c, impl: impl}
			// Into a new array: a copy of the object has this one too.
			cache.kept = append(cache.kept[:len(cache.kept):len(cache.kept)], w)
			return w
		}
	}
	w := c.kept[impl]
	if w == nil && make {
		w = &wrapping{c: c, impl: impl}
		c.kept[impl] = w
	}
	return w
}

// platform is what a platform object has: the engine object behind it, and
// the interface it was made as, the entry of the list that made it. It is a
// goja.Value, by the one it embeds, only for a WeakMap to take it as it is: no
// script sees it.
type platform struct {
	goja.Value
	impl any
	as   string
}

// remember makes obj a platform object of the interface called name, with
// impl behind it, and the wrapper of impl. What cannot be a map key (a slice,
// or a struct holding one) cannot be looked up, and so gets a new wrapper each
// time it is seen, which unwraps to it all the same.
func (c *Ctx) remember(impl any, obj *goja.Object, name string) {
	is := &platform{goja.Undefined(), impl, name}
	if it := &c.iteration; it.keepsStates() {
		// The object itself holds what a WeakMap has for it.
		it.keep(obj, is)
	} else {
		c.platforms[obj] = is
	}
	if w := c.wrappingOf(impl, true); w != nil {
		w.obj = obj
	}
}

// platformOf is what obj has as a platform object: nil where it is none, or
// one that nothing was adopted for (adopt).
func (c *Ctx) platformOf(obj *goja.Object) *platform {
	it := &c.iteration
	if !it.keepsStates() {
		return c.platforms[obj]
	}
	is, _ := it.state(obj).(*platform)
	return is
}

// wrapped is the wrapper impl has in the context.
func (c *Ctx) wrapped(impl any) (obj *goja.Object, ok bool) {
	if w := c.wrappingOf(impl, false); w != nil && w.obj != nil {
		return w.obj, true
	}
	return nil, false
}

// SameObject memoizes an attribute's object so repeated reads are === (CATH-65),
// by (owner, attribute name), for as long as the owner's wrapper is kept.
// compute runs at most once for each, but for an owner that can be the key of
// no map, of which nothing is kept.
func (c *Ctx) SameObject(owner any, key string, compute func() goja.Value) goja.Value {
	w := c.wrappingOf(owner, true)
	if w == nil {
		return compute()
	}
	if v, ok := w.same[key]; ok {
		return v
	}
	v := compute()
	if w.same == nil {
		w.same = map[string]goja.Value{}
	}
	w.same[key] = v
	return v
}
