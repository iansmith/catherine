package codegen_test

import "testing"

// CATH-212: an optional argument that declares no default and is not given was
// the zero value of its Go type, so the engine could not tell `toggle("x")`
// from `toggle("x", false)`. Chrome calls a C++ overload for each count of
// arguments given; Go has no overloads, and the argument is a pointer, nil
// where it is not given, as an optional dictionary member is.

const cath212IDL = `
enum Mode { "", "open" };
dictionary Opts { long depth; };
callback Done = undefined ();
callback interface Filter { boolean accept(); };
typedef (long or DOMString) LongOrString;

[Exposed=Window] interface Node {};

[Exposed=Window] interface S {
  constructor(optional boolean force);

  undefined flag(optional boolean a);
  undefined num(optional long a);
  undefined real(optional double a);
  undefined str(optional DOMString a);
  undefined mode(optional Mode a);
  undefined opts(optional Opts a);
  undefined whatever(optional any a);
  undefined obj(optional object a);

  undefined flagN(optional boolean? a);
  undefined numN(optional long? a);
  undefined strN(optional DOMString? a);
  undefined modeN(optional Mode? a);
  undefined optsN(optional Opts? a);
  undefined nodeN(optional Node? a);
  undefined doneN(optional Done? a);
  undefined filterN(optional Filter? a);
  undefined listN(optional sequence<long>? a);
  undefined recordN(optional record<DOMString, long>? a);
  undefined unionN(optional (long or DOMString)? a);
  undefined innerN(optional (long? or DOMString) a);
  undefined bytesN(optional ArrayBuffer? a);

  undefined node(optional Node a);
  undefined done(optional Done a);
  undefined filter(optional Filter a);
  undefined list(optional sequence<long> a);
  undefined rec(optional record<DOMString, long> a);
  undefined either(optional LongOrString a);
  undefined bytes(optional ArrayBuffer a);

  undefined flagD(optional boolean a = true);
  undefined strD(optional DOMString a = "d");
  undefined numNull(optional long? a = null);
  undefined numD(optional long? a = 7);
  undefined optsD(optional Opts a = {});

  undefined two(optional long a, optional boolean b);
  undefined over(DOMString a, optional boolean b);
  undefined over(Node a, optional long b, optional long c = 4);
  static undefined make(optional boolean a, optional long? b);
};

[Exposed=Window] interface Many {
  constructor(DOMString a, optional boolean b);
  constructor(Node a, optional long b);
};
`

const cath212Runner = `package gen

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeNode struct{}

// show is a value as the engine was given it: a nil pointer is "nil", any
// other is "&" and what it points to.
func show(v any) string {
	r := reflect.ValueOf(v)
	switch x := v.(type) {
	case nil:
		return "nil"
	case *fakeNode:
		return "node"
	case *goja.Object:
		return "object"
	case Done:
		return "done"
	case Filter:
		return "filter"
	case Opts:
		return "opts"
	case Buffer:
		return fmt.Sprintf("%s:%v", x.Kind, x.Bytes)
	}
	switch r.Kind() {
	case reflect.Pointer:
		if r.IsNil() {
			return "nil"
		}
		return "&" + show(r.Elem().Interface())
	case reflect.Slice, reflect.Map:
		if r.IsNil() {
			return "nil"
		}
	case reflect.String:
		return fmt.Sprintf("%q", v)
	}
	return fmt.Sprint(v)
}

type fakeS struct{ log []string }

func (s *fakeS) say(name string, args ...any) {
	shown := make([]string, len(args))
	for i, a := range args {
		shown[i] = show(a)
	}
	s.log = append(s.log, name+"("+strings.Join(shown, ",")+")")
}

func (s *fakeS) Flag(a *bool)      { s.say("flag", a) }
func (s *fakeS) Num(a *int32)      { s.say("num", a) }
func (s *fakeS) Real(a *float64)   { s.say("real", a) }
func (s *fakeS) Str(a *string)     { s.say("str", a) }
func (s *fakeS) Mode(a *Mode)      { s.say("mode", a) }
func (s *fakeS) Opts(a *Opts)      { s.say("opts", a) }
func (s *fakeS) Whatever(a *any)   { s.say("whatever", a) }
func (s *fakeS) Obj(a *any)        { s.say("obj", a) }

func (s *fakeS) FlagN(a **bool)                { s.say("flagN", a) }
func (s *fakeS) NumN(a **int32)                { s.say("numN", a) }
func (s *fakeS) StrN(a **string)               { s.say("strN", a) }
func (s *fakeS) ModeN(a **Mode)                { s.say("modeN", a) }
func (s *fakeS) OptsN(a **Opts)                { s.say("optsN", a) }
func (s *fakeS) NodeN(a *Node)                 { s.say("nodeN", a) }
func (s *fakeS) DoneN(a *Done)                 { s.say("doneN", a) }
func (s *fakeS) FilterN(a *Filter)             { s.say("filterN", a) }
func (s *fakeS) ListN(a *[]int32)              { s.say("listN", a) }
func (s *fakeS) RecordN(a *map[string]int32)   { s.say("recordN", a) }
func (s *fakeS) UnionN(a *any)                 { s.say("unionN", a) }
func (s *fakeS) InnerN(a *any)                 { s.say("innerN", a) }
func (s *fakeS) BytesN(a **Buffer)             { s.say("bytesN", a) }

func (s *fakeS) Node(a Node)              { s.say("node", a) }
func (s *fakeS) Done(a Done)              { s.say("done", a) }
func (s *fakeS) Filter(a Filter)          { s.say("filter", a) }
func (s *fakeS) List(a []int32)           { s.say("list", a) }
func (s *fakeS) Rec(a map[string]int32)   { s.say("rec", a) }
func (s *fakeS) Either(a LongOrString)    { s.say("either", a) }
func (s *fakeS) Bytes(a Buffer)           { s.say("bytes", a) }

func (s *fakeS) FlagD(a bool)       { s.say("flagD", a) }
func (s *fakeS) StrD(a string)      { s.say("strD", a) }
func (s *fakeS) NumNull(a *int32)   { s.say("numNull", a) }
func (s *fakeS) NumD(a *int32)      { s.say("numD", a) }
func (s *fakeS) OptsD(a Opts)       { s.say("optsD", a) }

func (s *fakeS) Two(a *int32, b *bool)                { s.say("two", a, b) }
func (s *fakeS) Over2(a string, b *bool)        { s.say("overString", a, b) }
func (s *fakeS) Over3(a Node, b *int32, c int32)      { s.say("overNode", a, b, c) }

type env struct {
	e2eEnv
	s *fakeS
}

func (e env) Construct(name string, args []any) any {
	e.s.say("new "+name, args...)
	return e.s
}
func (e env) CallStatic(iface, name string, overload int, args []any) any {
	e.s.say(iface+"."+name, args...)
	return nil
}
func (e env) GetStatic(iface, name string) any        { return nil }
func (e env) SetStatic(iface, name string, value any) {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	s := &fakeS{}
	ctx := Register(vm, env{s: s})
	vm.Set("s", jsbinding.WrapAs[S](ctx, s))
	vm.Set("n", jsbinding.WrapAs[Node](ctx, &fakeNode{}))

	// One that is not given is nil, and undefined is not given.
	for _, name := range []string{
		"flag", "num", "real", "str", "mode", "opts", "whatever", "obj",
		"flagN", "numN", "strN", "modeN", "optsN", "nodeN", "doneN", "filterN",
		"listN", "recordN", "unionN", "innerN", "bytesN",
		"node", "done", "filter", "list", "rec", "either",
	} {
		said(t, vm, &s.log, []saidRow{
			{"s." + name + "()", name + "(nil)"},
			{"s." + name + "(undefined)", name + "(nil)"},
		})
	}
	// Null is a value of a nullable type.
	for _, name := range []string{
		"flagN", "numN", "strN", "modeN", "optsN", "nodeN", "doneN", "filterN",
		"listN", "recordN", "unionN", "innerN", "bytesN",
	} {
		said(t, vm, &s.log, []saidRow{{"s." + name + "(null)", name + "(&nil)"}})
	}
	said(t, vm, &s.log, []saidRow{
		// So is each type's zero value.
		{"s.flag(false)", "flag(&false)"},
		{"s.flag(null)", "flag(&false)"},
		{"s.flag(true)", "flag(&true)"},
		{"s.num(0)", "num(&0)"},
		{"s.num({ valueOf() { throw 'x' } })", "threw x"},
		{"s.real(0)", "real(&0)"},
		{"s.str('')", "str(&\"\")"},
		{"s.mode('')", "mode(&\"\")"},
		{"s.mode('shut')", "TypeError"},
		{"s.opts({})", "opts(&opts)"},
		{"s.opts(null)", "opts(&opts)"},
		{"s.whatever(null)", "whatever(&null)"},
		{"s.whatever(n)", "whatever(&object)"},
		{"s.obj(n)", "obj(&object)"},

		{"s.flagN(false)", "flagN(&&false)"},
		{"s.numN(0)", "numN(&&0)"},
		{"s.strN('')", "strN(&&\"\")"},
		{"s.modeN('')", "modeN(&&\"\")"},
		{"s.optsN({})", "optsN(&&opts)"},
		{"s.nodeN(n)", "nodeN(&node)"},
		{"s.doneN(() => {})", "doneN(&done)"},
		{"s.filterN({})", "filterN(&filter)"},
		{"s.listN([])", "listN(&[])"},
		{"s.recordN({})", "recordN(&map[])"},
		{"s.unionN(0)", "unionN(&0)"},
		{"s.innerN(0)", "innerN(&0)"},
		{"s.bytesN(new ArrayBuffer(1))", "bytesN(&&ArrayBuffer:[0])"},

		// A type that has a value no script gives it is its plain Go type.
		{"s.node(n)", "node(node)"},
		{"s.node(null)", "TypeError"},
		{"s.done(() => {})", "done(done)"},
		{"s.done(null)", "TypeError"},
		{"s.filter({})", "filter(filter)"},
		{"s.filter(null)", "TypeError"},
		{"s.list([])", "list([])"},
		{"s.list(null)", "TypeError"},
		{"s.rec({})", "rec(map[])"},
		{"s.either(0)", "either(0)"},
		{"s.either('')", "either(\"\")"},
		{"s.bytes()", "bytes(:[])"},
		{"s.bytes(undefined)", "bytes(:[])"},
		{"s.bytes(new ArrayBuffer(0))", "bytes(ArrayBuffer:[])"},

		// One with a default is its plain Go type, with the default.
		{"s.flagD()", "flagD(true)"},
		{"s.flagD(undefined)", "flagD(true)"},
		{"s.flagD(false)", "flagD(false)"},
		{"s.strD()", "strD(\"d\")"},
		{"s.numNull()", "numNull(nil)"},
		{"s.numNull(null)", "numNull(nil)"},
		{"s.numNull(0)", "numNull(&0)"},
		{"s.numD()", "numD(&7)"},
		{"s.numD(null)", "numD(nil)"},
		{"s.optsD()", "optsD(opts)"},

		// Each by itself, wherever it stands.
		{"s.two()", "two(nil,nil)"},
		{"s.two(0)", "two(&0,nil)"},
		{"s.two(undefined, false)", "two(nil,&false)"},

		// Constructors, static operations and overloads.
		{"new S()", "new S(nil)"},
		{"new S(undefined)", "new S(nil)"},
		{"new S(false)", "new S(&false)"},
		{"new Many('a')", "new Many(\"a\",nil)"},
		{"new Many('a', false)", "new Many(\"a\",&false)"},
		{"new Many(n)", "new Many(node,nil)"},
		{"new Many(n, 0)", "new Many(node,&0)"},
		{"S.make()", "S.make(nil,nil)"},
		{"S.make(false, null)", "S.make(&false,&nil)"},
		{"S.make(undefined, 0)", "S.make(nil,&&0)"},
		{"s.over('a')", "overString(\"a\",nil)"},
		{"s.over('a', false)", "overString(\"a\",&false)"},
		{"s.over(n)", "overNode(node,nil,4)"},
		{"s.over(n, 0)", "overNode(node,&0,4)"},
		{"s.over(n, undefined, 5)", "overNode(node,nil,5)"},
	})
}
`

func TestCATH212_AnOptionalArgumentThatIsNotGivenEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath212IDL, cath212Runner)
}

// A callback's own arguments are the engine's to give, and are as they were.
func TestCATH212_ACallbacksOptionalArgumentsAreItsPlainTypes(t *testing.T) {
	out, _ := layer1Messages(t, `
callback Done = undefined (optional boolean ok);
callback interface One { undefined run(optional boolean ok); };
callback interface Two { undefined a(optional boolean ok); undefined b(optional long? n); };
`)
	wantSource(t, out, "Call(Ok bool)", "Run(Ok bool)", "A(Ok bool)", "B(N *int32)")
}
