package jsbinding_test

import (
	"iter"
	"reflect"
	"slices"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-179: the iterators of an interface that declares iterable, maplike or
// setlike. A pair iterable's entries, keys and values return default iterator
// objects, which read what the engine has when next is called; a maplike's
// return Map iterators and a setlike's Set iterators, of what the engine had
// when the method was called; and a value iterable's are Array.prototype's.

// ledger is the engine's side of all three kinds: an ordered list of pairs.
type ledger interface {
	Entries() iter.Seq2[string, int32]
	Keys() iter.Seq[string]
	Values() iter.Seq[int32]
}

type book struct {
	keys []string
	vals []int32
	// none has the methods give a nil sequence, as an engine with nothing to
	// give may.
	none bool
}

func (b *book) Keys() iter.Seq[string] {
	if b.none {
		return nil
	}
	return slices.Values(b.keys)
}
func (b *book) Values() iter.Seq[int32] {
	if b.none {
		return nil
	}
	return slices.Values(b.vals)
}
func (b *book) Entries() iter.Seq2[string, int32] {
	if b.none {
		return nil
	}
	return func(yield func(string, int32) bool) {
		for i, k := range b.keys {
			if !yield(k, b.vals[i]) {
				return
			}
		}
	}
}

func entriesOf(l ledger) any { return l.Entries() }
func keysOf(l ledger) any    { return l.Keys() }
func valuesOf(l ledger) any  { return l.Values() }

// iterCtx is a context that knows Ledger, a pair iterable, Chart, a maplike,
// and Bag, a setlike, each over a ledger; and Strip, a value iterable. ran is
// what a script runs before the context is made.
func iterCtx(t *testing.T, ran string) *jsbinding.Ctx {
	t.Helper()
	vm := goja.New()
	if _, err := vm.RunString(ran); err != nil {
		t.Fatal(err)
	}
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	of := reflect.TypeFor[ledger]()
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Ledger", Type: of, Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.PairIterator(i, "entries", entriesOf)
			jsbinding.PairIterator(i, "keys", keysOf)
			jsbinding.PairIterator(i, "values", valuesOf)
			i.IteratedBy("entries")
		}},
		{Name: "Chart", Type: of, Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.MapIterator(i, "entries", entriesOf)
			jsbinding.MapIterator(i, "keys", keysOf)
			jsbinding.MapIterator(i, "values", valuesOf)
			i.IteratedBy("entries")
		}},
		{Name: "Bag", Type: of, Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.SetIterator(i, "entries", entriesOf)
			jsbinding.SetIterator(i, "values", keysOf)
			i.SameAs("keys", "values")
			i.IteratedBy("values")
		}},
		{Name: "Strip", Indexed: true, Type: reflect.TypeFor[rows](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "length", func(r rows) goja.Value { return c.VM().ToValue(r.Length()) }, nil)
			i.ArrayIteration("values", "keys", "entries", "forEach")
			jsbinding.Instances(i, func(r rows) goja.DynamicObject { return gridIndices{c.VM(), r} })
		}},
	})
	return ctx
}

// as is impl wrapped as the interface name, which says what it is.
type as struct {
	*book
	name string
}

func (a as) InterfaceName() string { return a.name }

func wrapLedger(ctx *jsbinding.Ctx, name string, b *book) goja.Value {
	return jsbinding.WrapAs[ledger](ctx, as{b, name})
}

func runAll(t *testing.T, ctx *jsbinding.Ctx, rows ...string) {
	t.Helper()
	for _, js := range rows {
		v, err := ctx.VM().RunString(js)
		if err != nil {
			t.Errorf("%s: %v", js, err)
		} else if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}
}

const iterHelpers = `var s = JSON.stringify, proto = Object.getPrototypeOf,
	tag = function (o) { return Object.prototype.toString.call(o) },
	typeErr = function (f) { try { f() } catch (e) { return e instanceof TypeError } return false };`

func TestPairIterator_ReadsWhatTheEngineHasWhenNextIsCalled(t *testing.T) {
	ctx := iterCtx(t, iterHelpers)
	b := &book{keys: []string{"a", "b"}, vals: []int32{1, 2}}
	ctx.VM().Set("l", wrapLedger(ctx, "Ledger", b))
	ctx.VM().Set("grow", func(k string, v int32) { b.keys, b.vals = append(b.keys, k), append(b.vals, v) })
	ctx.VM().Set("empty", func() { b.keys, b.vals = nil, nil })
	ctx.VM().Set("none", func(none bool) { b.none = none })
	runAll(t, ctx,
		`s([...l]) === '[["a",1],["b",2]]' && s([...l.keys()]) === '["a","b"]' && s([...l.values()]) === '[1,2]'`,
		`Ledger.prototype[Symbol.iterator] === Ledger.prototype.entries`,
		// The index is the iterator's, and the pairs the engine's now.
		`var it = l.entries(); s(it.next()) === '{"value":["a",1],"done":false}'`,
		`(grow("c", 3), s([it.next().value, it.next().value])) === '[["b",2],["c",3]]'`,
		// Done is not for good: nothing says the pairs cannot grow.
		`s(it.next()) === '{"done":true}' && (grow("d", 4), s(it.next())) === '{"value":["d",4],"done":false}'`,
		`(empty(), it.next().done) === true`,
		// Two iterators do not share an index.
		`(grow("x", 1), grow("y", 2), true)`,
		`var one = l.keys(), two = l.keys(); one.next(); one.next().value === "y" && two.next().value === "x"`,
		// A nil sequence is one of nothing.
		`(none(true), s([l.entries().next(), l.keys().next()])) === '[{"done":true},{"done":true}]' && [...l].length === 0`,
		`(none(false), [...l].length) === 2`,
	)
}

func TestPairIterator_TheIteratorPrototypeObject(t *testing.T) {
	ctx := iterCtx(t, iterHelpers)
	ctx.VM().Set("l", wrapLedger(ctx, "Ledger", &book{keys: []string{"a"}, vals: []int32{1}}))
	ctx.VM().Set("c", wrapLedger(ctx, "Chart", &book{keys: []string{"a"}, vals: []int32{1}}))
	runAll(t, ctx,
		`var ip = proto(l.entries()); ip === proto(l.keys()) && ip === proto(l.values())`,
		`proto(ip) === proto(proto([][Symbol.iterator]())) && tag(l.keys()) === "[object Ledger Iterator]"`,
		`s(Object.getOwnPropertyDescriptor(ip, "next")) === '{"writable":true,"enumerable":true,"configurable":true}'`,
		`ip.next.name === "next" && ip.next.length === 0 && Reflect.ownKeys(ip).length === 2`,
		`var d = Object.getOwnPropertyDescriptor(ip, Symbol.toStringTag); d.value === "Ledger Iterator" && !d.writable && !d.enumerable && d.configurable`,
		// An iterator has nothing of its own, and is its own iterator.
		`var it = l.entries(); Reflect.ownKeys(it).length === 0 && it[Symbol.iterator]() === it`,
		// next is for a default iterator object of the interface.
		`typeErr(function () { ip.next.call({}) }) && typeErr(function () { ip.next.call(l) })`,
		`typeErr(function () { ip.next.call(c.entries()) }) && typeErr(function () { ip.next.call(Object.create(ip)) })`,
		`typeErr(function () { ip.next.call(undefined) }) && typeErr(function () { ip.next.call(1) })`,
		// And the methods for an object of theirs.
		`typeErr(function () { Ledger.prototype.entries.call(c) }) && typeErr(function () { Ledger.prototype.keys.call({}) })`,
		`typeErr(function () { Chart.prototype.values.call(l) }) && typeErr(function () { Chart.prototype[Symbol.iterator].call(undefined) })`,
	)
}

// A maplike's iterators are Map's own and a setlike's Set's own, whatever a
// script has done to Map and Set since the context was made.
func TestMapAndSetIterators_AreMapsAndSetsOwn(t *testing.T) {
	ctx := iterCtx(t, iterHelpers+`var mapIter = proto(new Map().entries()), setIter = proto(new Set().values());`)
	b := &book{keys: []string{"a", "b"}, vals: []int32{1, 1}}
	ctx.VM().Set("c", wrapLedger(ctx, "Chart", b))
	ctx.VM().Set("g", wrapLedger(ctx, "Bag", b))
	ctx.VM().Set("grow", func(k string, v int32) { b.keys, b.vals = append(b.keys, k), append(b.vals, v) })
	ctx.VM().Set("none", func(none bool) { b.none = none })
	rows := []string{
		`s([...c]) === '[["a",1],["b",1]]' && s([...c.keys()]) === '["a","b"]' && s([...c.values()]) === '[1,1]'`,
		`s([...g]) === '["a","b"]' && s([...g.entries()]) === '[["a",1],["b",1]]' && s([...g.keys()]) === '["a","b"]'`,
		`proto(c.entries()) === mapIter && proto(c.keys()) === mapIter && proto(c.values()) === mapIter`,
		`proto(g.entries()) === setIter && proto(g.values()) === setIter`,
		`tag(c.keys()) === "[object Map Iterator]" && tag(g.values()) === "[object Set Iterator]"`,
		`Chart.prototype[Symbol.iterator] === Chart.prototype.entries && Bag.prototype[Symbol.iterator] === Bag.prototype.values`,
		`Bag.prototype.keys === Bag.prototype.values && Chart.prototype.keys !== Chart.prototype.values`,
		`s(Object.getOwnPropertyDescriptor(Bag.prototype, "keys")) === s(Object.getOwnPropertyDescriptor(Bag.prototype, "values"))`,
		`var d = Object.getOwnPropertyDescriptor(Chart.prototype, Symbol.iterator); d.writable && !d.enumerable && d.configurable`,
		// Of what the engine had when the method was called.
		`var it = c.keys(), st = g.values(); (grow("z", 26), [...it].join() + "|" + [...st].join()) === "a,b|a,b"`,
		`[...c.keys()].join() === "a,b,z"`,
		// A nil sequence is one of nothing.
		`(none(true), [...c].length + [...c.values()].length + [...g].length + [...g.entries()].length) === 0 && tag(c.entries()) === "[object Map Iterator]"`,
		`(none(false), [...c].length) === 3`,
	}
	runAll(t, ctx, rows...)
	// A script that replaces what Map and Set have changes none of it.
	runAll(t, ctx, `var gone = function () { throw new Error("replaced") };
		Map.prototype.set = Map.prototype.values = Map.prototype.keys = Map.prototype.entries = Map.prototype[Symbol.iterator] = gone;
		Set.prototype.add = Set.prototype.values = Set.prototype.keys = Set.prototype.entries = Set.prototype[Symbol.iterator] = gone;
		Map = Set = gone; true`)
	runAll(t, ctx,
		`s([...c.keys()]) === '["a","b","z"]' && s([...c.entries()].length) === "3" && proto(c.values()) === mapIter`,
		`s([...g]) === '["a","b","z"]' && proto(g.entries()) === setIter`,
	)
}

// A value iterable's iteration methods are Array.prototype's, as they were
// when the context was made.
func TestArrayIteration_IsArrayPrototypes(t *testing.T) {
	ctx := iterCtx(t, iterHelpers+`var was = {entries: Array.prototype.entries, keys: Array.prototype.keys, values: Array.prototype.values, forEach: Array.prototype.forEach};`)
	ctx.VM().Set("r", jsbinding.WrapAs[rows](ctx, &grid{cells: []string{"p", "q"}}))
	runAll(t, ctx,
		`Array.prototype.entries = Array.prototype.keys = Array.prototype.forEach = function () { throw new Error("replaced") }; true`,
		`Strip.prototype.entries === was.entries && Strip.prototype.keys === was.keys`,
		`Strip.prototype.values === was.values && Strip.prototype.forEach === was.forEach && Strip.prototype[Symbol.iterator] === was.values`,
		`["entries", "keys", "values", "forEach"].every(function (k) { return s(Object.getOwnPropertyDescriptor(Strip.prototype, k)) === '{"writable":true,"enumerable":true,"configurable":true}' })`,
		`s([...r.entries()]) === '[[0,"p"],[1,"q"]]' && s([...r.keys()]) === '[0,1]' && s([...r.values()]) === '["p","q"]'`,
		`var got = []; r.forEach(function (v, i) { got.push(i + v) }); got.join() === "0p,1q"`,
	)
}

// Asking for what the prototype does not have is a fault of the list's.
func TestIteratedBy_WhatThePrototypeDoesNotHave(t *testing.T) {
	for name, define := range map[string]func(i *jsbinding.Interface){
		"IteratedBy": func(i *jsbinding.Interface) { i.IteratedBy("entries") },
		"SameAs":     func(i *jsbinding.Interface) { i.SameAs("keys", "values") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("Expose did not panic")
				}
			}()
			newCtx().Expose([]jsbinding.ExposedBinding{{
				Name: "Bare", Type: reflect.TypeFor[ledger](),
				Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) { define(i) },
			}})
		})
	}
}
