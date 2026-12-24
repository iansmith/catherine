package codegen_test

// CATH-92: an interface may declare again a member it inherits, with another
// type. Go has no such thing: an interface that embeds its parent cannot
// declare a method of the same name with another signature. The child's
// method gets a name of its own, and the child's binding calls it.

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath92IDL has a parent, a child that declares five of its members again with
// other types and two with the same, a grandchild that declares one of them
// yet again as the child has it, a collection whose named getter a child
// declares again with another result, one whose named getter is declared again
// two interfaces further down, and two chains in which the length attribute
// that counts an interface's indices changes type on the way down.
const cath92IDL = `
[Exposed=Window] interface Anim {};
[Exposed=Window] interface El {
  attribute DOMString className;
  readonly attribute DOMString id;
  attribute boolean returnValue;
  El clone();
  DOMString start(double when);
  DOMString same();
  DOMString idOf(El other);
};
[Exposed=Window] interface Svg : El {
  readonly attribute Anim className;
  attribute DOMString returnValue;
  Svg clone();
  DOMString start(double when, double offset);
  DOMString same();
  readonly attribute DOMString id;
  attribute DOMString extra;
};
[Exposed=Window] interface Deep : Svg {
  readonly attribute Anim className;
  Deep clone();
};
[Exposed=Window] interface Coll {
  readonly attribute unsigned long length;
  getter El? item(unsigned long index);
  getter El? namedItem(DOMString name);
};
[Exposed=Window] interface Controls : Coll {
  getter (Anim or El)? namedItem(DOMString name);
};
[Exposed=Window] interface Base { getter DOMString (DOMString name); };
[Exposed=Window] interface Mid : Base { attribute long mid; };
[Exposed=Window] interface Leaf : Mid { getter long (DOMString name); };
[Exposed=Window] interface Label { readonly attribute DOMString length; };
[Exposed=Window] interface Counted : Label { readonly attribute unsigned long length; };
[Exposed=Window] interface CountedList : Counted { getter DOMString item(unsigned long index); };
[Exposed=Window] interface Sized { readonly attribute unsigned long length; };
[Exposed=Window] interface Worded : Sized {
  readonly attribute DOMString length;
  getter DOMString item(unsigned long index);
};
`

// goInterface returns the Go interface named name in src, through its last
// method.
func goInterface(t *testing.T, src, name string) string {
	t.Helper()
	decl := sliceBetween(src, "type "+name+" interface {\n", "\n}\n")
	if decl == "" {
		t.Fatalf("no interface %s in:\n%s", name, src)
	}
	return decl + "\n"
}

// The child's method for a member declared again with another type has the
// child's name in front. One declared again as it was is not declared a second
// time, and neither generator has anything to report about the names. What is
// reported is that Worded's length, a string, does not count its indices.
func TestCATH92_ShadowingMethodsAreNamedForTheChild(t *testing.T) {
	out, diags := both(t, cath92IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"], noLengthWarning("Worded"))

	el := goInterface(t, out, "El")
	wantSource(t, el, "ClassNameAttr() string\n", "ReturnValueAttr() bool\n", "Clone() El\n", "Same() string\n", "IdAttr() string\n")
	if strings.Contains(el, "El"+"ClassNameAttr") {
		t.Errorf("the parent's methods are renamed:\n%s", el)
	}

	svg := goInterface(t, out, "Svg")
	wantSource(t, svg,
		"El\n",
		"SvgClassNameAttr() Anim\n",
		"SvgReturnValueAttr() string\n",
		"SvgSetReturnValueAttr(V string)\n",
		"SvgClone() Svg\n",
		"SvgStart(When float64, Offset float64) string\n",
		"ExtraAttr() string\n",
	)
	for _, again := range []string{" ClassNameAttr(", " ReturnValueAttr(", " SetReturnValueAttr(", " Clone(", " Start(", " Same(", " IdAttr("} {
		if strings.Contains(svg, again) {
			t.Errorf("Svg declares%s a second time:\n%s", again, svg)
		}
	}

	// Deep's className is what Svg's is, so it is Svg's method. Its clone is
	// its own.
	deep := goInterface(t, out, "Deep")
	wantSource(t, deep, "Svg\n", "DeepClone() Deep\n")
	if strings.Contains(deep, "ClassNameAttr") {
		t.Errorf("Deep declares className again, though it is Svg's:\n%s", deep)
	}

	controls := goInterface(t, out, "Controls")
	wantSource(t, controls, "Coll\n", "ControlsNamed(Name string) any\n")
	if strings.Contains(controls, "SupportedNames") {
		t.Errorf("Controls declares SupportedNames again:\n%s", controls)
	}
}

// The generated method says whose member it is and which method it stands
// beside.
func TestCATH92_ShadowingMethodIsCommented(t *testing.T) {
	out, _ := both(t, cath92IDL)
	wantSource(t, goInterface(t, out, "Svg"), "// SvgClassNameAttr is ClassNameAttr as Svg declares it: El's has another type.\n")
	wantSource(t, goInterface(t, out, "Deep"), "// DeepClone is Clone as Deep declares it: Svg's has another type.\n")
}

// The method an interface's own name would make can be the usual name of a
// member further down. That member moves out of the way as well, and the
// result compiles.
func TestCATH92_GeneratedNameMeetsAMember(t *testing.T) {
	ir := mustIR(t, `
[Exposed=Window] interface A { attribute DOMString foo; };
[Exposed=Window] interface B : A { attribute long foo; };
[Exposed=Window] interface C : B { attribute DOMString bFoo; };`)
	out := normalizeSpaces(generateAndBuild(t, ir))
	wantSource(t, goInterface(t, out, "B"), "BFooAttr() int32\n", "BSetFooAttr(V int32)\n")
	wantSource(t, goInterface(t, out, "C"), "CBFooAttr() string\n", "SetBFooAttr(V string)\n")
}

// A method cannot take the interface's own name when a member already has
// that name: one of the interface's own, or one it inherits. That is an error
// which names the interface as the IDL does.
func TestCATH92_OwnNameTakenIsAnError(t *testing.T) {
	for name, idl := range map[string]string{
		"by a member of the interface": `
[Exposed=Window] interface A { attribute long x; };
[Exposed=Window] interface my_b : A { attribute DOMString x; attribute long myBX; };`,
		"by an inherited member": `
[Exposed=Window] interface G { attribute long x; attribute long myBX; };
[Exposed=Window] interface A : G {};
[Exposed=Window] interface my_b : A { attribute DOMString x; };`,
	} {
		_, diags := both(t, idl)
		const want = `interface "my_b": method "XAttr" cannot be declared again as "MyBXAttr": a member has that name`
		found := false
		for _, e := range diags["layer 1"].Errors() {
			found = found || strings.Contains(e.Message, want)
		}
		if !found {
			t.Errorf("%s: no error containing %q in:\n%s", name, want, diags["layer 1"].Format())
		}
	}
}

// A key of the interface that is also an attribute it inherits is not passed
// up for assignment, whatever kind of member it is here, unless this
// interface has something to do with the assignment itself. What the
// interface's prototype has under the key is what an assignment finds first,
// and the parent's setter is beyond it: so each is a property of that
// prototype, and one nothing assigns to has no setter.
func TestCATH92_AssignmentStopsAtTheNearestMember(t *testing.T) {
	f, _ := codegen.BuildBindings(mustIR(t, `
[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface A {
  attribute DOMString plain;
  attribute DOMString reflected;
  attribute Loc loc;
  attribute long constant;
  attribute long operation;
  attribute long written;
  attribute long untouched;
};
[Exposed=Window] interface B : A {
  readonly attribute long plain;
  [Reflect] readonly attribute DOMString reflected;
  [PutForwards=href] readonly attribute Loc loc;
  const long constant = 9;
  undefined operation();
  attribute DOMString written;
  static readonly attribute long untouched;
};`), codegen.Options{PackageName: "gen"})
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	def := definition(t, string(src), "B")
	for _, key := range []string{"plain", "reflected"} {
		wantNoSetter(t, string(src), "B", key)
	}
	// A constant is a property of B's prototype that nothing writes, and no
	// accessor (CATH-177): the runtime's test for it is
	// TestInterface_AConstantStopsAnAssignment.
	if got := strings.Count(def, `i.Constant("constant", `); got != 1 || strings.Contains(def, `rt.Attribute(i, "constant", `) {
		t.Errorf("assigning constant is passed up to A: want the one constant of the name on B's prototype, and no accessor:\n%s", def)
	}
	// An operation is a property of B's prototype too, and no accessor: an
	// assignment to its name is no call of A's setter.
	if got := strings.Count(def, `rt.Operation(i, "operation", `); got != 1 {
		t.Errorf("assigning operation is passed up to A: B's prototype has %d properties of the name:\n%s", got, def)
	}
	for _, key := range []string{"loc", "written"} {
		if _, has := attrSetter(t, string(src), "B", key); !has || strings.Count(def, `(i, "`+key+`", `) != 1 {
			t.Errorf("assigning %s: want the one setter that carries it out:\n%s", key, def)
		}
	}
	// It is the interface object's (CATH-177), and of the prototype's members
	// none has the name.
	if strings.Contains(def, `(i, "untouched", `) || strings.Count(def, `i.StaticAttribute("untouched", `) != 1 {
		t.Errorf("a static attribute is no key of the object, yet assigning it stops at B:\n%s", def)
	}
}

// A method that moves out of the way of an inherited method of another member
// says so.
func TestCATH92_CommentForANameThatWasTaken(t *testing.T) {
	out, _ := both(t, `
[Exposed=Window] interface A { attribute DOMString foo; };
[Exposed=Window] interface B : A { attribute long foo; };
[Exposed=Window] interface C : B { attribute DOMString bFoo; };`)
	wantSource(t, goInterface(t, out, "C"), "// CBFooAttr is BFooAttr as C declares it: an inherited method has that name.\n")
}

// The length that counts an interface's indices is the nearest one, and only
// when it is a number.
func TestCATH92_NearestLengthCountsTheIndices(t *testing.T) {
	f, _ := codegen.BuildBindings(mustIR(t, cath92IDL), codegen.Options{PackageName: "gen"})
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	keys := func(binding string) string {
		_, rest, _ := strings.Cut(string(src), "func (b *"+binding+") Keys() []string {")
		body, _, _ := strings.Cut(rest, "\n}\n")
		return body
	}
	if got := keys("CountedListBinding"); !strings.Contains(got, "rt.IndexKeys(uint32(impl.CountedLengthAttr()))") {
		t.Errorf("CountedList does not count its indices by Counted's length:\n%s", got)
	}
	if got := keys("WordedBinding"); strings.Contains(got, "rt.IndexKeys") {
		t.Errorf("Worded counts its indices, though its length is a string:\n%s", got)
	}
}

// cath92Runner drives the generated bindings from JavaScript.
const cath92Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeAnim struct{}

// fakeEl is a plain El.
type fakeEl struct {
	id, class string
	flag      bool
}

func (e *fakeEl) ClassNameAttr() string      { return e.class }
func (e *fakeEl) SetClassNameAttr(v string)  { e.class = v }
func (e *fakeEl) IdAttr() string             { return e.id }
func (e *fakeEl) ReturnValueAttr() bool      { return e.flag }
func (e *fakeEl) SetReturnValueAttr(v bool)  { e.flag = v }
func (e *fakeEl) Clone() El                  { return e }
func (e *fakeEl) Start(when float64) string  { return "el" }
func (e *fakeEl) Same() string               { return "same" }
func (e *fakeEl) IdOf(other El) string       { return other.IdAttr() }

// fakeSvg is an Svg, and so an El as well: it has both methods for each
// member Svg declares again.
type fakeSvg struct {
	fakeEl
	anim  *fakeAnim
	text  string
	extra string
}

func (s *fakeSvg) SvgClassNameAttr() Anim              { return s.anim }
func (s *fakeSvg) SvgReturnValueAttr() string          { return s.text }
func (s *fakeSvg) SvgSetReturnValueAttr(v string)      { s.text = v }
func (s *fakeSvg) SvgClone() Svg                       { return s }
func (s *fakeSvg) SvgStart(when, offset float64) string { return "svg" }
func (s *fakeSvg) ExtraAttr() string                   { return s.extra }
func (s *fakeSvg) SetExtraAttr(v string)               { s.extra = v }

type fakeDeep struct{ fakeSvg }

func (d *fakeDeep) DeepClone() Deep { return d }

// The child's Go interface is still the parent's.
var _ El = Svg(nil)
var _ Svg = Deep(nil)

type fakeColl struct {
	items []El
	anim  *fakeAnim
}

func (c *fakeColl) LengthAttr() uint32 { return uint32(len(c.items)) }
func (c *fakeColl) Index(i uint32) El {
	if int(i) < len(c.items) {
		return c.items[i]
	}
	return nil
}
func (c *fakeColl) Named(name string) El     { return c.items[0] }
func (c *fakeColl) SupportedNames() []string { return []string{"x", "length"} }

// ControlsNamed is Controls' own getter: it answers with the Anim.
func (c *fakeColl) ControlsNamed(name string) any { return c.anim }

// fakeLeaf is a Leaf: Base's named getter, and Leaf's own beside it.
type fakeLeaf struct{ mid int32 }

func (l *fakeLeaf) Named(name string) string     { return "base:" + name }
func (l *fakeLeaf) LeafNamed(name string) int32  { return 42 }
func (l *fakeLeaf) SupportedNames() []string     { return []string{"foo", "mid"} }
func (l *fakeLeaf) MidAttr() int32               { return l.mid }
func (l *fakeLeaf) SetMidAttr(v int32)           { l.mid = v }

// fakeList backs both chains whose length changes type.
type fakeList struct{ items []string }

func (l *fakeList) LengthAttr() string         { return "a label" }
func (l *fakeList) CountedLengthAttr() uint32  { return uint32(len(l.items)) }
func (l *fakeList) Index(i uint32) string      { return l.items[i] }

type fakeWorded struct{ fakeList }

func (w *fakeWorded) LengthAttr() uint32        { return uint32(len(w.items)) }
func (w *fakeWorded) WordedLengthAttr() string  { return "many" }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	anim := &fakeAnim{}
	vm.Set("anim", jsbinding.WrapAs[Anim](ctx, anim))

	el := &fakeEl{id: "el", class: "cls"}
	vm.Set("el", jsbinding.WrapAs[El](ctx, el))

	svg := &fakeSvg{fakeEl: fakeEl{id: "svg", class: "plain"}, anim: anim, text: "t"}
	vm.Set("svg", jsbinding.WrapAs[Svg](ctx, svg))

	deep := &fakeDeep{fakeSvg{fakeEl: fakeEl{id: "deep"}, anim: anim}}
	vm.Set("deep", jsbinding.WrapAs[Deep](ctx, deep))

	coll := &fakeColl{items: []El{el}, anim: anim}
	vm.Set("coll", jsbinding.WrapAs[Coll](ctx, coll))
	// A second object, so that the two wrappers are not one.
	ctrl := &fakeColl{items: []El{el}, anim: anim}
	vm.Set("controls", jsbinding.WrapAs[Controls](ctx, ctrl))

	leaf, midObj := &fakeLeaf{mid: 7}, &fakeLeaf{mid: 7}
	vm.Set("mid", jsbinding.WrapAs[Mid](ctx, midObj))
	vm.Set("leaf", jsbinding.WrapAs[Leaf](ctx, leaf))
	list := &fakeList{items: []string{"a", "b"}}
	vm.Set("list", jsbinding.WrapAs[CountedList](ctx, list))
	worded := &fakeWorded{fakeList{items: []string{"a"}}}
	vm.Set("worded", jsbinding.WrapAs[Worded](ctx, worded))

	for _, js := range []string{
		// A plain parent object reaches the parent's declarations.
		"el.className === 'cls' && el.returnValue === false && el.clone() === el && el.start(1) === 'el'",
		// A child object reaches the child's, for each member it declares again.
		"svg.className === anim",
		// Svg's className cannot be written. Assigning to it does not reach
		// the setter of the className El declares.
		"(svg.className = 'assigned', svg.className) === anim",
		"svg.returnValue === 't' && (svg.returnValue = 'u', svg.returnValue) === 'u'",
		"svg.clone() === svg && svg.start(1, 2) === 'svg'",
		// And the parent's for what it does not, or declares again as it was.
		"svg.id === 'svg' && svg.same() === 'same' && (svg.extra = 'x', svg.extra) === 'x'",
		// The child is passed where the parent is expected.
		"el.idOf(svg) === 'svg' && svg.idOf(el) === 'el' && svg.idOf(deep) === 'deep'",
		// A member is listed once, however many interfaces declare it: by the
		// prototype of each that does, and not by the object, which has no
		// keys of its own (CATH-176; it listed className once).
		"Object.keys(svg).length === new Set(Object.keys(svg)).size",
		"Object.keys(svg).length === 0 && Object.keys(Svg.prototype).filter(function (k) { return k === 'className' }).length === 1",
		"Object.keys(El.prototype).filter(function (k) { return k === 'className' }).length === 1",
		"Object.keys(deep).length === new Set(Object.keys(deep)).size",
		// A grandchild that declares a member as the child has it reaches the
		// child's method, and its own for the one it changes.
		"deep.className === anim && deep.clone() === deep && deep.id === 'deep'",
		// A named getter declared again is the one a name reaches, by property
		// and by its identifier. The parent's is what a plain parent reaches.
		"coll.x === el && coll.namedItem('x') === el",
		"controls.x === anim && controls.namedItem('x') === anim",
		"controls[0] === el && controls.item(0) === el && controls.length === 1",
		// The members are the prototype's (CATH-176; the keys were
		// '0,item,length,namedItem,x').
		"Object.keys(controls).sort().join() === '0,x' && 'item' in controls && 'length' in controls && 'namedItem' in controls",
		// A named getter declared again two interfaces down is reached past
		// the interface between, whose member still wins over a name.
		"leaf.foo === 42 && mid.foo === 'base:foo' && leaf.mid === 7 && mid.mid === 7",
		// The name is the object's key, and the member its prototype's
		// (CATH-176; the keys were 'foo,mid').
		"Object.keys(leaf).sort().join() === 'foo' && 'mid' in leaf",
		// The indices are counted by the nearest length: the one an ancestor
		// declared again as a number, and not one declared again as a string.
		"list.length === 2 && list[1] === 'b' && Object.keys(list).slice(0, 2).join() === '0,1'",
		"worded.length === 'many' && worded[0] === 'a' && Object.keys(worded).indexOf('0') === -1",
	} {
		holds(t, vm, js)
	}
	if svg.class != "plain" {
		t.Errorf("assigning Svg's className reached El's setter: the class is %q", svg.class)
	}
	if svg.text != "u" || svg.flag {
		t.Errorf("assigning returnValue reached text %q and flag %v, want only the child's setter", svg.text, svg.flag)
	}
}
`

func TestCATH92_ShadowedMembersEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath92IDL, cath92Runner)
}
