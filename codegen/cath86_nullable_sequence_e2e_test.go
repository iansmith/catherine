package codegen_test

// CATH-86: nullable primitives and sequences, as arguments, settable attributes
// and results. The end-to-end test generates from the IDL below, compiles the
// output with a fake implementation, and drives it from JavaScript.

import (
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
// three wrapped instances (a, k1, k2), and one subtest per group of behaviors.
const cath86Runner = `package gen

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeA struct {
	cross   *string
	tab     *int32
	kids    []A
	labels  []string
	names   []string
	maybe   *string
	n       *int32
	adopted []A
	parts   []string
	rows    [][]float64
	items   []string
}

func (a *fakeA) CrossOriginAttr() *string     { return a.cross }
func (a *fakeA) SetCrossOriginAttr(v *string) { a.cross = v }
func (a *fakeA) TabStopAttr() *int32          { return a.tab }
func (a *fakeA) SetTabStopAttr(v *int32)      { a.tab = v }
func (a *fakeA) KidsAttr() []A                { return a.kids }
func (a *fakeA) SetKidsAttr(v []A)            { a.kids = v }
func (a *fakeA) LabelsAttr() []string         { return a.labels }
func (a *fakeA) Take(names []string, maybe *string, n *int32) {
	a.names, a.maybe, a.n = names, maybe, n
}
func (a *fakeA) Adopt(kids []A)         { a.adopted = kids }
func (a *fakeA) Children() []A          { return a.kids }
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
	holds(t, w.vm, js)
}

// same fails the test unless got and want are deeply equal. Pointers compare by
// what they point to.
func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %s, want %s", what, show(got), show(want))
	}
}

func show(x any) string {
	if rv := reflect.ValueOf(x); rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "nil"
		}
		return fmt.Sprintf("a pointer to %#v", rv.Elem().Interface())
	}
	return fmt.Sprintf("%#v", x)
}

func ptr[T any](v T) *T { return &v }

// sameObjects fails the test unless got holds exactly the objects want, in
// order. It compares identity: two fakes with equal fields are not the same.
func sameObjects(t *testing.T, what string, got []A, want ...A) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		ok = got[i] == want[i]
	}
	if !ok {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestE2E(t *testing.T) {
	t.Run("nullable attribute", nullableAttribute)
	t.Run("arguments", arguments)
	t.Run("object sequences", objectSequences)
	t.Run("primitive results", primitiveResults)
}

// A nullable primitive attribute: a value arrives as a pointer to it and null
// as nil; reading gives back the primitive itself, or null.
func nullableAttribute(t *testing.T) {
	w := seed(t)

	w.run(t, "a.crossOrigin = 'x'")
	same(t, "crossOrigin = 'x'", w.a.cross, ptr("x"))
	w.holds(t, "a.crossOrigin === 'x'")
	w.run(t, "a.crossOrigin = null")
	same(t, "crossOrigin = null", w.a.cross, (*string)(nil))
	w.holds(t, "a.crossOrigin === null")

	w.run(t, "a.tabStop = 5")
	same(t, "tabStop = 5", w.a.tab, ptr(int32(5)))
	w.holds(t, "a.tabStop === 5")
	w.run(t, "a.tabStop = null")
	same(t, "tabStop = null", w.a.tab, (*int32)(nil))
	w.holds(t, "a.tabStop === null")
}

// Arguments: a sequence of strings, a nullable string and a nullable number,
// and the nullable string coming back as an operation's result.
func arguments(t *testing.T) {
	w := seed(t)

	w.run(t, "a.take(['p', 'q'], null, 7)")
	same(t, "names", w.a.names, []string{"p", "q"})
	same(t, "maybe", w.a.maybe, (*string)(nil))
	same(t, "n", w.a.n, ptr(int32(7)))
	w.holds(t, "a.maybe() === null")

	w.run(t, "a.take([], 'm', null)")
	same(t, "names", w.a.names, []string{})
	same(t, "maybe", w.a.maybe, ptr("m"))
	same(t, "n", w.a.n, (*int32)(nil))
	w.holds(t, "a.maybe() === 'm'")

	w.run(t, "a.log('x', 'y')")
	same(t, "variadic strings", w.a.parts, []string{"x", "y"})
	w.run(t, "a.each([1, 2], [3])")
	same(t, "variadic sequences", w.a.rows, [][]float64{{1, 2}, {3}})

	// A hole in an array reads as undefined, and is converted as undefined
	// is: to the string "undefined", and to no double at all.
	w.run(t, "a.take(['p', , 'q'], null, 1)")
	same(t, "names with a hole", w.a.names, []string{"p", "undefined", "q"})
	w.holds(t, "(() => { try { a.each([1, , 2]); return false } catch (e) { return e instanceof TypeError } })()")
	same(t, "variadic sequences after one that was refused", w.a.rows, [][]float64{{1, 2}, {3}})
}

// Sequences of interface objects: the implementation receives the objects
// behind the wrappers, in order, and a result is an array of the same wrappers.
func objectSequences(t *testing.T) {
	w := seed(t)

	w.run(t, "a.adopt([k1, k2])")
	sameObjects(t, "adopt", w.a.adopted, w.k1, w.k2)
	w.run(t, "a.adopt([k2, k1])")
	sameObjects(t, "adopt, reversed", w.a.adopted, w.k2, w.k1)

	w.run(t, "a.kids = [k2, k1]")
	sameObjects(t, "kids", w.a.kids, w.k2, w.k1)

	w.run(t, "var c = a.children()")
	w.holds(t, "Array.isArray(c)")
	w.holds(t, "c.length === 2 && c[0] === k2 && c[1] === k1")
	w.holds(t, "a.kids[0] === k2 && a.kids[1] === k1")

	// A sequence result is a new array each time, not a view of the Go slice.
	w.run(t, "c.push(a)")
	same(t, "kids after pushing to a returned array", len(w.a.kids), 2)
	w.holds(t, "a.children().length === 2")

	// A hole in an array reads as undefined, which is no object of the
	// interface: the sequence is refused, and the engine is not called.
	w.holds(t, "(() => { try { a.adopt([k1, , k2]); return false } catch (e) { return e instanceof TypeError } })()")
	sameObjects(t, "adopted after a sequence with a hole was refused", w.a.adopted, w.k2, w.k1)
	w.holds(t, "(() => { try { a.kids = [k1, , k2]; return false } catch (e) { return e instanceof TypeError } })()")
	sameObjects(t, "kids after a sequence with a hole was refused", w.a.kids, w.k2, w.k1)
}

// Sequences and nullable primitives as results that are not objects.
func primitiveResults(t *testing.T) {
	w := seed(t)
	w.holds(t, "Array.isArray(a.labels)")
	w.holds(t, "a.labels.length === 2 && a.labels[0] === 'l1' && a.labels[1] === 'l2'")
	w.holds(t, "a[0] === 'i0'")
	w.holds(t, "a[7] === null")
}
`

func TestCATH86_EndToEnd(t *testing.T) {
	runGeneratedJS(t, cath86IDL, cath86Runner)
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
	if !strings.Contains(out, "rt.WrapAs[*string](b.ctx, b.impl.Get(") {
		t.Errorf("maplike get of a nullable value is not converted as a result of its type:\n%s", out)
	}
}

// A sequence of interface objects raises no diagnostic as a variadic argument,
// just as it raises none as a plain argument or an attribute.
func TestCATH86_VariadicSequenceOfObjectsIsNotADiagnostic(t *testing.T) {
	ir := mustIR(t, `[Exposed=Window] interface N {
  attribute sequence<N> kids;
  undefined plain(sequence<N> rows);
  undefined spread(sequence<N>... rows);
};`)
	_, diag := codegen.BuildBindings(ir, codegen.Options{PackageName: "gen"})
	wantNoDiagnostics(t, diag)
}
