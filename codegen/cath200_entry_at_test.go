package codegen_test

import (
	"strings"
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
	for _, gone := range []string{"Entries(", "Keys(", "Values(", "iter."} {
		if strings.Contains(layer1, gone) {
			t.Errorf("layer 1 of a pair iterable still has %s:\n%s", gone, layer1)
		}
	}
}

// fakePairs counts the pairs it is asked for, whichever way it is asked: at an
// index, or by a sequence, as it was before CATH-200.
const cath200Runner = `package gen

import (
	"iter"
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
	if i >= len(p.keys) {
		return "", 0, false
	}
	return p.keys[i], p.vals[i], true
}

func (p *fakePairs) Entries() iter.Seq2[string, int32] {
	return func(yield func(string, int32) bool) {
		for i, k := range p.keys {
			if p.read++; !yield(k, p.vals[i]) {
				return
			}
		}
	}
}

func (p *fakePairs) Keys() iter.Seq[string] {
	return func(yield func(string) bool) {
		p.Entries()(func(k string, _ int32) bool { return yield(k) })
	}
}

func (p *fakePairs) Values() iter.Seq[int32] {
	return func(yield func(int32) bool) {
		p.Entries()(func(_ string, v int32) bool { return yield(v) })
	}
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
	if strings.Contains(def, "i.IteratedBy(") {
		t.Errorf("an interface whose entries is its own member is iterated by it:\n%s", def)
	}

	const taken = `[Exposed=Window] interface Taken { undefined entryAt(); iterable<DOMString, long>; };`
	layer1, diags := both(t, taken)
	if n := strings.Count(layer1, "EntryAt("); n != 1 {
		t.Errorf("layer 1 has %d methods EntryAt, want the operation's alone:\n%s", n, layer1)
	}
	for layer, diag := range diags {
		if !diag.IsClean() {
			t.Errorf("%s: the iterable's EntryAt gives way to the operation's, which is no error:\n%s", layer, diag.Format())
		}
	}
	src, _ = bindingsOf(t, taken)
	def = definition(t, src, "Taken")
	wantSource(t, def, `rt.Operation(i, "entryAt", `, `rt.Operation(i, "forEach", `)
	for _, not := range []string{"rt.PairIteration(", "i.IteratedBy("} {
		if strings.Contains(def, not) {
			t.Errorf("%s is written, and EntryAt is not the iterable's:\n%s", not, def)
		}
	}
}
