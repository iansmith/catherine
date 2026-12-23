package codegen_test

import "testing"

// CATH-155: a callback function argument takes only a value that can be
// called, calls it with each argument converted as a result of its type is,
// and converts what it returns as an argument of the callback's return type
// is. It was converted by goja to the Go func type: a value that is no
// function reached the engine as a nil func, an interface argument was not its
// wrapper, and the result was whatever goja made of it for the Go type.

const cath155IDL = `
[Exposed=Window] interface Node {};

callback Done = undefined (DOMString what);
callback Pick = long (long a, long b);
callback Ratio = double (Node n);
callback Label = DOMString (Node? n, sequence<long> l);
callback Many = undefined (DOMString first, any... rest);
[LegacyTreatNonObjectAsNull] callback HandlerNonNull = any (DOMString e);
typedef HandlerNonNull? Handler;

[Exposed=Window] interface Doc {
  undefined call(Done d);
  long pick(Pick p);
  double ratio(Ratio r);
  DOMString label(Label l);
  undefined many(Many m);
  undefined maybe(Done? d);
  undefined opt(optional Done d);
  undefined each(sequence<Done> ds);
  undefined later(Done d);
  undefined run();
  attribute Handler onthing;
  DOMString fire();
};
`

// Each callback function type has a method that makes it call a function,
// and the conversion to the type is the runtime's, wherever a value of it is.
func TestCATH155_ACallbackFunctionHasAConversion(t *testing.T) {
	src, diag := bindingsOf(t, cath155IDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, normalizeSpaces(src),
		normalizeSpaces(`func (f *Done) FromJS(c *rt.Ctx, fn goja.Callable) {
			*f = func(a0 string) {
				c.Invoke(fn, goja.Undefined(), c.VM().ToValue(a0))
			}
}`),
		// The result is converted as an argument of its type is.
		normalizeSpaces(`func (f *Pick) FromJS(c *rt.Ctx, fn goja.Callable) {
			*f = func(a0 int32, a1 int32) int32 {
				return rt.ToInteger[int32](c, c.Invoke(fn, goja.Undefined(), c.VM().ToValue(a0), c.VM().ToValue(a1)))
			}
}`),
		// Each argument is converted as a result of its type is.
		normalizeSpaces(`func (f *Label) FromJS(c *rt.Ctx, fn goja.Callable) {
			*f = func(a0 Node, a1 []int32) string {
				return rt.ToDOMString[string](c, c.Invoke(fn, goja.Undefined(), rt.WrapAs[Node](c, a0), rt.WrapAs[[]int32](c, a1)))
			}
}`),
		// A variadic argument is as many arguments as it has values.
		normalizeSpaces(`func (f *Many) FromJS(c *rt.Ctx, fn goja.Callable) {
			*f = func(a0 string, a1 ...any) {
				args := []goja.Value{c.VM().ToValue(a0)}
				for _, a := range a1 {
					args = append(args, c.WrapAny(a))
				}
				c.Invoke(fn, goja.Undefined(), args...)
			}
}`),
		// An argument, a nullable one, an optional one, an element.
		`b.impl.Call(rt.ToCallback[Done](b.ctx, call.Argument(0)))`,
		`b.impl.Maybe(rt.Nilable(rt.ToCallback[Done])(b.ctx, call.Argument(0)))`,
		`b.impl.Opt(rt.Optional(b.ctx, call.Argument(0), rt.ToCallback[Done]))`,
		`b.impl.Each(rt.Sequence(rt.ToCallback[Done])(b.ctx, call.Argument(0)))`,
		// One with [LegacyTreatNonObjectAsNull] is null for what is no object.
		`b.impl.SetOnthingAttr(rt.Nilable(rt.ToCallbackOrNull[HandlerNonNull])(b.ctx, val))`,
	)
	// No callback function is converted by its Go type.
	wantCounts(t, src, map[string]int{
		"rt.Coerce[Done]": 0, "rt.Coerce[Pick]": 0, "rt.Coerce[Ratio]": 0, "rt.Coerce[Label]": 0,
		"rt.Coerce[Many]": 0, "rt.Coerce[Handler]": 0, "rt.Coerce[HandlerNonNull]": 0,
	})
	generateAndBuild(t, mustIR(t, cath155IDL))
}

const cath155Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{}

type fakeDoc struct {
	log     []string
	node    Node
	stored  Done
	handler Handler
}

func (d *fakeDoc) say(format string, a ...any) { d.log = append(d.log, fmt.Sprintf(format, a...)) }

func (d *fakeDoc) Call(cb Done) {
	d.say("call nil=%v", cb == nil)
	if cb != nil {
		cb("hi")
	}
}
func (d *fakeDoc) Pick(p Pick) int32     { return p(3, 4) }
func (d *fakeDoc) Ratio(r Ratio) float64 { return r(d.node) }
func (d *fakeDoc) Label(l Label) string  { return l(nil, []int32{1, 2}) }
func (d *fakeDoc) Many(m Many)           { m("f", int32(1), "two", d.node) }
func (d *fakeDoc) Maybe(cb Done) {
	d.say("maybe nil=%v", cb == nil)
	if cb != nil {
		cb("m")
	}
}
func (d *fakeDoc) Opt(cb Done) { d.say("opt nil=%v", cb == nil) }
func (d *fakeDoc) Each(ds []Done) {
	for i, cb := range ds {
		cb(fmt.Sprint(i))
	}
}
func (d *fakeDoc) Later(cb Done) { d.stored = cb }
func (d *fakeDoc) Run()          { d.stored("late") }

func (d *fakeDoc) OnthingAttr() Handler     { return d.handler }
func (d *fakeDoc) SetOnthingAttr(h Handler) { d.handler = h }
func (d *fakeDoc) Fire() string {
	if d.handler == nil {
		return "none"
	}
	r := d.handler("e")
	return fmt.Sprintf("%T:%v", r, r)
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	n := &fakeNode{}
	doc := &fakeDoc{node: n}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	vm.Set("node", ctx.Wrap(n, func() goja.DynamicObject { return newNodeBinding(ctx, n) }))

	for _, js := range []string{
		// The function is called with the argument, and with no this.
		"(function () { var got; doc.call(function (w) { 'use strict'; got = w + ':' + (this === undefined) + ':' + arguments.length }); return got === 'hi:true:1' })()",
		// What it throws reaches the script that called the operation.
		"(function () { try { doc.call(function () { throw new RangeError('boom') }) } catch (e) { return e instanceof RangeError && e.message === 'boom' } return false })()",
		// What it returns is converted as an argument of the return type is.
		"doc.pick(function (a, b) { return a * b }) === 12",
		"doc.pick(function () { return '7' }) === 7",
		"doc.pick(function () { return 'x' }) === 0",
		"doc.pick(function () { return 2.9 }) === 2",
		"doc.pick(function () {}) === 0",
		"doc.ratio(function () { return '1.5' }) === 1.5",
		"doc.label(function () { return 5 }) === '5'",
		"doc.label(function () { return null }) === 'null'",
		"doc.label(function () {}) === 'undefined'",
		// Each argument is what a result of its type is: an interface is the
		// wrapper the object has anywhere else, null is null, a sequence an array.
		"doc.ratio(function (n) { return n === node ? 2.5 : -1 }) === 2.5",
		"doc.label(function (n, l) { return n === null && Array.isArray(l) ? l.join('+') : 'bad' }) === '1+2'",
		"(function () { var got; doc.many(function () { got = arguments.length + ':' + Array.prototype.slice.call(arguments, 0, 3).join() + ':' + (arguments[3] === node) }); return got === '4:f,1,two:true' })()",
		// A nullable one, an optional one, and one in a sequence.
		"(function () { var got; doc.maybe(function (w) { got = w }); return got === 'm' })()",
		"(function () { var got = []; doc.each([function (w) { got.push('a' + w) }, function (w) { got.push('b' + w) }]); return got.join() === 'a0,b1' })()",
		// The engine can call it after the operation has returned.
		"(function () { var got; doc.later(function (w) { got = w }); doc.run(); return got === 'late' })()",
		// A callback with [LegacyTreatNonObjectAsNull]: what is no object is
		// null, and an object that cannot be called is one that does nothing.
		"doc.fire() === 'none'",
		"(function () { doc.onthing = function (e) { return e + '!' }; return doc.fire() === 'string:e!' })()",
		"(function () { doc.onthing = function () { return false }; return doc.fire() === 'bool:false' })()",
		"(function () { doc.onthing = 5; return doc.fire() === 'none' })()",
		"(function () { doc.onthing = function () {}; doc.onthing = 'x'; return doc.fire() === 'none' })()",
		"(function () { doc.onthing = function () {}; doc.onthing = null; return doc.fire() === 'none' })()",
		"(function () { doc.onthing = {}; return doc.fire() === '<nil>:<nil>' })()",
	} {
		holds(t, vm, js)
	}

	// What cannot be called is refused, and the engine is not called.
	doc.log = nil
	for _, js := range []string{
		"doc.call(5)", "doc.call(null)", "doc.call(undefined)", "doc.call({})", "doc.call('f')", "doc.call()",
		"doc.maybe(5)", "doc.maybe({})", "doc.opt(5)", "doc.opt(null)", "doc.each([5])", "doc.each([function () {}, null])",
	} {
		throwsTypeError(t, vm, js)
	}
	if len(doc.log) != 0 {
		t.Errorf("the engine was called for a value that was refused: %v", doc.log)
	}
	// Null and undefined are null where the type is nullable, and an optional
	// argument need not be given.
	for _, js := range []string{"doc.maybe(null)", "doc.maybe(undefined)", "doc.opt()", "doc.opt(undefined)"} {
		holds(t, vm, js+" === undefined")
	}
	if got, want := fmt.Sprint(doc.log), "[maybe nil=true maybe nil=true opt nil=true opt nil=true]"; got != want {
		t.Errorf("the engine was given %s, want %s", got, want)
	}
	// A result that cannot be converted is a TypeError to whoever the
	// engine's call is running for.
	for _, js := range []string{
		"doc.pick(function () { return Symbol() })",
		"doc.ratio(function () { return NaN })",
		"doc.ratio(function () {})",
		"doc.label(function () { return Symbol() })",
	} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

func TestCATH155_CallbackFunctionArgumentsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath155IDL, cath155Runner)
}
