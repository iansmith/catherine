package webidl

import (
	"errors"
	"slices"
	"testing"
)

// CATH-91: a later level of a spec refines an earlier one by declaring a member
// again in a partial (cssom-view makes MouseEvent.screenX a double where
// uievents has a long). Merge keeps one declaration for each member name.

// memberTypes lists a definition's own attributes, constants and fields as
// "name:type", in order, and its operations as "name()".
func memberTypes(md *MergedDef) []string {
	var out []string
	for _, m := range md.Members {
		switch v := m.(type) {
		case *Attribute:
			out = append(out, v.Name+":"+typeText(v.IDLType))
		case *Constant:
			out = append(out, v.Name+":"+typeText(v.IDLType))
		case *Field:
			out = append(out, v.Name+":"+typeText(v.IDLType))
		case *Operation:
			out = append(out, v.Name+"()")
		}
	}
	return out
}

// warningTexts splits what Merge reported into its warnings and its errors.
func warningTexts(errs []error) (warnings, problems []string) {
	for _, e := range errs {
		var w *MergeWarning
		if errors.As(e, &w) {
			warnings = append(warnings, e.Error())
		} else {
			problems = append(problems, e.Error())
		}
	}
	return warnings, problems
}

func TestMergeMemberDeclaredAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		src      string
		def      string
		members  []string
		warnings []string
	}{
		"a partial replaces the primary's": {
			src: `
interface M { readonly attribute long screenX; attribute long y; };
partial interface M { readonly attribute double screenX; attribute long z; };`,
			def:      "M",
			members:  []string{"screenX:double", "y:long", "z:long"},
			warnings: []string{`interface "M": attribute "screenX" is declared again: type "double" replaces "long"`},
		},
		"a partial written before the primary still replaces it": {
			src: `
partial interface M { readonly attribute double screenX; };
interface M { readonly attribute long screenX; attribute long y; };`,
			def:      "M",
			members:  []string{"screenX:double", "y:long"},
			warnings: []string{`interface "M": attribute "screenX" is declared again: type "double" replaces "long"`},
		},
		"of two partials the later wins": {
			src: `
interface M { attribute long x; };
partial interface M { attribute double x; };
partial interface M { attribute DOMString? x; };`,
			def:     "M",
			members: []string{"x:DOMString?"},
			warnings: []string{
				`interface "M": attribute "x" is declared again: type "double" replaces "long"`,
				`interface "M": attribute "x" is declared again: type "DOMString?" replaces "double"`,
			},
		},
		"a mixin never replaces what the interface declares": {
			src: `
interface M { attribute long x; };
interface mixin Mx { attribute double x; attribute long z; };
M includes Mx;`,
			def:      "M",
			members:  []string{"x:long", "z:long"},
			warnings: []string{`interface "M": attribute "x" of mixin "Mx" is left out: the interface declares it, with type "long" where the mixin has "double"`},
		},
		"nor what a partial of the interface declares": {
			src: `
interface M {};
interface mixin Mx { attribute double x; };
M includes Mx;
partial interface M { attribute long x; };`,
			def:      "M",
			members:  []string{"x:long"},
			warnings: []string{`interface "M": attribute "x" of mixin "Mx" is left out: the interface declares it, with type "long" where the mixin has "double"`},
		},
		"of two mixins the later wins": {
			src: `
interface M { attribute long y; };
interface mixin A { attribute long x; };
interface mixin B { attribute sequence<double> x; };
M includes A;
M includes B;`,
			def:      "M",
			members:  []string{"y:long", "x:sequence<double>"},
			warnings: []string{`interface "M": attribute "x" is declared again: type "sequence<double>" replaces "long"`},
		},
		"a dictionary field": {
			src: `
dictionary D { long a = 0; DOMString b; };
partial dictionary D { (double or DOMString) a = 0; };`,
			def:      "D",
			members:  []string{"a:(double or DOMString)", "b:DOMString"},
			warnings: []string{`dictionary "D": field "a" is declared again: type "(double or DOMString)" replaces "long"`},
		},
		"a constant": {
			src: `
interface M { const unsigned short X = 1; };
partial interface M { const unsigned long X = 2; };`,
			def:      "M",
			members:  []string{"X:unsigned long"},
			warnings: []string{`interface "M": constant "X" is declared again: type "unsigned long" replaces "unsigned short"`},
		},
		"a namespace attribute": {
			src: `
namespace N { readonly attribute long x; };
partial namespace N { readonly attribute double x; };`,
			def:      "N",
			members:  []string{"x:double"},
			warnings: []string{`namespace "N": attribute "x" is declared again: type "double" replaces "long"`},
		},
		"twice in one definition": {
			src:      `interface M { attribute long x; attribute double x; };`,
			def:      "M",
			members:  []string{"x:double"},
			warnings: []string{`interface "M": attribute "x" is declared again: type "double" replaces "long"`},
		},
		"operations are overloads, not replacements": {
			src: `
interface M { undefined f(); };
partial interface M { undefined f(long a); };`,
			def:     "M",
			members: []string{"f()", "f()"},
		},
		"an attribute and an operation of one name are both kept": {
			src: `
interface M { attribute long f; };
partial interface M { undefined f(); };`,
			def:     "M",
			members: []string{"f:long", "f()"},
		},
	} {
		ir, errs := mergeSource(t, c.src)
		warnings, problems := warningTexts(errs)
		if len(problems) != 0 {
			t.Errorf("%s: errors %q, want none", name, problems)
		}
		if !slices.Equal(warnings, c.warnings) {
			t.Errorf("%s: warnings\n got %q\nwant %q", name, warnings, c.warnings)
		}
		if got := memberTypes(ir.Lookup(c.def)); !slices.Equal(got, c.members) {
			t.Errorf("%s: members %q, want %q", name, got, c.members)
		}
	}
}

// What another definition sees of a replaced member is the replacement: a child
// inherits it, another interface that includes the mixin is untouched, and
// LookupMember and AllMembers hold it once.
func TestMergeDeclaredAgainAsOthersSeeIt(t *testing.T) {
	t.Parallel()
	ir, _ := mergeSource(t, `
interface Base { attribute long x; };
partial interface Base { attribute double x; };
interface Child : Base { attribute long y; };

interface mixin Mx { attribute double m; };
interface Own { attribute long m; };
interface Plain {};
Own includes Mx;
Plain includes Mx;`)

	child := ir.Lookup("Child")
	var inherited []string
	for _, m := range child.InheritedMembers {
		inherited = append(inherited, m.(*Attribute).Name+":"+typeText(m.(*Attribute).IDLType))
	}
	if want := []string{"x:double"}; !slices.Equal(inherited, want) {
		t.Errorf("Child inherits %q, want %q", inherited, want)
	}
	if n := len(child.AllMembers()); n != 2 {
		t.Errorf("Child has %d members in all, want 2", n)
	}
	m, ok := child.LookupMember("x")
	if !ok || typeText(m.(*Attribute).IDLType) != "double" {
		t.Errorf("Child.LookupMember(x) = %v, %v; want the double", m, ok)
	}

	if got, want := memberTypes(ir.Lookup("Own")), []string{"m:long"}; !slices.Equal(got, want) {
		t.Errorf("Own has %q, want %q", got, want)
	}
	if got, want := memberTypes(ir.Lookup("Plain")), []string{"m:double"}; !slices.Equal(got, want) {
		t.Errorf("Plain has %q, want %q: leaving a mixin's member out of one interface must not take it from another", got, want)
	}
	if got, want := memberTypes(ir.Lookup("Mx")), []string{"m:double"}; !slices.Equal(got, want) {
		t.Errorf("the mixin itself has %q, want %q", got, want)
	}
}

// The warnings come in the same order every time, definition by definition in
// name order, whatever order a map hands the definitions out in.
func TestMergeDeclaredAgainIsReportedInAFixedOrder(t *testing.T) {
	t.Parallel()
	const src = `
interface Zed { attribute long a; attribute long b; };
partial interface Zed { attribute double b; attribute double a; };
interface Alpha { attribute long a; };
partial interface Alpha { attribute double a; };
dictionary Mid { long a; };
partial dictionary Mid { double a; };
interface mixin Mx { attribute double a; };
Zed includes Mx;
interface Lone : Missing {};`
	want := []string{
		`interface "Alpha": attribute "a" is declared again: type "double" replaces "long"`,
		`dictionary "Mid": field "a" is declared again: type "double" replaces "long"`,
		`interface "Zed": attribute "b" is declared again: type "double" replaces "long"`,
		`interface "Zed": attribute "a" is declared again: type "double" replaces "long"`,
		`interface "Zed": attribute "a" of mixin "Mx" is left out: the interface declares it, with type "double" where the mixin has "double"`,
		`"Lone" inherits from "Missing" which is not defined`,
	}
	for range 30 {
		_, errs := mergeSource(t, src)
		if got := errorTexts(errs); !slices.Equal(got, want) {
			t.Fatalf("reported\n got %q\nwant %q", got, want)
		}
	}
}

// A partial in another file replaces as one in the same file does.
func TestMergeFilesDeclaredAgain(t *testing.T) {
	t.Parallel()
	var files [][]Definition
	for _, src := range []string{
		`partial interface M { attribute double x; };`,
		`interface M { attribute long x; };`,
	} {
		defs, err := Parse(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		files = append(files, defs)
	}
	ir, errs := MergeFiles(files)
	if warnings, problems := warningTexts(errs); len(warnings) != 1 || len(problems) != 0 {
		t.Errorf("want one warning and no error, got %q", errorTexts(errs))
	}
	if got, want := memberTypes(ir.Lookup("M")), []string{"x:double"}; !slices.Equal(got, want) {
		t.Errorf("M has %q, want %q", got, want)
	}
}

func TestTypeText(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"long":                           "long",
		"unsigned long long?":            "unsigned long long?",
		"sequence<DOMString>":            "sequence<DOMString>",
		"record<DOMString, long>?":       "record<DOMString, long>?",
		"(Node or sequence<double>?)":    "(Node or sequence<double>?)",
		"Promise<undefined>":             "Promise<undefined>",
		"[Clamp] long":                   "long",
		"FrozenArray<(long or boolean)>": "FrozenArray<(long or boolean)>",
	} {
		defs, err := Parse("interface T { attribute " + src + " a; };")
		if err != nil {
			t.Fatalf("parse %q: %v", src, err)
		}
		if got := typeText(defs[0].(*Interface).Members[0].(*Attribute).IDLType); got != want {
			t.Errorf("typeText(%s) = %q, want %q", src, got, want)
		}
	}
}
