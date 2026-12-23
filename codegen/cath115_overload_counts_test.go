package codegen_test

import (
	"strings"
	"testing"
)

// CATH-115: an overload accepts every argument count from the number of
// arguments it requires to the number it declares, and any number from the
// required one up if its last argument is variadic. The binding went by the
// declared number alone: f(1) below matched neither overload and returned
// undefined without calling anything.

// cath115Clear is overloads that can be told apart at every count.
const cath115Clear = `
  undefined f(long a, optional long b);
  undefined f(DOMString s, DOMString t, DOMString u);

  undefined g();
  undefined g(DOMString first, long... rest);

  undefined h(long a, long b);
  undefined h(long a, long b, long c, long d);

  DOMString k(long a, optional long b);
  DOMString k(DOMString s, optional long b);
`

// cath115Unclear is overloads that some count cannot tell apart. Both
// overloads of m accept one argument, an object in each. All three of p accept
// one argument or two: a number in one of them, an object in the other two.
const cath115Unclear = `
  undefined m(A x);
  undefined m(B x, optional long y);

  undefined p(long a, optional long b, optional long c);
  undefined p(A x, optional long y);
  undefined p(B x, optional long y, optional long z, optional long w);
`

// cath115IDL is an interface Over with members, and the interfaces A and B.
func cath115IDL(members string) string {
	return "[Exposed=Window] interface A {};\n[Exposed=Window] interface B {};\n[Exposed=Window] interface Over {" + members + "};\n"
}

// An optional or variadic argument among the overloads is nothing to warn
// about: the dispatcher knows what counts each overload accepts.
func TestCATH115_OptionalAndVariadicArgumentsAreNotWarnedAbout(t *testing.T) {
	_, diags := both(t, cath115IDL(cath115Clear))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
}

// The same holds for the overloads that are not bound to JavaScript, a
// namespace's and an interface's static ones.
func TestCATH115_NoWarningForUnboundOverloads(t *testing.T) {
	_, got := layer1Messages(t, `
[Exposed=Window] namespace Tools { undefined f(optional long a); undefined f(DOMString a, DOMString b); };
[Exposed=Window] interface Maker { static undefined f(optional long a); static undefined f(DOMString a, DOMString b); };`)
	if len(got) != 0 {
		t.Errorf("layer 1 reported:\n%s\nwant nothing", strings.Join(got, "\n"))
	}
}

// The method each overload has in layer 1 is named as it was.
func TestCATH115_MethodNamesDoNotMove(t *testing.T) {
	src, _ := both(t, cath115IDL(cath115Clear))
	wantSource(t, goInterface(t, src, "Over"),
		"F2(A int32, B int32)\n",
		"F3(S string, T string, U string)\n",
		"G0()\n",
		"G2(First string, Rest ...int32)\n",
		"H2(A int32, B int32)\n",
		"H4(A int32, B int32, C int32, D int32)\n",
		"K2Int32(A int32, B int32) string\n",
		"K2String(S string, B int32) string\n",
	)
}

// Overloads that accept the same count and that no argument's kind tells
// apart: the binding says which count, which method a call with it reaches,
// and which it reaches that one in place of. Where an argument's kind tells
// some of them apart (p's number from its two objects), it still chooses among
// those. Layer 1 declares every overload and has nothing to say.
func TestCATH115_OverloadsOneCountCannotTellApart(t *testing.T) {
	_, diags := both(t, cath115IDL(cath115Unclear))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "Over": overloads of "m" called with 1 argument(s) are not distinguishable by a single runtime argument kind — "M1" is called in place of "M2"`,
		`warning: interface "Over": overloads of "p" called with 1 or 2 argument(s) are not distinguishable by a single runtime argument kind — "P2" is called in place of "P4"`,
	)
}

const cath115Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeOver writes down each method called on it, with its arguments.
type fakeOver struct{ log []string }

func (o *fakeOver) say(format string, a ...any) { o.log = append(o.log, fmt.Sprintf(format, a...)) }

func (o *fakeOver) F2(a int32, b int32)           { o.say("F2(%d,%d)", a, b) }
func (o *fakeOver) F3(s string, t string, u string) { o.say("F3(%s,%s,%s)", s, t, u) }
func (o *fakeOver) G0()                            { o.say("G0()") }
func (o *fakeOver) G2(first string, rest ...int32) { o.say("G2(%s,%v)", first, rest) }
func (o *fakeOver) H2(a int32, b int32)            { o.say("H2(%d,%d)", a, b) }
func (o *fakeOver) H4(a int32, b int32, c int32, d int32) {
	o.say("H4(%d,%d,%d,%d)", a, b, c, d)
}
func (o *fakeOver) K2Int32(a int32, b int32) string { o.say("K2Int32(%d,%d)", a, b); return "number" }
func (o *fakeOver) K2String(s string, b int32) string {
	o.say("K2String(%s,%d)", s, b)
	return "string"
}
func (o *fakeOver) M1(x A)          { o.say("M1") }
func (o *fakeOver) M2(x B, y int32) { o.say("M2(%d)", y) }
func (o *fakeOver) P2(x A, y int32) { o.say("P2(%d)", y) }
func (o *fakeOver) P3(a int32, b int32, c int32) { o.say("P3(%d,%d,%d)", a, b, c) }
func (o *fakeOver) P4(x B, y int32, z int32, w int32) { o.say("P4(%d,%d,%d)", y, z, w) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	over := &fakeOver{}
	vm.Set("over", ctx.Wrap(over, func() goja.DynamicObject { return &OverBinding{ctx: ctx, impl: over} }))

	for _, c := range []struct{ js, want string }{
		// Fewer arguments than an overload declares, where the rest are optional.
		{"over.f(1)", "F2(1,0)"},
		{"over.f(1, 2)", "F2(1,2)"},
		{"over.f('a', 'b', 'c')", "F3(a,b,c)"},
		// More than any overload declares: the extra ones are ignored.
		{"over.f('a', 'b', 'c', 'd')", "F3(a,b,c)"},
		{"over.h(1, 2)", "H2(1,2)"},
		{"over.h(1, 2, 3, 4)", "H4(1,2,3,4)"},
		{"over.h(1, 2, 3, 4, 5)", "H4(1,2,3,4)"},
		// A variadic argument takes none, one, or more than the overload declares.
		{"over.g()", "G0()"},
		{"over.g('x')", "G2(x,[])"},
		{"over.g('x', 1)", "G2(x,[1])"},
		{"over.g('x', 1, 2, 3)", "G2(x,[1 2 3])"},
		// Several overloads accept the count: an argument's kind chooses.
		{"over.k(7)", "K2Int32(7,0)"},
		{"over.k('s')", "K2String(s,0)"},
		{"over.k(7, 8)", "K2Int32(7,8)"},
		{"over.k('s', 8)", "K2String(s,8)"},
		// Two that no argument's kind tells apart: the one the warning names.
		{"over.m({})", "M1"},
		{"over.m({}, 5)", "M2(5)"},
		// Three, two of which no argument's kind tells apart: the kind still
		// tells the third from them.
		{"over.p(5)", "P3(5,0,0)"},
		{"over.p(5, 6)", "P3(5,6,0)"},
		{"over.p({})", "P2(0)"},
		{"over.p({}, 1)", "P2(1)"},
		{"over.p(5, 6, 7)", "P3(5,6,7)"},
		{"over.p({}, 1, 2)", "P4(1,2,0)"},
		{"over.p({}, 1, 2, 3)", "P4(1,2,3)"},
		// An argument of no overload's kind goes where the last overload's
		// kind goes: to the one the warning says is called, not the one it
		// says is not.
		{"over.p(null)", "P2(0)"},
		{"over.k(null)", "K2String(,0)"},
	} {
		over.log = nil
		if _, err := vm.RunString(c.js); err != nil {
			t.Errorf("%s: %v", c.js, err)
			continue
		}
		if got := strings.Join(over.log, " "); got != c.want {
			t.Errorf("%s called %q, want %q", c.js, got, c.want)
		}
	}

	// A result comes back from the overload that was reached.
	holds(t, vm, "over.k(7) === 'number' && over.k('s') === 'string'")

	// A count no overload accepts is a TypeError, and nothing is called.
	for _, js := range []string{"over.f()", "over.h()", "over.h(1)", "over.h(1, 2, 3)", "over.m()"} {
		over.log = nil
		holds(t, vm, "(function () { try { "+js+"; return false } catch (e) { return e instanceof TypeError } })()")
		if len(over.log) != 0 {
			t.Errorf("%s called %q, want nothing", js, strings.Join(over.log, " "))
		}
	}
}
`

func TestCATH115_DispatchEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath115IDL(cath115Clear+cath115Unclear), cath115Runner)
}
