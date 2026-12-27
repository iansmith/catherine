package codegen_test

// CATH-94: every constructor an interface declares is generated, and `new`
// reaches the one the call matches, by the rule operation overloads go by.

import (
	"strings"
	"testing"
)

// cath94IDL has constructors that differ in the number of arguments, in the
// kind of one argument, in both, and in neither; an interface with one
// constructor; and one with none.
const cath94IDL = `
[Exposed=Window] interface Buf {};
[Exposed=Window] interface Img {
  constructor(unsigned long sw, unsigned long sh);
  constructor(Buf data, unsigned long sw, optional unsigned long sh);
};
[Exposed=Window] interface Pt {
  constructor();
  constructor(double x, double y);
  constructor(Pt other);
};
[Exposed=Window] interface Req {
  constructor(USVString url);
  constructor(sequence<USVString> urls);
};
[Exposed=Window] interface Stream {
  constructor();
  constructor(Stream other);
  constructor(sequence<Buf> tracks);
};
[Exposed=Window] interface Twin {
  constructor(long n);
  constructor(double x);
};
[Exposed=Window] interface One {
  constructor(long n);
};
[Exposed=Window] interface None {};
`

// Layer 1 declares a function for each constructor: numbered from 0 in the
// order they are declared where there are several, and under the name it
// always had where there is one. Nothing is dropped, so nothing is reported.
func TestCATH94_EveryConstructorIsDeclared(t *testing.T) {
	out, diags := both(t, cath94IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantSource(t, out,
		"func NewImg0(Sw uint32, Sh uint32) Img {",
		"func NewImg1(Data Buf, Sw uint32, Sh *uint32) Img {",
		"func NewPt0() Pt {",
		"func NewPt1(X float64, Y float64) Pt {",
		"func NewPt2(Other Pt) Pt {",
		"func NewOne(N int32) One {",
	)
	wantCounts(t, out, map[string]int{"func NewImg(": 0, "func NewOne0(": 0, "func NewNone": 0})
}

// The constructor an interface is defined with tells the engine which
// constructor a call chose, by its number, and gives it the arguments
// converted for that one. An interface with one constructor asks the engine
// as it always did. What the engine builds is returned to the runtime, which
// makes its object (CATH-176): the interface object says it takes as many
// arguments as the shortest constructor must be given. Constructors that Web IDL does
// not tell apart are reported, as overloads of an operation are: Twin's two,
// a number each. Stream's are told apart, an interface from a sequence
// (CATH-135).
func TestCATH94_RegisterChoosesAConstructor(t *testing.T) {
	src, diag := bindingsOf(t, cath94IDL)
	wantMessages(t, "bindings", diag,
		`warning: interface "Twin": overloads of "constructor" called with 1 or more argument(s): Web IDL does not tell "constructor 0" from "constructor 1" — a value both take reaches whichever the algorithm comes to first`)
	wantSource(t, definition(t, src, "One")+"\n",
		// One constructor: the engine is asked as before.
		"\ti.Constructor(1, func(call goja.FunctionCall) any {\n"+
			"\t\tctx.RequireArgs(len(call.Arguments), 1, \"One constructor\")\n"+
			"\t\treturn ctx.Environment().Construct(\"One\", []any{rt.ToInteger[int32](ctx, call.Argument(0))})\n"+
			"\t})\n",
	)
	wantCounts(t, definition(t, src, "None"), map[string]int{"i.Constructor(": 0})
	wantSource(t, src,
		// Several: the number of the one chosen, and its own arguments.
		`ctx.ConstructOverload("Img", 0, []any{rt.ToInteger[uint32](ctx, call.Argument(0)), rt.ToInteger[uint32](ctx, call.Argument(1))})`,
		`ctx.ConstructOverload("Img", 1, []any{rt.ToInterface[Buf]("Buf")(ctx, call.Argument(0)), rt.ToInteger[uint32](ctx, call.Argument(1)), rt.Given(ctx, call.Argument(2), rt.ToInteger[uint32])})`,
		`ctx.ConstructOverload("Pt", 0, []any{})`,
		`ctx.ConstructOverload("Req", 1, []any{rt.Sequence(rt.ToDOMString[string])(ctx, call.Argument(0))})`,
		`ctx.ConstructOverload("Stream", 2, []any{rt.Sequence(rt.ToInterface[Buf]("Buf"))(ctx, call.Argument(0))})`,
		"rt.ThrowType(ctx.VM(), \"Img constructor: no overload takes this many arguments\")\n\t\t\treturn nil\n",
		"\ti.Constructor(2, func(call goja.FunctionCall) any {\n\t\tswitch len(call.Arguments) {\n\t\tcase 0, 1:\n",
		`return ctx.ConstructOverload("Img", 0, `,
		// Pt and Stream can be constructed with no argument.
		"func ptInterface(ctx *rt.Ctx, i *rt.Interface) {\n\ti.Constructor(0, ",
		"func streamInterface(ctx *rt.Ctx, i *rt.Interface) {\n\ti.Constructor(0, ",
	)
	// The constructor nothing tells from the one before it is never chosen.
	if strings.Contains(src, `ctx.ConstructOverload("Twin", 1,`) {
		t.Errorf("Twin's second constructor is chosen, though no call can be told to be for it:\n%s", src)
	}
}

// cath94Runner calls the constructors from JavaScript, with an engine that
// records what it was asked to construct.
const cath94Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// made is what the engine constructs: it satisfies every interface here, none
// of which has a member.
type made struct{ of string }

// asked is one request to construct. overload is -1 where the engine was not
// told which constructor.
type asked struct {
	name     string
	overload int
	args     []any
}

func (a asked) String() string {
	args := make([]string, len(a.args))
	for i, arg := range a.args {
		arg = given(arg)
		if m, ok := arg.(*made); ok {
			args[i] = "<" + m.of + ">"
		} else {
			args[i] = fmt.Sprintf("%T:%v", arg, arg)
		}
	}
	return fmt.Sprintf("%s/%d/[%s]", a.name, a.overload, strings.Join(args, " "))
}

// plainEnv is an engine that is not told which constructor was chosen.
type plainEnv struct {
	e2eEnv
	asks *[]asked
}

func (e plainEnv) Construct(name string, args []any) any {
	*e.asks = append(*e.asks, asked{name, -1, args})
	return &made{name}
}

// tellingEnv is one that is.
type tellingEnv struct{ plainEnv }

func (e tellingEnv) ConstructOverload(name string, overload int, args []any) any {
	*e.asks = append(*e.asks, asked{name, overload, args})
	return &made{name}
}

func TestE2E(t *testing.T) {
	var asks []asked
	vm := goja.New()
	ctx := Register(vm, tellingEnv{plainEnv{asks: &asks}})
	buf := &made{"Buf"}
	vm.Set("buf", jsbinding.WrapAs[Buf](ctx, buf))

	// constructs runs js, which is to construct one object, and compares what
	// the engine was asked for.
	constructs := func(vm *goja.Runtime, js, want string) {
		t.Helper()
		before := len(asks)
		holds(t, vm, "typeof ("+js+") === 'object'")
		if len(asks) != before+1 {
			t.Errorf("%s: the engine was asked to construct %d objects, want 1", js, len(asks)-before)
		} else if got := asks[before].String(); got != want {
			t.Errorf("%s: the engine was asked for %s, want %s", js, got, want)
		}
	}
	// refuses runs js, which is to throw a TypeError without the engine being asked.
	refuses := func(js string) {
		t.Helper()
		before := len(asks)
		throwsTypeError(t, vm, js)
		if len(asks) != before {
			t.Errorf("%s: the engine was asked to construct %v", js, asks[before:])
		}
	}

	// By the number of arguments and, where two accept it, the kind of one.
	constructs(vm, "new Img(2, 3)", "Img/0/[uint32:2 uint32:3]")
	constructs(vm, "new Img(buf, 4)", "Img/1/[<Buf> uint32:4 string:none]")
	constructs(vm, "new Img(buf, 4, 5)", "Img/1/[<Buf> uint32:4 uint32:5]")
	// Arguments past the most any constructor declares are ignored.
	constructs(vm, "new Img(buf, 4, 5, 6)", "Img/1/[<Buf> uint32:4 uint32:5]")
	// A number no constructor accepts is refused.
	refuses("new Img()")
	refuses("new Img(1)")

	// By the number of arguments alone.
	constructs(vm, "new Pt()", "Pt/0/[]")
	constructs(vm, "new Pt(1.5, 2)", "Pt/1/[float64:1.5 float64:2]")
	holds(t, vm, "(globalThis.pt = new Pt(), globalThis.stream = new Stream(), true)")
	constructs(vm, "new Pt(pt)", "Pt/2/[<Pt>]")

	// By the kind of the one argument alone.
	constructs(vm, "new Req('u')", "Req/0/[string:u]")
	constructs(vm, "new Req(['a', 'b'])", "Req/1/[[]string:[a b]]")

	// By what the one argument is: an object of the interface, or one that
	// can be iterated.
	constructs(vm, "new Stream()", "Stream/0/[]")
	constructs(vm, "new Stream(stream)", "Stream/1/[<Stream>]")
	constructs(vm, "new Stream([])", "Stream/2/[[]gen.Buf:[]]")

	// Of two that nothing tells apart, the first declared.
	constructs(vm, "new Twin(5)", "Twin/0/[int32:5]")
	constructs(vm, "new Twin(5.5)", "Twin/0/[int32:5]")

	// One constructor: the engine is asked as it always was.
	constructs(vm, "new One(7)", "One/-1/[int32:7]")
	// None: not constructible.
	refuses("new None()")
	// Each call constructs an object of its own.
	holds(t, vm, "new Img(2, 3) !== new Img(2, 3)")

	// An engine that does not ask to be told is given the same arguments,
	// and not the number.
	plain := goja.New()
	Register(plain, plainEnv{asks: &asks})
	constructs(plain, "new Img(2, 3)", "Img/-1/[uint32:2 uint32:3]")
	constructs(plain, "new Pt(1.5, 2)", "Pt/-1/[float64:1.5 float64:2]")
}
`

func TestCATH94_ConstructorsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath94IDL, cath94Runner)
}
