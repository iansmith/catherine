package codegen_test

import (
	"fmt"
	"strings"
	"testing"
)

// CATH-179: an object whose interface declares maplike, setlike or iterable
// is iterable, and entries, keys and values return iterator objects (Web
// IDL's iterable, maplike and setlike declarations).
//
// The interfaces are a map, a set, two pair iterables, a value iterable, a
// child of a pair iterable, and a list with an indexed getter and no iterable
// declaration.
const cath179IDL = `
[Exposed=Window] interface Scores { maplike<DOMString, long>; };
[Exposed=Window] interface Tags { setlike<DOMString>; };
[Exposed=Window] interface Pairs { iterable<DOMString, long>; };
[Exposed=Window] interface Others { iterable<DOMString, long>; };
[Exposed=Window] interface MorePairs : Pairs { attribute DOMString extra; };
[Exposed=Window] interface Row {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  iterable<DOMString>;
};
[Exposed=Window] interface List {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
};
`

const cath179Runner = `package gen

import (
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeTags is a set: each value is its own key.
type fakeTags struct{ pairs[string, string] }

func (s *fakeTags) Add(v string) { s.Set(v, v) }

// fakeRow is a list, which is iterated by index.
type fakeRow struct{ pairs[uint32, string] }

func (r *fakeRow) LengthAttr() uint32    { return uint32(len(r.keys)) }
func (r *fakeRow) Index(i uint32) string { return r.Get(i) }

type fakeMore struct{ pairs[string, int32] }

func (*fakeMore) InterfaceName() string { return "MorePairs" }
func (*fakeMore) ExtraAttr() string     { return "" }
func (*fakeMore) SetExtraAttr(string)   {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	scores := &pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}
	vm.Set("scores", jsbinding.WrapAs[Scores](ctx, scores))
	tags := &fakeTags{pairs[string, string]{[]string{"x", "y"}, []string{"x", "y"}}}
	vm.Set("tags", jsbinding.WrapAs[Tags](ctx, tags))
	both := &pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}
	vm.Set("pairs", jsbinding.WrapAs[Pairs](ctx, both))
	// grow and drop change what the engine behind pairs has, as an engine
	// does between two steps of a script's iteration.
	vm.Set("grow", func(k string, v int32) { both.Set(k, v) })
	vm.Set("drop", func(i int) { both.keys, both.vals = slices.Delete(both.keys, i, i+1), slices.Delete(both.vals, i, i+1) })
	vm.Set("others", jsbinding.WrapAs[Others](ctx, &pairs[string, int32]{[]string{"o"}, []int32{9}}))
	vm.Set("more", jsbinding.WrapAs[Pairs](ctx, &fakeMore{pairs[string, int32]{[]string{"m"}, []int32{5}}}))
	row := &fakeRow{pairs[uint32, string]{[]uint32{0, 1}, []string{"p", "q"}}}
	vm.Set("row", jsbinding.WrapAs[Row](ctx, row))
	vm.Set("list", jsbinding.WrapAs[List](ctx, &fakeRow{pairs[uint32, string]{[]uint32{0, 1}, []string{"l", "m"}}}))

	// Each row is run whatever became of the one before it.
	check := func(js string) {
		t.Helper()
		if v, err := vm.RunString(js); err != nil {
			t.Errorf("%s: %v", js, err)
		} else if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}
	throws := func(js string) {
		t.Helper()
		throwsTypeError(t, vm, js)
	}
	check("var s = JSON.stringify, proto = Object.getPrototypeOf, tag = function (o) { return Object.prototype.toString.call(o) }; true")
	check("var desc = function (o, k) { var p = Object.getOwnPropertyDescriptor(o, k); return [p.writable, p.enumerable, p.configurable].join() }; true")
	check("var iteratorProto = proto(proto([][Symbol.iterator]())); true")

	// The object is iterable: the entries of a map and of a pair iterable,
	// the values of a set and of a value iterable.
	check("s([...scores]) === '[[\"a\",1],[\"b\",2]]'")
	check("s([...pairs]) === '[[\"a\",1],[\"b\",2]]'")
	check("s([...tags]) === '[\"x\",\"y\"]'")
	check("s([...row]) === '[\"p\",\"q\"]'")
	check("var seen = []; for (const e of scores) { seen.push(e[0] + e[1]) } seen.join() === 'a1,b2'")
	check("s(Array.from(pairs)) === '[[\"a\",1],[\"b\",2]]' && s(new Map(scores).get('b')) === '2'")

	// Symbol.iterator is the function entries is, of a map and a pair
	// iterable, and the function values is, of a set; and a set's keys is its
	// values. It is written and defined again, and not listed.
	check("Scores.prototype[Symbol.iterator] === Scores.prototype.entries")
	check("Pairs.prototype[Symbol.iterator] === Pairs.prototype.entries")
	check("Tags.prototype[Symbol.iterator] === Tags.prototype.values && Tags.prototype.keys === Tags.prototype.values")
	check("Tags.prototype.entries !== Tags.prototype.values && Scores.prototype.keys !== Scores.prototype.values")
	for _, name := range []string{"Scores", "Pairs", "Tags", "Row"} {
		check("desc(" + name + ".prototype, Symbol.iterator) === 'true,false,true'")
		for _, method := range []string{"entries", "keys", "values", "forEach"} {
			check("desc(" + name + ".prototype, '" + method + "') === 'true,true,true'")
		}
	}
	check("Pairs.prototype.entries.name === 'entries' && Pairs.prototype.entries.length === 0")
	check("Pairs.prototype.keys.name === 'keys' && Pairs.prototype.values.name === 'values' && Pairs.prototype.keys.length === 0")
	check("Scores.prototype.entries.name === 'entries' && Scores.prototype.keys.name === 'keys' && Scores.prototype.values.length === 0")
	check("Tags.prototype.values.name === 'values' && Tags.prototype.entries.name === 'entries' && Tags.prototype.values.length === 0")

	// Of a value iterable they are Array.prototype's, the same functions.
	check("Row.prototype[Symbol.iterator] === Array.prototype.values")
	check("Row.prototype.entries === Array.prototype.entries && Row.prototype.keys === Array.prototype.keys")
	check("Row.prototype.values === Array.prototype.values && Row.prototype.forEach === Array.prototype.forEach")
	check("s([...row.entries()]) === '[[0,\"p\"],[1,\"q\"]]' && s([...row.keys()]) === '[0,1]' && s([...row.values()]) === '[\"p\",\"q\"]'")
	check("var got = []; row.forEach(function (v, i, o) { got.push(v + i + (o === row)) }); got.join() === 'p0true,q1true'")
	check("tag(row.entries()) === '[object Array Iterator]'")

	// entries, keys and values return iterator objects: next gives a value
	// and whether it is done, and an iterator is itself iterable.
	for _, o := range []string{"scores", "tags", "pairs"} {
		for _, method := range []string{"entries", "keys", "values"} {
			check("var it = " + o + "." + method + "(); typeof it.next === 'function' && it[Symbol.iterator]() === it && !Array.isArray(it)")
			check("var r = " + o + "." + method + "().next(); r.done === false && Object.keys(r).sort().join() === 'done,value'")
		}
	}
	check("var it = pairs.entries(); s([it.next(), it.next(), it.next()]) === '[{\"value\":[\"a\",1],\"done\":false},{\"value\":[\"b\",2],\"done\":false},{\"done\":true}]'")
	check("var r = pairs.entries(); r.next(); r.next(); var last = r.next(); last.done === true && last.value === undefined && 'value' in last")
	check("s([...pairs.keys()]) === '[\"a\",\"b\"]' && s([...pairs.values()]) === '[1,2]'")
	check("s([...scores.keys()]) === '[\"a\",\"b\"]' && s([...scores.values()]) === '[1,2]' && s([...scores.entries()]) === '[[\"a\",1],[\"b\",2]]'")
	check("s([...tags.keys()]) === '[\"x\",\"y\"]' && s([...tags.values()]) === '[\"x\",\"y\"]' && s([...tags.entries()]) === '[[\"x\",\"x\"],[\"y\",\"y\"]]'")
	// Each pair is an array of its own.
	check("var a = pairs.entries().next().value, b = pairs.entries().next().value; Array.isArray(a) && a !== b && a.length === 2")

	// A map's are Map iterators and a set's Set iterators, as Map's and
	// Set's own are.
	check("tag(scores.entries()) === '[object Map Iterator]' && tag(scores.keys()) === '[object Map Iterator]' && tag(scores.values()) === '[object Map Iterator]'")
	check("tag(tags.entries()) === '[object Set Iterator]' && tag(tags.values()) === '[object Set Iterator]'")
	check("proto(scores.entries()) === proto(new Map().entries()) && proto(tags.values()) === proto(new Set().values())")

	// A pair iterable's are default iterator objects: their prototype is the
	// interface's iterator prototype object, which is one object, inherits
	// from %Iterator.prototype%, says what it is, and has next.
	check("tag(pairs.entries()) === '[object Pairs Iterator]' && tag(others.keys()) === '[object Others Iterator]'")
	check("var ip = proto(pairs.entries()); ip === proto(pairs.keys()) && ip === proto(pairs.values()) && ip !== proto(others.entries())")
	check("proto(ip) === iteratorProto && ip !== iteratorProto")
	check("desc(ip, 'next') === 'true,true,true' && ip.next.name === 'next' && ip.next.length === 0")
	check("desc(ip, Symbol.toStringTag) === 'false,false,true' && ip[Symbol.toStringTag] === 'Pairs Iterator'")
	check("Object.getOwnPropertyNames(pairs.entries()).length === 0 && !pairs.entries().hasOwnProperty('next')")
	// next is for a default iterator object of its interface.
	throws("ip.next.call({})")
	throws("ip.next.call(pairs)")
	throws("ip.next.call(others.entries())")
	throws("ip.next.call(scores.entries())")
	throws("ip.next.call(undefined)")
	check("s(ip.next.call(pairs.values())) === '{\"value\":1,\"done\":false}'")
	// An interface that inherits from the pair iterable has its iterators.
	check("more instanceof MorePairs && s([...more]) === '[[\"m\",5]]' && tag(more.keys()) === '[object Pairs Iterator]'")
	check("!MorePairs.prototype.hasOwnProperty('entries') && !MorePairs.prototype.hasOwnProperty(Symbol.iterator)")

	// The methods are for an object of the interface.
	throws("Pairs.prototype.entries.call({})")
	throws("Pairs.prototype[Symbol.iterator].call(others)")
	throws("Pairs.prototype.keys.call(scores)")
	throws("Scores.prototype.entries.call(pairs)")
	throws("Scores.prototype.values.call({})")
	throws("Tags.prototype.values.call(scores)")
	throws("Tags.prototype[Symbol.iterator].call(undefined)")

	// What a map and a set are otherwise is as it was: functions and an
	// accessor of the prototype, for an object of the interface.
	check("typeof Scores.prototype.forEach === 'function' && typeof Scores.prototype.get === 'function' && typeof Scores.prototype.has === 'function'")
	check("typeof Scores.prototype.set === 'function' && typeof Tags.prototype.add === 'function' && typeof Tags.prototype.clear === 'function'")
	check("typeof Object.getOwnPropertyDescriptor(Scores.prototype, 'size').get === 'function' && scores.size === 2")
	throws("Scores.prototype.get.call({}, 'a')")
	throws("Scores.prototype.forEach.call(pairs, function () {})")
	throws("Object.getOwnPropertyDescriptor(Scores.prototype, 'size').get.call({})")
	check("var got = []; scores.forEach(function (v, k, o) { got.push(k + v + (o === scores)) }); got.join() === 'a1true,b2true'")
	check("var got = []; pairs.forEach(function (v, k, o) { got.push(k + v + (o === pairs)) }); got.join() === 'a1true,b2true'")

	// A default iterator object reads the pairs the object has when next is
	// called, at its own index (the iterator prototype object's next).
	check("var it = pairs.entries(); it.next(); grow('c', 3); s([...it]) === '[[\"b\",2],[\"c\",3]]'")
	check("var it = pairs.keys(); it.next(); drop(0); s([it.next().value, it.next().done]) === '[\"c\",true]'")
	check("grow('d', 4); s(it.next()) === '{\"value\":\"d\",\"done\":false}' && it.next().done")
	check("var it = pairs.values(); drop(0); drop(0); drop(0); it.next().done === true && (grow('a', 1), grow('b', 2), s([...it]) === '[1,2]')")

	// An object with an indexed getter and no iterable declaration is
	// iterated as it was, and has none of the methods.
	check("s([...list]) === '[\"l\",\"m\"]' && List.prototype[Symbol.iterator] === Array.prototype.values")
	check("list.entries === undefined && list.keys === undefined && list.values === undefined && list.forEach === undefined")

	// size is the prototype's, so a map has nothing of its own to list.
	check("JSON.stringify(scores) === '{}' && JSON.stringify(tags) === '{}' && Object.keys(scores).length === 0")

	// Each kind is what a for-of goes over, and an object has what its
	// prototype has.
	check("var seen = []; for (const e of pairs) { seen.push(e[0] + e[1]) } seen.join() === 'a1,b2'")
	check("var seen = []; for (const e of tags) { seen.push(e) } seen.join() === 'x,y'")
	check("var seen = []; for (const e of row) { seen.push(e) } seen.join() === 'p,q'")
	check("scores[Symbol.iterator] === scores.entries && pairs[Symbol.iterator] === pairs.entries && more[Symbol.iterator] === more.entries")
	check("tags[Symbol.iterator] === tags.values && tags.keys === tags.values && row[Symbol.iterator] === row.values")

	// A set is otherwise as it was too, and so is all of what a map, a set
	// and a pair iterable have: each is for an object of its interface, and
	// does nothing to another.
	check("tags.size === 2 && tags.has('x') && !tags.has('z') && typeof Tags.prototype.delete === 'function' && typeof Tags.prototype.has === 'function'")
	check("var got = []; tags.forEach(function (v, k, o) { got.push(v + k + (o === tags)) }); got.join() === 'xxtrue,yytrue'")
	throws("Scores.prototype.set.call({}, 'q', 1)")
	throws("Scores.prototype.set.call(pairs, 'q', 1)")
	throws("Scores.prototype.delete.call(tags, 'x')")
	check("typeof Scores.prototype.delete === 'function' && Scores.prototype.delete.call(scores, 'zz') === undefined")
	throws("Scores.prototype.clear.call(pairs)")
	throws("Scores.prototype.has.call({}, 'a')")
	throws("Tags.prototype.add.call(scores, 'q')")
	throws("Tags.prototype.delete.call({}, 'x')")
	check("Tags.prototype.delete.call(tags, 'zz') === undefined")
	throws("Tags.prototype.clear.call(scores)")
	throws("Tags.prototype.has.call(pairs, 'a')")
	throws("Tags.prototype.forEach.call(scores, function () {})")
	throws("Object.getOwnPropertyDescriptor(Tags.prototype, 'size').get.call(scores)")
	throws("Pairs.prototype.forEach.call(others, function () {})")
	throws("Pairs.prototype.forEach.call({}, function () {})")
	check("scores.size === 2 && tags.size === 2 && s([...pairs.keys()]) === '[\"a\",\"b\"]'")
}
`

func TestCATH179_IterationEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath179IDL, cath179Runner)
}

// What a map's and a set's iterators do not do as Web IDL has it (CATH-196):
// a Map iterator is made over the entries the map has when entries, keys or
// values is called, and does not follow the map after. Web IDL's follows it,
// as a Map's own does.
const cath179SnapshotRunner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeTags struct{ pairs[string, string] }

func (s *fakeTags) Add(v string) { s.Set(v, v) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("scores", jsbinding.WrapAs[Scores](ctx, &pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}))
	vm.Set("tags", jsbinding.WrapAs[Tags](ctx, &fakeTags{pairs[string, string]{[]string{"x", "y"}, []string{"x", "y"}}}))
	// Web IDL: b, z.
	holds(t, vm, "var it = scores.keys(); it.next(); scores.set('z', 26); [...it].join() === 'b'")
	holds(t, vm, "[...scores.keys()].join() === 'a,b,z'")
	// Web IDL: x, y, w.
	holds(t, vm, "var it = tags.values(); tags.add('w'); [...it].join() === 'x,y'")
	// Web IDL: nothing.
	holds(t, vm, "var it = scores.entries(); scores.clear(); [...it].length === 3 && scores.size === 0")
}
`

func TestCATH179_AMapsIteratorIsOfTheEntriesItHadWhenMade(t *testing.T) {
	runGeneratedJS(t, cath179IDL, cath179SnapshotRunner)
}

// keys of a setlike is its values under a second name only where it has
// values: where a member the interface declares took that method's place,
// keys returns a Set iterator of its own.
func TestCATH179_ASetlikesKeysWhereItsValuesIsAnothers(t *testing.T) {
	src, _ := bindingsOf(t, `[Exposed=Window] interface S { undefined values(); setlike<DOMString>; };`)
	def := definition(t, src, "S")
	if want := `rt.SetIterator(i, "keys", func(impl S) any { return impl.Keys() })`; !strings.Contains(def, want) {
		t.Errorf("keys is not an iterator of its own:\n%s\nwant:\n%s", def, want)
	}
	for _, not := range []string{"i.SameAs(", "i.IteratedBy(", `rt.SetIterator(i, "values"`} {
		if strings.Contains(def, not) {
			t.Errorf("%s is written, and the setlike's values is not the interface's:\n%s", not, def)
		}
	}
}

// A member the interface declares under the name of an iteration method is
// the interface's, on a value iterable as on any: Array.prototype's is not
// put over it.
func TestCATH179_AValueIterablesValuesWhereTheInterfaceDeclaresOne(t *testing.T) {
	src, diag := bindingsOf(t, `[Exposed=Window] interface V {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  undefined values();
  iterable<DOMString>;
};`)
	def := definition(t, src, "V")
	if want := `i.ArrayIteration("keys", "entries", "forEach")`; !strings.Contains(def, want) {
		t.Errorf("the iteration methods are not %s:\n%s\n%s", want, def, diag.Format())
	}
	if !strings.Contains(def, "impl.Values()") {
		t.Errorf("the declared values is not the interface's:\n%s", def)
	}
}

// What an iterable is on an interface with an indexed getter, end to end: a
// pair iterable on one is iterated by its entries, and not by its indices,
// which a script still reads; a value iterable on an interface that inherits
// its getter has the Array's methods, and the iterator its ancestor's
// prototype has.
const cath179IndexedIDL = `
[Exposed=Window] interface PairIdx {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  iterable<DOMString, long>;
};
[Exposed=Window] interface Base {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface ValKid : Base { iterable<DOMString>; };
`

const cath179IndexedRunner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakePairIdx struct{ pairs[string, int32] }

func (p *fakePairIdx) LengthAttr() uint32    { return uint32(len(p.keys)) }
func (p *fakePairIdx) Index(i uint32) string { return fmt.Sprint("i", i) }

type fakeValKid struct{ pairs[uint32, string] }

func (*fakeValKid) InterfaceName() string   { return "ValKid" }
func (r *fakeValKid) LengthAttr() uint32    { return uint32(len(r.keys)) }
func (r *fakeValKid) Index(i uint32) string { return r.Get(i) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("pairIdx", jsbinding.WrapAs[PairIdx](ctx, &fakePairIdx{pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}}))
	vm.Set("valKid", jsbinding.WrapAs[ValKid](ctx, &fakeValKid{pairs[uint32, string]{[]uint32{0, 1}, []string{"p", "q"}}}))
	holds(t, vm, "JSON.stringify([...pairIdx]) === '[[\"a\",1],[\"b\",2]]'")
	holds(t, vm, "PairIdx.prototype[Symbol.iterator] === PairIdx.prototype.entries && pairIdx[Symbol.iterator] !== Array.prototype.values")
	holds(t, vm, "pairIdx.length === 2 && pairIdx[0] === 'i0' && pairIdx[1] === 'i1'")
	holds(t, vm, "JSON.stringify([...valKid]) === '[\"p\",\"q\"]' && JSON.stringify([...valKid.entries()]) === '[[0,\"p\"],[1,\"q\"]]'")
	holds(t, vm, "ValKid.prototype.values === Array.prototype.values && ValKid.prototype.forEach === Array.prototype.forEach")
	holds(t, vm, "valKid[Symbol.iterator] === Array.prototype.values && !Object.prototype.hasOwnProperty.call(ValKid.prototype, Symbol.iterator)")
}
`

func TestCATH179_AnIterableOnAnInterfaceWithAnIndexedGetterEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath179IndexedIDL, cath179IndexedRunner)
}

// A pair iterator must not be declared on an interface that supports indexed
// properties (Web IDL, "Iterable declarations"), and a maplike or a setlike
// interface and those it inherits from must not have an indexed property
// getter ("Maplike declarations", "Setlike declarations"): the generator says
// so of one that is (and of a pair iterable that only inherits the getter,
// that it does), whose Symbol.iterator is its entries, or its values, and
// not the indices'. Where the interface declares a member of that name itself
// the indices' is left, and only the declaration is reported. A value
// iterable is of the indexed properties, and nothing is said of one on the
// interface that has the getter; of one whose getter is an ancestor's, that
// it has its methods all the same.
func TestCATH179_AnIterableThatIsNotOfTheIndicesWithAnIndexedGetterIsReported(t *testing.T) {
	const indexed = `
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
`
	const idl = `[Exposed=Window] interface PairIdx {` + indexed + `  iterable<DOMString, long>; };
[Exposed=Window] interface Under : PairIdx {};
[Exposed=Window] interface Kid : Base { iterable<DOMString, long>; };
[Exposed=Window] interface Base {` + indexed + `};
[Exposed=Window] interface Fine { iterable<DOMString, long>; };
[Exposed=Window] interface FineMap { maplike<DOMString, long>; };
[Exposed=Window] interface FineSet { setlike<DOMString>; };
[Exposed=Window] interface Mapped {` + indexed + `  maplike<DOMString, long>; };
[Exposed=Window] interface SetKid : Base { setlike<DOMString>; };
[Exposed=Window] interface Own {` + indexed + `  undefined entries();
  iterable<DOMString, long>; };
[Exposed=Window] interface Row {` + indexed + `  iterable<DOMString>; };
[Exposed=Window] interface ValKid : Base { iterable<DOMString>; };`
	src, diag := bindingsOf(t, idl)
	const not = " is declared on an interface with an indexed property getter, which Web IDL does not allow"
	for name, what := range map[string]string{
		"PairIdx": "a pair iterable" + not + " — it is iterated by its entries and not by its indices",
		// Its getter is an ancestor's, and an interface supports indexed
		// properties where it defines one: only what is done is said.
		"Kid":    "a pair iterable is declared on an interface that inherits an indexed property getter — it is iterated by its entries and not by its indices",
		"Mapped": "a maplike" + not + " — it is iterated by its entries and not by its indices",
		"SetKid": "a setlike" + not + " — it is iterated by its values and not by its indices",
		"Own":    "a pair iterable" + not,
		// A value iterator is to be declared only on an interface that
		// supports indexed properties, and this one inherits its getter:
		// by the same reading, only what is done is said.
		"ValKid": "a value iterable is declared on an interface that inherits an indexed property getter — it is given the iteration methods of the indexed properties all the same",
	} {
		wantWarning(t, diag, fmt.Sprintf("interface %q: %s", name, what))
	}
	if n := strings.Count(diag.Format(), not); n != 4 {
		t.Errorf("the declaration is said not to be allowed %d times, want 4 (PairIdx, Mapped, SetKid and Own):\n%s", n, diag.Format())
	}
	if n := strings.Count(diag.Format(), " indexed property getter"); n != 6 {
		t.Errorf("an indexed getter is named %d times, want 6 (those, Kid and ValKid):\n%s", n, diag.Format())
	}
	// Each is iterated by its entries, or its values, all the same; and the
	// one whose entries is its own member is not.
	for name, by := range map[string]string{"PairIdx": `i.IteratedBy("entries")`, "Mapped": `i.IteratedBy("entries")`, "SetKid": `i.IteratedBy("values")`} {
		if def := definition(t, src, name); !strings.Contains(def, by) {
			t.Errorf("%s has no %s:\n%s", name, by, def)
		}
	}
	if def := definition(t, src, "ValKid"); !strings.Contains(def, `i.ArrayIteration(`) {
		t.Errorf("ValKid has no iteration methods:\n%s", def)
	}
	if def := definition(t, src, "Own"); strings.Contains(def, "i.IteratedBy(") {
		t.Errorf("Own, whose entries is a member it declares, is iterated by it:\n%s", def)
	}
}
