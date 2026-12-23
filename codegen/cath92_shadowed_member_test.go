package codegen_test

// CATH-92: an interface may declare again a member it inherits, with another
// type. Go has no such thing: an interface that embeds its parent cannot
// declare a method of the same name with another signature. The child's
// method gets a name of its own, and the child's binding calls it.

import (
	"strings"
	"testing"
)

// cath92IDL has a parent, a child that declares five of its members again with
// other types and two with the same, a grandchild that declares one of them
// yet again as the child has it, and a collection whose named getter a child
// declares again with another result.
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
`

// goInterface returns the body of the Go interface named name in src.
func goInterface(t *testing.T, src, name string) string {
	t.Helper()
	_, body, found := strings.Cut(src, "type "+name+" interface {\n")
	if !found {
		t.Fatalf("no interface %s in:\n%s", name, src)
	}
	body, _, _ = strings.Cut(body, "\n}\n")
	return body + "\n"
}

// The child's method for a member declared again with another type has the
// child's name in front. One declared again as it was is not declared a second
// time, and neither generator has anything to report.
func TestCATH92_ShadowingMethodsAreNamedForTheChild(t *testing.T) {
	out, diags := both(t, cath92IDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}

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

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	anim := &fakeAnim{}
	vm.Set("anim", ctx.Wrap(anim, func() goja.DynamicObject { return &AnimBinding{ctx: ctx, impl: anim} }))

	el := &fakeEl{id: "el", class: "cls"}
	elBinding := func(impl El) *ElBinding { return &ElBinding{ctx: ctx, impl: impl} }
	vm.Set("el", ctx.Wrap(el, func() goja.DynamicObject { return elBinding(el) }))

	svg := &fakeSvg{fakeEl: fakeEl{id: "svg", class: "plain"}, anim: anim, text: "t"}
	svgBinding := func(impl Svg) *SvgBinding { return &SvgBinding{ctx: ctx, impl: impl, parent: elBinding(impl)} }
	vm.Set("svg", ctx.Wrap(svg, func() goja.DynamicObject { return svgBinding(svg) }))

	deep := &fakeDeep{fakeSvg{fakeEl: fakeEl{id: "deep"}, anim: anim}}
	vm.Set("deep", ctx.Wrap(deep, func() goja.DynamicObject {
		return &DeepBinding{ctx: ctx, impl: deep, parent: svgBinding(deep)}
	}))

	coll := &fakeColl{items: []El{el}, anim: anim}
	vm.Set("coll", ctx.Wrap(coll, func() goja.DynamicObject { return &CollBinding{ctx: ctx, impl: coll} }))
	// A second object, so that the two wrappers are not one.
	ctrl := &fakeColl{items: []El{el}, anim: anim}
	vm.Set("controls", ctx.Wrap(ctrl, func() goja.DynamicObject {
		return &ControlsBinding{ctx: ctx, impl: ctrl, parent: &CollBinding{ctx: ctx, impl: ctrl}}
	}))

	for _, js := range []string{
		// A plain parent object reaches the parent's declarations.
		"el.className === 'cls' && el.returnValue === false && el.clone() === el && el.start(1) === 'el'",
		// A child object reaches the child's, for each member it declares again.
		"svg.className === anim",
		"svg.returnValue === 't' && (svg.returnValue = 'u', svg.returnValue) === 'u'",
		"svg.clone() === svg && svg.start(1, 2) === 'svg'",
		// And the parent's for what it does not, or declares again as it was.
		"svg.id === 'svg' && svg.same() === 'same' && (svg.extra = 'x', svg.extra) === 'x'",
		// The child is passed where the parent is expected.
		"el.idOf(svg) === 'svg' && svg.idOf(el) === 'el' && svg.idOf(deep) === 'deep'",
		// A member is listed once, however many interfaces declare it.
		"Object.keys(svg).length === new Set(Object.keys(svg)).size",
		"Object.keys(svg).filter(function (k) { return k === 'className' }).length === 1",
		"Object.keys(deep).length === new Set(Object.keys(deep)).size",
		// A grandchild that declares a member as the child has it reaches the
		// child's method, and its own for the one it changes.
		"deep.className === anim && deep.clone() === deep && deep.id === 'deep'",
		// A named getter declared again is the one a name reaches, by property
		// and by its identifier. The parent's is what a plain parent reaches.
		"coll.x === el && coll.namedItem('x') === el",
		"controls.x === anim && controls.namedItem('x') === anim",
		"controls[0] === el && controls.item(0) === el && controls.length === 1",
		"Object.keys(controls).sort().join() === '0,item,length,namedItem,x'",
	} {
		holds(t, vm, js)
	}
	if svg.text != "u" || svg.flag {
		t.Errorf("assigning returnValue reached text %q and flag %v, want only the child's setter", svg.text, svg.flag)
	}
}
`

func TestCATH92_ShadowedMembersEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath92IDL, cath92Runner)
}
