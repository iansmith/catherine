package codegen_test

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-97: the generators make up package-level Go names by adding to IDL
// names (FooBinding, NewFoo, FooParams, ColorRed, ParseColor), and a name made
// that way may be one a definition has. WebGPU's dictionary GPUBufferBinding was
// the binding type of its interface GPUBuffer, while every interface had one
// (see below); LanguageModel's static params() is the interface
// LanguageModelParams. The definition keeps its name, and the
// made-up one has an underscore after it.
//
// Since CATH-176 only an interface whose objects have indexed or named
// properties has a binding type, so the interfaces here that are to have one
// declare a named getter. The name is kept for every interface all the same,
// whether or not it has the type: what layer 1 names does not depend on which
// interfaces have one ("an interface with no binding type").

const cath97IDL = `
[Exposed=Window]
interface Foo {
  constructor();
  getter DOMString (DOMString name);
  const unsigned short KIND = 7;
  static Promise<FooParams?> params();
  static undefined plain();
  readonly attribute Color color;
};

// Foo's binding type would be FooBinding.
dictionary FooBinding { long x; };
// Foo.params() would be the function FooParams.
[Exposed=Window] interface FooParams { readonly attribute long top; getter DOMString (DOMString name); };
// Foo's constructor would be NewFoo.
dictionary NewFoo { long x; };
// The constant Foo.KIND would be FooKIND.
dictionary FooKIND { long x; };

enum Color { "red", "green" };
// Color's "red" would be ColorRed, and its parser ParseColor.
dictionary ColorRed { long x; };
dictionary ParseColor { long x; };
`

// messages returns what diag holds, one "severity: message" line each.
func messages(diag *codegen.Diagnostics) []string {
	var out []string
	for _, d := range diag.Entries() {
		out = append(out, d.Severity+": "+d.Message)
	}
	return out
}

func wantMessages(t *testing.T, layer string, diag *codegen.Diagnostics, want ...string) {
	t.Helper()
	if got := messages(diag); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s reported:\n%s\nwant:\n%s", layer, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func wantCounts(t *testing.T, src string, counts map[string]int) {
	t.Helper()
	for fragment, want := range counts {
		if n := strings.Count(src, fragment); n != want {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", fragment, n, want, src)
		}
	}
}

// Every definition keeps its name; each made-up name that is a definition's
// has an underscore after it, and a warning says so. A made-up name nothing
// else has is what it was.
func TestCATH97_AMadeUpNameThatADefinitionHas(t *testing.T) {
	out, diags := both(t, cath97IDL)
	wantMessages(t, "layer 1", diags["layer 1"],
		`warning: enum "Color": value "red" is named "ColorRed_" in Go — "ColorRed" is dictionary "ColorRed"`,
		`warning: enum "Color": parser is named "ParseColor_" in Go — "ParseColor" is dictionary "ParseColor"`,
		`warning: interface "Foo": constant "KIND" is named "FooKIND_" in Go — "FooKIND" is dictionary "FooKIND"`,
		`warning: interface "Foo": constructor is named "NewFoo_" in Go — "NewFoo" is dictionary "NewFoo"`,
		`warning: interface "Foo": static operation "params" is named "FooParams_" in Go — "FooParams" is interface "FooParams"`,
	)
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "Foo": binding type is named "FooBinding_" in Go — "FooBinding" is dictionary "FooBinding"`,
		`warning: interface "Foo": constant "KIND" is named "FooKIND_" in Go — "FooKIND" is dictionary "FooKIND"`,
	)
	wantCounts(t, out, map[string]int{
		// The definitions.
		"type FooBinding struct {": 1, "type FooParams interface {": 1, "type NewFoo struct {": 1,
		"type FooKIND struct {": 1, "type ColorRed struct {": 1, "type ParseColor struct {": 1,
		// What is named for them.
		"func FooParams_() any {":                 1,
		"func NewFoo_() Foo {":                    1,
		" FooKIND_ uint16 = 7\n":                  1,
		" ColorRed_ Color = \"red\"\n":            1,
		"func ParseColor_(s string) (Color, bool": 1,
		// What clashes with nothing.
		"func FooPlain() {":             1,
		" ColorGreen Color = \"green\"": 1,
	})

	// The bindings name the binding type, and read the constant, by the same names.
	wantCounts(t, bindingSource(t, cath97IDL), map[string]int{
		"type FooBinding_ struct {":       1,
		"type FooBinding struct {":        0,
		"&FooBinding{":                    0,
		"ToValue(FooKIND_)":               1,
		"type FooParamsBinding struct {":  1,
		"type FooParamsBinding_ struct {": 0,
	})
}

// The two files are one package, and it compiles.
func TestCATH97_ClashingNamesCompile(t *testing.T) {
	generateAndBuild(t, mustIR(t, cath97IDL))
}

// The ticket's own case, alone.
func TestCATH97_InterfaceAndDictionaryNamedForItsBinding(t *testing.T) {
	generateAndBuild(t, mustIR(t, `
[Exposed=Window] interface Foo { attribute long x; };
[Exposed=Window] interface Kid : Foo {};
dictionary FooBinding { long y; };`))
}

func TestCATH97_WhatCountsAsAClash(t *testing.T) {
	for name, c := range map[string]struct {
		idl      string
		layer1   []string // its warnings
		bindings []string
		counts   map[string]int // in generated.go and bindings.go together
	}{
		// Two made-up names may be one name. The first, in the order the
		// definitions are taken, keeps it.
		"two made-up names": {
			idl: `[Exposed=Window] interface Foo { static undefined barBaz(); };
[Exposed=Window] interface FooBar { static undefined baz(); };`,
			layer1: []string{`warning: interface "FooBar": static operation "baz" is named "FooBarBaz_" in Go — "FooBarBaz" is static operation "barBaz" of interface "Foo"`},
			counts: map[string]int{"func FooBarBaz() {": 1, "func FooBarBaz_() {": 1},
		},
		// A binding type keeps its name before anything layer 1 makes up, so
		// that the two files agree whichever is generated.
		"a static operation named for the binding type": {
			idl:    `[Exposed=Window] interface Foo { static undefined binding(); getter DOMString (DOMString name); };`,
			layer1: []string{`warning: interface "Foo": static operation "binding" is named "FooBinding_" in Go — "FooBinding" is binding type of interface "Foo"`},
			counts: map[string]int{"func FooBinding_() {": 1, "type FooBinding struct {": 1},
		},
		// And keeps it where the interface has no such type, its objects
		// having no indexed or named properties: layer 1 names what it did.
		"an interface with no binding type": {
			idl:    `[Exposed=Window] interface Foo { static undefined binding(); };`,
			layer1: []string{`warning: interface "Foo": static operation "binding" is named "FooBinding_" in Go — "FooBinding" is binding type of interface "Foo"`},
			counts: map[string]int{"func FooBinding_() {": 1, "type FooBinding struct {": 0, "FooBinding{": 0, "func fooInterface(": 1},
		},
		// A mixin has no Go type, so its name is free.
		"a mixin's name is nobody's": {
			idl: `[Exposed=Window] interface Foo { getter DOMString (DOMString name); };
interface mixin FooBinding { attribute long x; };
Foo includes FooBinding;`,
			counts: map[string]int{"type FooBinding struct {": 1},
		},
		// A mixin's constant is a member of every interface that includes the
		// mixin, and each has its own Go constant for it.
		"a mixin's constant is each interface's own": {
			idl: `interface mixin Consts { const unsigned short KIND = 7; };
[Exposed=Window] interface Foo {};
Foo includes Consts;
[Exposed=Window] interface Bar {};
Bar includes Consts;
dictionary FooKIND { long x; };`,
			layer1:   []string{`warning: interface "Foo": constant "KIND" is named "FooKIND_" in Go — "FooKIND" is dictionary "FooKIND"`},
			bindings: []string{`warning: interface "Foo": constant "KIND" is named "FooKIND_" in Go — "FooKIND" is dictionary "FooKIND"`},
			counts: map[string]int{
				" FooKIND_ uint16 = 7\n": 1, " BarKIND uint16 = 7\n": 1,
				"ToValue(FooKIND_)": 1, "ToValue(BarKIND)": 1,
			},
		},
		// A namespace is a Go variable of its name.
		"a namespace's name": {
			idl: `[Exposed=Window] interface Foo { constructor(); };
[Exposed=Window] namespace NewFoo { undefined go(); };`,
			layer1: []string{`warning: interface "Foo": constructor is named "NewFoo_" in Go — "NewFoo" is namespace "NewFoo"`},
			counts: map[string]int{"func NewFoo_() Foo {": 1, "var NewFoo = ": 1},
		},
		// The functions and the type the generators always write.
		"the bindings' own names": {
			idl: `[Exposed=Window] interface Foo {};
dictionary Register { long x; };
dictionary ExposedBindings { long x; };`,
			bindings: []string{
				`warning: the function that registers the bindings is named "Register_" in Go — "Register" is dictionary "Register"`,
				`warning: the list of exposed bindings is named "ExposedBindings_" in Go — "ExposedBindings" is dictionary "ExposedBindings"`,
			},
			counts: map[string]int{"func Register_(vm ": 1, "var ExposedBindings_ = ": 1},
		},
		"the entry of a pair async iterable": {
			idl: `[Exposed=Window] interface Entry { readonly attribute long x; };
[Exposed=Window] interface Stream { async_iterable<DOMString, long>; };`,
			layer1: []string{`warning: the entry type of a pair async iterable is named "Entry_" in Go — "Entry" is interface "Entry"`},
			counts: map[string]int{"type Entry_[K, V any] struct {": 1, "iter.Seq2[Entry_[string, int32], error]": 1, "type Entry interface {": 1},
		},
		// Two interfaces with pair async iterables have one entry type.
		"one entry type for every pair async iterable": {
			idl: `[Exposed=Window] interface One { async_iterable<DOMString, long>; };
[Exposed=Window] interface Two { async_iterable<DOMString, long>; };`,
			counts: map[string]int{"type Entry[K, V any] struct {": 1},
		},
		// A name with an underscore after it may be taken as well.
		"a made-up name taken twice over": {
			idl: `[Exposed=Window] interface Foo { static undefined binding(); getter DOMString (DOMString name); };
dictionary FooBinding { long x; };`,
			layer1:   []string{`warning: interface "Foo": static operation "binding" is named "FooBinding__" in Go — "FooBinding" is dictionary "FooBinding"`},
			bindings: []string{`warning: interface "Foo": binding type is named "FooBinding_" in Go — "FooBinding" is dictionary "FooBinding"`},
			counts:   map[string]int{"func FooBinding__() {": 1, "type FooBinding_ struct {": 1, "type FooBinding struct {": 1},
		},
		// A constant is found by its interface's IDL name, which need not be
		// the Go one.
		"a constant of an interface whose Go name is not its IDL name": {
			idl: `[Exposed=Window] interface foo_bar { const long KIND = 1; };
dictionary FooBarKIND { long x; };`,
			layer1:   []string{`warning: interface "foo_bar": constant "KIND" is named "FooBarKIND_" in Go — "FooBarKIND" is dictionary "FooBarKIND"`},
			bindings: []string{`warning: interface "foo_bar": constant "KIND" is named "FooBarKIND_" in Go — "FooBarKIND" is dictionary "FooBarKIND"`},
			counts:   map[string]int{" FooBarKIND_ int32 = 1\n": 1, "ToValue(FooBarKIND_)": 1},
		},
		// What both files name is settled in a fixed order: the generators'
		// own names first, then each interface's binding type before its
		// constants.
		"a constant named for the binding type": {
			idl:      `[Exposed=Window] interface Foo { const long Binding = 1; getter DOMString (DOMString name); };`,
			layer1:   []string{`warning: interface "Foo": constant "Binding" is named "FooBinding_" in Go — "FooBinding" is binding type of interface "Foo"`},
			bindings: []string{`warning: interface "Foo": constant "Binding" is named "FooBinding_" in Go — "FooBinding" is binding type of interface "Foo"`},
			counts:   map[string]int{" FooBinding_ int32 = 1\n": 1, "type FooBinding struct {": 1},
		},
		"a constant named for the list of bindings": {
			idl:      `[Exposed=Window] interface Exposed { const long Bindings = 1; };`,
			layer1:   []string{`warning: interface "Exposed": constant "Bindings" is named "ExposedBindings_" in Go — "ExposedBindings" is the list of exposed bindings`},
			bindings: []string{`warning: interface "Exposed": constant "Bindings" is named "ExposedBindings_" in Go — "ExposedBindings" is the list of exposed bindings`},
			counts:   map[string]int{" ExposedBindings_ int32 = 1\n": 1, "var ExposedBindings = ": 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, diags := both(t, c.idl)
			wantMessages(t, "layer 1", diags["layer 1"], c.layer1...)
			wantMessages(t, "bindings", diags["bindings"], c.bindings...)
			wantCounts(t, out+bindingSource(t, c.idl), c.counts)
			generateAndBuild(t, mustIR(t, c.idl))
		})
	}
}

// The names do not depend on which generator runs, on which runs first when
// both are given one IR, or on how often.
func TestCATH97_NamesAreTheSameOnEveryRun(t *testing.T) {
	first, _ := both(t, cath97IDL)
	firstBindings := bindingSource(t, cath97IDL)
	for range 5 {
		if again, _ := both(t, cath97IDL); again != first {
			t.Fatalf("layer 1 differs between runs")
		}
		if again := bindingSource(t, cath97IDL); again != firstBindings {
			t.Fatalf("the bindings differ between runs")
		}
	}

	opts := codegen.Options{PackageName: "gen"}
	render := func(f *codegen.File) string {
		t.Helper()
		src, err := f.Render()
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		return string(src)
	}
	for _, bindingsFirst := range []bool{false, true} {
		ir := mustIR(t, cath97IDL)
		var layer1, bindings *codegen.File
		if bindingsFirst {
			bindings, _ = codegen.BuildBindings(ir, opts)
			layer1, _ = codegen.BuildGenerated(ir, opts)
		} else {
			layer1, _ = codegen.BuildGenerated(ir, opts)
			bindings, _ = codegen.BuildBindings(ir, opts)
		}
		if normalizeSpaces(render(layer1)) != first {
			t.Errorf("layer 1 differs when one IR is given to both generators (bindings first: %v)", bindingsFirst)
		}
		if render(bindings) != firstBindings {
			t.Errorf("the bindings differ when one IR is given to both generators (bindings first: %v)", bindingsFirst)
		}
	}
}

// A block of constants is not a declaration of any name of its own: a
// definition named for the block (FooConsts) is not in its way.
func TestCATH97_ABlockOfConstantsHasNoName(t *testing.T) {
	const idl = `[Exposed=Window] interface Foo { const long A = 1; };
dictionary FooConsts { long x; };`
	out, diags := both(t, idl)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	wantCounts(t, out, map[string]int{"type FooConsts struct {": 1, " FooA int32 = 1\n": 1})
	generateAndBuild(t, mustIR(t, idl))
}

// Two definitions that have one Go name cannot both be declared, and neither
// gives way: both generators say so, and neither leaves one of them out
// without a word.
func TestCATH97_TwoDefinitionsOfOneGoName(t *testing.T) {
	for name, c := range map[string]struct{ idl, want string }{
		"two names that differ in case": {
			idl:  `dictionary Foo { long x; }; enum foo { "a" };`,
			want: `error: dictionary "Foo" and enum "foo" are both named "Foo" in Go`,
		},
		// A callback interface is declared under its own name (CATH-156).
		"two callback interfaces whose names differ in case": {
			idl:  `callback interface Foo { undefined f(); }; callback interface foo { undefined g(); };`,
			want: `error: callback interface "Foo" and callback interface "foo" are both named "Foo" in Go`,
		},
		// Each one after the first is reported against the first.
		"three of one name": {
			idl: `dictionary Foo { long x; }; enum foo { "a" }; typedef long foo_;`,
			want: `error: dictionary "Foo" and enum "foo" are both named "Foo" in Go
error: dictionary "Foo" and typedef "foo_" are both named "Foo" in Go`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			opts := codegen.Options{PackageName: "gen"}
			f, layer1 := codegen.BuildGenerated(mustIR(t, c.idl), opts)
			wantMessages(t, "layer 1", layer1, c.want)
			_, bindings := codegen.BuildBindings(mustIR(t, c.idl), opts)
			wantMessages(t, "bindings", bindings, c.want)
			// The file holds both declarations, and so is not one to write.
			if _, err := f.Render(); err == nil || !strings.Contains(err.Error(), "duplicate declaration") {
				t.Errorf("Render: want the duplicate declaration refused, got %v", err)
			}
		})
	}
}

// The comment on an enum's parser names the constant by the name it has.
func TestCATH97_ParserCommentNamesTheConstant(t *testing.T) {
	out, _ := both(t, `enum Color { "", "red" }; dictionary ColorEmpty { long x; };`)
	wantCounts(t, out, map[string]int{"equals ColorEmpty_ because": 1, "equals ColorEmpty because": 0})
}
