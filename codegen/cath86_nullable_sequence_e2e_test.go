package codegen_test

// CATH-86: nullable primitives and sequences, as arguments, settable attributes
// and results. Each test generates from the IDL below, compiles the output with
// a fake implementation, and drives it from JavaScript.

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

const cath86IDL = `
[Exposed=Window]
interface A {
  attribute DOMString? crossOrigin;
  attribute long? tabStop;
  attribute FrozenArray<A> kids;
  readonly attribute FrozenArray<DOMString> labels;
  undefined take(sequence<DOMString> names, DOMString? maybe, long? n);
  undefined adopt(sequence<A> kids);
  sequence<A> children();
  DOMString? maybe();
  undefined log(DOMString... parts);
  undefined each(sequence<double>... rows);
  getter DOMString? item(unsigned long index);
};
`

// cath86Runner is the package-gen side: a fake A that records what it is given,
// three wrapped instances (a, k1, k2), and helpers for the cases below.
const cath86Runner = `package gen

import (
	"reflect"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type e2eEnv struct{}

func (e2eEnv) Root() any                   { return nil }
func (e2eEnv) Construct(string, []any) any { return nil }

type fakeA struct {
	cross   *string
	tab     *int32
	kids    []any
	labels  []string
	names   []string
	maybe   *string
	n       *int32
	adopted []any
	parts   []string
	rows    [][]float64
	items   []string
}

func (a *fakeA) CrossOriginAttr() *string     { return a.cross }
func (a *fakeA) SetCrossOriginAttr(v *string) { a.cross = v }
func (a *fakeA) TabStopAttr() *int32          { return a.tab }
func (a *fakeA) SetTabStopAttr(v *int32)      { a.tab = v }
func (a *fakeA) KidsAttr() []any              { return a.kids }
func (a *fakeA) SetKidsAttr(v []any)          { a.kids = v }
func (a *fakeA) LabelsAttr() []string         { return a.labels }
func (a *fakeA) Take(names []string, maybe *string, n *int32) {
	a.names, a.maybe, a.n = names, maybe, n
}
func (a *fakeA) Adopt(kids []any)       { a.adopted = kids }
func (a *fakeA) Children() []any        { return a.kids }
func (a *fakeA) Maybe() *string         { return a.maybe }
func (a *fakeA) Log(parts ...string)    { a.parts = parts }
func (a *fakeA) Each(rows ...[]float64) { a.rows = rows }
func (a *fakeA) Index(i uint32) *string {
	if int(i) < len(a.items) {
		return &a.items[i]
	}
	return nil
}

var _ A = (*fakeA)(nil)

type world struct {
	vm        *goja.Runtime
	a, k1, k2 *fakeA
}

func seed(t *testing.T) *world {
	t.Helper()
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	w := &world{vm: vm, a: &fakeA{labels: []string{"l1", "l2"}, items: []string{"i0"}}, k1: &fakeA{}, k2: &fakeA{}}
	for name, impl := range map[string]*fakeA{"a": w.a, "k1": w.k1, "k2": w.k2} {
		vm.Set(name, ctx.Wrap(impl, func() goja.DynamicObject { return &ABinding{ctx: ctx, impl: impl} }))
	}
	return w
}

// run evaluates js and fails the test if it throws.
func (w *world) run(t *testing.T, js string) goja.Value {
	t.Helper()
	v, err := w.vm.RunString(js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return v
}

// holds fails the test unless the JavaScript expression is exactly true.
func (w *world) holds(t *testing.T, js string) {
	t.Helper()
	if v := w.run(t, js); v.Export() != true {
		t.Errorf("%s: got %v, want true", js, v)
	}
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %#v, want %#v", what, got, want)
	}
}
`

// A nullable primitive attribute: a value arrives as a pointer to it and null
// as nil; reading gives back the primitive itself, or null.
const cath86NullableAttrTest = `
func TestE2E(t *testing.T) {
	w := seed(t)

	w.run(t, "a.crossOrigin = 'x'")
	if w.a.cross == nil || *w.a.cross != "x" {
		t.Errorf("crossOrigin = 'x': impl got %v, want a pointer to \"x\"", w.a.cross)
	}
	w.holds(t, "a.crossOrigin === 'x'")
	w.run(t, "a.crossOrigin = null")
	if w.a.cross != nil {
		t.Errorf("crossOrigin = null: impl got %q, want nil", *w.a.cross)
	}
	w.holds(t, "a.crossOrigin === null")

	w.run(t, "a.tabStop = 5")
	if w.a.tab == nil || *w.a.tab != 5 {
		t.Errorf("tabStop = 5: impl got %v, want a pointer to 5", w.a.tab)
	}
	w.holds(t, "a.tabStop === 5")
	w.run(t, "a.tabStop = null")
	if w.a.tab != nil {
		t.Errorf("tabStop = null: impl got %d, want nil", *w.a.tab)
	}
	w.holds(t, "a.tabStop === null")
}
`

// Arguments: a sequence of strings, a nullable string and a nullable number,
// and the nullable string coming back as an operation's result.
const cath86ArgumentsTest = `
func TestE2E(t *testing.T) {
	w := seed(t)

	w.run(t, "a.take(['p', 'q'], null, 7)")
	same(t, "names", w.a.names, []string{"p", "q"})
	if w.a.maybe != nil {
		t.Errorf("maybe: got %q, want nil", *w.a.maybe)
	}
	if w.a.n == nil || *w.a.n != 7 {
		t.Errorf("n: got %v, want a pointer to 7", w.a.n)
	}
	w.holds(t, "a.maybe() === null")

	w.run(t, "a.take([], 'm', null)")
	if len(w.a.names) != 0 {
		t.Errorf("names: got %v, want none", w.a.names)
	}
	if w.a.maybe == nil || *w.a.maybe != "m" {
		t.Errorf("maybe: got %v, want a pointer to \"m\"", w.a.maybe)
	}
	if w.a.n != nil {
		t.Errorf("n: got %d, want nil", *w.a.n)
	}
	w.holds(t, "a.maybe() === 'm'")

	w.run(t, "a.log('x', 'y')")
	same(t, "variadic strings", w.a.parts, []string{"x", "y"})
	w.run(t, "a.each([1, 2], [3])")
	same(t, "variadic sequences", w.a.rows, [][]float64{{1, 2}, {3}})
}
`

// Sequences of interface objects: the implementation receives the objects
// behind the wrappers, in order, and a result is an array of the same wrappers.
const cath86ObjectSequenceTest = `
func TestE2E(t *testing.T) {
	w := seed(t)

	w.run(t, "a.adopt([k1, k2])")
	same(t, "adopt", w.a.adopted, []any{w.k1, w.k2})

	w.run(t, "a.kids = [k2, k1]")
	same(t, "kids", w.a.kids, []any{w.k2, w.k1})

	w.run(t, "var c = a.children()")
	w.holds(t, "Array.isArray(c)")
	w.holds(t, "c.length === 2 && c[0] === k2 && c[1] === k1")
	w.holds(t, "a.kids[0] === k2 && a.kids[1] === k1")

	// A sequence result is a new array each time, not a view of the Go slice.
	w.run(t, "c.push(a)")
	if len(w.a.kids) != 2 {
		t.Errorf("pushing to a returned array changed the implementation's slice: %d elements", len(w.a.kids))
	}
	w.holds(t, "a.children().length === 2")
}
`

// Sequences and nullable primitives as results that are not objects.
const cath86PrimitiveResultsTest = `
func TestE2E(t *testing.T) {
	w := seed(t)
	w.holds(t, "Array.isArray(a.labels)")
	w.holds(t, "a.labels.length === 2 && a.labels[0] === 'l1' && a.labels[1] === 'l2'")
	w.holds(t, "a[0] === 'i0'")
	w.holds(t, "a[7] === null")
}
`

func TestCATH86_EndToEnd(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found; skipping end-to-end run")
	}
	for name, body := range map[string]string{
		"nullable attribute": cath86NullableAttrTest,
		"arguments":          cath86ArgumentsTest,
		"object sequences":   cath86ObjectSequenceTest,
		"primitive results":  cath86PrimitiveResultsTest,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runGeneratedJS(t, cath86IDL, cath86Runner+body)
		})
	}
}

// A maplike's get takes the same path as any other result, so a nullable value
// comes back as the value or null and an object as its wrapper.
func TestCATH86_MaplikeGetConvertsLikeAResult(t *testing.T) {
	dir := t.TempDir()
	ir := mustIR(t, `[Exposed=Window] interface M { maplike<DOMString, DOMString?>; };`)
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	out := readDir(t, dir)
	if !strings.Contains(out, "b.ctx.WrapAny(b.impl.Get(") {
		t.Errorf("maplike get of a nullable value is not converted with WrapAny:\n%s", out)
	}
}
