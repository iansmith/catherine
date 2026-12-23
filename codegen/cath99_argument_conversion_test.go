package codegen_test

import "testing"

// CATH-99: what a script passes is converted by the rule of the Web IDL type
// it is passed for. The binding went by the Go type, which has lost what
// tells [Clamp] octet from octet and float from unrestricted float, and left
// the conversion to goja: a value that could not be converted became zero.
// An operation ran with fewer arguments than it requires, and an optional
// argument that was not given never had the default it declares.

const cath99IDL = `
typedef unsigned long Size;
typedef [Clamp] octet Channel;
enum Mode { "a", "b" };

[Exposed=Window] interface Conv {
  constructor(long a, optional DOMString b = "x");

  undefined takeLong(long a);
  undefined takeOctet(octet a);
  undefined takeClamped([Clamp] octet a);
  undefined takeEnforced([EnforceRange] unsigned short a);
  undefined takeChannel(Channel a);
  undefined takeSize(Size a);
  undefined takeFloat(float a);
  undefined takeDouble(double a);
  undefined takeUnrestricted(unrestricted double a);
  undefined takeString(DOMString a);
  undefined takeLegacy([LegacyNullToEmptyString] DOMString a);
  undefined takeNullable(long? a);
  undefined takeNullableString(DOMString? a);

  undefined two(long a, DOMString b);
  undefined opt(long a, optional long b, optional DOMString c);
  undefined defaults(optional long a = 5, optional DOMString s = "d", optional boolean flag = true,
                     optional Mode m = "b", optional double d = 0.5, optional long? n = null);
  undefined rest(long a, long... more);

  attribute long tabIndex;
  attribute [Clamp] octet level;
  attribute [EnforceRange] unsigned long count;
  attribute [LegacyNullToEmptyString] DOMString text;
  attribute DOMString title;
  attribute float ratio;
};

[Exposed=Window] interface Bag {
  constructor(DOMString name, [Clamp] octet... levels);
};
`

// The conversion is chosen from the IDL type, with what a typedef and the
// argument itself say about it, and applied to the Go type the method takes.
func TestCATH99_ConversionIsChosenFromTheIDLType(t *testing.T) {
	_, diags := both(t, cath99IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, bindingSource(t, cath99IDL),
		"b.impl.TakeLong(rt.ToInteger[int32](b.ctx, call.Argument(0)))",
		"b.impl.TakeOctet(rt.ToInteger[uint8](b.ctx, call.Argument(0)))",
		"b.impl.TakeClamped(rt.ToIntegerClamp[uint8](b.ctx, call.Argument(0)))",
		"b.impl.TakeEnforced(rt.ToIntegerEnforceRange[uint16](b.ctx, call.Argument(0)))",
		// A typedef is an alias of what it names: the conversion is that type's.
		"b.impl.TakeChannel(rt.ToIntegerClamp[uint8](b.ctx, call.Argument(0)))",
		"b.impl.TakeSize(rt.ToInteger[uint32](b.ctx, call.Argument(0)))",
		"b.impl.TakeFloat(rt.ToFloat[float32](b.ctx, call.Argument(0)))",
		"b.impl.TakeDouble(rt.ToFloat[float64](b.ctx, call.Argument(0)))",
		"b.impl.TakeUnrestricted(rt.ToUnrestrictedFloat[float64](b.ctx, call.Argument(0)))",
		"b.impl.TakeString(rt.ToDOMString[string](b.ctx, call.Argument(0)))",
		"b.impl.TakeLegacy(rt.ToDOMStringNullEmpty[string](b.ctx, call.Argument(0)))",
		"b.impl.TakeNullable(rt.Nullable(rt.ToInteger[int32])(b.ctx, call.Argument(0)))",
		"b.impl.TakeNullableString(rt.Nullable(rt.ToDOMString[string])(b.ctx, call.Argument(0)))",
		// An optional argument that is not given is not converted: it is the
		// zero value, or the default it declares.
		"b.impl.Opt(rt.ToInteger[int32](b.ctx, call.Argument(0)), rt.Optional(b.ctx, call.Argument(1), rt.ToInteger[int32]), rt.Optional(b.ctx, call.Argument(2), rt.ToDOMString[string]))",
		`rt.OptionalOr(b.ctx, call.Argument(0), rt.ToInteger[int32], 5)`,
		`rt.OptionalOr(b.ctx, call.Argument(1), rt.ToDOMString[string], "d")`,
		`rt.OptionalOr(b.ctx, call.Argument(2), rt.Coerce[bool], true)`,
		`rt.OptionalOr(b.ctx, call.Argument(3), rt.Coerce[Mode], "b")`,
		`rt.OptionalOr(b.ctx, call.Argument(4), rt.ToFloat[float64], 0.5)`,
		// null is what a nullable type is when it is not given.
		`rt.Optional(b.ctx, call.Argument(5), rt.Nullable(rt.ToInteger[int32])))`,
		"b.impl.Rest(rt.ToInteger[int32](b.ctx, call.Argument(0)), rt.ConvertArgs(b.ctx, call.Arguments, 1, rt.ToInteger[int32])...)",
		// A setter converts as an argument of the attribute's type is.
		"b.impl.SetTabIndexAttr(rt.ToInteger[int32](b.ctx, val))",
		"b.impl.SetLevelAttr(rt.ToIntegerClamp[uint8](b.ctx, val))",
		"b.impl.SetCountAttr(rt.ToIntegerEnforceRange[uint32](b.ctx, val))",
		"b.impl.SetTextAttr(rt.ToDOMStringNullEmpty[string](b.ctx, val))",
		"b.impl.SetTitleAttr(rt.ToDOMString[string](b.ctx, val))",
		"b.impl.SetRatioAttr(rt.ToFloat[float32](b.ctx, val))",
		// A call with fewer arguments than are required is refused before
		// anything is converted.
		`b.ctx.RequireArgs(len(call.Arguments), 1, "Conv.takeLong")`,
		`b.ctx.RequireArgs(len(call.Arguments), 2, "Conv.two")`,
		`b.ctx.RequireArgs(len(call.Arguments), 1, "Conv.opt")`,
		`b.ctx.RequireArgs(len(call.Arguments), 1, "Conv.rest")`,
		// A constructor's arguments are an operation's: counted, converted,
		// defaulted, and a variadic one all of those from its place on.
		`ctx.RequireArgs(len(call.Arguments), 1, "Conv constructor")`,
		`env.Construct("Conv", []any{rt.ToInteger[int32](ctx, call.Argument(0)), rt.OptionalOr(ctx, call.Argument(1), rt.ToDOMString[string], "x")})`,
		`ctx.RequireArgs(len(call.Arguments), 1, "Bag constructor")`,
		`env.Construct("Bag", []any{rt.ToDOMString[string](ctx, call.Argument(0)), rt.ConvertArgs(ctx, call.Arguments, 1, rt.ToIntegerClamp[uint8])})`,
	)
}

// An operation that requires no argument has no count to check.
func TestCATH99_NothingRequiredNothingChecked(t *testing.T) {
	src := bindingSource(t, `[Exposed=Window] interface Free {
  undefined none();
  undefined maybe(optional long a);
  undefined many(long... all);
};`)
	wantCounts(t, src, map[string]int{"RequireArgs": 0})
}

// cath99At is a runner's way of writing down a nullable value it was given.
const cath99At = `
// at is what p points at, or "nil".
func at[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}
`

const cath99Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// fakeConv writes down each method called on it, with what it was given.
type fakeConv struct{ log []string }

func (c *fakeConv) say(format string, a ...any) { c.log = append(c.log, fmt.Sprintf(format, a...)) }

` + cath99At + `
func (c *fakeConv) TakeLong(a int32)            { c.say("takeLong(%d)", a) }
func (c *fakeConv) TakeOctet(a uint8)           { c.say("takeOctet(%d)", a) }
func (c *fakeConv) TakeClamped(a uint8)         { c.say("takeClamped(%d)", a) }
func (c *fakeConv) TakeEnforced(a uint16)       { c.say("takeEnforced(%d)", a) }
func (c *fakeConv) TakeChannel(a Channel)       { c.say("takeChannel(%d)", a) }
func (c *fakeConv) TakeSize(a Size)             { c.say("takeSize(%d)", a) }
func (c *fakeConv) TakeFloat(a float32)         { c.say("takeFloat(%v)", a) }
func (c *fakeConv) TakeDouble(a float64)        { c.say("takeDouble(%v)", a) }
func (c *fakeConv) TakeUnrestricted(a float64)  { c.say("takeUnrestricted(%v)", a) }
func (c *fakeConv) TakeString(a string)         { c.say("takeString(%q)", a) }
func (c *fakeConv) TakeLegacy(a string)         { c.say("takeLegacy(%q)", a) }
func (c *fakeConv) TakeNullable(a *int32)       { c.say("takeNullable(%s)", at(a)) }
func (c *fakeConv) TakeNullableString(a *string) { c.say("takeNullableString(%s)", at(a)) }
func (c *fakeConv) Two(a int32, b string)       { c.say("two(%d,%q)", a, b) }
func (c *fakeConv) Opt(a int32, b int32, s string) { c.say("opt(%d,%d,%q)", a, b, s) }
func (c *fakeConv) Defaults(a int32, s string, flag bool, m Mode, d float64, n *int32) {
	c.say("defaults(%d,%q,%v,%s,%v,%s)", a, s, flag, m, d, at(n))
}
func (c *fakeConv) Rest(a int32, more ...int32) { c.say("rest(%d,%v)", a, more) }

func (c *fakeConv) TabIndexAttr() int32     { return 0 }
func (c *fakeConv) SetTabIndexAttr(v int32) { c.say("tabIndex=%d", v) }
func (c *fakeConv) LevelAttr() uint8        { return 0 }
func (c *fakeConv) SetLevelAttr(v uint8)    { c.say("level=%d", v) }
func (c *fakeConv) CountAttr() uint32       { return 0 }
func (c *fakeConv) SetCountAttr(v uint32)   { c.say("count=%d", v) }
func (c *fakeConv) TextAttr() string        { return "" }
func (c *fakeConv) SetTextAttr(v string)    { c.say("text=%q", v) }
func (c *fakeConv) TitleAttr() string       { return "" }
func (c *fakeConv) SetTitleAttr(v string)   { c.say("title=%q", v) }
func (c *fakeConv) RatioAttr() float32      { return 0 }
func (c *fakeConv) SetRatioAttr(v float32)  { c.say("ratio=%v", v) }

// convEnv is an engine that writes down what it is asked to construct, with
// the Go type of each argument it is given.
type convEnv struct {
	e2eEnv
	conv *fakeConv
}

func (e convEnv) Construct(name string, args []any) any {
	said := make([]string, len(args))
	for i, arg := range args {
		said[i] = fmt.Sprintf("%T:%v", arg, arg)
	}
	e.conv.say("new %s(%s)", name, strings.Join(said, ","))
	return e.conv
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	conv := &fakeConv{}
	ctx := Register(vm, convEnv{conv: conv})
	vm.Set("c", ctx.Wrap(conv, func() goja.DynamicObject { return newConvBinding(ctx, conv) }))

	for _, row := range []struct{ js, want string }{
		// Integers wrap, unless the type says to saturate or to refuse.
		{"c.takeLong(4294967297)", "takeLong(1)"},
		{"c.takeLong('12')", "takeLong(12)"},
		{"c.takeLong(NaN)", "takeLong(0)"},
		{"c.takeOctet(257)", "takeOctet(1)"},
		{"c.takeOctet(-1)", "takeOctet(255)"},
		{"c.takeClamped(300)", "takeClamped(255)"},
		{"c.takeClamped(-5)", "takeClamped(0)"},
		{"c.takeClamped(2.5)", "takeClamped(2)"},
		{"c.takeEnforced(65535)", "takeEnforced(65535)"},
		{"c.takeEnforced(65536)", "TypeError"},
		{"c.takeEnforced(NaN)", "TypeError"},
		// A typedef's own [Clamp], and a typedef that says nothing.
		{"c.takeChannel(300)", "takeChannel(255)"},
		{"c.takeSize(-1)", "takeSize(4294967295)"},
		// A float is finite unless it is unrestricted.
		{"c.takeFloat(1.5)", "takeFloat(1.5)"},
		{"c.takeFloat(NaN)", "TypeError"},
		{"c.takeFloat(1e300)", "TypeError"},
		{"c.takeDouble(Infinity)", "TypeError"},
		{"c.takeDouble(1e300)", "takeDouble(1e+300)"},
		{"c.takeUnrestricted(NaN)", "takeUnrestricted(NaN)"},
		{"c.takeUnrestricted(-Infinity)", "takeUnrestricted(-Inf)"},
		// A string is ToString of what was passed.
		{"c.takeString('s')", ` + "`takeString(\"s\")`" + `},
		{"c.takeString(5)", ` + "`takeString(\"5\")`" + `},
		{"c.takeString(null)", ` + "`takeString(\"null\")`" + `},
		{"c.takeString(undefined)", ` + "`takeString(\"undefined\")`" + `},
		{"c.takeString(Symbol())", "TypeError"},
		{"c.takeLegacy(null)", ` + "`takeLegacy(\"\")`" + `},
		{"c.takeLegacy(undefined)", ` + "`takeLegacy(\"undefined\")`" + `},
		// A nullable type is nil for null and for undefined.
		{"c.takeNullable(null)", "takeNullable(nil)"},
		{"c.takeNullable(undefined)", "takeNullable(nil)"},
		{"c.takeNullable(4294967297)", "takeNullable(1)"},
		{"c.takeNullableString(null)", "takeNullableString(nil)"},
		{"c.takeNullableString(7)", "takeNullableString(7)"},

		// Fewer arguments than are required: nothing is called.
		{"c.takeLong()", "TypeError"},
		{"c.two()", "TypeError"},
		{"c.two(1)", "TypeError"},
		{"c.two(1, 'b')", ` + "`two(1,\"b\")`" + `},
		{"c.two(1, 'b', 'more')", ` + "`two(1,\"b\")`" + `},
		// One that is given as undefined is given.
		{"c.two(undefined, undefined)", ` + "`two(0,\"undefined\")`" + `},
		{"c.opt()", "TypeError"},
		{"c.rest()", "TypeError"},

		// An optional argument that is not given, or is undefined, is the zero
		// value. null is a value.
		{"c.opt(1)", ` + "`opt(1,0,\"\")`" + `},
		{"c.opt(1, undefined, undefined)", ` + "`opt(1,0,\"\")`" + `},
		{"c.opt(1, null, null)", ` + "`opt(1,0,\"null\")`" + `},
		{"c.opt(1, 2, 'c')", ` + "`opt(1,2,\"c\")`" + `},
		// With a default it is the default.
		{"c.defaults()", ` + "`defaults(5,\"d\",true,b,0.5,nil)`" + `},
		{"c.defaults(undefined, undefined, undefined, undefined, undefined, undefined)", ` + "`defaults(5,\"d\",true,b,0.5,nil)`" + `},
		{"c.defaults(1, 's', false, 'a', 2, 3)", ` + "`defaults(1,\"s\",false,a,2,3)`" + `},
		{"c.defaults(0, '', false)", ` + "`defaults(0,\"\",false,b,0.5,nil)`" + `},
		// Each of a variadic argument's values is converted.
		{"c.rest(1)", "rest(1,[])"},
		{"c.rest(1, 4294967297, 2.9, '7')", "rest(1,[1 2 7])"},

		// Assignment converts as an argument does, and a value that is refused
		// is not assigned.
		{"c.tabIndex = 4294967297", "tabIndex=1"},
		{"c.level = 300", "level=255"},
		{"c.count = 7.9", "count=7"},
		{"c.count = -1", "TypeError"},
		{"c.text = null", ` + "`text=\"\"`" + `},
		{"c.title = null", ` + "`title=\"null\"`" + `},
		{"c.ratio = 0.5", "ratio=0.5"},
		{"c.ratio = NaN", "TypeError"},

		// A constructor's arguments are counted, converted and defaulted too.
		{"new Conv()", "TypeError"},
		{"new Conv(4294967297)", "new Conv(int32:1,string:x)"},
		{"new Conv(1, null)", "new Conv(int32:1,string:null)"},
		{"new Bag()", "TypeError"},
		{"new Bag('n')", "new Bag(string:n,[]uint8:[])"},
		{"new Bag('n', 1, 300, -4)", "new Bag(string:n,[]uint8:[1 255 0])"},
	} {
		conv.log = nil
		got, err := vm.RunString("(function () { try { " + row.js + "; return '' } catch (e) { return e instanceof TypeError ? 'TypeError' : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		said := strings.Join(conv.log, " ") + got.String()
		if said != row.want {
			t.Errorf("%s: %q, want %q", row.js, said, row.want)
		}
	}
}
`

func TestCATH99_ConversionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath99IDL, cath99Runner)
}

// A nullable argument may declare a default that is not null:
// `optional DOMString? attrNs = ""`, as the Sanitizer API has. Not given, it
// is that default; given as null, it is nil.
const cath99NullableIDL = `
enum Mode { "a", "b" };

[Exposed=Window] interface Nul {
  undefined ns(optional DOMString? attrNs = "", optional long? n = 5, optional Mode? m = "b",
               optional boolean? flag = true, optional double? d = null);
  undefined inf(optional unrestricted double up = Infinity, optional unrestricted double down = -Infinity,
                optional unrestricted float none = NaN);
};
`

func TestCATH99_ANullableArgumentHasItsDefault(t *testing.T) {
	_, diags := both(t, cath99NullableIDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, bindingSource(t, cath99NullableIDL),
		`rt.OptionalOr(b.ctx, call.Argument(0), rt.Nullable(rt.ToDOMString[string]), new(string("")))`,
		`rt.OptionalOr(b.ctx, call.Argument(1), rt.Nullable(rt.ToInteger[int32]), new(int32(5)))`,
		`rt.OptionalOr(b.ctx, call.Argument(2), rt.Coerce[*Mode], new(Mode("b")))`,
		`rt.OptionalOr(b.ctx, call.Argument(3), rt.Coerce[*bool], new(bool(true)))`,
		`rt.Optional(b.ctx, call.Argument(4), rt.Nullable(rt.ToFloat[float64])))`,
		// A default that is no number a Go constant can be.
		`rt.OptionalOr(b.ctx, call.Argument(0), rt.ToUnrestrictedFloat[float64], rt.Infinity[float64](false))`,
		`rt.OptionalOr(b.ctx, call.Argument(1), rt.ToUnrestrictedFloat[float64], rt.Infinity[float64](true))`,
		`rt.OptionalOr(b.ctx, call.Argument(2), rt.ToUnrestrictedFloat[float32], rt.NaN[float32]())`,
	)
	runGeneratedJS(t, cath99NullableIDL, `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeNul struct{ said string }
`+cath99At+`
func (n *fakeNul) Inf(up, down float64, none float32) { n.said = fmt.Sprintf("inf(%v,%v,%v)", up, down, none) }

func (n *fakeNul) Ns(attrNs *string, num *int32, m *Mode, flag *bool, d *float64) {
	n.said = fmt.Sprintf("ns(%q,%s,%s,%s,%s)", at(attrNs), at(num), at(m), at(flag), at(d))
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	nul := &fakeNul{}
	ctx := Register(vm, e2eEnv{})
	vm.Set("n", ctx.Wrap(nul, func() goja.DynamicObject { return newNulBinding(ctx, nul) }))
	for _, row := range []struct{ js, want string }{
		{"n.ns()", `+"`ns(\"\",5,b,true,nil)`"+`},
		{"n.ns(undefined, undefined, undefined, undefined, undefined)", `+"`ns(\"\",5,b,true,nil)`"+`},
		{"n.ns(null, null, null, null, null)", `+"`ns(\"nil\",nil,nil,nil,nil)`"+`},
		{"n.ns('x', 4294967297, 'a', false, 0.5)", `+"`ns(\"x\",1,a,false,0.5)`"+`},
		{"n.inf()", "inf(+Inf,-Inf,NaN)"},
		{"n.inf(1, 2, 3)", "inf(1,2,3)"},
	} {
		if _, err := vm.RunString(row.js); err != nil {
			t.Errorf("%s: %v", row.js, err)
		} else if nul.said != row.want {
			t.Errorf("%s: %s, want %s", row.js, nul.said, row.want)
		}
	}
}
`)
}
