package codegen_test

import (
	"strings"
	"testing"
)

// CATH-96: an interface's regular operations may be overloaded, and each
// overload gets a Go method of its own. Static operations and a namespace's
// operations were not treated so: of two static overloads the second was
// dropped with an error, and two of a namespace's made two Go methods of one
// name, which does not compile (CSS.supports, WebAssembly.instantiate).

const cath96IDL = `
[Exposed=Window]
namespace Tools {
  boolean supports(DOMString property, DOMString value);
  boolean supports(DOMString conditionText);
  undefined plain(long x);
};

[Exposed=Window]
interface Maker {
  static Maker make(DOMString name);
  static Maker make(long size);
  static Maker make(DOMString name, long size);
  static boolean only(DOMString type);
};
`

// Each overload has its own Go name, made the way a regular operation's is:
// the argument count, and the kind of the argument that tells two of one count
// apart. What is not overloaded keeps the name it had.
func TestCATH96_OverloadsOfStaticAndNamespaceOperations(t *testing.T) {
	out, diags := both(t, cath96IDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	for fragment, want := range map[string]int{
		// The namespace's methods.
		") Supports1(ConditionText string) bool":          1,
		") Supports2(Property string, Value string) bool": 1,
		") Supports(":      0,
		") Plain(X int32)": 1,
		// The interface's static functions.
		"func MakerMake1String(Name string) Maker":       1,
		"func MakerMake1Int32(Size int32) Maker":         1,
		"func MakerMake2(Name string, Size int32) Maker": 1,
		"func MakerMake(":                  0,
		"func MakerOnly(Type string) bool": 1,
	} {
		if n := strings.Count(out, fragment); n != want {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", fragment, n, want, out)
		}
	}
}

// The generated code compiles: two methods of one name do not.
func TestCATH96_OverloadsCompile(t *testing.T) {
	generateAndBuild(t, mustIR(t, cath96IDL))
}

// Overloads that cannot be told apart by one argument's kind are reported as a
// regular operation's are, and the first is kept.
func TestCATH96_IndistinguishableOverloadsAreReported(t *testing.T) {
	out, diags := both(t, `
[Exposed=Window] interface A {};
[Exposed=Window] interface B {};
[Exposed=Window] namespace Tools { undefined take(A a); undefined take(B b); };
[Exposed=Window] interface Maker { static undefined take(A a); static undefined take(B b); };`)
	reported := diags["layer 1"].Entries()
	if len(reported) != 2 {
		t.Fatalf("want one warning for each owner and nothing else, got:\n%s", diags["layer 1"].Format())
	}
	// The generator takes the definitions in name order: Maker, then Tools.
	for i, owner := range []string{`interface "Maker"`, `namespace "Tools"`} {
		d := reported[i]
		if want := owner + `: overloads of "take" at 1 argument(s) are not distinguishable`; d.Severity != "warning" || !strings.HasPrefix(d.Message, want) {
			t.Errorf("want a warning starting %q, got %s: %s", want, d.Severity, d.Message)
		}
	}
	for fragment, want := range map[string]int{") Take1(A A)": 1, "func MakerTake1(A A)": 1, "Take1(B B)": 0} {
		if n := strings.Count(out, fragment); n != want {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", fragment, n, want, out)
		}
	}
}

// The name an overload is given may be one another operation of the owner has
// already (supports1 beside two overloads of supports). One of the two is
// dropped and reported; two methods of one name would not compile.
func TestCATH96_AnOverloadsNameMayBeTaken(t *testing.T) {
	out, diags := both(t, `
[Exposed=Window] namespace Tools {
  boolean supports(DOMString a);
  boolean supports(DOMString a, DOMString b);
  boolean supports1(DOMString x);
};
[Exposed=Window] interface Maker {
  static boolean make(DOMString a);
  static boolean make(DOMString a, DOMString b);
  static boolean make1(DOMString x);
};`)
	var got []string
	for _, d := range diags["layer 1"].Entries() {
		got = append(got, d.Severity+": "+d.Message)
	}
	want := []string{
		`error: interface "Maker": static operation "make1" dropped — collision (first wins)`,
		`error: namespace "Tools": operation "supports1" dropped — name collision (first wins)`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("layer 1 reported:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for fragment, want := range map[string]int{
		") Supports1(A string) bool": 1, ") Supports1(": 1, ") Supports2(": 1,
		"func MakerMake1(A string) bool": 1, "func MakerMake1(": 1, "func MakerMake2(": 1,
	} {
		if n := strings.Count(out, fragment); n != want {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", fragment, n, want, out)
		}
	}
}
