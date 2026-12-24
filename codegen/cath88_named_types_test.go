package codegen_test

// CATH-88: a type name the IR defines maps to the Go type generated for it,
// not to any.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

// cath88IDL uses one name of each kind in type position: an interface, an
// enum, a dictionary, a typedef, a callback function and a callback interface.
const cath88IDL = `
[Exposed=Window] interface Element {};
enum Mode { "open", "closed" };
dictionary Init { Element? root; Mode mode; sequence<Element> more; };
typedef unsigned long GLenum;
callback Handler = undefined (Element target);
callback interface Listener { undefined handleEvent(Element target); };
[Exposed=Window] interface Document {
  const GLenum DEPTH = 0x100;
  readonly attribute Element? documentElement;
  attribute Mode mode;
  undefined configure(Init init, Mode mode, Handler? onDone);
  sequence<Element> all(optional Element? from);
  GLenum? depth();
  undefined listen(Listener l);
};
`

func TestCATH88_NamedTypesInLayer1(t *testing.T) {
	f, diag := codegen.BuildGenerated(mustIR(t, cath88IDL), codegen.Options{PackageName: "gen"})
	wantNoDiagnostics(t, diag)
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantSource(t, normalizeSpaces(string(src)),
		"DocumentElementAttr() Element\n",
		"ModeAttr() Mode\n",
		"SetModeAttr(V Mode)\n",
		"Configure(Init Init, Mode Mode, OnDone Handler)\n",
		"All(From Element) []Element\n",
		"Depth() *GLenum\n",
		// A callback interface with one operation is an interface with the
		// operation as its method, under its own name.
		"type Listener interface {\n HandleEvent(Target Element)\n}\n",
		"Listen(L Listener)\n",
		"DocumentDEPTH GLenum = 0x100\n",
		// A callback function is an interface with the method Call.
		"type Handler interface {\n Call(Target Element)\n}\n",
		"Root *Element `json:\"root,omitempty\"`\n",
		"Mode *Mode `json:\"mode,omitempty\"`\n",
		"More *[]Element `json:\"more,omitempty\"`\n",
	)
}

// wantNoDiagnostics fails the test for each error or warning in diag.
func wantNoDiagnostics(t *testing.T, diag *codegen.Diagnostics) {
	t.Helper()
	for _, e := range diag.Entries() {
		t.Errorf("unexpected diagnostic: %s: %s", e.Severity, e.Message)
	}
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
	wantNoDiagnostics(t, diag)
}

// A constant whose type has no Go type is still a constant that compiles: it
// is declared without a type, and the warning says why.
func TestCATH88_ConstantOfUnresolvedTypeCompiles(t *testing.T) {
	ir := mustIR(t, `[Exposed=Window] interface Thing { const Nowhere K = 1; };`)
	out := generateAndBuild(t, ir)
	if strings.Contains(out, "ThingK any") {
		t.Errorf("the constant is typed any:\n%s", out)
	}
	_, diag := codegen.BuildGenerated(ir, codegen.Options{PackageName: "gen"})
	got := diag.Format()
	if !strings.Contains(got, `"Thing" constant "K": type "Nowhere" has no Go type`) {
		t.Errorf("no warning about the constant's type; diagnostics:\n%s", got)
	}
	// One warning says why; a second about the same constant is noise.
	if strings.Contains(got, "declared without a type") {
		t.Errorf("a second warning about the same constant; diagnostics:\n%s", got)
	}
}

// The same holds one typedef away, where the constant's Go type is a name and
// not the word any: a typedef of a name nothing defines, and a typedef of a
// union. The constant is named in a warning either way.
func TestCATH88_ConstantOfNonPrimitiveTypedefCompiles(t *testing.T) {
	ir := mustIR(t, `
typedef Nowhere NW;
typedef (long or DOMString) U;
[Exposed=Window] interface Thing { const NW K = 1; const U UK = 5; const unsigned long OK = 7; };`)
	out := generateAndBuild(t, ir)
	wantSource(t, normalizeSpaces(out), "ThingK = 1\n", "ThingUK = 5\n", "ThingOK uint32 = 7\n")
	_, diag := codegen.BuildGenerated(ir, codegen.Options{PackageName: "gen"})
	got := diag.Format()
	for _, name := range []string{"K", "UK"} {
		if !strings.Contains(got, `"Thing" constant "`+name+`": `) {
			t.Errorf("no warning names constant %s; diagnostics:\n%s", name, got)
		}
	}
	if strings.Contains(got, `constant "OK"`) {
		t.Errorf("a warning about the constant that has a primitive type:\n%s", got)
	}
}

// A constant with no type is still a number of any size to the binding, which
// must not take it for a Go int.
func TestCATH88_LargeConstantOfUnresolvedTypeCompiles(t *testing.T) {
	generateAndBuild(t, mustIR(t, `[Exposed=Window] interface Thing {
  const Nowhere BIG = 0xFFFFFFFFFFFFFFFF;
  const Nowhere FRACTION = 1.5;
  const Nowhere FLAG = true;
};`))
}

// A typedef defined in terms of itself has no Go type: an alias cannot name
// itself. It is an error, not Go that does not compile.
func TestCATH88_TypedefNamingItselfIsAnError(t *testing.T) {
	for _, tc := range []struct {
		idl  string
		want []string
	}{
		{`typedef A B; typedef B A;`, []string{`typedef "A" is defined in terms of itself`, `typedef "B" is defined in terms of itself`}},
		{`typedef sequence<Tree> Tree;`, []string{`typedef "Tree" is defined in terms of itself`}},
		{`typedef record<DOMString, Bag> Bag;`, []string{`typedef "Bag" is defined in terms of itself`}},
		// Z leads into a cycle it is not part of.
		{`typedef X Y; typedef Y X; typedef Y Z;`, []string{`typedef "X" is defined in terms of itself`, `typedef "Y" is defined in terms of itself`}},
	} {
		// Both generators refuse: the bindings would name a type that layer 1
		// does not declare.
		for name, build := range map[string]func(*webidl.IR, codegen.Options) (*codegen.File, *codegen.Diagnostics){
			"layer 1": codegen.BuildGenerated, "bindings": codegen.BuildBindings,
		} {
			_, diag := build(mustIR(t, tc.idl), codegen.Options{PackageName: "gen"})
			var got []string
			for _, e := range diag.Errors() {
				got = append(got, e.Message)
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("%s, %s:\n got errors %q\nwant %q", tc.idl, name, got, tc.want)
			}
		}
	}
	// A union and a Promise end the chain: each is any whatever it names.
	for _, idl := range []string{`typedef (long or sequence<JSONish>) JSONish;`, `typedef Promise<Later> Later;`} {
		_, diag := codegen.BuildGenerated(mustIR(t, idl), codegen.Options{PackageName: "gen"})
		wantNoDiagnostics(t, diag)
	}
}

// A type that cannot be mapped at all is an error wherever it appears, and an
// error stops both generators before they write a file.
func TestCATH88_UnmappableTypeIsAnErrorThatRefuses(t *testing.T) {
	ir := mustIR(t, `[Exposed=Window] interface Thing {
  async_sequence<long> f();
  undefined g(async_sequence<long> s);
  attribute async_sequence<long> a;
  getter async_sequence<long> (unsigned long i);
  setter undefined (unsigned long i, async_sequence<long> v);
};`)
	opts := codegen.Options{PackageName: "gen"}
	_, diag := codegen.BuildGenerated(ir, opts)
	got := diag.Format()
	for _, user := range []string{`"Thing" operation "f" return type`, `"Thing" argument "s"`, `"Thing" attribute "a"`, `"Thing" getter return type`, `"Thing" setter value`} {
		if !strings.Contains(got, "error: "+user+": cannot map type: ") {
			t.Errorf("layer 1 has no error for %s; diagnostics:\n%s", user, got)
		}
	}
	if _, diag := codegen.BuildBindings(ir, opts); diag.IsClean() {
		t.Errorf("the binding generator reports no error; diagnostics:\n%s", diag.Format())
	}
	for name, generate := range map[string]func(*webidl.IR, codegen.Options) error{
		"Generate": codegen.Generate, "GenerateBindings": codegen.GenerateBindings,
	} {
		opts.OutputDir = t.TempDir()
		err := generate(ir, opts)
		if err == nil || !strings.Contains(err.Error(), "cannot map type") {
			t.Errorf("%s: got error %v, want one naming the type that cannot be mapped", name, err)
		}
		if files, _ := filepath.Glob(filepath.Join(opts.OutputDir, "*")); len(files) != 0 {
			t.Errorf("%s wrote %v after refusing", name, files)
		}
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
  DOMString kind(Other o);
  DOMString kinds(sequence<Other> os);
  const Nowhere LIMIT = 4294967296;
  const Nowhere HALF = 0.5;
  const GLenum DEPTH = 0x100;
};
`

// cath88Runner drives the generated binding from JavaScript: a named type
// crosses as the value it stands for, and an interface as its wrapper.
const cath88Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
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
func (f *fakeThing) Kind(o Other) string     { return fmt.Sprintf("%T", o) }
func (f *fakeThing) Kinds(os []Other) string {
	var kinds []string
	for _, o := range os {
		kinds = append(kinds, fmt.Sprintf("%T", o))
	}
	return strings.Join(kinds, " ")
}

type fakeOther struct{}

func TestE2E(t *testing.T) {
	vm := goja.New()
	// The context knows which interface each wrapper is of: without that, an
	// object is of every interface its Go type satisfies.
	ctx := Register(vm, e2eEnv{})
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
		"a.kind(other) === '*gen.fakeOther'",
		"a.kinds([other, other]) === '*gen.fakeOther *gen.fakeOther'",
		// A constant is its number, with a type or without one.
		"a.DEPTH === 256",
		"a.LIMIT === 4294967296",
		"a.HALF === 0.5",
	} {
		holds(t, vm, js)
	}
	for _, js := range []string{
		// An object of another interface is not a Thing, and the
		// implementation is not called (CATH-152).
		"a.pick(other)",
		"a.pick(42)",
		// Other has no members, so its Go interface has no methods and any Go
		// value would satisfy it. Still only an object of it is taken.
		"a.kind(a)",
		"a.kind(42)",
		"a.kind('s')",
		"a.kind({x: 1})",
		"a.kind(function () {})",
		"a.kind(null)",
		"a.kinds([other, 1])",
		"a.kinds([other, {}])",
	} {
		throwsTypeError(t, vm, js)
	}
	if a.mode != ModeClosed {
		t.Errorf("the implementation holds mode %q, want %q", a.mode, ModeClosed)
	}
}
`

func TestCATH88_NamedValuesCrossEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath88E2EIDL, cath88Runner)
}
