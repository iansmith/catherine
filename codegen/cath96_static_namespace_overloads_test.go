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

// layer1Messages returns what layer 1 reports for idl, one "severity: message"
// line each, and its source.
func layer1Messages(t *testing.T, idl string) (out string, got []string) {
	t.Helper()
	out, diags := both(t, idl)
	for _, d := range diags["layer 1"].Entries() {
		got = append(got, d.Severity+": "+d.Message)
	}
	return out, got
}

// Where it is an overload that loses the name, the report says which: the
// other overloads of the operation are still declared.
func TestCATH96_ADroppedOverloadIsNamed(t *testing.T) {
	out, got := layer1Messages(t, `
[Exposed=Window] namespace Tools {
  boolean supports1(DOMString x);
  boolean supports(DOMString a);
  boolean supports(DOMString a, DOMString b);
};
[Exposed=Window] interface Maker {
  static boolean make1(DOMString x);
  static boolean make(DOMString a);
  static boolean make(DOMString a, DOMString b);
};`)
	want := []string{
		`error: interface "Maker": overloaded static operation "make" → function "MakerMake1" dropped — collision (first wins)`,
		`error: namespace "Tools": overloaded operation "supports" → method "Supports1" dropped — name collision (first wins)`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("layer 1 reported:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for fragment, want := range map[string]int{
		") Supports1(X string) bool": 1, ") Supports1(": 1, ") Supports2(": 1,
		"func MakerMake1(X string) bool": 1, "func MakerMake1(": 1, "func MakerMake2(": 1,
	} {
		if n := strings.Count(out, fragment); n != want {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", fragment, n, want, out)
		}
	}
}

// A static attribute's accessor may have the name an overload was given. The
// accessor is dropped, and that is reported: it used to go without a word.
func TestCATH96_AStaticAttributeUnderAnOverloadsName(t *testing.T) {
	out, got := layer1Messages(t, `
[Exposed=Window] interface Maker {
  static long getX(long a);
  static long getX(long a, long b);
  static long setX(long a);
  static long setX(long a, long b);
  static attribute long x1;
};`)
	want := []string{
		`error: interface "Maker": getter of static attribute "x1" dropped — collision (first wins)`,
		`error: interface "Maker": setter of static attribute "x1" dropped — collision (first wins)`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("layer 1 reported:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if n := strings.Count(out, "func MakerGetX1("); n != 1 {
		t.Errorf("MakerGetX1 is declared %d times, want once, in:\n%s", n, out)
	}
}

// The warning about optional arguments says whose operation it is.
func TestCATH96_OverloadWarningsNameTheOwner(t *testing.T) {
	_, got := layer1Messages(t, `
[Exposed=Window] namespace Tools { undefined f(optional long a); undefined f(DOMString a, DOMString b); };
[Exposed=Window] interface Maker { static undefined f(optional long a); static undefined f(DOMString a, DOMString b); };`)
	if len(got) != 2 {
		t.Fatalf("want one warning for each owner, got:\n%s", strings.Join(got, "\n"))
	}
	for i, owner := range []string{`interface "Maker"`, `namespace "Tools"`} {
		if want := "warning: " + owner + `: overloaded operation "f" has optional/variadic argument(s)`; !strings.HasPrefix(got[i], want) {
			t.Errorf("want a warning starting %q, got %s", want, got[i])
		}
	}
}

// The overloads may be written apart, in a partial or with another operation
// between them. They are declared together, where the first is written.
func TestCATH96_OverloadsWrittenApart(t *testing.T) {
	out, got := layer1Messages(t, `
[Exposed=Window] namespace Tools { boolean supports(DOMString a, DOMString b); undefined mid(); };
partial namespace Tools { boolean supports(DOMString c); };
[Exposed=Window] interface Maker { static Maker make(DOMString a, DOMString b); static undefined mid(); };
partial interface Maker { static Maker make(DOMString c); };`)
	if len(got) != 0 {
		t.Errorf("unexpected diagnostics:\n%s", strings.Join(got, "\n"))
	}
	wantOrder := func(fragments ...string) {
		t.Helper()
		at := -1
		for _, f := range fragments {
			i := strings.Index(out, f)
			if i < 0 || i < at {
				t.Errorf("want %q in that order, in:\n%s", fragments, out)
				return
			}
			at = i
		}
	}
	wantOrder(") Supports1(C string) bool", ") Supports2(A string, B string) bool", ") Mid()")
	wantOrder("func MakerMake1(C string) Maker", "func MakerMake2(A string, B string) Maker", "func MakerMid()")
}
