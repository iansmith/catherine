package codegen_test

// CATH-95: a getter, setter or deleter that takes a name is a named one, with
// its own layer-1 method and its own place in the binding's property lookup,
// alongside the indexed one.

import (
	"slices"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath95IDL has a collection read by index and by name, a store written and
// deleted by name, the same store with operations that have no identifier,
// interfaces that inherit their special operations, one whose named getter
// comes after members it inherits, and one that has a setter of each kind.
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
  attribute DOMString mode;
  getter DOMString? getItem(DOMString key);
  setter undefined setItem(DOMString key, DOMString value);
  deleter undefined removeItem(DOMString key);
};
[Exposed=Window] interface Kid : Store {
  attribute DOMString own;
};
[Exposed=Window] interface Base {
  readonly attribute DOMString title;
};
[Exposed=Window] interface Form : Base {
  getter DOMString (DOMString name);
};
[Exposed=Window] interface Both {
  getter DOMString (unsigned long index);
  setter undefined (unsigned long index, DOMString value);
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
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
	// Every interface with a named getter says which names it has: Coll, Store,
	// Bag, Form and Both. Sub inherits Coll's and Kid Store's.
	if got := strings.Count(out, "SupportedNames() []string\n"); got != 5 {
		t.Errorf("SupportedNames is declared %d times, want 5:\n%s", got, src)
	}
}

// The one thing reported is that Both has no length to count its indices.
func TestCATH95_BindingDiagnostics(t *testing.T) {
	_, diag := codegen.BuildBindings(mustIR(t, cath95IDL), codegen.Options{PackageName: "gen"})
	wantMessages(t, "bindings", diag, noLengthWarning("Both"))
}

// cath95MixedIDL has a getter whose identifier is also the name of an ordinary
// operation: the two are overloads of one JavaScript method.
const cath95MixedIDL = `
[Exposed=Window] interface Mixed {
  getter DOMString item(unsigned long index);
  DOMString item(DOMString name);
  deleter boolean drop(unsigned long index);
  undefined drop();
};
`

// cath95LooseIDL has special operations whose declarations say more than the
// layer-1 method carries. A setter or deleter may be declared to return
// something: its method returns nothing all the same. Odd is not valid Web
// IDL (a getter takes one argument and a setter two); the two generators
// still have to agree about it, so that what they write compiles.
const cath95LooseIDL = `
[Exposed=Window] interface Loose {
  getter DOMString lookup(DOMString key);
  setter DOMString put(DOMString key, DOMString value);
  deleter boolean remove(DOMString key);
};
[Exposed=Window] interface Odd {
  getter DOMString item(unsigned long index, DOMString extra);
  setter undefined put(DOMString key);
  deleter undefined drop(DOMString key, DOMString... more);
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
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"], noLengthWarning("Mixed"))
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
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"], noLengthWarning("Keyed"))
	wantSource(t, out, "Index(I uint32) string\n", "Named(Name string) string\n")
}

// A setter or deleter is a method that returns nothing, whatever it is
// declared to return, and takes the key (and a setter the value), however many
// arguments it is declared with. This is the layer-1 half. That the binding
// calls the method the same way is what the end-to-end test shows, by
// compiling Loose, Odd and Mixed.
func TestCATH95_SpecialMethodSignatures(t *testing.T) {
	out, diags := both(t, cath95LooseIDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"], noLengthWarning("Odd"))
	wantSource(t, out,
		"Named(Name string) string\n",
		"SetNamed(Name string, V string)\n",
		"DeleteNamed(Name string)\n",
		"Index(I uint32) string\n",
		"SetNamed(Name string, V any)\n",
	)
}

// A type that has no Go type is reported once by each generator, also when
// the special operation that uses it is one of an identifier's overloads.
func TestCATH95_UnmappedTypeReportedOnce(t *testing.T) {
	_, diags := both(t, `
[Exposed=Window] interface L {
  getter Unknown1 item(unsigned long index);
  DOMString item(DOMString name);
  setter undefined put(DOMString key, Unknown3 value);
  undefined put(DOMString key);
};`)
	for who, diag := range diags {
		for _, name := range []string{`"Unknown1"`, `"Unknown3"`} {
			n := 0
			for _, e := range diag.Entries() {
				if strings.Contains(e.Message, name) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s reports %s %d times, want once:\n%s", who, name, n, diag.Format())
			}
		}
	}
}

// The indices are listed when a numeric length attribute counts them: the
// interface's own or an inherited one, also through a typedef. An attribute
// that is static, not a number, or reflected (so without a layer-1 getter)
// does not count them, and the generator says that nothing does.
func TestCATH95_LengthCountsTheIndices(t *testing.T) {
	const listed = "rt.IndexKeys(uint32(impl.LengthAttr()))"
	for _, tc := range []struct {
		name, idl string
		want      bool // the indices are listed
		warns     bool // nothing counts them, and that is reported
	}{
		{"own", `[Exposed=Window] interface C { readonly attribute unsigned long length; getter DOMString (unsigned long i); };`, true, false},
		{"typedef", `typedef unsigned long Count; [Exposed=Window] interface C { readonly attribute Count length; getter DOMString (unsigned long i); };`, true, false},
		{"inherited", `[Exposed=Window] interface P { readonly attribute unsigned long length; }; [Exposed=Window] interface C : P { getter DOMString (unsigned long i); };`, true, false},
		{"static", `[Exposed=Window] interface C { static readonly attribute unsigned long length; getter DOMString (unsigned long i); };`, false, true},
		{"not a number", `[Exposed=Window] interface C { readonly attribute DOMString length; getter DOMString (unsigned long i); };`, false, true},
		{"reflected", `[Exposed=Window] interface C { [Reflect] attribute unsigned long length; getter DOMString (unsigned long i); };`, false, true},
		{"no indexed getter", `[Exposed=Window] interface C { readonly attribute unsigned long length; getter DOMString (DOMString n); };`, false, false},
	} {
		src, diag := bindingsOf(t, tc.idl)
		if got := strings.Contains(src, listed); got != tc.want {
			t.Errorf("%s: the indices are listed: %v, want %v\n%s", tc.name, got, tc.want, src)
		}
		if got := slices.Contains(messages(diag), noLengthWarning("C")); got != tc.warns {
			t.Errorf("%s: reported that nothing counts the indices: %v, want %v\n%s", tc.name, got, tc.warns, diag.Format())
		}
	}
}

// An interface leaves assignment to a named setter it inherits, and so sets no
// attribute of its own, only when the setter is one it has: a named one, from
// any ancestor up to the first that has no binding. What it is defined with
// says which: it is given the named setter (rt.NamedSetter), which the
// accessor of an attribute gives the attribute's name, and the attribute has
// no setter of its own; or the attribute is set. The setter is called as the
// ancestor's that declares it (CATH-178): what the interface itself has under
// the method's name has no say.
func TestCATH95_WhichSettersAreInherited(t *testing.T) {
	const named = `getter DOMString (DOMString k); setter undefined (DOMString k, DOMString v);`
	for _, tc := range []struct {
		name, idl string
		// from is the ancestor whose named setter is given the name: "" where
		// the attribute is set.
		from string
	}{
		{"from the parent", `[Exposed=Window] interface P { ` + named + ` }; [Exposed=Window] interface C : P { attribute DOMString cattr; };`, "P"},
		{"from a grandparent", `[Exposed=Window] interface G { ` + named + ` }; [Exposed=Window] interface P : G {}; [Exposed=Window] interface C : P { attribute DOMString cattr; };`, "G"},
		{"an indexed setter", `[Exposed=Window] interface P { setter undefined (unsigned long i, DOMString v); }; [Exposed=Window] interface C : P { attribute DOMString cattr; };`, ""},
		{"a parent with no binding", `[Exposed=Worker] interface P { ` + named + ` }; [Exposed=Window] interface C : P { attribute DOMString cattr; };`, ""},
		{"a grandparent with no binding", `[Exposed=Worker] interface G { ` + named + ` }; [Exposed=Window] interface P : G {}; [Exposed=Window] interface C : P { attribute DOMString cattr; };`, ""},
	} {
		f, _ := codegen.BuildBindings(mustIR(t, tc.idl), codegen.Options{PackageName: "gen"})
		src, err := f.Render()
		if err != nil {
			t.Fatalf("%s: render: %v", tc.name, err)
		}
		def := definition(t, string(src), "C")
		set, has := attrSetter(t, string(src), "C", "cattr")
		if tc.from == "" {
			if want := `impl.SetCattrAttr(rt.ToDOMString[string](ctx, val))`; set != want {
				t.Errorf("%s: assigning to C's attribute does:\n%s\nwant:\n%s", tc.name, set, want)
			}
			if strings.Contains(def, "rt.NamedSetter(") {
				t.Errorf("%s: C is given a named setter, and has none:\n%s", tc.name, def)
			}
			continue
		}
		if has {
			t.Errorf("%s: C's attribute is given a setter of its own, and the named setter takes its name:\n%s", tc.name, set)
		}
		want := "rt.NamedSetter(i, func(impl C, key string, val goja.Value) {\n\t\t" + tc.from + "(impl).SetNamed(key, rt.ToDOMString[string](ctx, val))\n\t})\n"
		if !strings.Contains(def, want) {
			t.Errorf("%s: C is not given the named setter it inherits from %s:\n%s\nwant:\n%s", tc.name, tc.from, def, want)
		}
	}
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
	"strings"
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
	mode    string
}

func (s *fakeStore) LengthAttr() uint32 { return uint32(len(s.keys)) }
func (s *fakeStore) ModeAttr() string     { return s.mode }
func (s *fakeStore) SetModeAttr(v string) { s.mode = v }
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

// kidImpl is a Store with an attribute of its own.
type kidImpl struct {
	storeImpl
	own string
}

func (k *kidImpl) OwnAttr() string     { return k.own }
func (k *kidImpl) SetOwnAttr(v string) { k.own = v }

// formImpl has names of its own and a member it inherits.
type formImpl struct{ bagImpl }

func (formImpl) TitleAttr() string { return "the title" }

// fakeBoth has a setter of each kind.
type fakeBoth struct {
	bagImpl
	slots map[uint32]string
}

func (b *fakeBoth) Index(i uint32) string       { return b.slots[i] }
func (b *fakeBoth) SetIndex(i uint32, v string) { b.slots[i] = v }

type fakeMixed struct{ drops *[]string }

func (fakeMixed) Index(i uint32) string          { return "i" + strconv.Itoa(int(i)) }
func (fakeMixed) Item1String(name string) string { return "s:" + name }
func (m fakeMixed) Delete(i uint32)              { *m.drops = append(*m.drops, strconv.Itoa(int(i))) }
func (m fakeMixed) Drop0()                       { *m.drops = append(*m.drops, "all") }

// fakeOdd is what the layer-1 interface asks of Odd.
type fakeOdd struct{ *fakeStore }

func (fakeOdd) Index(i uint32) string       { return "odd" }
func (o fakeOdd) SetNamed(name string, v any) { o.fakeStore.SetNamed(name, "set") }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	x, y, z := &fakeItem{}, &fakeItem{}, &fakeItem{}
	for name, it := range map[string]*fakeItem{"x": x, "y": y, "z": z} {
		vm.Set(name, jsbinding.WrapAs[Item](ctx, it))
	}
	// "length" and "item" are names the collection has, and also members of
	// the interface. The members win. So does the index 1 over the name "1".
	coll := &fakeColl{
		items:  []*fakeItem{x, y},
		names:  []string{"first", "length", "item", "1"},
		byName: map[string]*fakeItem{"first": x, "length": z, "item": z, "1": z},
	}
	vm.Set("c", jsbinding.WrapAs[Coll](ctx, coll))
	// "extra" is a name the collection has and a member of Sub, which Coll,
	// where the getter is declared, knows nothing of.
	sub := &fakeColl{items: []*fakeItem{y}, names: []string{"only", "extra"}, byName: map[string]*fakeItem{"only": y, "extra": z}}
	vm.Set("sub", jsbinding.WrapAs[Sub](ctx, sub))
	store := &fakeStore{values: map[string]string{}}
	vm.Set("s", jsbinding.WrapAs[Store](ctx, storeImpl{store}))
	bag := &fakeStore{values: map[string]string{}}
	vm.Set("bag", jsbinding.WrapAs[Bag](ctx, bagImpl{bag}))
	var drops []string
	mixed := fakeMixed{&drops}
	vm.Set("m", jsbinding.WrapAs[Mixed](ctx, mixed))
	kid := &kidImpl{storeImpl: storeImpl{&fakeStore{values: map[string]string{}}}}
	vm.Set("kid", jsbinding.WrapAs[Kid](ctx, kid))
	pair := &fakeBoth{bagImpl{&fakeStore{values: map[string]string{}}}, map[uint32]string{}}
	vm.Set("both", jsbinding.WrapAs[Both](ctx, pair))
	form := formImpl{bagImpl{&fakeStore{keys: []string{"title", "x"}, values: map[string]string{"title": "named", "x": "vx"}}}}
	vm.Set("form", jsbinding.WrapAs[Form](ctx, form))
	loose := &fakeStore{values: map[string]string{}}
	vm.Set("loose", jsbinding.WrapAs[Loose](ctx, bagImpl{loose}))
	odd := fakeOdd{&fakeStore{values: map[string]string{}}}
	vm.Set("odd", jsbinding.WrapAs[Odd](ctx, odd))

	check := func(js string) {
		t.Helper()
		holds(t, vm, js)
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
	// Indices, then the names that no member hides. The members are the
	// prototype's, and no keys of the object's own (CATH-176): they were
	// listed after the names.
	check("Object.keys(c).slice(0, 3).join() === '0,1,first'")
	check("Object.keys(c).filter(function (k) { return k === 'length' || k === 'item' }).length === 0 && 'length' in c && 'item' in c")
	// A name that is an index is the index: it is listed once.
	check("c[1] === y && Object.keys(c).filter(function (k) { return k === '1' }).length === 1")

	// An inherited getter is reached through the parent.
	check("sub[0] === y && sub.only === y && sub.nope === undefined")
	check("(sub.extra = 'e', sub.extra) === 'e'")
	check("sub.length === 1 && sub.namedItem('only') === y")
	// The member of the inheriting interface wins there too, and is its
	// prototype's: no key of the object's own (CATH-176; it was listed once).
	check("sub.extra === 'e' && Object.keys(sub).filter(function (k) { return k === 'extra' }).length === 0 && 'extra' in sub")

	// Assigning to a name reaches the named setter, and delete the deleter.
	check("(s.k = 'v', s.k) === 'v' && s['k'] === 'v'")
	check("s.getItem('k') === 'v' && s.getItem('nope') === null && s.nope === undefined")
	check("(s.setItem('j', 'w'), s.j) === 'w'")
	check("s.length === 2 && Object.keys(s).slice(0, 2).join() === 'k,j'")
	// A name that is also a read-only member is still stored; reading it
	// gives the member.
	check("(s.length = 'stored', s.length) === 3 && s.getItem('length') === 'stored'")
	// So is the name of a member that can be written: with a named setter,
	// assignment never reaches an attribute's own setter.
	check("(s.mode = 'm', s.getItem('mode')) === 'm' && s.mode === ''")
	// A name that a member hides is not a named property, so delete does not
	// reach the deleter for it.
	deletes := len(store.deletes)
	check("(delete s.length, delete s.mode, s.getItem('length')) === 'stored'")
	if len(store.deletes) != deletes {
		t.Errorf("the deleter was called for a name a member hides: %v", store.deletes[deletes:])
	}
	check("delete s.k && s.k === undefined && s.getItem('k') === null")
	check("(s.removeItem('j'), s.j) === undefined")
	// Deleting a name the store does not have does not ask it.
	deletes = len(store.deletes)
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
	// So are a deleter and an ordinary operation. The deleter's method returns
	// nothing, whatever the operation is declared to return.
	check("m.drop(3) === undefined && m.drop() === undefined")
	if got := strings.Join(drops, ","); got != "3,all" {
		t.Errorf("drop reached %q, want the deleter for 3 and then the operation", got)
	}

	// An interface that inherits a named setter and deleter: its own members
	// are members there too. Assignment goes to the setter, the member is what
	// is read, and delete does not reach the deleter.
	check("(kid.own = 'o', kid.getItem('own')) === 'o' && kid.own === ''")
	check("(kid.k = 'v', kid.k) === 'v' && kid.length === 2")
	before = len(kid.deletes)
	check("(delete kid.own, kid.getItem('own')) === 'o'")
	if len(kid.deletes) != before {
		t.Errorf("the inherited deleter was called for a name a member hides: %v", kid.deletes[before:])
	}
	// The member is the prototype's, and the name it hides is no key either
	// (CATH-176; the member was listed once).
	check("Object.keys(kid).filter(function (k) { return k === 'own' }).length === 0 && 'own' in kid")
	check("delete kid.k && kid.k === undefined")

	// An inherited member wins over a name, as a member of the interface does.
	// The name it hides is not listed, and nor is the member, which is the
	// prototype's (CATH-176; the keys were 'x,title', the member last).
	check("form.x === 'vx' && form.title === 'the title' && Object.keys(form).join() === 'x'")

	// An index goes to the indexed setter and a name to the named one.
	check("(both[2] = 'two', both[2]) === 'two' && (both.n = 'name', both.n) === 'name'")
	if len(pair.slots) != 1 || len(pair.keys) != 1 {
		t.Errorf("the setters hold slots %v and names %v, want one of each", pair.slots, pair.keys)
	}

	// A setter and a deleter declared to return something are methods that
	// return nothing.
	check("loose.put('a', '1') === undefined && loose.lookup('a') === '1' && loose.a === '1'")
	check("loose.remove('a') === undefined && loose.a === undefined")
	// Declared with the wrong number of arguments, each still calls its method.
	check("odd.item(0, 'x') === 'odd' && (odd.put('k'), odd.drop('k', 'a', 'b')) === undefined")
}
`

func TestCATH95_NamedPropertiesEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath95IDL+cath95MixedIDL+cath95LooseIDL, cath95Runner)
}
