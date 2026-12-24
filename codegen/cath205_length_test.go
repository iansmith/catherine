package codegen_test

import "testing"

// CATH-205: the length of an interface object, and of an operation's
// function, is the length of the shortest entry of its effective overload
// set. An optional argument can be left out only where every argument after
// it can ("compute the effective overload set" shortens an argument list
// from its end, and stops at the first argument that is not optional), so
// one that a required argument follows counts; and a call with fewer
// arguments than that is the TypeError of too few.
//
// Overload resolution asks the same of each argument: undefined goes to the
// overload that declares the argument at that place optional, which is not
// the same as one the call may leave out.

const cath205IDL = `
dictionary Init { required DOMString reason; };

[Exposed=Window] interface Fault {
  constructor(optional DOMString message = "", Init options);

  undefined report(optional DOMString message = "", Init options);
  static undefined note(optional long code = 7, Init options);
  undefined between(DOMString a, optional DOMString b = "", DOMString c);
  undefined pick(optional DOMString a = "", Init b);
  undefined pick(DOMString a, DOMString b, DOMString c);
  undefined choose(optional long a = 1, Init b);
  undefined choose(DOMString a, DOMString b);
  undefined sort(optional long a = 1, long b);
  undefined sort(optional long a = 1, DOMString b);

  undefined spread(long... a);
  undefined spread(DOMString a);

  undefined tail(DOMString a, optional DOMString b = "");
  undefined rest(optional DOMString a = "", DOMString... more);
  undefined none(optional DOMString a = "", optional DOMString b = "");
};

[Exposed=Window] interface Two {
  constructor(optional DOMString message = "", Init options);
  constructor(DOMString a, DOMString b, DOMString c);
};
`

const cath205Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// heard is what the engine was asked, by a method or through its Env.
type heard struct{ log []string }

func (h *heard) say(format string, a ...any) { h.log = append(h.log, fmt.Sprintf(format, a...)) }

// each is the arguments the engine was given, one after another.
func each(args []any) string {
	said := make([]string, len(args))
	for i, arg := range args {
		said[i] = fmt.Sprint(arg)
	}
	return strings.Join(said, "|")
}

type fakeFault struct{ *heard }

func (f *fakeFault) Report(message string, options Init) { f.say("report(%s|%s)", message, options.Reason) }
func (f *fakeFault) Between(a, b, c string)              { f.say("between(%s|%s|%s)", a, b, c) }
func (f *fakeFault) Pick2(a string, b Init)              { f.say("pick2(%s|%s)", a, b.Reason) }
func (f *fakeFault) Pick3(a, b, c string)                { f.say("pick3(%s|%s|%s)", a, b, c) }
func (f *fakeFault) Spread1Int32(a ...int32) { f.say("spread1Int32(%v)", a) }
func (f *fakeFault) Spread1String(a string) { f.say("spread1String(%s)", a) }
func (f *fakeFault) Choose2Int32(a int32, b Init)        { f.say("choose2Int32(%d|%s)", a, b.Reason) }
func (f *fakeFault) Choose2String(a, b string)           { f.say("choose2String(%s|%s)", a, b) }
func (f *fakeFault) Sort2Int32(a, b int32)               { f.say("sort2Int32(%d|%d)", a, b) }
func (f *fakeFault) Sort2String(a int32, b string)       { f.say("sort2String(%d|%s)", a, b) }
func (f *fakeFault) Tail(a, b string)                    { f.say("tail(%s|%s)", a, b) }
func (f *fakeFault) Rest(a string, more ...string)       { f.say("rest(%s|%v)", a, more) }
func (f *fakeFault) None(a, b string)                    { f.say("none(%s|%s)", a, b) }

type fakeTwo struct{}

// faultEnv is an engine that constructs both interfaces and has the static
// operation, and says what it was asked.
type faultEnv struct {
	e2eEnv
	*heard
}

func (e faultEnv) Construct(name string, args []any) any {
	e.say("new %s(%s)", name, each(args))
	return &fakeFault{e.heard}
}

func (e faultEnv) ConstructOverload(name string, overload int, args []any) any {
	e.say("new %s#%d(%s)", name, overload, each(args))
	return &fakeTwo{}
}

func (e faultEnv) CallStatic(iface, name string, overload int, args []any) any {
	e.say("%s.%s(%s)", iface, name, each(args))
	return nil
}

func (faultEnv) GetStatic(iface, name string) any   { return nil }
func (faultEnv) SetStatic(iface, name string, _ any) {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	h := &heard{}
	ctx := Register(vm, faultEnv{heard: h})
	vm.Set("fault", jsbinding.WrapAs[Fault](ctx, &fakeFault{h}))

	// The length is that of the shortest entry of the effective overload
	// set: the optional argument a required one follows is in every entry.
	holds(t, vm, "Fault.length === 2")
	holds(t, vm, "Fault.prototype.report.length === 2")
	holds(t, vm, "Fault.note.length === 2")
	holds(t, vm, "Fault.prototype.between.length === 3")
	holds(t, vm, "Fault.prototype.pick.length === 2")
	holds(t, vm, "Two.length === 2")
	holds(t, vm, "Fault.prototype.choose.length === 2 && Fault.prototype.sort.length === 2")
	// Optional arguments at the end, and a variadic one, are left out of it
	// as they were.
	holds(t, vm, "Fault.prototype.tail.length === 1 && Fault.prototype.rest.length === 0 && Fault.prototype.none.length === 0")

	// Fewer arguments than that is the TypeError of too few, which says how
	// many there are to be.
	holds(t, vm, "var message = function (f) { try { f() } catch (e) { return e instanceof TypeError ? e.message : 'threw ' + e } return 'returned' }; true")
	holds(t, vm, "message(function () { new Fault() }) === 'Fault constructor: 2 argument(s) required, but only 0 present'")
	holds(t, vm, "message(function () { new Fault('m') }) === 'Fault constructor: 2 argument(s) required, but only 1 present'")
	holds(t, vm, "message(function () { fault.report('m') }) === 'Fault.report: 2 argument(s) required, but only 1 present'")
	holds(t, vm, "message(function () { Fault.note(1) }) === 'Fault.note: 2 argument(s) required, but only 1 present'")
	holds(t, vm, "message(function () { fault.between('a', 'b') }) === 'Fault.between: 3 argument(s) required, but only 2 present'")
	holds(t, vm, "message(function () { fault.pick('a') }) === 'Fault.pick: no overload takes this many arguments'")
	holds(t, vm, "message(function () { new Two('m') }) === 'Two constructor: no overload takes this many arguments'")

	said(t, vm, &h.log, []saidRow{
		// The engine is asked nothing by a call that is refused.
		{"new Fault()", "TypeError"},
		{"new Fault('m')", "TypeError"},
		{"fault.report('m')", "TypeError"},
		{"Fault.note(1)", "TypeError"},
		{"fault.between('a', 'b')", "TypeError"},
		{"fault.pick('a')", "TypeError"},
		{"new Two('m')", "TypeError"},
		// The optional argument is left out by undefined in its place, and
		// has its default.
		{"new Fault(undefined, { reason: 'r' })", "new Fault(|{r})"},
		{"new Fault('m', { reason: 'r' })", "new Fault(m|{r})"},
		{"fault.report(undefined, { reason: 'r' })", "report(|r)"},
		{"fault.report('m', { reason: 'r' })", "report(m|r)"},
		{"Fault.note(undefined, { reason: 'r' })", "Fault.note(7|{r})"},
		{"fault.between('a', undefined, 'c')", "between(a||c)"},
		{"fault.pick('a', { reason: 'r' })", "pick2(a|r)"},
		{"fault.pick('a', 'b', 'c')", "pick3(a|b|c)"},
		{"new Two(undefined, { reason: 'r' })", "new Two#0(|{r})"},
		{"new Two('a', 'b', 'c')", "new Two#1(a|b|c)"},
		// Where the overloads differ at an argument one of them declares
		// optional, undefined is a call of that one, with the default; and
		// where they differ at an argument both require, undefined is a
		// value like another, which only the string takes.
		{"fault.choose(undefined, { reason: 'r' })", "choose2Int32(1|r)"},
		{"fault.choose(5, { reason: 'r' })", "choose2Int32(5|r)"},
		{"fault.choose('x', 'y')", "choose2String(x|y)"},
		{"fault.sort(undefined, undefined)", "sort2String(1|undefined)"},
		{"fault.sort(2, 3)", "sort2Int32(2|3)"},
		{"fault.sort(2, 'b')", "sort2String(2|b)"},
		// A variadic argument may be left out, and is not optional.
		{"fault.spread(undefined)", "spread1String(undefined)"},
		{"fault.spread(4)", "spread1Int32([4])"},
		// What has its optional arguments at the end is called as it was.
		{"fault.tail('a')", "tail(a|)"},
		{"fault.rest()", "rest(|[])"},
		{"fault.none()", "none(|)"},
	})
}
`

func TestCATH205_TheLengthCountsAnOptionalArgumentARequiredOneFollows(t *testing.T) {
	runGeneratedJS(t, cath205IDL, cath205Runner)
}
