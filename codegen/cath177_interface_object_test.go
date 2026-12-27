package codegen_test

import "testing"

// CATH-177: what an interface has besides its regular members, as Web IDL has
// it. A constant is a property of the interface object and of the prototype;
// a static member is the interface object's; the prototype says what the
// interface is called; and a callback interface that declares constants has
// an object that holds them. A constant was read from an object alone, through
// an accessor, and the rest was not there.

const cath177IDL = `
[Exposed=Window] interface Node {
  const unsigned short ELEMENT_NODE = 1;
  const unsigned short TEXT_NODE = 3;
  const boolean LIVE = true;
  readonly attribute DOMString nodeName;
  static DOMString describe(DOMString what, optional long depth);
  static undefined reset();
  static Node? find(DOMString name);
  static sequence<DOMString> kinds();
  static DOMString pick(long n);
  static DOMString pick(DOMString a, DOMString b);
  static undefined wide(DOMString a, DOMString b);
  static undefined wide(optional long n);
  static attribute DOMString mode;
  static readonly attribute long count;
};
[Exposed=Window] interface Element : Node {
  constructor(DOMString id, optional long n);
  const unsigned short OWN = 7;
  attribute DOMString id;
  DOMString? getAttribute(DOMString name);
  undefined over(long a, long b);
  undefined over(DOMString a);
  stringifier;
};
[Exposed=Window] interface List {
  getter Node? item(unsigned long index);
  readonly attribute unsigned long length;
};
[Exposed=Window] callback interface NodeFilter {
  const unsigned short FILTER_ACCEPT = 1;
  const unsigned long SHOW_ALL = 0xFFFFFFFF;
  unsigned short acceptNode(Node node);
};
[Exposed=Window] callback interface Plain {
  undefined handle();
};
[Exposed=Worker] callback interface Elsewhere {
  const unsigned short ONE = 1;
  undefined handle();
};
`

const cath177Runner = `package gen

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeElement struct{ id string }

func (*fakeElement) InterfaceName() string         { return "Element" }
func (*fakeElement) NodeNameAttr() string          { return "ELEMENT" }
func (e *fakeElement) IdAttr() string              { return e.id }
func (e *fakeElement) SetIdAttr(v string)          { e.id = v }
func (e *fakeElement) GetAttribute(string) *string { return nil }
func (e *fakeElement) Over1(string)                {}
func (e *fakeElement) Over2(int32, int32)          {}
func (e *fakeElement) String() string              { return "element " + e.id }

type fakeList struct{ nodes []Node }

func (l *fakeList) Index(i uint32) Node {
	if int(i) < len(l.nodes) {
		return l.nodes[i]
	}
	return nil
}
func (l *fakeList) LengthAttr() uint32 { return uint32(len(l.nodes)) }

// staticEnv is an engine that has the static members of Node, and says what
// it was asked.
type staticEnv struct {
	e2eEnv
	found Node
	mode  string
	asked []string
}

func (s *staticEnv) Construct(name string, args []any) any { return &fakeElement{args[0].(string)} }

func (s *staticEnv) CallStatic(iface, name string, overload int, args []any) any {
	for i, arg := range args {
		args[i] = given(arg)
	}
	s.asked = append(s.asked, fmt.Sprintf("%s.%s#%d%v", iface, name, overload, args))
	switch name {
	case "describe":
		return fmt.Sprintf("%v at %v", args[0], args[1])
	case "find":
		if args[0] == "it" {
			return s.found
		}
		return nil
	case "kinds":
		return []string{"a", "b"}
	case "pick":
		return "picked " + strconv.Itoa(overload)
	}
	return nil
}

func (s *staticEnv) GetStatic(iface, name string) any {
	if name == "count" {
		return int32(4)
	}
	return s.mode
}

func (s *staticEnv) SetStatic(iface, name string, value any) { s.mode = value.(string) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	el := &fakeElement{"first"}
	env := &staticEnv{found: el, mode: "quirks"}
	ctx := Register(vm, env)
	for name, v := range map[string]goja.Value{
		"el":   jsbinding.WrapAs[Node](ctx, el),
		"list": jsbinding.WrapAs[List](ctx, &fakeList{nodes: []Node{el}}),
	} {
		vm.Set(name, v)
	}
	if _, err := vm.RunString(` + "`" + `function flags(o, k) {
		var d = Object.getOwnPropertyDescriptor(o, k)
		if (!d) return "none"
		return ("value" in d ? "data" : "accessor") + (d.writable ? " writable" : "") +
			(d.enumerable ? " enumerable" : "") + (d.configurable ? " configurable" : "")
	}
	function desc(o, k) { return Object.getOwnPropertyDescriptor(o, k) }` + "`" + `); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ js, want string }{
		// The ticket's table.
		{"Object.prototype.toString.call(el)", "[object Element]"},
		{"Node.ELEMENT_NODE", "1"},
		{"Node.prototype.ELEMENT_NODE", "1"},
		{"el.ELEMENT_NODE", "1"},

		// 1. A constant: a property of the interface object and of the
		// prototype, listed, not written and not defined again.
		{"flags(Node, 'ELEMENT_NODE')", "data enumerable"},
		{"flags(Node.prototype, 'ELEMENT_NODE')", "data enumerable"},
		{"[Node.TEXT_NODE, Node.LIVE, typeof Node.LIVE].join()", "3,true,boolean"},
		{"[Element.ELEMENT_NODE, Element.OWN, Element.prototype.OWN, el.OWN].join()", "1,7,7,7"},
		{"flags(Element, 'ELEMENT_NODE')", "none"},
		{"flags(Element.prototype, 'OWN')", "data enumerable"},
		{"Node.OWN", "undefined"},
		{"Node.ELEMENT_NODE = 9; Node.ELEMENT_NODE", "1"},
		{"(function () { 'use strict'; el.ELEMENT_NODE = 9 })()", "TypeError"},
		{"delete Node.prototype.ELEMENT_NODE", "false"},
		{"Object.keys(el).length", "0"},

		// 2. A static member: the interface object's, whatever this is.
		{"Node.describe('x', 2)", "x at 2"},
		{"Node.describe.call(null, 'y')", "y at none"},
		{"var describe = Node.describe; describe('z', 1)", "z at 1"},
		{"flags(Node, 'describe')", "data writable enumerable configurable"},
		{"[Node.describe.name, Node.describe.length].join()", "describe,1"},
		{"Node.describe()", "TypeError"},
		{"String(Node.reset())", "undefined"},
		{"Node.reset.length", "0"},
		{"Node.find('it') === el", "true"},
		{"Node.find('other')", "null"},
		{"Node.kinds().join()", "a,b"},
		{"Array.isArray(Node.kinds())", "true"},
		{"[Node.pick(1), Node.pick('a', 'b'), Node.pick.length].join()", "picked 0,picked 1,1"},
		{"Node.pick()", "TypeError"},
		// The fewest any overload requires, which is not the first's here.
		{"Node.wide.length", "0"},
		{"Node.mode", "quirks"},
		{"flags(Node, 'mode')", "accessor enumerable configurable"},
		{"[desc(Node, 'mode').get.name, desc(Node, 'mode').set.name, desc(Node, 'mode').set.length].join()", "get mode,set mode,1"},
		{"Node.mode = 'strict'; Node.mode", "strict"},
		{"desc(Node, 'mode').get.call(el)", "strict"},
		{"desc(Node, 'mode').set.call(el, 'loose'); Node.mode", "loose"},
		{"[desc(Node, 'mode').get.length, desc(Node, 'count').get.length].join()", "0,0"},
		{"Node.count", "4"},
		{"typeof desc(Node, 'count').set", "undefined"},
		{"flags(Node.prototype, 'describe')", "none"},
		{"typeof el.describe", "undefined"},
		{"typeof el.mode", "undefined"},
		// The interface object of one that inherits has them by its prototype.
		{"Element.describe('e', 0)", "e at 0"},
		{"flags(Element, 'describe')", "none"},

		// 3. The prototype says what the interface is called.
		{"Element.prototype[Symbol.toStringTag]", "Element"},
		{"flags(Element.prototype, Symbol.toStringTag)", "data configurable"},
		{"Object.prototype.toString.call(Node.prototype)", "[object Node]"},
		{"Object.prototype.toString.call(list)", "[object List]"},
		{"list[0] === el", "true"},
		{"class Sub extends Element {}; Object.prototype.toString.call(new Sub('s'))", "[object Element]"},

		// 6. A callback interface that declares constants.
		{"typeof NodeFilter", "function"},
		{"[NodeFilter.FILTER_ACCEPT, NodeFilter.SHOW_ALL].join()", "1,4294967295"},
		{"flags(NodeFilter, 'SHOW_ALL')", "data enumerable"},
		{"[NodeFilter.name, NodeFilter.length].join()", "NodeFilter,0"},
		{"NodeFilter()", "TypeError"},
		{"new NodeFilter()", "TypeError"},
		{"'prototype' in NodeFilter", "false"},
		{"flags(globalThis, 'NodeFilter')", "data writable configurable"},
		// One that declares none has no object, nor has one this global is
		// not to have.
		{"typeof Plain", "undefined"},
		{"typeof Elsewhere", "undefined"},
	} {
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(row.js) + ")) } catch (e) { return e instanceof Error ? e.name : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, got, row.want)
		}
	}
	want := []string{
		"Node.describe#0[x 2]", "Node.describe#0[y none]", "Node.describe#0[z 1]", "Node.reset#0[]",
		"Node.find#0[it]", "Node.find#0[other]", "Node.kinds#0[]", "Node.kinds#0[]",
		"Node.pick#0[1]", "Node.pick#1[a b]", "Node.describe#0[e 0]",
	}
	if !reflect.DeepEqual(env.asked, want) {
		t.Errorf("the engine was asked\n\t%v\nwant\n\t%v", env.asked, want)
	}
}
`

func TestCATH177_InterfaceObjectsAndPrototypesAsWebIDLHasThem(t *testing.T) {
	runGeneratedJS(t, cath177IDL, cath177Runner)
}

// What the generated code says of each.
func TestCATH177_GeneratedText(t *testing.T) {
	src := bindingSource(t, cath177IDL)
	wantSource(t, src,
		// A constant is the interface's, with the value layer 1 declares.
		`i.Constant("ELEMENT_NODE", ctx.VM().ToValue(NodeELEMENTNODE))`,
		`i.Constant("OWN", ctx.VM().ToValue(ElementOWN))`,
		// A static operation asks the engine, and makes what it returns a
		// value of the type the operation returns.
		"\ti.StaticOperation(\"describe\", 1, func(call goja.FunctionCall) goja.Value {\n"+
			"\t\tctx.RequireArgs(len(call.Arguments), 1, \"Node.describe\")\n"+
			"\t\treturn ctx.VM().ToValue(rt.StaticResult[string](ctx, ctx.CallStatic(\"Node\", \"describe\", 0, []any{rt.ToDOMString[string](ctx, call.Argument(0)), rt.Given(ctx, call.Argument(1), rt.ToInteger[int32])}), \"Node.describe\"))\n"+
			"\t})\n",
		"\ti.StaticOperation(\"reset\", 0, func(call goja.FunctionCall) goja.Value {\n"+
			"\t\tctx.CallStatic(\"Node\", \"reset\", 0, []any{})\n"+
			"\t\treturn goja.Undefined()\n"+
			"\t})\n",
		`return rt.WrapAs[Node](ctx, rt.StaticResult[Node](ctx, ctx.CallStatic("Node", "find", 0, []any{rt.ToDOMString[string](ctx, call.Argument(0))}), "Node.find"))`,
		// Each overload is the one the engine is told.
		`ctx.CallStatic("Node", "pick", 0, []any{rt.ToInteger[int32](ctx, call.Argument(0))})`,
		`ctx.CallStatic("Node", "pick", 1, []any{rt.ToDOMString[string](ctx, call.Argument(0)), rt.ToDOMString[string](ctx, call.Argument(1))})`,
		// A static attribute, and one that is read only.
		"\ti.StaticAttribute(\"mode\", func() goja.Value {\n"+
			"\t\treturn ctx.VM().ToValue(rt.StaticResult[string](ctx, ctx.GetStatic(\"Node\", \"mode\"), \"Node.mode\"))\n"+
			"\t}, func(val goja.Value) {\n"+
			"\t\tctx.SetStatic(\"Node\", \"mode\", rt.ToDOMString[string](ctx, val))\n"+
			"\t})\n",
		"\ti.StaticAttribute(\"count\", func() goja.Value {\n"+
			"\t\treturn ctx.VM().ToValue(rt.StaticResult[int32](ctx, ctx.GetStatic(\"Node\", \"count\"), \"Node.count\"))\n"+
			"\t}, nil)\n",
		// A callback interface that declares constants is in the list, and
		// its constants are the values the IDL gives: layer 1 declares none.
		`{Name: "NodeFilter", Callback: true, Globals: []string{"Window"}, Define: nodeFilterInterface},`,
		"func nodeFilterInterface(ctx *rt.Ctx, i *rt.Interface) {\n"+
			"\ti.Constant(\"FILTER_ACCEPT\", ctx.VM().ToValue(uint16(1)))\n"+
			"\ti.Constant(\"SHOW_ALL\", ctx.VM().ToValue(uint32(0xFFFFFFFF)))\n"+
			"}\n",
	)
	wantCounts(t, src, map[string]int{
		// A constant is no accessor now, and no static member is a regular one.
		`rt.Attribute(i, "ELEMENT_NODE"`: 0,
		`rt.Operation(i, "describe"`:     0,
		`rt.Attribute(i, "mode"`:         0,
		"i.Constant(":                    6,
		"i.StaticOperation(":             6,
		"i.StaticAttribute(":             2,
		// Not one that declares no constants, nor one this global has not.
		`Name: "Plain"`:      0,
		`Name: "Elsewhere"`:  0,
		"plainInterface":     0,
		"elsewhereInterface": 0,
	})
}

// What was so already when the members went to the prototype (CATH-176), and
// is held here: the ticket's behaviors 4 and 5, and the last row of its
// table. These pass before this ticket's change.
const cath177BackfillRunner = `package gen

import (
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeElement struct{ id string }

func (*fakeElement) InterfaceName() string         { return "Element" }
func (*fakeElement) NodeNameAttr() string          { return "ELEMENT" }
func (e *fakeElement) IdAttr() string              { return e.id }
func (e *fakeElement) SetIdAttr(v string)          { e.id = v }
func (e *fakeElement) GetAttribute(string) *string { return nil }
func (e *fakeElement) Over1(string)                {}
func (e *fakeElement) Over2(int32, int32)          {}
func (e *fakeElement) String() string              { return "element " + e.id }

type madeEnv struct{ e2eEnv }

func (madeEnv) Construct(name string, args []any) any { return &fakeElement{args[0].(string)} }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, madeEnv{})
	vm.Set("el", jsbinding.WrapAs[Node](ctx, &fakeElement{"first"}))
	if _, err := vm.RunString(` + "`" + `function flags(o, k) {
		var d = Object.getOwnPropertyDescriptor(o, k)
		if (!d) return "none"
		return ("value" in d ? "data" : "accessor") + (d.writable ? " writable" : "") +
			(d.enumerable ? " enumerable" : "") + (d.configurable ? " configurable" : "")
	}
	function desc(o, k) { return Object.getOwnPropertyDescriptor(o, k) }` + "`" + `); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ js, want string }{
		// The last row of the ticket's table.
		{"Element.name", "Element"},
		{"Element.length", "1"},
		{"Element.prototype.getAttribute.length", "1"},

		// 4. The interface object says the fewest arguments its constructor
		// takes, and 0 where it has none; an operation the fewest any
		// overload requires; a getter 0 and a setter 1.
		{"Node.length", "0"},
		{"flags(Element, 'length')", "data configurable"},
		{"flags(Element, 'name')", "data configurable"},
		{"flags(Element, 'prototype')", "data"},
		{"Element.prototype.over.length", "1"},
		{"flags(Element.prototype.getAttribute, 'length')", "data configurable"},
		{"[desc(Element.prototype, 'id').get.length, desc(Element.prototype, 'id').set.length].join()", "0,1"},
		{"[desc(Element.prototype, 'id').get.name, desc(Element.prototype, 'id').set.name].join()", "get id,set id"},
		{"Element.prototype.getAttribute.name", "getAttribute"},

		// 5. A stringifier is toString on the prototype, an operation as any.
		{"String(el)", "element first"},
		{"el + ''", "element first"},
		{"el.toString()", "element first"},
		{"flags(Element.prototype, 'toString')", "data writable enumerable configurable"},
		{"[Element.prototype.toString.name, Element.prototype.toString.length].join()", "toString,0"},
		{"Element.prototype.toString.call({})", "TypeError"},
		{"el.hasOwnProperty('toString')", "false"},
	} {
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(row.js) + ")) } catch (e) { return e instanceof Error ? e.name : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, got, row.want)
		}
	}
}
`

const cath177BackfillIDL = `
[Exposed=Window] interface Node {
  readonly attribute DOMString nodeName;
};
[Exposed=Window] interface Element : Node {
  constructor(DOMString id, optional long n);
  attribute DOMString id;
  DOMString? getAttribute(DOMString name);
  undefined over(long a, long b);
  undefined over(DOMString a);
  stringifier;
};
`

func TestCATH177_FunctionLengthsAndTheStringifier(t *testing.T) {
	runGeneratedJS(t, cath177BackfillIDL, cath177BackfillRunner)
}

// A key of the interface object is one member's, the first declared: a second
// static member of the name is dropped, as a second regular member of a name
// is, and a constant of it is left out. A static member and a regular one of
// one name are two members, of two objects.
func TestCATH177_OneMemberToAKeyOfTheInterfaceObject(t *testing.T) {
	src, diag := bindingsOf(t, `
[Exposed=Window] interface A {
  static readonly attribute long taken;
  static undefined taken();
  static undefined KEY();
  const long KEY = 1;
  static readonly attribute long both;
  readonly attribute DOMString both;
};`)
	wantMessages(t, "the bindings", diag,
		`error: interface "A": static operation "taken" dropped — collision (first wins)`,
		`warning: interface "A": binding constant "KEY" skipped — collides with an existing member`)
	wantCounts(t, src, map[string]int{
		`i.StaticAttribute("taken", `: 1,
		`i.StaticOperation("taken", `: 0,
		`i.StaticOperation("KEY", `:   1,
		`i.Constant("KEY", `:          0,
		`i.StaticAttribute("both", `:  1,
		`rt.Attribute(i, "both", `:    1,
	})
}

// A callback interface's constants are written as the IDL gives them, each a
// value of the Go type its IDL type maps to, whatever the interface's
// operations are. One that is no value of its type is left out, with a
// warning, and an interface with no other has no object.
const cath177CallbackIDL = `
typedef unsigned long Flags;
[Exposed=Window] callback interface F {
  const Flags ALL = 0x10;
  const octet BIG = 256;
  const double HALF = 0.5;
  const unrestricted double DOWN = -Infinity;
  const boolean YES = true;
  const long long NEG = -3;
  undefined handle();
};
[Exposed=Window] callback interface OnlyBad {
  const octet BIG = 256;
  undefined handle();
};
[Exposed=Window] callback interface Two {
  const octet ONE = 1;
  undefined a();
  undefined b();
};
`

const cath177CallbackRunner = `package gen

import (
	"strconv"
	"testing"

	"github.com/dop251/goja"
)

func TestE2E(t *testing.T) {
	vm := goja.New()
	Register(vm, e2eEnv{})
	for _, row := range []struct{ js, want string }{
		{"[F.ALL, F.HALF, F.DOWN, F.YES, F.NEG].join()", "16,0.5,-Infinity,true,-3"},
		{"[typeof F.ALL, typeof F.DOWN, typeof F.YES, typeof F.NEG].join()", "number,number,boolean,number"},
		{"Object.keys(F).join()", "ALL,HALF,DOWN,YES,NEG"},
		{"typeof F.BIG", "undefined"},
		{"typeof OnlyBad", "undefined"},
		{"[typeof Two, Two.ONE].join()", "function,1"},
	} {
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(row.js) + ")) } catch (e) { return e instanceof Error ? e.name : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, got, row.want)
		}
	}
}
`

func TestCATH177_ACallbackInterfacesConstantsAreWritten(t *testing.T) {
	src, diag := bindingsOf(t, cath177CallbackIDL)
	wantMessages(t, "the bindings", diag,
		`warning: callback interface "F": constant "BIG" is not a value of its type the generator can write — its object does not have it`,
		`warning: callback interface "OnlyBad": constant "BIG" is not a value of its type the generator can write — its object does not have it`)
	wantSource(t, src,
		"func fInterface(ctx *rt.Ctx, i *rt.Interface) {\n"+
			"\ti.Constant(\"ALL\", ctx.VM().ToValue(uint32(0x10)))\n"+
			"\ti.Constant(\"HALF\", ctx.VM().ToValue(float64(0.5)))\n"+
			"\ti.Constant(\"DOWN\", ctx.VM().ToValue(rt.Infinity[float64](true)))\n"+
			"\ti.Constant(\"YES\", ctx.VM().ToValue(true))\n"+
			"\ti.Constant(\"NEG\", ctx.VM().ToValue(int64(-3)))\n"+
			"}\n",
		`{Name: "Two", Callback: true, Globals: []string{"Window"}, Define: twoInterface},`,
	)
	wantCounts(t, src, map[string]int{
		"onlyBadInterface": 0,
		`Name: "OnlyBad"`:  0,
		// No entry names a Go type, so nothing is imported to name one with.
		`"reflect"`: 0,
	})
	runGeneratedJS(t, cath177CallbackIDL, cath177CallbackRunner)
}

// An interface that inherits from DOMException has the constants it declares,
// and none of DOMException's again: those are the runtime's DOMException's,
// which its interface object and its prototype inherit from (CATH-180; they
// were given to it again, as constants of its own read by the Go names
// DOMException's have). Nor is a static member the declaration of
// DOMException has: nothing of the generator's defines that interface, so
// what the runtime's has not is no one's.
func TestCATH177_ConstantsOfAnInterfaceUnderDOMException(t *testing.T) {
	const idl = `
[Exposed=Window] interface DOMException {
  readonly attribute DOMString name;
  readonly attribute DOMString message;
  readonly attribute unsigned short code;
  const unsigned short INDEX_SIZE_ERR = 1;
  static undefined OWN();
  static undefined made();
};
[Exposed=Window] interface QuotaError : DOMException {
  const unsigned short OWN = 2;
};`
	def := definition(t, bindingSource(t, idl), "QuotaError")
	wantSource(t, def, `i.Constant("OWN", ctx.VM().ToValue(QuotaErrorOWN))`)
	wantCounts(t, def, map[string]int{`"OWN"`: 1, "INDEX_SIZE_ERR": 0, `"made"`: 0, "i.Constant(": 1, "i.StaticOperation(": 0})
	generateAndBuild(t, mustIR(t, idl))
}

// A static member may be called name or length, and is then the interface
// object's property of that name, constructor or no. The names Web IDL keeps
// from a member are left out with a warning, and the interface object keeps
// its own property: prototype from a static member, and name, length and
// prototype from a constant. (webidl.Merge accepts them: the generated
// package has to register all the same.)
const cath177NamesIDL = `
[Exposed=Window] interface A {
  constructor(DOMString a, DOMString b);
  static readonly attribute DOMString name;
  static long length();
};
[Exposed=Window] interface R1 {
  constructor();
  const long prototype = 1;
  const long name = 2;
  const long length = 3;
  const long KEPT = 4;
};
[Exposed=Window] interface R2 {
  static readonly attribute long prototype;
  static readonly attribute long kept;
};
[Exposed=Window] interface R3 {
  static undefined prototype();
};
[Exposed=Window] callback interface CB {
  const long name = 1;
  const long length = 2;
  const long prototype = 3;
  const long KEPT = 4;
  undefined handle();
};
`

const cath177NamesRunner = `package gen

import (
	"strconv"
	"testing"

	"github.com/dop251/goja"
)

type aImpl struct{}

type namesEnv struct{ e2eEnv }

func (namesEnv) Construct(name string, args []any) any { return &aImpl{} }
func (namesEnv) CallStatic(iface, name string, overload int, args []any) any {
	return int32(7)
}
func (namesEnv) GetStatic(iface, name string) any {
	if name == "name" {
		return "the engine's name"
	}
	return int32(5)
}
func (namesEnv) SetStatic(iface, name string, value any) {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	Register(vm, namesEnv{})
	for _, row := range []struct{ js, want string }{
		{"A.name", "the engine's name"},
		{"A.length()", "7"},
		{"new A('a', 'b') instanceof A", "true"},
		{"[R1.name, R1.length, typeof R1.prototype, R1.KEPT].join()", "R1,0,object,4"},
		{"[typeof R2.prototype, R2.kept].join()", "object,5"},
		{"typeof R3.prototype", "object"},
		{"[CB.name, CB.length, 'prototype' in CB, CB.KEPT].join()", "CB,0,false,4"},
	} {
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(row.js) + ")) } catch (e) { return e instanceof Error ? e.name : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, got, row.want)
		}
	}
}
`

func TestCATH177_NamesTheInterfaceObjectHasAlready(t *testing.T) {
	src, diag := bindingsOf(t, cath177NamesIDL)
	wantMessages(t, "the bindings", diag,
		`warning: callback interface "CB": constant "name" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: callback interface "CB": constant "length" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: callback interface "CB": constant "prototype" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: interface "R1": constant "prototype" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: interface "R1": constant "name" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: interface "R1": constant "length" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: interface "R2": static attribute "prototype" skipped — Web IDL keeps the name for the interface object's own property`,
		`warning: interface "R3": static operation "prototype" skipped — Web IDL keeps the name for the interface object's own property`)
	wantCounts(t, src, map[string]int{
		`i.StaticAttribute("name", `:   1,
		`i.StaticOperation("length", `: 1,
		`i.Constant("KEPT", `:          2,
		`i.Constant(`:                  2,
		`i.StaticAttribute("kept", `:   1,
		`"prototype"`:                  0,
	})
	runGeneratedJS(t, cath177NamesIDL, cath177NamesRunner)
}

// What is wrong with a callback interface's extended attributes is said by the
// bindings only where they make its object: of one that declares no constant,
// or that this global has not, they say nothing, as they make nothing.
func TestCATH177_WhatIsSaidOfACallbackInterface(t *testing.T) {
	_, diag := bindingsOf(t, `
[Exposed=Window, Frob] callback interface K { const long A = 1; undefined handle(); };
[Exposed=Window, Frob] callback interface L { undefined handle(); };
[Exposed=Worker, Frob] callback interface M { const long A = 1; const octet BIG = 256; undefined handle(); };
`)
	wantMessages(t, "the bindings", diag, `warning: unknown extended attribute "Frob" — ignored`)
}
