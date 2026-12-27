package codegen_test

import (
	"testing"
)

// CATH-200: the engine gives the pair a pair iterable has at an index
// (EntryAt), and that is what the iterators entries, keys and values return
// read. Before, it gave each as a sequence, which can only be walked from its
// start: iterating n pairs walked about n²/2 of them.

const cath200IDL = `
[Exposed=Window] interface Pairs { iterable<DOMString, long>; };
`

// The engine is asked for the pair at an index, in place of the three
// sequences.
func TestCATH200_Layer1AsksForTheEntryAtAnIndex(t *testing.T) {
	t.Parallel()
	layer1, diags := both(t, cath200IDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	wantSource(t, layer1, "EntryAt(Index int) (string, int32, bool)", "ForEach(Fn func(int32, string))")
	wantCounts(t, layer1, map[string]int{"Entries(": 0, "Keys(": 0, "Values(": 0, "iter.": 0})
}

// fakePairs counts what it is asked for.
const cath200Runner = `package gen

import (
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakePairs struct {
	pairs[string, int32]
	read int
}

func (p *fakePairs) EntryAt(i int) (k string, v int32, ok bool) {
	p.read++
	return p.pairs.EntryAt(i)
}

// insert puts a pair at the index at, and remove takes away the one there.
func (p *fakePairs) insert(at int, k string, v int32) {
	p.keys, p.vals = slices.Insert(p.keys, at, k), slices.Insert(p.vals, at, v)
}

func (p *fakePairs) remove(at int) {
	p.keys, p.vals = slices.Delete(p.keys, at, at+1), slices.Delete(p.vals, at, at+1)
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	pairs := &fakePairs{}
	vm.Set("pairs", jsbinding.WrapAs[Pairs](ctx, pairs))
	vm.Set("insert", pairs.insert)
	vm.Set("remove", pairs.remove)
`

// Iterating n pairs costs in proportion to n: each is asked for once, and
// there is one more question, whose answer is that there are no more.
func TestCATH200_IteratingReadsEachPairOnce(t *testing.T) {
	runGeneratedJS(t, cath200IDL, cath200Runner+`
	const n = 500
	for i := range int32(n) {
		pairs.Set("k", i)
	}
	for _, js := range []string{"[...pairs]", "[...pairs.entries()]", "[...pairs.keys()]", "[...pairs.values()]"} {
		pairs.read = 0
		holds(t, vm, js+".length === 500")
		if pairs.read != n+1 {
			t.Errorf("%s of %d pairs had the engine give %d, want %d", js, n, pairs.read, n+1)
		}
	}
}
`)
}

// What a script sees of a list that changes while it is iterated is what Web
// IDL's index into the live list gives, the odd parts included: a pair is
// skipped where one before it was taken away, and comes up twice where one
// was put in before it.
func TestCATH200_AnIterationFollowsTheListByItsIndex(t *testing.T) {
	runGeneratedJS(t, cath200IDL, cath200Runner+`
	for _, tc := range []struct{ name, change, want string }{
		{"nothing changes", "", "a1,b2,c3,d4"},
		{"the pair ahead is removed", "remove(2)", "a1,b2,d4"},
		{"the pair it is at is removed: the next is skipped", "remove(1)", "a1,b2,d4"},
		{"pairs are put in ahead", "insert(2, 'e', 5); insert(3, 'f', 6)", "a1,b2,e5,f6,c3,d4"},
		{"a pair is put in behind: the one it is at comes again", "insert(0, 'x', 9)", "a1,b2,b2,c3,d4"},
		{"a pair is put in at the end", "insert(4, 'e', 5)", "a1,b2,c3,d4,e5"},
		{"all of them are removed", "remove(3); remove(2); remove(1); remove(0)", "a1,b2"},
	} {
		pairs.keys, pairs.vals = []string{"a", "b", "c", "d"}, []int32{1, 2, 3, 4}
		v, err := vm.RunString("(function () { var seen = [], done = false; for (const [k, v] of pairs) { seen.push(k + v); if (k === 'b' && !done) { done = true; " + tc.change + " } } return seen.join() })()")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		} else if got := v.String(); got != tc.want {
			t.Errorf("%s: the loop saw %s, want %s", tc.name, got, tc.want)
		}
	}
}
`)
}

// An interface that declares a pair iterable of other types than the one it
// inherits has an EntryAt of its own, under its own name, beside the
// inherited one; and each prototype's methods read their own.
func TestCATH200_AChildsPairIterableOfOtherTypes(t *testing.T) {
	runGeneratedJS(t, cath200IDL+`
[Exposed=Window] interface Words : Pairs { iterable<DOMString, DOMString>; };
`, `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeWords struct{}

func (fakeWords) InterfaceName() string { return "Words" }
func (fakeWords) EntryAt(i int) (string, int32, bool) { return "n", 7, i < 1 }
func (fakeWords) WordsEntryAt(i int) (string, string, bool) { return "w", "seven", i < 2 }
func (fakeWords) ForEach(func(int32, string)) {}
func (fakeWords) WordsForEach(func(string, string)) {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("words", jsbinding.WrapAs[Words](ctx, fakeWords{}))
	holds(t, vm, "JSON.stringify([...words]) === '[[\"w\",\"seven\"],[\"w\",\"seven\"]]'")
	holds(t, vm, "JSON.stringify([...Pairs.prototype.entries.call(words)]) === '[[\"n\",7]]'")
}
`)
}

// A member the interface declares under the name of one of the three takes
// that one's place, and the others are iterators all the same: they no longer
// have a method each. One that takes the name of EntryAt leaves none of them
// anything to read.
func TestCATH200_WhereAMemberHasTheName(t *testing.T) {
	t.Parallel()
	src, diag := bindingsOf(t, `[Exposed=Window] interface Own { undefined entries(); iterable<DOMString, long>; };`)
	def := definition(t, src, "Own")
	wantSource(t, def, `rt.Operation(i, "entries", `, `return impl.EntryAt(index) }, "values", "keys")`)
	wantWarning(t, diag, `interface "Own": binding "entries" skipped — collides with an existing member`)
	wantCounts(t, def, map[string]int{"i.IteratedBy(": 0})

	src, diag = bindingsOf(t, `[Exposed=Window] interface All { undefined entries(); undefined keys(); undefined values(); iterable<DOMString, long>; };`)
	wantCounts(t, definition(t, src, "All"), map[string]int{"rt.PairIteration(": 0})
	if errs := diag.Errors(); len(errs) != 0 {
		t.Errorf("unexpected errors:\n%s", diag.Format())
	}

	// The iterable's keys hides an attribute of that name further up.
	src, diag = bindingsOf(t, `
[Exposed=Window] interface Base { attribute DOMString keys; };
[Exposed=Window] interface List : Base { iterable<DOMString, long>; };
[Exposed=Window] interface Doc { [PutForwards=keys] readonly attribute List list; };
`)
	wantNoSetter(t, src, "Doc", "list")
	wantWarning(t, diag, `interface "Doc": [PutForwards=keys] on attribute "list" ignored — "keys" of interface "List" is not an attribute`)

	const taken = `[Exposed=Window] interface Taken { undefined entryAt(); iterable<DOMString, long>; };`
	layer1, diags := both(t, taken)
	wantCounts(t, layer1, map[string]int{"EntryAt(": 1})
	for layer, diag := range diags {
		if !diag.IsClean() {
			t.Errorf("%s: the iterable's EntryAt gives way to the operation's, which is no error:\n%s", layer, diag.Format())
		}
	}
	src, diag = bindingsOf(t, taken)
	wantWarning(t, diag, `interface "Taken": iterable method "EntryAt" conflicts with existing member — this declaration gives it no values, keys, entries`)
	def = definition(t, src, "Taken")
	wantSource(t, def, `rt.Operation(i, "entryAt", `, `rt.Operation(i, "forEach", `)
	wantCounts(t, def, map[string]int{"rt.PairIteration(": 0, "i.IteratedBy(": 0})
}
