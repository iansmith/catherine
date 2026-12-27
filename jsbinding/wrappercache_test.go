package jsbinding_test

import (
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-181: an object whose engine type embeds a WrapperCache is kept, with
// its wrapper, for as long as the engine or a script holds either, and no
// longer.

// thing is the Go type of the interface Thing.
type thing interface{ Weight() uint32 }

// cached is an engine object that keeps its wrapper, with something in it
// large enough to be an allocation of its own.
type cached struct {
	jsbinding.WrapperCache
	weight [4]uint32
}

func (c *cached) Weight() uint32 { return c.weight[0] }

// Length and At make it the engine object of an interface with indexed
// properties too, whose objects are dynamic.
func (c *cached) Length() uint32     { return 0 }
func (c *cached) At(i uint32) string { return "" }

// cachedCtx knows Thing, whose objects are ordinary, and Row, whose objects
// are dynamic. ran is what a script runs before the context is made.
func cachedCtx(t *testing.T, ran string) *jsbinding.Ctx {
	t.Helper()
	vm := goja.New()
	if _, err := vm.RunString(ran); err != nil {
		t.Fatal(err)
	}
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Thing", Type: reflect.TypeFor[thing](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "weight", func(n thing) goja.Value { return c.VM().ToValue(n.Weight()) }, nil)
			jsbinding.Attribute(i, "inner", func(n thing) goja.Value {
				return c.SameObject(n, "inner", func() goja.Value { return c.VM().NewObject() })
			}, nil)
		}},
		{Name: "Row", Indexed: true, Type: reflect.TypeFor[rows](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Instances(i, func(r rows, _ *jsbinding.OwnProperties) goja.DynamicObject { return gridIndices{c.VM(), r} })
		}},
	})
	return ctx
}

func wrapThing(ctx *jsbinding.Ctx, n thing) goja.Value { return jsbinding.WrapAs[thing](ctx, n) }

// collected reports how many of the objects counted by gone go in the end:
// it collects until want of them have, or long enough.
func collected(gone *atomic.Int64, want int64) int64 {
	for range 20 {
		runtime.GC()
		// The cleanups run on a goroutine of their own.
		time.Sleep(5 * time.Millisecond)
		if gone.Load() >= want {
			break
		}
	}
	return gone.Load()
}

// madeAndDropped makes n engine objects, has the function js called with the
// wrapper of each, and asserts that they are collected while the context
// lives.
func madeAndDropped(t *testing.T, ctx *jsbinding.Ctx, n int64, wrap func(*jsbinding.Ctx, *cached) goja.Value, js string) {
	t.Helper()
	touch, _ := goja.AssertFunction(evalJS(t, ctx, js))
	var gone atomic.Int64
	for range n {
		impl := &cached{}
		runtime.AddCleanup(impl, func(int) { gone.Add(1) }, 0)
		if _, err := touch(goja.Undefined(), wrap(ctx, impl)); err != nil {
			t.Fatal(err)
		}
	}
	// The last few may still be on goja's stack.
	if got := collected(&gone, n-100); got < n-100 {
		t.Errorf("%d of %d engine objects were collected", got, n)
	}
	runtime.KeepAlive(ctx)
}

func TestWrapperCache_WhatNothingHoldsIsCollected(t *testing.T) {
	const n = 100_000
	for name, wrap := range map[string]func(*jsbinding.Ctx, *cached) goja.Value{
		"an ordinary object": func(c *jsbinding.Ctx, n *cached) goja.Value { return wrapThing(c, n) },
		"a dynamic object":   func(c *jsbinding.Ctx, n *cached) goja.Value { return jsbinding.WrapAs[rows](c, n) },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := cachedCtx(t, "")
			madeAndDropped(t, ctx, n, wrap, `(function (o) { o.mine = o; return o.weight })`)
			if got := ctx.WrappersRemembered(); got != 0 {
				t.Errorf("the context has a note of %d wrappers, want none", got)
			}
		})
	}
}

// While a script holds the wrapper the engine object lives, and is what the
// wrapper unwraps to.
func TestWrapperCache_AScriptHoldsTheEngineObject(t *testing.T) {
	ctx := cachedCtx(t, "")
	var gone atomic.Int64
	func() {
		impl := &cached{weight: [4]uint32{7}}
		runtime.AddCleanup(impl, func(int) { gone.Add(1) }, 0)
		ctx.VM().Set("held", wrapThing(ctx, impl))
	}()
	if collected(&gone, 1) != 0 {
		t.Fatal("the engine object of a wrapper a script holds was collected")
	}
	if got, ok := ctx.Unwrap(ctx.VM().Get("held")).(*cached); !ok || got.weight[0] != 7 {
		t.Errorf("the wrapper unwraps to %v", got)
	}
	runAll(t, ctx, `held.weight === 7 && held instanceof Thing`)
}

// While the engine holds the object, a script that is given it again has the
// wrapper it had, with what it put on it, and the same [SameObject] results.
func TestWrapperCache_TheEngineHoldsTheWrapper(t *testing.T) {
	ctx := cachedCtx(t, "")
	impl := &cached{}
	give := func() { ctx.VM().Set("el", wrapThing(ctx, impl)) }
	give()
	runAll(t, ctx, `el.mine = 1; el.inner.mine = 2; el = null; true`)
	for range 5 {
		runtime.GC()
	}
	give()
	runAll(t, ctx, `el.mine === 1 && el.inner.mine === 2 && el.inner === el.inner`)
	runtime.KeepAlive(impl)
}

// A [SameObject] result that holds its owner does not keep it.
func TestWrapperCache_ASameObjectResultGoesWithItsOwner(t *testing.T) {
	ctx := cachedCtx(t, "")
	madeAndDropped(t, ctx, 1000, func(c *jsbinding.Ctx, n *cached) goja.Value { return wrapThing(c, n) }, `(function (o) { o.inner.owner = o })`)
}

// labelled is an engine object with another in it, which has its
// WrapperCache.
type labelled struct {
	cached
	label string
}

// Each context has a wrapper of its own for an object, and each of two
// objects that share a WrapperCache has its own too.
func TestWrapperCache_OneWrapperForEachObjectAndContext(t *testing.T) {
	one, two := cachedCtx(t, ""), cachedCtx(t, "")
	around := &labelled{label: "around"}
	impl := &around.cached
	a, b := wrapThing(one, impl), wrapThing(two, impl)
	c := wrapThing(one, around)
	if a.SameAs(b) || a.SameAs(c) {
		t.Error("two contexts, or two objects, have one wrapper")
	}
	if !wrapThing(one, impl).SameAs(a) || !wrapThing(two, impl).SameAs(b) || !wrapThing(one, around).SameAs(c) {
		t.Error("an object wrapped again has another wrapper")
	}
	if one.Unwrap(a) != any(impl) || two.Unwrap(b) != any(impl) || one.Unwrap(c) != any(around) {
		t.Error("a wrapper unwraps to another object than its own")
	}
	if one.Unwrap(b) != nil {
		t.Error("a context unwraps another's wrapper")
	}
	// A copy of the struct is another object, with none of its wrappers.
	copied := *impl
	if wrapThing(one, &copied).SameAs(a) {
		t.Error("a copy of an object has the object's wrapper")
	}
	if !wrapThing(one, impl).SameAs(a) || !wrapThing(two, impl).SameAs(b) {
		t.Error("wrapping a copy of an object took its wrapper away")
	}
}

// Identity is not a script's to change: one that did what it could to WeakMap
// before the context was made has the same wrappers, and is not given what
// the context knows of them.
func TestWrapperCache_AfterAScriptReplacedWeakMap(t *testing.T) {
	for _, ran := range []string{
		`delete WeakMap.prototype.set`,
		`WeakMap.prototype.get = function () {}`,
		`WeakMap.prototype.set = function () { seen = true }`,
	} {
		t.Run(ran, func(t *testing.T) {
			ctx := cachedCtx(t, `var seen = false; `+ran)
			impl := &cached{}
			w := wrapThing(ctx, impl)
			if !wrapThing(ctx, impl).SameAs(w) || ctx.Unwrap(w) != any(impl) {
				t.Error("an object is not its wrapper's, or the wrapper not the object's")
			}
			ctx.VM().Set("el", w)
			runAll(t, ctx, `el.weight === 0 && !seen`)
		})
	}
}

// A copy of an engine object that is wrapped itself no longer has what the
// object it was made from kept.
func TestWrapperCache_ACopyDoesNotKeepWhatItWasMadeFrom(t *testing.T) {
	ctx := cachedCtx(t, "")
	const n = 1000
	var gone atomic.Int64
	last := &cached{}
	for range n {
		runtime.AddCleanup(last, func(int) { gone.Add(1) }, 0)
		wrapThing(ctx, last)
		c := *last
		last = &c
	}
	wrapThing(ctx, last)
	if got := collected(&gone, n-10); got < n-10 {
		t.Errorf("%d of %d objects that were copied were collected", got, n)
	}
	runtime.KeepAlive(last)
	runtime.KeepAlive(ctx)
}

// around has a pointer to an engine object, so that one's WrapperCache is not
// its own: the context keeps its wrapper, and the other object nothing of it.
type around struct {
	*cached
	weight uint32
}

func (a *around) Weight() uint32 { return a.weight }

func TestWrapperCache_OfAnObjectAnotherPointsTo(t *testing.T) {
	ctx := cachedCtx(t, "")
	impl := &around{&cached{}, 3}
	w := wrapThing(ctx, impl)
	if !wrapThing(ctx, impl).SameAs(w) || ctx.Unwrap(w) != any(impl) || wrapThing(ctx, impl.cached).SameAs(w) {
		t.Error("an object is not its wrapper's, or is another's")
	}
	if got := ctx.WrappersRemembered(); got != 1 {
		t.Errorf("the context has a note of %d wrappers, want 1", got)
	}
	// It need not point to one.
	alone := &around{nil, 4}
	if w := wrapThing(ctx, alone); !wrapThing(ctx, alone).SameAs(w) || ctx.Unwrap(w) != any(alone) {
		t.Error("an object that points to none is not its wrapper's")
	}
}

type alsoCached struct{ jsbinding.WrapperCache }

// twice has two WrapperCaches, neither nearer than the other: one is used.
type twice struct {
	cached
	alsoCached
}

func TestWrapperCache_OneOfTwo(t *testing.T) {
	ctx := cachedCtx(t, "")
	impl := &twice{}
	if w := wrapThing(ctx, impl); !wrapThing(ctx, impl).SameAs(w) || wrapThing(ctx, &impl.cached).SameAs(w) {
		t.Error("an object is not its wrapper's, or is another's")
	}
	if got := ctx.WrappersRemembered(); got != 0 {
		t.Errorf("the context has a note of %d wrappers, want none", got)
	}
}

type base struct {
	before [3]uint32
	jsbinding.WrapperCache
	after uint32
}

type middle struct {
	before byte
	base
	after uint32
}

// deep has a WrapperCache two structs down, with fields around each.
type deep struct {
	weight uint32
	middle
	after uint32
}

func (d *deep) Weight() uint32 { return d.weight }

// nearer has two WrapperCaches, and its own is the nearer.
type nearer struct {
	deep
	jsbinding.WrapperCache
}

func TestWrapperCache_WhereItIsInTheObject(t *testing.T) {
	ctx := cachedCtx(t, "")
	of := func() deep {
		return deep{1, middle{2, base{before: [3]uint32{3, 4, 5}, after: 6}, 7}, 8}
	}
	impl := of()
	w := wrapThing(ctx, &impl)
	if !wrapThing(ctx, &impl).SameAs(w) || ctx.Unwrap(w) != any(&impl) {
		t.Error("an object is not its wrapper's, or the wrapper not the object's")
	}
	if impl.WrapperCache == (jsbinding.WrapperCache{}) {
		t.Error("the object does not keep its wrapper")
	}
	impl.WrapperCache = jsbinding.WrapperCache{}
	if impl != of() {
		t.Errorf("wrapping an object changed a field of it: %v", impl)
	}

	two := &nearer{}
	wrapThing(ctx, two)
	if two.WrapperCache == (jsbinding.WrapperCache{}) || two.deep.WrapperCache != (jsbinding.WrapperCache{}) {
		t.Error("the WrapperCache used is not the one Go selects")
	}
	if got := ctx.WrappersRemembered(); got != 0 {
		t.Errorf("the context has a note of %d wrappers, want none", got)
	}
}

// uncached is an engine object with nowhere to keep its wrapper: the context
// does, for as long as it lives.
type uncached struct{ weight uint32 }

func (u *uncached) Weight() uint32 { return u.weight }

func TestWrapperCache_AnObjectWithoutOne(t *testing.T) {
	ctx := cachedCtx(t, "")
	impl := &uncached{3}
	ctx.VM().Set("el", wrapThing(ctx, impl))
	runAll(t, ctx, `el.mine = 1; el.inner.mine = 2; el = null; true`)
	for range 5 {
		runtime.GC()
	}
	ctx.VM().Set("el", wrapThing(ctx, impl))
	runAll(t, ctx, `el.mine === 1 && el.inner.mine === 2 && el.weight === 3`)
	if got := ctx.WrappersRemembered(); got != 1 {
		t.Errorf("the context has a note of %d wrappers, want 1", got)
	}
}
