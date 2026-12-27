package jsbinding_test

import (
	"iter"
	"reflect"
	"slices"
	"strings"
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
	EntryAt(index int) (string, int32, bool)
	Entries() iter.Seq2[string, int32]
	Keys() iter.Seq[string]
	Values() iter.Seq[int32]
}

type book struct {
	keys []string
	vals []int32
	// none has the methods give a nil sequence, as an engine with nothing to
	// give may, and no pair at any index.
	none bool
}

func (b *book) EntryAt(i int) (k string, v int32, ok bool) {
	if b.none || i >= len(b.keys) {
		return "", 0, false
	}
	return b.keys[i], b.vals[i], true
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
			jsbinding.PairIteration(i, ledger.EntryAt, "entries", "keys", "values")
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
			jsbinding.Instances(i, func(r rows, _ *jsbinding.OwnProperties) goja.DynamicObject { return gridIndices{c.VM(), r} })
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

func TestPairIteration_ReadsWhatTheEngineHasWhenNextIsCalled(t *testing.T) {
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
		// An engine that has no pair at 0 has none.
		`(none(true), s([l.entries().next(), l.keys().next()])) === '[{"done":true},{"done":true}]' && [...l].length === 0`,
		`(none(false), [...l].length) === 2`,
	)
}

func TestPairIteration_TheIteratorPrototypeObject(t *testing.T) {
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

// The state of a default iterator object is kept with WeakMap's own get and
// set, as they were when the context was made: what a script does to WeakMap
// after changes nothing, for an iterator made before or one made after.
func TestPairIteration_AfterAScriptReplacedWeakMap(t *testing.T) {
	ctx := iterCtx(t, iterHelpers)
	ctx.VM().Set("l", wrapLedger(ctx, "Ledger", &book{keys: []string{"a", "b"}, vals: []int32{1, 2}}))
	runAll(t, ctx,
		`var before = l.entries(); before.next().value[0] === "a"`,
		`var gone = function () { throw new Error("replaced") };
			WeakMap.prototype.get = WeakMap.prototype.set = WeakMap.prototype.has = WeakMap.prototype.delete = gone; WeakMap = gone; true`,
		`s([...before]) === '[["b",2]]' && s([...l.keys()]) === '["a","b"]' && s([...l]) === '[["a",1],["b",2]]'`,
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

// Asking for what the prototype does not have as a property of its own is a
// fault of the list's, and Expose panics saying which.
// An interface with an indexed getter that says what it is iterated by is
// iterated by that: the indices' iterator, which the runtime gives its
// prototype, is given before the interface says anything of itself, and what
// it says is what is left. One that says nothing has the indices'.
func TestIteratedBy_OfAnInterfaceWithAnIndexedGetter(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Both", Indexed: true, Type: reflect.TypeFor[ledger](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.PairIteration(i, ledger.EntryAt, "entries")
			i.IteratedBy("entries")
		}},
		{Name: "Only", Indexed: true, Type: reflect.TypeFor[ledger](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.PairIteration(i, ledger.EntryAt, "entries")
		}},
	})
	if err := ctx.VM().Set("both", wrapLedger(ctx, "Both", &book{keys: []string{"a", "b"}, vals: []int32{1, 2}})); err != nil {
		t.Fatal(err)
	}
	runAll(t, ctx,
		`Both.prototype[Symbol.iterator] === Both.prototype.entries`,
		`Both.prototype[Symbol.iterator] !== Array.prototype.values`,
		`JSON.stringify([...both]) === '[["a",1],["b",2]]'`,
		`Only.prototype[Symbol.iterator] === Array.prototype.values`,
	)
}

func TestIteratedBy_WhatThePrototypeDoesNotHave(t *testing.T) {
	for name, tc := range map[string]struct {
		define func(i *jsbinding.Interface)
		want   string
	}{
		"IteratedBy":                       {func(i *jsbinding.Interface) { i.IteratedBy("entries") }, `interface "Bare" has no "entries"`},
		"SameAs":                           {func(i *jsbinding.Interface) { i.SameAs("keys", "values") }, `interface "Bare" has no "values"`},
		"what it only inherits":            {func(i *jsbinding.Interface) { i.IteratedBy("toString") }, `interface "Bare" has no "toString"`},
		"no iterator of a pair iterable's": {func(i *jsbinding.Interface) { jsbinding.PairIteration(i, ledger.EntryAt, "forEach") }, `"forEach" is no iterator of a pair iterable's`},
		"no method of an Array's":          {func(i *jsbinding.Interface) { i.ArrayIteration("map") }, `"map" is no iteration method of an Array's`},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if got, _ := recover().(string); !strings.Contains(got, tc.want) {
					t.Errorf("Expose panicked with %q, want it to say %s", got, tc.want)
				}
			}()
			newCtx().Expose([]jsbinding.ExposedBinding{{
				Name: "Bare", Type: reflect.TypeFor[ledger](),
				Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) { tc.define(i) },
			}})
		})
	}
}

// A script that ran before the context was made may have taken away or
// replaced what the iterators are made with. The context is made all the
// same; an iterator that needs what is gone is a TypeError where a script
// asks for it, and nothing else is changed.
func TestIteration_AfterAScriptTookBuiltInsAway(t *testing.T) {
	const (
		pair  = `s([...l]) === '[["a",1]]' && s([...l.keys()]) === '["a"]'`
		maps  = `s([...c]) === '[["a",1]]' && s([...c.values()]) === '[1]'`
		sets  = `s([...g]) === '["a"]' && s([...g.entries()]) === '[["a",1]]'`
		strip = `s([...r.entries()]) === '[[0,"p"],[1,"q"]]' && s([...r.keys()]) === '[0,1]' && s([...r]) === '["p","q"]'`
	)
	for _, tc := range []struct {
		name, ran string
		rows      []string
	}{
		// What the context collects the built-ins with is none of Array's.
		{"Array.prototype.map deleted", `delete Array.prototype.map`, []string{pair, maps, sets, strip}},
		{"Array.prototype.map gives a number", `Array.prototype.map = function () { return 7 }`, []string{pair, maps, sets, strip}},
		{"Array.prototype.map gives nothing", `Array.prototype.map = function () { return [] }`, []string{pair, maps, sets, strip}},
		{"an index of Array.prototype has a setter", `Object.defineProperty(Array.prototype, 0, {set: function () {}, configurable: true})`, []string{pair, maps, sets}},

		// %Iterator.prototype%, which an iterator prototype object inherits
		// from, is none of Array's either: a default iterator object is
		// iterable whatever became of Array's iterator.
		{"no Array.prototype[Symbol.iterator]", `delete Array.prototype[Symbol.iterator]`,
			[]string{`var it = l.keys(); it[Symbol.iterator]() === it && proto(proto(it)) === proto(proto(new Map().keys()))`, `s(Array.from(l.keys())) === '["a"]' && s(Array.from(l)) === '[["a",1]]'`}},
		{"Array.prototype[Symbol.iterator] is a number", `Array.prototype[Symbol.iterator] = 7`,
			[]string{`var it = l.values(); it[Symbol.iterator]() === it && proto(proto(it)) === proto(proto(new Map().keys()))`, `s(Array.from(l.values())) === '[1]'`}},

		// What %GeneratorPrototype% inherits from is a script's to change, and
		// then it is what the iterators inherit from. The object is iterable
		// still, its iterators asked for next and no more.
		{"%GeneratorPrototype% inherits from nothing", `Object.setPrototypeOf(Object.getPrototypeOf((function* () {}).prototype), null)`,
			[]string{pair[:strings.Index(pair, " && ")], `typeof l.keys()[Symbol.iterator] === "undefined" && l.keys().next().value === "a"`, maps, sets, strip}},

		{"no Map", `Map = undefined`, []string{`typeErr(function () { c.entries() }) && typeErr(function () { c.keys() }) && typeErr(function () { [...c] })`, pair, sets, strip}},
		{"no Map.prototype.set", `delete Map.prototype.set`, []string{`typeErr(function () { c.values() })`, `var said; try { c.values() } catch (e) { said = e.message }; said === "Map.prototype.set was not a function when the bindings were made"`, pair, sets}},
		{"no Map.prototype.values", `delete Map.prototype.values`, []string{`typeErr(function () { c.values() })`, pair, sets}},
		{"no Set", `Set = undefined`, []string{`typeErr(function () { g.values() }) && typeErr(function () { g.entries() })`, pair, maps, strip}},
		{"no Set.prototype.add", `delete Set.prototype.add`, []string{`typeErr(function () { g.keys() })`, pair, maps}},
		{"no Set.prototype.values", `delete Set.prototype.values`, []string{`typeErr(function () { g.keys() })`, pair, maps}},

		// A default iterator object's index is kept in a WeakMap.
		{"WeakMap makes one and no more", `var W = WeakMap, made = 0; WeakMap = function () { if (made++) { throw new Error("no more") } return new W() }; WeakMap.prototype = W.prototype`,
			[]string{`typeErr(function () { l.entries() }) && typeErr(function () { l.keys() }) && typeErr(function () { [...l] })`, maps, sets, strip}},
		{"no WeakMap.prototype.set", `delete WeakMap.prototype.set`, []string{`typeErr(function () { l.entries() })`, maps, sets}},
		{"no WeakMap.prototype.get", `delete WeakMap.prototype.get`, []string{`typeErr(function () { l.values() })`, maps, sets}},

		// A value iterable has what Array.prototype had.
		{"Array.prototype.entries throws when read", `Object.defineProperty(Array.prototype, "entries", {get: function () { throw new Error("no") }, configurable: true})`,
			[]string{`Strip.prototype.entries === undefined && s([...r.keys()]) === '[0,1]'`, pair, maps, sets}},
		// (Array.prototype.forEach is not among these: without it no context
		// is made at all, which is the typed arrays' program's and not
		// iteration's.)
		{"no Array.prototype.keys", `delete Array.prototype.keys`, []string{`Strip.prototype.keys === undefined && "keys" in Strip.prototype && s([...r.entries()]) === '[[0,"p"],[1,"q"]]'`, pair}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A Go panic here is a context that could not be made, or a
			// fault that was no exception of the script's.
			ctx := iterCtx(t, iterHelpers+tc.ran)
			b := &book{keys: []string{"a"}, vals: []int32{1}}
			ctx.VM().Set("l", wrapLedger(ctx, "Ledger", b))
			ctx.VM().Set("c", wrapLedger(ctx, "Chart", b))
			ctx.VM().Set("g", wrapLedger(ctx, "Bag", b))
			ctx.VM().Set("r", jsbinding.WrapAs[rows](ctx, &grid{cells: []string{"p", "q"}}))
			runAll(t, ctx, tc.rows...)
		})
	}
}

// asked is a ledger that writes down the indices it is asked for.
type asked struct {
	book
	at []int
}

func (a *asked) InterfaceName() string { return "Ledger" }
func (a *asked) EntryAt(i int) (string, int32, bool) {
	a.at = append(a.at, i)
	return a.book.EntryAt(i)
}

// Each next asks the engine once, for the pair at the iterator's own index,
// and making an iterator asks nothing: so iterating costs in proportion to
// the pairs. One that is done asks again for the index it stopped at.
func TestPairIteration_AsksOnceForEachNext(t *testing.T) {
	for _, name := range []string{"entries", "keys", "values"} {
		ctx := iterCtx(t, iterHelpers)
		a := &asked{book: book{keys: []string{"a", "b", "c"}, vals: []int32{1, 2, 3}}}
		ctx.VM().Set("l", jsbinding.WrapAs[ledger](ctx, a))
		runAll(t, ctx, `var it = l.`+name+`(); true`)
		if len(a.at) != 0 {
			t.Errorf("%s: making the iterator asked for %v, want nothing", name, a.at)
		}
		runAll(t, ctx, `[...it].length === 3 && it.next().done`)
		if want := []int{0, 1, 2, 3, 3}; !slices.Equal(a.at, want) {
			t.Errorf("%s: iterating asked for %v, want %v", name, a.at, want)
		}
	}
}

type linked interface {
	EntryAt(index int) (element, node, bool)
}

// links is a pair iterable of an Element and a Node, whose objects do not say
// which interface they are of, but for the first value: that names one there
// is no binding of.
type links struct{}

func (links) EntryAt(i int) (element, node, bool) {
	if i == 0 {
		return &mute{}, &named{iface: "Nope"}, true
	}
	return &mute{}, &mute{}, i < 3
}

func linksCtx() *jsbinding.Ctx {
	ctx := domCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Links", Type: reflect.TypeFor[linked](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.PairIteration(i, linked.EntryAt, "entries", "keys", "values")
		}},
	})
	ctx.VM().Set("l", jsbinding.WrapAs[linked](ctx, links{}))
	return ctx
}

// A key and a value are wrapped as the types the iterable declares, which is
// all that says what an object is that does not name its interface.
func TestPairIteration_KeysAndValuesAreOfTheDeclaredTypes(t *testing.T) {
	runAll(t, linksCtx(),
		`var it = l.entries(); try { it.next() } catch (e) {} var pair = it.next().value; pair[0].madeBy === "Element" && pair[1].madeBy === "Node"`,
		`l.keys().next().value.madeBy === "Element"`,
		`it = l.values(); try { it.next() } catch (e) {} it.next().value.madeBy === "Node"`)
}

// The index moves on before the pair is given to the script, as Web IDL has
// it: a pair that cannot be is an error once, and not at each next.
func TestPairIteration_GoesOnAfterAPairThatCannotBeWrapped(t *testing.T) {
	runAll(t, linksCtx(),
		`var it = l.values(), threw = false; try { it.next() } catch (e) { threw = e instanceof TypeError } threw`,
		`!it.next().done && !it.next().done && it.next().done`)
}

// What SameAs and ArrayIteration give an interface is its prototype's own
// property, as an operation is, and so hides a named property of its name
// (OwnProperties.Inherited).
func TestSameAsAndArrayIteration_AreThePrototypesOwn(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Bag", Type: reflect.TypeFor[ledger](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.SetIterator(i, "values", keysOf)
			i.SameAs("keys", "values")
		}},
		{Name: "Strip", Indexed: true, Type: reflect.TypeFor[rows](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.ArrayIteration("values", "keys", "entries", "forEach")
		}},
	})
	runAll(t, ctx,
		`Object.getOwnPropertyNames(Bag.prototype).sort().join() === "constructor,keys,values"`,
		`Object.getOwnPropertyNames(Strip.prototype).sort().join() === "constructor,entries,forEach,keys,values"`)
}
