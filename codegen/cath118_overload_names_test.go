package codegen_test

import "testing"

// CATH-118: overloads that declare the same number of arguments, and that the
// coarse kind of no argument tells every one of apart, were named for the
// count alone. Only the first could have that name, so the rest were dropped:
// they had no layer-1 method and no call reached them. f(a) below reached the
// overload that takes a number, and g(b) threw, though the second overload of
// g is the one that accepts a single argument.

// cath118Named is overloads the type of an argument gives a name each.
const cath118Named = `
  undefined f(long a);
  undefined f(A a);
  undefined f(B a);

  undefined g(A x, B y);
  undefined g(B x, optional B y);

  // The types are the same at the first argument: the second names them.
  undefined w(A x, A y);
  undefined w(A x, B y);

  // The first argument has two types among the three, the second has three.
  undefined u(A x, A y);
  undefined u(A x, B y);
  undefined u(B x, C y);
`

// cath118Alike is overloads of which two have one name whichever argument
// names them: DOMString and USVString are both "String".
const cath118Alike = `
  undefined s(DOMString a);
  undefined s(USVString a);

  undefined t(DOMString a);
  undefined t(USVString a);
  undefined t(A a);
`

// cath118Apart is overloads a kind tells apart, at the second argument. The
// first argument's types differ too, and do not name them.
const cath118Apart = `
  undefined v(A a, long b);
  undefined v(B a, DOMString b);
`

func cath118IDL(members string) string {
	return "[Exposed=Window] interface C {};\n" + cath115IDL(members)
}

// Every overload has a method in layer 1, named for the type of the argument
// that has the most types among them, the first such argument.
func TestCATH118_EveryOverloadHasAMethod(t *testing.T) {
	src, diags := both(t, cath118IDL(cath118Named))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantSource(t, goInterface(t, src, "Over"),
		"F1Int32(A int32)\n",
		"F1A(A A)\n",
		"F1B(A B)\n",
		"G2A(X A, Y B)\n",
		"G2B(X B, Y B)\n",
		"W2A(X A, Y A)\n",
		"W2B(X A, Y B)\n",
		"U2A(X A, Y A)\n",
		"U2B(X A, Y B)\n",
		"U2C(X B, Y C)\n",
	)
}

// The binding has nothing to report about their names. What it reports is
// CATH-115's: which of those Web IDL does not tell apart (a B is an A). Of u's
// three, the second argument tells the third from the other two.
func TestCATH118_DispatchSaysWhichIsCalled(t *testing.T) {
	_, diags := both(t, cath118IDL(cath118Named))
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "Over": overloads of "f" called with 1 or more argument(s): Web IDL does not tell "F1A" from "F1B" — a value both take reaches whichever the algorithm comes to first`,
		`warning: interface "Over": overloads of "g" called with 2 or more argument(s): Web IDL does not tell "G2A" from "G2B" — a value both take reaches whichever the algorithm comes to first`,
		`warning: interface "Over": overloads of "w" called with 2 or more argument(s): Web IDL does not tell "W2A" from "W2B" — a value both take reaches whichever the algorithm comes to first`,
		`warning: interface "Over": overloads of "u" called with 2 or more argument(s): Web IDL does not tell "U2A" from "U2B" — a value both take reaches whichever the algorithm comes to first`,
	)
}

// Two overloads that would have one name: the first has it, and each
// generator says the other is dropped. An overload with a name of its own
// beside them (t's, which takes an A) is kept.
func TestCATH118_OverloadsNamedAlike(t *testing.T) {
	src, diags := both(t, cath118IDL(cath118Alike))
	dropped := []string{
		`warning: interface "Over": 1 overload(s) of "s" at 1 argument(s) dropped — each would have the Go method name of an earlier overload: no one argument has a type name for each of them (DOMString and USVString are both "String")`,
		`warning: interface "Over": 1 overload(s) of "t" at 1 argument(s) dropped — each would have the Go method name of an earlier overload: no one argument has a type name for each of them (DOMString and USVString are both "String")`,
	}
	wantMessages(t, "layer 1", diags["layer 1"], dropped...)
	wantMessages(t, "bindings", diags["bindings"], dropped...)

	over := goInterface(t, src, "Over")
	wantSource(t, over, "S1String(A string)\n", "T1String(A string)\n", "T1A(A A)\n")
	wantCounts(t, over, map[string]int{"S1": 1, "T1": 2})
}

// Overloads a kind tells apart are named as they were, for the argument whose
// kind does: not for an earlier one whose types differ as well.
func TestCATH118_DistinguishableOverloadsAreNamedAsTheyWere(t *testing.T) {
	src, diags := both(t, cath118IDL(cath118Apart))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, goInterface(t, src, "Over"), "V2Int32(A A, B int32)\n", "V2String(A B, B string)\n")
}

// A setter, getter or deleter among the overloads is the method it already
// is: its arguments name nothing, and do not choose the argument that names
// the others. Here the setter's key is a third type at the first argument,
// where the two operations have one.
func TestCATH118_ASpecialOperationDoesNotChooseTheArgument(t *testing.T) {
	src, diags := both(t, cath118IDL(`
  getter A (DOMString k);
  undefined put(A x, A y);
  undefined put(A x, B y);
  setter undefined put(DOMString k, A v);
`))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantSource(t, goInterface(t, src, "Over"), "Put2A(X A, Y A)\n", "Put2B(X A, Y B)\n", "SetNamed(Name string, V A)\n")
}

// Where a class tells every overload of a count apart, each has the name it
// had before any overload was named by another rule: that of the argument
// whose class does, though their types differ at an earlier one as well. A
// nullable string, number or boolean is a pointer in Go, which is of the
// object class and not of the class of what it may hold, and its name is the
// words of its IDL type: so `DOMString y` and `DOMString? y` are told apart
// and named apart.
//
// The last pair, sup, is not such a set (a nullable number and an interface
// are both objects) and was one overload before. It is here for the tag of
// its nullable argument, which is the same as in the sets above.
func TestCATH118_NamesAClassSettlesAreAsTheyWere(t *testing.T) {
	src, diags := both(t, cath118IDL(`
  undefined f(Mode x, DOMString y);
  undefined f(A x, DOMString? y);
  undefined g(Size x, long y);
  undefined g(A x, long? y);
  undefined h(Mode x, boolean y);
  undefined h(B x, optional boolean? y);
  undefined i(DOMString a);
  undefined i(long? a);
  undefined j(long a);
  undefined j(DOMString? a);
  undefined k(Size x, long y);
  undefined k(B x, unsigned long? y);
  undefined sup(A alg, optional unsigned long? length);
  undefined sup(A alg, A more);
`))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, goInterface(t, src, "Over"),
		"F2String(X Mode, Y string)\n", "F2DOMString(X A, Y *string)\n",
		"G2Int32(X Size, Y int32)\n", "G2Long(X A, Y *int32)\n",
		"H2Bool(X Mode, Y bool)\n", "H2Boolean(X B, Y **bool)\n",
		"I1String(A string)\n", "I1Long(A *int32)\n",
		"J1Int32(A int32)\n", "J1DOMString(A *string)\n",
		"K2Int32(X Size, Y int32)\n", "K2Unsignedlong(X B, Y *uint32)\n",
		"Sup2Unsignedlong(Alg A, Length **uint32)\n", "Sup2A(Alg A, More A)\n",
	)
}

// One operation that shares its name and count with a setter or deleter is
// the only one named here. It has a tag where a class tells it from the
// setter, as it had before; where none does it needs none. The setter has
// its own method either way, as it always had; what is new is that it is one
// of the overloads a call by the name is matched to, and is no longer warned
// of as dropped.
func TestCATH118_OneOperationBesideASpecialOne(t *testing.T) {
	src, diags := both(t, cath118IDL(`
  getter A (DOMString k);
  undefined put(DOMString k, long v);
  setter undefined put(DOMString k, A v);
  undefined drop(DOMString k);
  deleter undefined drop(DOMString k);
`))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "Over": overloads of "drop" called with 1 or more argument(s): Web IDL does not tell "Drop1" from "DeleteNamed" — a value both take reaches whichever the algorithm comes to first`)
	wantSource(t, goInterface(t, src, "Over"),
		"Put2Int32(K string, V int32)\n", "SetNamed(Name string, V A)\n",
		"Drop1(K string)\n", "DeleteNamed(Name string)",
	)

	src, diags = both(t, cath118IDL(`
  readonly attribute unsigned long length;
  getter B (unsigned long i);
  undefined at(unsigned long i, A v);
  setter undefined at(unsigned long i, B v);
`))
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"],
		`warning: interface "Over": overloads of "at" called with 2 or more argument(s): Web IDL does not tell "At2" from "SetIndex" — a value both take reaches whichever the algorithm comes to first`)
	wantSource(t, goInterface(t, src, "Over"), "At2(I uint32, V A)\n", "SetIndex(I uint32, V B)\n")
}

const cath118Runner = `package gen

import (
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeOver writes down each method called on it.
type fakeOver struct{ log []string }

func (o *fakeOver) say(name string) { o.log = append(o.log, name) }

func (o *fakeOver) F1Int32(a int32) { o.say("F1Int32") }
func (o *fakeOver) F1A(a A)         { o.say("F1A") }
func (o *fakeOver) F1B(a B)         { o.say("F1B") }
func (o *fakeOver) G2A(x A, y B)    { o.say("G2A") }
func (o *fakeOver) G2B(x B, y B)    { o.say("G2B") }
func (o *fakeOver) W2A(x A, y A)    { o.say("W2A") }
func (o *fakeOver) W2B(x A, y B)    { o.say("W2B") }
func (o *fakeOver) U2A(x A, y A)    { o.say("U2A") }
func (o *fakeOver) U2B(x A, y B)    { o.say("U2B") }
func (o *fakeOver) U2C(x B, y C)    { o.say("U2C") }
func (o *fakeOver) S1String(a string) { o.say("S1String") }
func (o *fakeOver) T1String(a string) { o.say("T1String") }
func (o *fakeOver) T1A(a A)           { o.say("T1A") }
func (o *fakeOver) V2Int32(a A, b int32)  { o.say("V2Int32") }
func (o *fakeOver) V2String(a B, b string) { o.say("V2String") }

// thing is an object of whichever interface it is first wrapped as: A and B
// declare nothing. It has a size, so that two of them are two objects to the
// runtime, which knows an object by its pointer.
type thing struct{ n int }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	over := &fakeOver{}
	vm.Set("over", jsbinding.WrapAs[Over](ctx, over))
	a, b := &thing{1}, &thing{2}
	vm.Set("a", jsbinding.WrapAs[A](ctx, a))
	vm.Set("b", jsbinding.WrapAs[B](ctx, b))

	for _, c := range []struct{ js, want string }{
		// A number reaches the overload that takes one, and an object the
		// first of the two that take an object.
		{"over.f(5)", "F1Int32"},
		{"over.f(a)", "F1A"},
		{"over.f(b)", "F1A"},
		// The second overload of g is the only one that accepts one argument.
		{"over.g(b)", "G2B"},
		{"over.g(a, b)", "G2A"},
		// A string reaches the overload that is kept, and with one that takes
		// an object beside it, an object reaches that.
		{"over.s('x')", "S1String"},
		{"over.t('x')", "T1String"},
		{"over.t(a)", "T1A"},
		{"over.w(a, b)", "W2A"},
		{"over.u(b, a)", "U2A"},
		{"over.v(a, 1)", "V2Int32"},
		{"over.v(b, 'x')", "V2String"},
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
}
`

func TestCATH118_DispatchEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath118IDL(cath118Named+cath118Alike+cath118Apart), cath118Runner)
}
