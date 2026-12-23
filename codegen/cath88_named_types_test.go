package codegen_test

// CATH-88: a type name the IR defines maps to the Go type generated for it,
// not to any.

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath88IDL uses one name of each kind in type position: an interface, an
// enum, a dictionary, a typedef and a callback function.
const cath88IDL = `
[Exposed=Window] interface Element {};
enum Mode { "open", "closed" };
dictionary Init { Element? root; Mode mode; sequence<Element> more; };
typedef unsigned long GLenum;
callback Handler = undefined (Element target);
[Exposed=Window] interface Document {
  const GLenum DEPTH = 0x100;
  readonly attribute Element? documentElement;
  attribute Mode mode;
  undefined configure(Init init, Mode mode, Handler? onDone);
  sequence<Element> all(optional Element? from);
  GLenum? depth();
};
`

func TestCATH88_NamedTypesInLayer1(t *testing.T) {
	f, diag := codegen.BuildGenerated(mustIR(t, cath88IDL), codegen.Options{PackageName: "gen"})
	for _, e := range diag.Entries() {
		t.Errorf("unexpected diagnostic: %s: %s", e.Severity, e.Message)
	}
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"DocumentElementAttr() Element\n",
		"ModeAttr() Mode\n",
		"SetModeAttr(V Mode)\n",
		"Configure(Init Init, Mode Mode, OnDone Handler)\n",
		"All(From Element) []Element\n",
		"Depth() *GLenum\n",
		"DocumentDEPTH GLenum = 0x100\n",
		"type Handler func(Element)\n",
		"Root *Element `json:\"root,omitempty\"`\n",
		"Mode *Mode `json:\"mode,omitempty\"`\n",
		"More *[]Element `json:\"more,omitempty\"`\n",
	} {
		if !strings.Contains(squeezeSpaces(string(src)), want) {
			t.Errorf("layer-1 output lacks %q:\n%s", want, src)
		}
	}
}

// squeezeSpaces collapses each run of spaces to one, so an assertion does not
// depend on how gofmt aligned a column.
func squeezeSpaces(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

func TestCATH88_NamedTypesCompile(t *testing.T) {
	if out := generateAndBuild(t, mustIR(t, cath88IDL)); strings.Contains(out, "DocumentDEPTH any") {
		t.Errorf("the constant is still typed any")
	}
}

// cath88UndefinedIDL uses ten names nothing defines, one in each position a
// type can appear.
const cath88UndefinedIDL = `
[Exposed=Window] interface Thing {
  constructor(Nowhere1 c);
  attribute Nowhere2 attr;
  Nowhere3 op(Nowhere4 arg);
  const Nowhere10 K = 1;
};
dictionary Opts { Nowhere5 field; };
typedef sequence<Nowhere6> Alias;
callback Cb = Nowhere7 (Nowhere8 arg);
[Exposed=Window] namespace Tools { undefined run((DOMString or Nowhere9) arg); };
`

// A name with no Go type is reported wherever it is used, by name, against the
// definition that uses it.
func TestCATH88_UnresolvedNamesReportedEverywhere(t *testing.T) {
	_, diag := codegen.BuildGenerated(mustIR(t, cath88UndefinedIDL), codegen.Options{PackageName: "gen"})
	var warnings []string
	for _, e := range diag.Entries() {
		if e.Severity == "warning" {
			warnings = append(warnings, e.Message)
		}
	}
	for name, owner := range map[string]string{
		"Nowhere1": "Thing", "Nowhere2": "Thing", "Nowhere3": "Thing", "Nowhere4": "Thing", "Nowhere10": "Thing",
		"Nowhere5": "Opts", "Nowhere6": "Alias", "Nowhere7": "Cb", "Nowhere8": "Cb", "Nowhere9": "Tools",
	} {
		found := false
		for _, w := range warnings {
			if strings.Contains(w, `type "`+name+`" has no Go type`) && strings.Contains(w, `"`+owner+`"`) {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning that %s (used by %s) has no Go type; warnings:\n%s", name, owner, strings.Join(warnings, "\n"))
		}
	}
}

// A defined name raises no warning, whatever kind it is.
func TestCATH88_DefinedNamesRaiseNoWarning(t *testing.T) {
	_, diag := codegen.BuildBindings(mustIR(t, cath88IDL), codegen.Options{PackageName: "gen"})
	for _, e := range diag.Entries() {
		t.Errorf("unexpected binding diagnostic: %s: %s", e.Severity, e.Message)
	}
}

// cath88E2EIDL passes a value of each named kind through a binding.
const cath88E2EIDL = `
enum Mode { "open", "closed" };
typedef unsigned long GLenum;
[Exposed=Window] interface Other {};
[Exposed=Window] interface Thing {
  attribute Mode mode;
  attribute Thing? friend;
  Thing? pick(Thing? t);
  Mode flip(Mode m);
  GLenum twice(GLenum n);
  sequence<Thing> all(sequence<Thing> ts);
};
`

// cath88Runner drives the generated binding from JavaScript: a named type
// crosses as the value it stands for, and an interface as its wrapper.
const cath88Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeThing struct {
	mode   Mode
	friend Thing
}

func (f *fakeThing) ModeAttr() Mode          { return f.mode }
func (f *fakeThing) SetModeAttr(v Mode)      { f.mode = v }
func (f *fakeThing) FriendAttr() Thing       { return f.friend }
func (f *fakeThing) SetFriendAttr(v Thing)   { f.friend = v }
func (f *fakeThing) Pick(t Thing) Thing      { return t }
func (f *fakeThing) Flip(m Mode) Mode {
	if m == ModeOpen {
		return ModeClosed
	}
	return ModeOpen
}
func (f *fakeThing) Twice(n GLenum) GLenum   { return 2 * n }
func (f *fakeThing) All(ts []Thing) []Thing  { return ts }

type fakeOther struct{}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	a, b := &fakeThing{mode: ModeOpen}, &fakeThing{}
	for name, impl := range map[string]*fakeThing{"a": a, "b": b} {
		vm.Set(name, ctx.Wrap(impl, func() goja.DynamicObject { return &ThingBinding{ctx: ctx, impl: impl} }))
	}
	other := &fakeOther{}
	vm.Set("other", ctx.Wrap(other, func() goja.DynamicObject { return &OtherBinding{ctx: ctx, impl: other} }))

	for _, js := range []string{
		// An enum is its string.
		"a.mode === 'open'",
		"(a.mode = 'closed', a.mode) === 'closed'",
		"a.flip('open') === 'closed' && typeof a.flip('closed') === 'string'",
		// A typedef is what it names.
		"a.twice(21) === 42",
		// An interface is the wrapper of the object, and null is nil.
		"a.pick(b) === b",
		"a.pick(null) === null",
		"(a.friend = b, a.friend) === b",
		"(a.friend = null, a.friend) === null",
		"(function () { var r = a.all([b, a]); return r.length === 2 && r[0] === b && r[1] === a })()",
		// An object of another interface is not a Thing: the implementation
		// is handed nil, not something it cannot use.
		"a.pick(other) === null",
		"a.pick(42) === null",
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}
	if a.mode != ModeClosed {
		t.Errorf("the implementation holds mode %q, want %q", a.mode, ModeClosed)
	}
}
`

func TestCATH88_NamedValuesCrossEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath88E2EIDL, cath88Runner)
}
