package codegen_test

// CATH-124: entries() of a maplike, a setlike and an iterable yields pairs, and
// size is a number, not a function.

import (
	"strings"
	"testing"
)

// cath124IDL has a map, a map that cannot be changed, a set, a pair iterable, a
// value iterable, and a map whose values are objects.
const cath124IDL = `
[Exposed=Window] interface Item {};
[Exposed=Window] interface Scores { maplike<DOMString, long>; };
[Exposed=Window] interface Fixed { readonly maplike<DOMString, long>; };
[Exposed=Window] interface Tags { setlike<DOMString>; };
[Exposed=Window] interface Pairs { iterable<DOMString, long>; };
[Exposed=Window] interface Row {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  iterable<DOMString>;
};
[Exposed=Window] interface Shelf { readonly maplike<DOMString, Item>; };
`

// size is read as an attribute is: the binding gives the number, not a
// function that would give it. Nothing assigns to it.
func TestCATH124_SizeIsAValue(t *testing.T) {
	src, diag := bindingsOf(t, cath124IDL)
	wantNoDiagnostics(t, diag)
	for _, binding := range []string{"Scores", "Fixed", "Tags", "Shelf"} {
		get := sliceBetween(src, "func (b *"+binding+"Binding) Get(key string) goja.Value {", "\n}\n")
		wantSource(t, get, "case \"size\":\n\t\treturn b.ctx.VM().ToValue(b.impl.Size())\n")
		if set := setMethod(t, src, binding); strings.Contains(set, `"size"`) {
			t.Errorf("%s: size can be assigned to:\n%s", binding, set)
		}
	}
	// An iterable has no size, of pairs or of values.
	if strings.Contains(sliceBetween(src, "type PairsBinding struct", "type ScoresBinding struct"), `"size"`) {
		t.Errorf("an iterable has a size:\n%s", src)
	}
}

// cath124Runner drives the generated bindings from JavaScript. pairs is an
// ordered map that every kind of declaration here can be read from.
const cath124Runner = `package gen

import (
	"iter"
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type pairs[K comparable, V any] struct {
	keys []K
	vals []V
}

func (p *pairs[K, V]) Get(k K) (v V) {
	if i := slices.Index(p.keys, k); i >= 0 {
		return p.vals[i]
	}
	return v
}
func (p *pairs[K, V]) Has(k K) bool         { return slices.Contains(p.keys, k) }
func (p *pairs[K, V]) Keys() iter.Seq[K]    { return slices.Values(p.keys) }
func (p *pairs[K, V]) Values() iter.Seq[V]  { return slices.Values(p.vals) }
func (p *pairs[K, V]) Size() int            { return len(p.keys) }
func (p *pairs[K, V]) Set(k K, v V)         { p.keys, p.vals = append(p.keys, k), append(p.vals, v) }
func (p *pairs[K, V]) Delete(K)             {}
func (p *pairs[K, V]) Clear()               { p.keys, p.vals = nil, nil }
func (p *pairs[K, V]) Entries() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for i, k := range p.keys {
			if !yield(k, p.vals[i]) {
				return
			}
		}
	}
}
func (p *pairs[K, V]) ForEach(fn func(V, K)) {
	for i, k := range p.keys {
		fn(p.vals[i], k)
	}
}

// fakeTags is a set: each value is its own key.
type fakeTags struct{ pairs[string, string] }

func (s *fakeTags) Add(v string) { s.Set(v, v) }

// fakeRow is a list, which is iterated by index.
type fakeRow struct{ pairs[uint32, string] }

func (r *fakeRow) LengthAttr() uint32    { return uint32(len(r.keys)) }
func (r *fakeRow) Index(i uint32) string { return r.Get(i) }

type fakeItem struct{}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	scores := &pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}
	vm.Set("scores", ctx.Wrap(scores, func() goja.DynamicObject { return newScoresBinding(ctx, scores) }))
	fixed := &pairs[string, int32]{[]string{"k"}, []int32{7}}
	vm.Set("fixed", ctx.Wrap(fixed, func() goja.DynamicObject { return newFixedBinding(ctx, fixed) }))
	tags := &fakeTags{pairs[string, string]{[]string{"x", "y"}, []string{"x", "y"}}}
	vm.Set("tags", ctx.Wrap(tags, func() goja.DynamicObject { return newTagsBinding(ctx, tags) }))
	both := &pairs[string, int32]{[]string{"a", "b"}, []int32{1, 2}}
	vm.Set("pairs", ctx.Wrap(both, func() goja.DynamicObject { return newPairsBinding(ctx, both) }))
	row := &fakeRow{pairs[uint32, string]{[]uint32{0, 1}, []string{"p", "q"}}}
	vm.Set("row", ctx.Wrap(row, func() goja.DynamicObject { return newRowBinding(ctx, row) }))
	item := &fakeItem{}
	vm.Set("item", ctx.Wrap(item, func() goja.DynamicObject { return newItemBinding(ctx, item) }))
	shelf := &pairs[string, Item]{[]string{"it", "none"}, []Item{item, nil}}
	vm.Set("shelf", ctx.Wrap(shelf, func() goja.DynamicObject { return newShelfBinding(ctx, shelf) }))

	check := func(js string) {
		t.Helper()
		holds(t, vm, js)
	}
	// entries() yields each [key, value], in order.
	check("JSON.stringify([...scores.entries()]) === '[[\"a\",1],[\"b\",2]]'")
	check("JSON.stringify([...fixed.entries()]) === '[[\"k\",7]]'")
	check("JSON.stringify([...pairs.entries()]) === '[[\"a\",1],[\"b\",2]]'")
	// Of a set, each value twice. Of a list, each index and its value.
	check("JSON.stringify([...tags.entries()]) === '[[\"x\",\"x\"],[\"y\",\"y\"]]'")
	check("JSON.stringify([...row.entries()]) === '[[0,\"p\"],[1,\"q\"]]'")
	// Each pair is an array of its own, and what is in it converts as any
	// result does: an object is the wrapper the script already has.
	check("var e = shelf.entries(); Array.isArray(e[0]) && e[0].length === 2 && e[0][0] === 'it' && e[0][1] === item")
	check("e[1][0] === 'none' && e[1][1] === null")
	// keys() and values() are what they were.
	check("[...scores.keys()].join() === 'a,b' && [...scores.values()].join() === '1,2'")

	// size is the number, and follows the map.
	check("scores.size === 2 && typeof scores.size === 'number'")
	check("(scores.set('c', 3), scores.size) === 3")
	check("fixed.size === 1 && tags.size === 2 && shelf.size === 2")
	check("'size' in scores && Object.keys(scores).includes('size')")
	// Assigning to it does nothing.
	check("(scores.size = 9, scores.size) === 3")
	// An iterable has none.
	check("pairs.size === undefined && row.size === undefined")
}
`

func TestCATH124_EntriesAndSizeEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath124IDL, cath124Runner)
}
