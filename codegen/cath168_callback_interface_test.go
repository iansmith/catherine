package codegen_test

import "testing"

// CATH-168: a callback function is a Go interface with the method Call, and
// the value the engine is given for a script's function is the same one each
// time, and is that function again when it is given back to a script. It was
// a Go func: two of them cannot be compared, so the engine could not find a
// listener it had been given, and one read back was a new native function.

const cath168IDL = `
[Exposed=Window] interface Node {};

callback Done = undefined (DOMString what);
callback Pick = long (long a, long b);
callback Many = undefined (DOMString first, any... rest);
callback None = undefined ();
[RaisesException] callback Quiet = undefined (DOMString a);
[RaisesException] callback Count = long (DOMString a);
[LegacyTreatNonObjectAsNull] callback HandlerNonNull = any (DOMString e);
typedef HandlerNonNull? Handler;
dictionary Hooks { Done done; };

[Exposed=Window] interface Doc {
  undefined add(Done d);
  boolean has(Done d);
  undefined remove(Done d);
  long size();
  undefined addAll(sequence<Done> ds);
  undefined addHooks(Hooks h);
  boolean same(Done a, Pick b);
  DOMString run();

  attribute Handler onthing;
  attribute Done? ondone;
  Done? last();
  sequence<Done> all();
  Hooks hooks();

  long pick(Pick p);
  DOMString counted(Count c);
  DOMString quiet(Quiet q);
  undefined many(Many m);
  undefined none(None n);
};
`

func TestCATH168_ACallbackFunctionIsAnInterface(t *testing.T) {
	src := generateAndBuild(t, mustIR(t, cath168IDL))
	wantSource(t, normalizeSpaces(src),
		// Layer 1: an interface, its one method named Call, with the
		// arguments' names and what the func type returned.
		normalizeSpaces("type Done interface {\n\tCall(What string)\n}\n"),
		normalizeSpaces("type Pick interface {\n\tCall(A int32, B int32) int32\n}\n"),
		normalizeSpaces("type Many interface {\n\tCall(First string, Rest ...any)\n}\n"),
		normalizeSpaces("type None interface {\n\tCall()\n}\n"),
		normalizeSpaces("type Quiet interface {\n\tCall(A string) error\n}\n"),
		normalizeSpaces("type Count interface {\n\tCall(A string) (int32, error)\n}\n"),
		normalizeSpaces("type HandlerNonNull interface {\n\tCall(E string) any\n}\n"),
		"type Handler = HandlerNonNull\n",
		// The bindings: a type for each that calls a script's function.
		normalizeSpaces(`type doneCallback struct{ rt.Callback }

func (f *doneCallback) Call(a0 string) {
	f.Invoke(f.Ctx().VM().ToValue(a0))
}`),
		normalizeSpaces(`func (f *pickCallback) Call(a0 int32, a1 int32) int32 {
	return rt.ToInteger[int32](f.Ctx(), f.Invoke(f.Ctx().VM().ToValue(a0), f.Ctx().VM().ToValue(a1)))
}`),
		normalizeSpaces(`func (f *manyCallback) Call(a0 string, a1 ...any) {
	args := []goja.Value{f.Ctx().VM().ToValue(a0)}
	for _, a := range a1 {
		args = append(args, f.Ctx().WrapAny(a))
	}
	f.Invoke(args...)
}`),
		normalizeSpaces(`func (f *noneCallback) Call() {
	f.Invoke()
}`),
		normalizeSpaces(`func (f *quietCallback) Call(a0 string) error {
	_, err := f.TryInvoke(f.Ctx().VM().ToValue(a0))
	return err
}`),
		normalizeSpaces(`func (f *countCallback) Call(a0 string) (int32, error) {
	return rt.TryCallAs(&f.Callback, rt.ToInteger[int32], f.Ctx().VM().ToValue(a0))
}`),
		// The conversion names the interface and the type that is one.
		`b.impl.Add(rt.ToCallback[Done, doneCallback](b.ctx, call.Argument(0)))`,
		`b.impl.AddAll(rt.Sequence(rt.ToCallback[Done, doneCallback])(b.ctx, call.Argument(0)))`,
		`b.impl.SetOndoneAttr(rt.Nilable(rt.ToCallback[Done, doneCallback])(b.ctx, val))`,
		`b.impl.SetOnthingAttr(rt.ToCallbackOrNull[HandlerNonNull, handlerNonNullCallback](b.ctx, val))`,
		`d.Done = rt.Member(c, obj, "done", rt.ToCallback[Done, doneCallback])`,
	)
	// No callback function's type has a method of the bindings', and none is
	// a func.
	wantCounts(t, src, map[string]int{") FromJS(": 0, "type Done func": 0, "type Pick func": 0})
}

const cath168Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct {
	listeners map[Done]bool
	order     []Done
	onthing   Handler
	ondone    Done
}

// A callback is a key: the engine keeps each listener once, and finds it.
func (d *fakeDoc) Add(cb Done) {
	if !d.listeners[cb] {
		d.listeners[cb] = true
		d.order = append(d.order, cb)
	}
}
func (d *fakeDoc) Has(cb Done) bool { return d.listeners[cb] }
func (d *fakeDoc) Remove(cb Done) {
	delete(d.listeners, cb)
	for i, l := range d.order {
		if l == cb {
			d.order = append(d.order[:i:i], d.order[i+1:]...)
			return
		}
	}
}
func (d *fakeDoc) Size() int32 { return int32(len(d.order)) }
func (d *fakeDoc) AddAll(cbs []Done) {
	for _, cb := range cbs {
		d.Add(cb)
	}
}
func (d *fakeDoc) AddHooks(h Hooks) {
	if h.Done != nil {
		d.Add(*h.Done)
	}
}
func (d *fakeDoc) Same(a Done, b Pick) bool { return any(a) == any(b) }
func (d *fakeDoc) Run() string {
	for i, l := range d.order {
		l.Call(fmt.Sprint(i))
	}
	return fmt.Sprint(len(d.order))
}

func (d *fakeDoc) OnthingAttr() Handler     { return d.onthing }
func (d *fakeDoc) SetOnthingAttr(h Handler) { d.onthing = h }
func (d *fakeDoc) OndoneAttr() Done         { return d.ondone }
func (d *fakeDoc) SetOndoneAttr(cb Done)    { d.ondone = cb }
func (d *fakeDoc) Last() Done {
	if len(d.order) == 0 {
		return nil
	}
	return d.order[len(d.order)-1]
}
func (d *fakeDoc) All() []Done { return d.order }
func (d *fakeDoc) Hooks() Hooks {
	if last := d.Last(); last != nil {
		return Hooks{Done: &last}
	}
	return Hooks{}
}

func (d *fakeDoc) Pick(p Pick) int32 { return p.Call(3, 4) }
func (d *fakeDoc) Counted(c Count) string {
	n, err := c.Call("a")
	return fmt.Sprintf("%d:%v", n, err != nil)
}
func (d *fakeDoc) Quiet(q Quiet) string {
	if err := q.Call("a"); err != nil {
		return "error"
	}
	return "ok"
}
func (d *fakeDoc) Many(m Many) { m.Call("f", int32(1), "two") }
func (d *fakeDoc) None(n None) { n.Call() }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{listeners: map[Done]bool{}}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	if _, err := vm.RunString("var said = []; function f(w) { said.push('f' + w) } function g(w) { said.push('g' + w) }"); err != nil {
		t.Fatal(err)
	}

	for _, js := range []string{
		// The same function is the same listener, however often it is given.
		"(function () { doc.add(f); doc.add(f); return doc.size() === 1 })()",
		"doc.has(f) === true",
		"doc.has(g) === false",
		"doc.has(function (w) { said.push('f' + w) }) === false",
		"doc.has(f.bind(null)) === false",
		// In a sequence and as a member of a dictionary it is that listener too.
		"(function () { doc.addAll([f, g, f]); return doc.size() === 2 })()",
		"(function () { doc.addHooks({done: g}); doc.addHooks({done: f}); doc.addHooks({}); return doc.size() === 2 })()",
		"(function () { function h() {} doc.addHooks({done: h}); var had = doc.has(h); doc.remove(h); return had && doc.size() === 2 })()",
		// The engine calls each, and can let one go.
		"(function () { doc.run(); return said.join() === 'f0,g1' })()",
		"(function () { doc.remove(f); return doc.size() === 1 && doc.has(f) === false && doc.has(g) === true })()",
		"(function () { said = []; doc.run(); return said.join() === 'g0' })()",
		// The same function as two callbacks is a value of each.
		"doc.same(f, f) === false",

		// A callback the engine returns is the function it was given.
		"doc.last() === g",
		"doc.all().length === 1 && doc.all()[0] === g",
		"doc.hooks().done === g",
		"(function () { doc.remove(g); return doc.last() === null && !('done' in doc.hooks()) })()",
		"doc.ondone === null",
		"(function () { doc.ondone = f; return doc.ondone === f })()",
		"(function () { doc.ondone = null; return doc.ondone === null })()",
		"doc.onthing === null",
		"(function () { doc.onthing = f; return doc.onthing === f })()",
		"(function () { var o = {}; doc.onthing = o; return doc.onthing === o })()",
		"(function () { doc.onthing = 5; return doc.onthing === null })()",

		// It calls the function as before.
		"doc.pick(function (a, b) { return a * b }) === 12",
		"doc.counted(function () { return '7' }) === '7:false'",
		"doc.counted(function () { throw 5 }) === '0:true'",
		"doc.counted(function () { return Symbol() }) === '0:true'",
		"doc.quiet(function () {}) === 'ok'",
		"doc.quiet(function () { throw new RangeError('boom') }) === 'error'",
		"(function () { var got; doc.many(function () { 'use strict'; got = Array.prototype.join.call(arguments) + ':' + (this === undefined) }); return got === 'f,1,two:true' })()",
		"(function () { var got; doc.none(function () { got = arguments.length }); return got === 0 })()",
	} {
		holds(t, vm, js)
	}
	for _, js := range []string{"doc.add(5)", "doc.add({})", "doc.add(null)", "doc.ondone = 5", "doc.addHooks({done: {}})", "doc.addAll([f, 5])"} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

func TestCATH168_TheSameFunctionIsTheSameCallbackEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath168IDL, cath168Runner)
}
