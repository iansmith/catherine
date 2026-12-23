package codegen_test

import "testing"

// CATH-152: an argument whose type is an interface takes only an object of
// the interface. It was converted by its Go type, so an object of another
// interface, a plain object, a number and null all reached the engine as nil,
// and an object of any interface with the same members as the argument's own.

// Node, Element and Other declare nothing, so one Go type satisfies all three:
// only what the object is an object of tells them apart.
const cath152IDL = `
[Exposed=Window] interface Node {};
[Exposed=Window] interface Element : Node {};
[Exposed=Window] interface Other {};
[Exposed=Window] interface foo_bar {};

[Exposed=Window] interface Doc {
  constructor(Node root);

  undefined take(Node n);
  undefined maybe(Node? n);
  undefined opt(optional Node n);
  undefined optMaybe(optional Node? n = null);
  undefined each(sequence<Node> ns);
  undefined named(record<DOMString, Node> r);
  undefined rest(Node... ns);
  undefined narrow(Element e);
  undefined odd(foo_bar f);

  attribute Node current;
  attribute Node? last;
};
`

func TestCATH152_AnInterfaceIsConvertedAsOne(t *testing.T) {
	src, diag := bindingsOf(t, cath152IDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, src,
		`b.impl.Take(rt.ToInterface[Node]("Node")(b.ctx, call.Argument(0)))`,
		`b.impl.Maybe(rt.Nilable(rt.ToInterface[Node]("Node"))(b.ctx, call.Argument(0)))`,
		`b.impl.Opt(rt.Optional(b.ctx, call.Argument(0), rt.ToInterface[Node]("Node")))`,
		`b.impl.Each(rt.Sequence(rt.ToInterface[Node]("Node"))(b.ctx, call.Argument(0)))`,
		`b.impl.Named(rt.Record(rt.ToDOMString[string], rt.ToInterface[Node]("Node"))(b.ctx, call.Argument(0)))`,
		`b.impl.Rest(rt.ConvertArgs(b.ctx, call.Arguments, 0, rt.ToInterface[Node]("Node"))...)`,
		`b.impl.Narrow(rt.ToInterface[Element]("Element")(b.ctx, call.Argument(0)))`,
		// The interface is asked for by its IDL name, which its Go type's
		// need not be.
		`b.impl.Odd(rt.ToInterface[FooBar]("foo_bar")(b.ctx, call.Argument(0)))`,
		`b.impl.SetCurrentAttr(rt.ToInterface[Node]("Node")(b.ctx, val))`,
		`b.impl.SetLastAttr(rt.Nilable(rt.ToInterface[Node]("Node"))(b.ctx, val))`,
		`env.Construct("Doc", []any{rt.ToInterface[Node]("Node")(ctx, call.Argument(0))})`,
	)
	wantCounts(t, src, map[string]int{"rt.Coerce[Node]": 0, "rt.Coerce[Element]": 0})
}

// DOMException is converted as any other interface is, and so is an interface
// that inherits from it. (Until CATH-143 it was left to its Go type: the
// runtime makes its objects itself, and one a script made was no object the
// engine could be given.)
func TestCATH152_DOMExceptionIsConvertedAsAnyInterface(t *testing.T) {
	src := bindingSource(t, `
[Exposed=Window] interface DOMException { readonly attribute DOMString name; };
[Exposed=Window] interface RTCError : DOMException {};
[Exposed=Window] interface Reporter {
  undefined report(DOMException e);
  undefined reportMaybe(DOMException? e);
  undefined reportDerived(RTCError e);
};
`)
	wantSource(t, src,
		`b.impl.Report(rt.ToInterface[DOMException]("DOMException")(b.ctx, call.Argument(0)))`,
		`b.impl.ReportMaybe(rt.Nilable(rt.ToInterface[DOMException]("DOMException"))(b.ctx, call.Argument(0)))`,
		`b.impl.ReportDerived(rt.ToInterface[RTCError]("RTCError")(b.ctx, call.Argument(0)))`,
	)
	wantCounts(t, src, map[string]int{"rt.Coerce[DOMException]": 0})
}

const cath152Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

// fakeNode is an engine object of any of the three interfaces.
type fakeNode struct{ tag string }

// tag is the tag of the node n is, or "nil".
func tag(n any) string {
	if n == nil {
		return "nil"
	}
	return n.(*fakeNode).tag
}

func tags[T any](ns []T) []string {
	each := make([]string, len(ns))
	for i, n := range ns {
		each[i] = tag(n)
	}
	return each
}

// fakeDoc writes down each method called on it, with what it was given.
type fakeDoc struct{ log []string }

func (d *fakeDoc) say(format string, a ...any) { d.log = append(d.log, fmt.Sprintf(format, a...)) }

func (d *fakeDoc) Take(n Node)               { d.say("take(%s)", tag(n)) }
func (d *fakeDoc) Maybe(n Node)              { d.say("maybe(%s)", tag(n)) }
func (d *fakeDoc) Opt(n Node)                { d.say("opt(%s)", tag(n)) }
func (d *fakeDoc) OptMaybe(n Node)           { d.say("optMaybe(%s)", tag(n)) }
func (d *fakeDoc) Each(ns []Node)            { d.say("each(%v)", tags(ns)) }
func (d *fakeDoc) Named(r map[string]Node)   { d.say("named(a=%s)", tag(r["a"])) }
func (d *fakeDoc) Rest(ns ...Node)           { d.say("rest(%v)", tags(ns)) }
func (d *fakeDoc) Narrow(e Element)          { d.say("narrow(%s)", tag(e)) }
func (d *fakeDoc) Odd(f FooBar)              { d.say("odd(%s)", tag(f)) }
func (d *fakeDoc) CurrentAttr() Node         { return nil }
func (d *fakeDoc) SetCurrentAttr(n Node)     { d.say("current=%s", tag(n)) }
func (d *fakeDoc) LastAttr() Node            { return nil }
func (d *fakeDoc) SetLastAttr(n Node)        { d.say("last=%s", tag(n)) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	doc := &fakeDoc{}
	ctx := Register(vm, sayingEnv{say: doc.say, made: doc})
	vm.Set("d", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	node, el, other := &fakeNode{"node"}, &fakeNode{"el"}, &fakeNode{"other"}
	vm.Set("node", ctx.Wrap(node, func() goja.DynamicObject { return newNodeBinding(ctx, node) }))
	vm.Set("el", ctx.Wrap(el, func() goja.DynamicObject { return newElementBinding(ctx, el) }))
	vm.Set("other", ctx.Wrap(other, func() goja.DynamicObject { return newOtherBinding(ctx, other) }))
	fb := &fakeNode{"fb"}
	vm.Set("fb", ctx.Wrap(fb, func() goja.DynamicObject { return newFooBarBinding(ctx, fb) }))

	said(t, vm, &doc.log, []saidRow{
		// An object of the interface, or of one that inherits from it.
		{"d.take(node)", "take(node)"},
		{"d.take(el)", "take(el)"},
		// Anything else is refused, and the engine is not called.
		{"d.take(other)", "TypeError"},
		{"d.take({})", "TypeError"},
		{"d.take(5)", "TypeError"},
		{"d.take('node')", "TypeError"},
		{"d.take(null)", "TypeError"},
		{"d.take(undefined)", "TypeError"},
		{"d.narrow(el)", "narrow(el)"},
		{"d.narrow(node)", "TypeError"},
		{"d.odd(fb)", "odd(fb)"},
		{"d.odd(node)", "TypeError"},
		{"d.take(fb)", "TypeError"},
		{"new Doc(el)", "new Doc(*gen.fakeNode:&{el})"},
		{"new Doc(other)", "TypeError"},
		{"new Doc({})", "TypeError"},

		// Null is null where the type is nullable, and only there.
		{"d.maybe(null)", "maybe(nil)"},
		{"d.maybe(undefined)", "maybe(nil)"},
		{"d.maybe(node)", "maybe(node)"},
		{"d.maybe(other)", "TypeError"},
		{"d.maybe({})", "TypeError"},
		// An optional argument that is not given is not converted.
		{"d.opt()", "opt(nil)"},
		{"d.opt(undefined)", "opt(nil)"},
		{"d.opt(el)", "opt(el)"},
		{"d.opt(null)", "TypeError"},
		{"d.opt(other)", "TypeError"},
		{"d.optMaybe()", "optMaybe(nil)"},
		{"d.optMaybe(null)", "optMaybe(nil)"},
		{"d.optMaybe(node)", "optMaybe(node)"},
		{"d.optMaybe(other)", "TypeError"},

		// Inside a sequence, a record and the rest of the arguments.
		{"d.each([node, el])", "each([node el])"},
		{"d.each([])", "each([])"},
		{"d.each([node, other])", "TypeError"},
		{"d.each([node, null])", "TypeError"},
		{"d.named({ a: el })", "named(a=el)"},
		{"d.named({ a: other })", "TypeError"},
		{"d.rest(node, el)", "rest([node el])"},
		{"d.rest()", "rest([])"},
		{"d.rest(node, other)", "TypeError"},

		// What is assigned to an attribute.
		{"d.current = el", "current=el"},
		{"d.current = other", "TypeError"},
		{"d.current = null", "TypeError"},
		{"d.last = null", "last=nil"},
		{"d.last = node", "last=node"},
		{"d.last = other", "TypeError"},
		{"d.last = 5", "TypeError"},
	})
}
`

func TestCATH152_InterfaceArgumentsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath152IDL, cath152Runner)
}
