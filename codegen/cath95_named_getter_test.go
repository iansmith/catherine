package codegen_test

// CATH-95: a getter, setter or deleter that takes a name is a named one, with
// its own layer-1 method and its own place in the binding's property lookup,
// alongside the indexed one.

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath95IDL has a collection read by index and by name, a store written and
// deleted by name, the same store with operations that have no identifier, and
// an interface that inherits its getters.
const cath95IDL = `
[Exposed=Window] interface Item {};
[Exposed=Window] interface Coll {
  readonly attribute unsigned long length;
  getter Item? item(unsigned long index);
  getter Item? namedItem(DOMString name);
};
[Exposed=Window] interface Sub : Coll {
  attribute DOMString extra;
};
[Exposed=Window] interface Store {
  readonly attribute unsigned long length;
  getter DOMString? getItem(DOMString key);
  setter undefined setItem(DOMString key, DOMString value);
  deleter undefined removeItem(DOMString key);
};
[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
  deleter undefined (DOMString name);
};
`

// The layer-1 interface has one method for each special operation, by kind,
// and a way to ask which names there are.
func TestCATH95_NamedSpecialsInLayer1(t *testing.T) {
	f, diag := codegen.BuildGenerated(mustIR(t, cath95IDL), codegen.Options{PackageName: "gen"})
	wantNoDiagnostics(t, diag)
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	out := normalizeSpaces(string(src))
	wantSource(t, out,
		"Index(I uint32) Item\n",
		"Named(Name string) Item\n",
		"Named(Name string) *string\n",
		"SetNamed(Name string, V string)\n",
		"DeleteNamed(Name string)\n",
		"Named(Name string) string\n",
	)
	// Every interface with a named getter says which names it has: Coll, Store
	// and Bag. Sub inherits Coll's.
	if got := strings.Count(out, "SupportedNames() []string\n"); got != 3 {
		t.Errorf("SupportedNames is declared %d times, want 3:\n%s", got, src)
	}
}

func TestCATH95_BindingHasNoDiagnostics(t *testing.T) {
	_, diag := codegen.BuildBindings(mustIR(t, cath95IDL), codegen.Options{PackageName: "gen"})
	wantNoDiagnostics(t, diag)
}

// cath95MixedIDL has a getter whose identifier is also the name of an ordinary
// operation: the two are overloads of one JavaScript method.
const cath95MixedIDL = `
[Exposed=Window] interface Mixed {
  getter DOMString item(unsigned long index);
  DOMString item(DOMString name);
};
`

// both runs the two generators over idl and returns what each reported.
func both(t *testing.T, idl string) (layer1 string, diags map[string]*codegen.Diagnostics) {
	t.Helper()
	f, d1 := codegen.BuildGenerated(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	_, d2 := codegen.BuildBindings(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return normalizeSpaces(string(src)), map[string]*codegen.Diagnostics{"layer 1": d1, "bindings": d2}
}

// A getter's identifier that an ordinary operation also has makes the two
// overloads of one method. The getter's overload is the getter's own layer-1
// method: it is not declared a second time under an overload's name.
func TestCATH95_GetterIdentifierJoinsOverloads(t *testing.T) {
	out, diags := both(t, cath95MixedIDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	wantSource(t, out, "Index(I uint32) string\n", "Item1String(Name string) string\n")
	if got := strings.Count(out, "Item1"); got != 1 {
		t.Errorf("%d methods are named for an overload of item, want 1:\n%s", got, out)
	}
}

// What a getter is keyed by is the type its first argument leads to, through
// any typedefs.
func TestCATH95_KeyTypeThroughTypedef(t *testing.T) {
	out, diags := both(t, `
typedef unsigned long Slot;
typedef DOMString Label;
typedef Label Tag;
[Exposed=Window] interface Keyed {
  getter DOMString (Slot slot);
  getter DOMString (Tag tag);
};`)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	wantSource(t, out, "Index(I uint32) string\n", "Named(Name string) string\n")
}

// What cannot be told apart, or is said twice, is an error that names it.
func TestCATH95_SpecialOperationErrors(t *testing.T) {
	for _, tc := range []struct{ idl, want string }{
		{
			`[Exposed=Window] interface T { getter DOMString (DOMString a); getter DOMString other(DOMString b); };`,
			`interface "T": special operation "Named" already defined`,
		},
		{
			`[Exposed=Window] interface T { getter DOMString (unsigned long a); getter DOMString other(unsigned long b); };`,
			`interface "T": special operation "Index" already defined`,
		},
		{
			`[Exposed=Window] interface T { getter DOMString (boolean flag); };`,
			`interface "T": getter is neither indexed nor named: its first argument must be an unsigned long or a string`,
		},
		{
			`[Exposed=Window] interface T { deleter undefined (); };`,
			`interface "T": deleter is neither indexed nor named: its first argument must be an unsigned long or a string`,
		},
	} {
		for name, build := range map[string]func() *codegen.Diagnostics{
			"layer 1": func() *codegen.Diagnostics {
				_, diag := codegen.BuildGenerated(mustIR(t, tc.idl), codegen.Options{PackageName: "gen"})
				return diag
			},
			"bindings": func() *codegen.Diagnostics {
				_, diag := codegen.BuildBindings(mustIR(t, tc.idl), codegen.Options{PackageName: "gen"})
				return diag
			},
		} {
			found := false
			for _, e := range build().Errors() {
				found = found || strings.Contains(e.Message, tc.want)
			}
			if !found {
				t.Errorf("%s, %s: no error containing %q", tc.idl, name, tc.want)
			}
		}
	}
}

// cath95Runner drives the generated bindings from JavaScript.
const cath95Runner = `package gen

import (
	"slices"
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeItem struct{}

type fakeColl struct {
	items      []*fakeItem
	names      []string
	byName     map[string]*fakeItem
	namedCalls int
	extra      string
}

func (c *fakeColl) LengthAttr() uint32 { return uint32(len(c.items)) }
func (c *fakeColl) Index(i uint32) Item {
	if int(i) < len(c.items) {
		return c.items[i]
	}
	return nil
}
func (c *fakeColl) Named(name string) Item {
	c.namedCalls++
	if it, ok := c.byName[name]; ok {
		return it
	}
	return nil
}
func (c *fakeColl) SupportedNames() []string { return c.names }
func (c *fakeColl) ExtraAttr() string        { return c.extra }
func (c *fakeColl) SetExtraAttr(v string)    { c.extra = v }

// fakeStore backs both Store and Bag.
type fakeStore struct {
	keys    []string
	values  map[string]string
	deletes []string
}

func (s *fakeStore) LengthAttr() uint32 { return uint32(len(s.keys)) }
func (s *fakeStore) SupportedNames() []string { return s.keys }
func (s *fakeStore) get(name string) (string, bool) {
	v, ok := s.values[name]
	return v, ok
}
func (s *fakeStore) SetNamed(name, v string) {
	if _, ok := s.values[name]; !ok {
		s.keys = append(s.keys, name)
	}
	s.values[name] = v
}
func (s *fakeStore) DeleteNamed(name string) {
	s.deletes = append(s.deletes, name)
	delete(s.values, name)
	s.keys = slices.DeleteFunc(s.keys, func(k string) bool { return k == name })
}

type storeImpl struct{ *fakeStore }

func (s storeImpl) Named(name string) *string {
	if v, ok := s.get(name); ok {
		return &v
	}
	return nil
}

type bagImpl struct{ *fakeStore }

func (b bagImpl) Named(name string) string { v, _ := b.get(name); return v }

type fakeMixed struct{}

func (fakeMixed) Index(i uint32) string          { return "i" + strconv.Itoa(int(i)) }
func (fakeMixed) Item1String(name string) string { return "s:" + name }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	x, y, z := &fakeItem{}, &fakeItem{}, &fakeItem{}
	for name, it := range map[string]*fakeItem{"x": x, "y": y, "z": z} {
		vm.Set(name, ctx.Wrap(it, func() goja.DynamicObject { return &ItemBinding{ctx: ctx, impl: it} }))
	}
	// "length" and "item" are names the collection has, and also members of
	// the interface. The members win. So does the index 1 over the name "1".
	coll := &fakeColl{
		items:  []*fakeItem{x, y},
		names:  []string{"first", "length", "item", "1"},
		byName: map[string]*fakeItem{"first": x, "length": z, "item": z, "1": z},
	}
	vm.Set("c", ctx.Wrap(coll, func() goja.DynamicObject { return &CollBinding{ctx: ctx, impl: coll} }))
	sub := &fakeColl{items: []*fakeItem{y}, names: []string{"only"}, byName: map[string]*fakeItem{"only": y}}
	vm.Set("sub", ctx.Wrap(sub, func() goja.DynamicObject {
		return &SubBinding{ctx: ctx, impl: sub, parent: &CollBinding{ctx: ctx, impl: sub}}
	}))
	store := &fakeStore{values: map[string]string{}}
	vm.Set("s", ctx.Wrap(store, func() goja.DynamicObject { return &StoreBinding{ctx: ctx, impl: storeImpl{store}} }))
	bag := &fakeStore{values: map[string]string{}}
	vm.Set("bag", ctx.Wrap(bag, func() goja.DynamicObject { return &BagBinding{ctx: ctx, impl: bagImpl{bag}} }))
	vm.Set("m", ctx.Wrap(fakeMixed{}, func() goja.DynamicObject { return &MixedBinding{ctx: ctx, impl: fakeMixed{}} }))

	check := func(js string) {
		t.Helper()
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}

	// An index reaches the indexed getter and a name the named getter.
	check("c[0] === x && c[1] === y")
	check("c['first'] === x && c.first === x")
	// A getter that has an identifier is also a method.
	check("c.item(1) === y && c.item(5) === null")
	check("c.namedItem('first') === x && c.namedItem('nope') === null")
	// A member of the interface wins over a name the collection has.
	check("c.length === 2")
	check("typeof c.item === 'function'")
	// A name the collection does not have is not looked up: the property is
	// undefined, where the getter itself would have answered null.
	before := coll.namedCalls
	check("c.nope === undefined && c['nope'] === undefined")
	if coll.namedCalls != before {
		t.Errorf("the named getter was called %d times for a name that is not supported", coll.namedCalls-before)
	}
	check("'first' in c && !('nope' in c) && 0 in c")
	// Indices, then the names that no member hides, then the members.
	check("Object.keys(c).slice(0, 3).join() === '0,1,first'")
	check("Object.keys(c).filter(function (k) { return k === 'length' || k === 'item' }).length === 2")
	// A name that is an index is the index: it is listed once.
	check("c[1] === y && Object.keys(c).filter(function (k) { return k === '1' }).length === 1")

	// An inherited getter is reached through the parent.
	check("sub[0] === y && sub.only === y && sub.nope === undefined")
	check("(sub.extra = 'e', sub.extra) === 'e'")
	check("sub.length === 1 && sub.namedItem('only') === y")

	// Assigning to a name reaches the named setter, and delete the deleter.
	check("(s.k = 'v', s.k) === 'v' && s['k'] === 'v'")
	check("s.getItem('k') === 'v' && s.getItem('nope') === null && s.nope === undefined")
	check("(s.setItem('j', 'w'), s.j) === 'w'")
	check("s.length === 2 && Object.keys(s).slice(0, 2).join() === 'k,j'")
	// A name that is also a read-only member is still stored; reading it
	// gives the member.
	check("(s.length = 'stored', s.length) === 3 && s.getItem('length') === 'stored'")
	check("delete s.k && s.k === undefined && s.getItem('k') === null")
	check("(s.removeItem('j'), s.j) === undefined")
	// Deleting a name the store does not have does not ask it.
	deletes := len(store.deletes)
	check("(delete s.nope, true)")
	if len(store.deletes) != deletes {
		t.Errorf("the deleter was called for a name that is not supported: %v", store.deletes[deletes:])
	}

	// The same with special operations that have no identifier.
	check("(bag.a = '1', bag.a) === '1' && 'a' in bag")
	check("delete bag.a && bag.a === undefined && !('a' in bag)")
	check("Object.keys(bag).length === 0")

	// A getter and an ordinary operation that share an identifier are one
	// method, told apart by the argument.
	check("m.item(1) === 'i1' && m.item('a') === 's:a' && m[1] === 'i1'")
}
`

func TestCATH95_NamedPropertiesEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath95IDL+cath95MixedIDL, cath95Runner)
}
