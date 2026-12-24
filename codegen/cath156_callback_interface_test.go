package codegen_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/jsbinding"
)

// CATH-156: a callback interface with one operation is a Go interface with
// that operation as its method, under the interface's own name, and an
// argument of one takes any object: one that can be called is called, and of
// any other the property named as the operation is is read and called at each
// call. It was a Go func type (ListenerFunc) that goja converted to: an object
// with the method was a nil func, as 5 was, so the usual way of passing a
// listener registered nothing; and a func cannot be compared, so the engine
// could not find a listener it had been given.

const cath156IDL = `
[Exposed=Window] interface Node {};

callback interface Listener { undefined handleEvent(DOMString what); };
callback interface Filter { unsigned short acceptNode(long n); };
callback interface Quiet { [RaisesException] undefined run(DOMString a); };
callback interface Counter { [RaisesException] long count(DOMString a); };
callback interface Spread { undefined many(DOMString first, any... rest); };
callback Done = undefined (DOMString what);
typedef Listener? MaybeListener;
dictionary Hooks { Listener listener; };

[Exposed=Window] interface Doc {
  undefined listen(Listener l);
  undefined add(Listener? l);
  boolean has(Listener l);
  undefined remove(MaybeListener l);
  long size();
  undefined addAll(sequence<Listener> ls);
  undefined addHooks(Hooks h);
  boolean same(Listener a, Filter b);
  boolean sameAsFunction(Listener a, Done b);
  DOMString either((Listener or DOMString) x);
  DOMString run();

  attribute Listener? onlisten;
  Listener? last();
  sequence<Listener> all();
  Hooks hooks();

  long accept(Filter f);
  DOMString counted(Counter c);
  DOMString quiet(Quiet q);
  undefined many(Spread s);
};
`

func TestCATH156_ACallbackInterfaceIsAnInterface(t *testing.T) {
	src := generateAndBuild(t, mustIR(t, cath156IDL))
	wantSource(t, normalizeSpaces(src),
		// Layer 1: an interface under its own name, its one method the
		// operation, with the arguments' names.
		normalizeSpaces("type Listener interface {\n\tHandleEvent(What string)\n}\n"),
		normalizeSpaces("type Filter interface {\n\tAcceptNode(N int32) uint16\n}\n"),
		normalizeSpaces("type Quiet interface {\n\tRun(A string) error\n}\n"),
		normalizeSpaces("type Counter interface {\n\tCount(A string) (int32, error)\n}\n"),
		normalizeSpaces("type Spread interface {\n\tMany(First string, Rest ...any)\n}\n"),
		"type MaybeListener = Listener\n",
		"Listen(L Listener)\n",
		"OnlistenAttr() Listener\n",
		"Listener *Listener `json:\"listener,omitempty\"`\n",
		// The bindings: a type for each that calls a script's object.
		normalizeSpaces(`type listenerCallback struct{ rt.Callback }

func (f *listenerCallback) HandleEvent(a0 string) {
	f.Invoke(f.Ctx().VM().ToValue(a0))
}`),
		normalizeSpaces(`func (f *filterCallback) AcceptNode(a0 int32) uint16 {
	return rt.ToInteger[uint16](f.Ctx(), f.Invoke(f.Ctx().VM().ToValue(a0)))
}`),
		normalizeSpaces(`func (f *quietCallback) Run(a0 string) error {
	_, err := f.TryInvoke(f.Ctx().VM().ToValue(a0))
	return err
}`),
		normalizeSpaces(`func (f *counterCallback) Count(a0 string) (int32, error) {
	return rt.TryCallAs(&f.Callback, rt.ToInteger[int32], f.Ctx().VM().ToValue(a0))
}`),
		normalizeSpaces(`func (f *spreadCallback) Many(a0 string, a1 ...any) {
	args := []goja.Value{f.Ctx().VM().ToValue(a0)}
	for _, a := range a1 {
		args = append(args, f.Ctx().WrapAny(a))
	}
	f.Invoke(args...)
}`),
		// The conversion names the interface, the type that is one, and the
		// operation as a script names it.
		`b.impl.Listen(rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent")(b.ctx, call.Argument(0)))`,
		`b.impl.Add(rt.Nilable(rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent"))(b.ctx, call.Argument(0)))`,
		`b.impl.Remove(rt.Nilable(rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent"))(b.ctx, call.Argument(0)))`,
		`b.impl.AddAll(rt.Sequence(rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent"))(b.ctx, call.Argument(0)))`,
		`b.impl.SetOnlistenAttr(rt.Nilable(rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent"))(b.ctx, val))`,
		`d.Listener = rt.Member(c, obj, "listener", rt.ToCallbackInterface[Listener, listenerCallback]("handleEvent"))`,
		`b.impl.Accept(rt.ToCallbackInterface[Filter, filterCallback]("acceptNode")(b.ctx, call.Argument(0)))`,
	)
	// None is a func, none has a name made up from its own, and none is left
	// for goja to convert by its Go type.
	wantCounts(t, src, map[string]int{
		"type Listener func": 0, "ListenerFunc": 0, "FilterFunc": 0,
		"rt.Coerce[Listener]": 0, "rt.Coerce[Filter]": 0,
	})
}

const cath156Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct {
	listeners map[Listener]bool
	order     []Listener
	onlisten  Listener
}

func (d *fakeDoc) Listen(l Listener) { l.HandleEvent("heard") }

// A listener is a key: the engine keeps each once, and finds it. None is nil.
func (d *fakeDoc) Add(l Listener) {
	if l != nil && !d.listeners[l] {
		d.listeners[l] = true
		d.order = append(d.order, l)
	}
}
func (d *fakeDoc) Has(l Listener) bool { return d.listeners[l] }
func (d *fakeDoc) Remove(l MaybeListener) {
	delete(d.listeners, l)
	for i, known := range d.order {
		if known == l {
			d.order = append(d.order[:i:i], d.order[i+1:]...)
			return
		}
	}
}
func (d *fakeDoc) Size() int32 { return int32(len(d.order)) }
func (d *fakeDoc) AddAll(ls []Listener) {
	for _, l := range ls {
		d.Add(l)
	}
}
func (d *fakeDoc) AddHooks(h Hooks) {
	if h.Listener != nil {
		d.Add(*h.Listener)
	}
}
func (d *fakeDoc) Same(a Listener, b Filter) bool         { return any(a) == any(b) }
func (d *fakeDoc) SameAsFunction(a Listener, b Done) bool { return any(a) == any(b) }
func (d *fakeDoc) Either(x any) string {
	switch x := x.(type) {
	case Listener:
		x.HandleEvent("either")
		return fmt.Sprint("a listener, known: ", d.listeners[x])
	case string:
		return "the string " + x
	}
	return fmt.Sprintf("%T", x)
}
func (d *fakeDoc) Run() string {
	for i, l := range d.order {
		l.HandleEvent(fmt.Sprint(i))
	}
	return fmt.Sprint(len(d.order))
}

func (d *fakeDoc) OnlistenAttr() Listener     { return d.onlisten }
func (d *fakeDoc) SetOnlistenAttr(l Listener) { d.onlisten = l }
func (d *fakeDoc) Last() Listener {
	if len(d.order) == 0 {
		return nil
	}
	return d.order[len(d.order)-1]
}
func (d *fakeDoc) All() []Listener { return d.order }
func (d *fakeDoc) Hooks() Hooks {
	if last := d.Last(); last != nil {
		return Hooks{Listener: &last}
	}
	return Hooks{}
}

func (d *fakeDoc) Accept(f Filter) int32 { return int32(f.AcceptNode(7)) }
func (d *fakeDoc) Counted(c Counter) string {
	n, err := c.Count("a")
	return fmt.Sprintf("%d:%v", n, err != nil)
}
func (d *fakeDoc) Quiet(q Quiet) string {
	if err := q.Run("a"); err != nil {
		return "error"
	}
	return "ok"
}
func (d *fakeDoc) Many(s Spread) { s.Many("f", int32(1), "two") }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{listeners: map[Listener]bool{}}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	if _, err := vm.RunString("var said = []; var o = { handleEvent(w) { said.push('o' + w + (this === o)) } }; function f(w) { 'use strict'; said.push('f' + w + (this === undefined)) }"); err != nil {
		t.Fatal(err)
	}

	for _, js := range []string{
		// The ticket's table: a function is called, and so is the method of
		// an object that has it.
		"(function () { said = []; doc.listen(function (w) { said.push(w) }); return said.join() === 'heard' })()",
		"(function () { said = []; doc.listen({ handleEvent: function (w) { said.push('its ' + w) } }); return said.join() === 'its heard' })()",

		// 1. Any object is taken, and nothing of it is read until it is
		// called; null and undefined are no listener where the type says so.
		"doc.has({}) === false && doc.has([]) === false && doc.has(doc) === false",
		"(function () { var read = 0; var had = doc.has({ get handleEvent() { read++ } }); return had === false && read === 0 })()",
		"(function () { doc.add(null); doc.add(undefined); doc.remove(null); doc.remove(undefined); return doc.size() === 0 })()",

		// 2. An object that can be called is called with no this value,
		// whatever method it has.
		"(function () { said = []; var fn = function (w) { 'use strict'; said.push(w + ':' + (this === undefined)) }; fn.handleEvent = function () { said.push('its method') }; doc.listen(fn); return said.join() === 'heard:true' })()",

		// 3. Of any other the method is read at each call and called on the
		// object: one replaced between two calls is the one called.
		"(function () { said = []; var l = { handleEvent(w) { said.push(w + ':' + (this === l)) } }; doc.listen(l); return said.join() === 'heard:true' })()",
		"(function () { said = []; var l = { handleEvent(w) { said.push('first' + w) } }; doc.add(l); doc.run(); l.handleEvent = function (w) { said.push('second' + w) }; doc.run(); doc.remove(l); return said.join() === 'first0,second0' })()",
		"(function () { var read = 0; var l = { get handleEvent() { read++; return function () {} } }; doc.add(l); doc.run(); doc.run(); doc.remove(l); return read === 2 })()",
		"(function () { said = []; var l = {}; doc.add(l); l.handleEvent = function (w) { said.push('late' + w) }; doc.run(); doc.remove(l); return said.join() === 'late0' })()",
		"(function () { try { doc.listen({ handleEvent() { throw new RangeError('boom') } }) } catch (e) { return e instanceof RangeError && e.message === 'boom' } return false })()",
		"(function () { try { doc.listen({ get handleEvent() { throw new RangeError('read') } }) } catch (e) { return e instanceof RangeError && e.message === 'read' } return false })()",

		// 4. Arguments, the result and what is thrown are a callback
		// function's.
		"doc.accept({ acceptNode(n) { return n * 2 } }) === 14",
		"doc.accept(function (n) { return n + 1 }) === 8",
		"doc.accept({ acceptNode() { return '65537' } }) === 1",
		"doc.counted({ count() { return '7' } }) === '7:false'",
		"doc.counted({ count() { throw 5 } }) === '0:true'",
		"doc.counted({ count() { return Symbol() } }) === '0:true'",
		"doc.counted({}) === '0:true'",
		"doc.counted({ get count() { throw 5 } }) === '0:true'",
		"doc.quiet({ run() {} }) === 'ok'",
		"doc.quiet({ run() { throw new RangeError('boom') } }) === 'error'",
		"doc.quiet({ run: 5 }) === 'error'",
		"(function () { var got; doc.many({ many() { got = Array.prototype.join.call(arguments) + ':' + arguments.length } }); return got === 'f,1,two:3' })()",

		// 5. The same object is the same listener, however often it is
		// given, and in a sequence and as a member of a dictionary too.
		"(function () { doc.add(o); doc.add(o); return doc.size() === 1 })()",
		"doc.has(o) === true",
		"doc.has({ handleEvent: o.handleEvent }) === false",
		"(function () { doc.addAll([o, f, o]); return doc.size() === 2 })()",
		"(function () { doc.addHooks({listener: f}); doc.addHooks({listener: o}); doc.addHooks({}); return doc.size() === 2 })()",
		"(function () { said = []; doc.run(); return said.join() === 'o0true,f1true' })()",
		// The same object as two callback interfaces, or as one and a
		// callback function, is a value of each.
		"doc.same(o, o) === false",
		"doc.sameAsFunction(f, f) === false",
		// As a member of a union an object is the listener, the same one.
		"(function () { said = []; return doc.either(o) === 'a listener, known: true' && said.join() === 'oeithertrue' })()",
		"doc.either({ handleEvent() {} }) === 'a listener, known: false'",
		"doc.either('o') === 'the string o' && doc.either(5) === 'the string 5'",
		// A listener the engine returns is the object it was given.
		"doc.last() === f",
		"doc.all().length === 2 && doc.all()[0] === o && doc.all()[1] === f",
		"doc.hooks().listener === f",
		// The engine can let one go.
		"(function () { doc.remove(o); return doc.size() === 1 && doc.has(o) === false && doc.has(f) === true })()",
		"(function () { doc.remove(f); return doc.size() === 0 && doc.last() === null && !('listener' in doc.hooks()) })()",
		"doc.onlisten === null",
		"(function () { doc.onlisten = o; return doc.onlisten === o })()",
		"(function () { var plain = {}; doc.onlisten = plain; return doc.onlisten === plain })()",
		"(function () { doc.onlisten = null; return doc.onlisten === null })()",
	} {
		holds(t, vm, js)
	}
	for _, js := range []string{
		// The table's last row, and the rest of what is no object.
		"doc.listen(5)", "doc.listen(null)", "doc.listen(undefined)", "doc.listen('handleEvent')", "doc.listen(true)", "doc.listen(Symbol())",
		"doc.add(5)", "doc.remove('s')", "doc.onlisten = 5", "doc.addHooks({listener: 5})", "doc.addHooks({listener: null})", "doc.addAll([o, 5])", "doc.addAll([null])",
		// An object whose method cannot be called, when it is called.
		"doc.listen({})", "doc.listen([])", "doc.listen({ handleEvent: 5 })", "doc.listen({ handleEvent: {} })", "doc.listen({ HandleEvent() {} })",
		"var gone = { handleEvent() {} }; doc.add(gone); doc.run(); delete gone.handleEvent; try { doc.run() } finally { doc.remove(gone) }",
		"doc.accept({})", "doc.many({ many: null })",
	} {
		throwsTypeError(t, vm, js)
	}
	if n := doc.Size(); n != 0 {
		t.Errorf("the engine was left with %d listeners", n)
	}
}
` + "\n"

func TestCATH156_AnObjectWithTheMethodIsAListenerEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath156IDL, cath156Runner)
}

// The type the bindings have for a callback interface embeds rt.Callback, and
// so has its methods and a field of its name. An operation that would be one
// of those in Go has an underscore after it, in layer 1 and in the bindings
// alike, and a warning says so: without it the type would not compile
// (Callback, Ctx) or its method would call itself (Invoke, TryInvoke).
const cath156RuntimeNamesIDL = `
callback interface A { long invoke(long n); };
callback interface B { [RaisesException] long tryInvoke(long n); };
callback interface C { DOMString ctx(); };
callback interface D { DOMString _callback(); };
[Exposed=Window] interface Doc {
  DOMString all(A a, B b, C c, D d);
};
`

func TestCATH156_AnOperationNamedAsTheRuntimesTypeIs(t *testing.T) {
	_, diags := both(t, cath156RuntimeNamesIDL)
	wantMessages(t, "layer 1", diags["layer 1"],
		`warning: callback interface "A": operation "invoke" is named "Invoke_" in Go — the type the bindings have for it has "Invoke" already (rt.Callback)`,
		`warning: callback interface "B": operation "tryInvoke" is named "TryInvoke_" in Go — the type the bindings have for it has "TryInvoke" already (rt.Callback)`,
		`warning: callback interface "C": operation "ctx" is named "Ctx_" in Go — the type the bindings have for it has "Ctx" already (rt.Callback)`,
		`warning: callback interface "D": operation "callback" is named "Callback_" in Go — the type the bindings have for it has "Callback" already (rt.Callback)`)
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, normalizeSpaces(generateAndBuild(t, mustIR(t, cath156RuntimeNamesIDL))),
		normalizeSpaces("type A interface {\n\tInvoke_(N int32) int32\n}\n"),
		normalizeSpaces("type B interface {\n\tTryInvoke_(N int32) (int32, error)\n}\n"),
		normalizeSpaces("type C interface {\n\tCtx_() string\n}\n"),
		normalizeSpaces("type D interface {\n\tCallback_() string\n}\n"),
		"func (f *aCallback) Invoke_(a0 int32) int32 {",
		"func (f *bCallback) TryInvoke_(a0 int32) (int32, error) {",
		"func (f *cCallback) Ctx_() string {",
		"func (f *dCallback) Callback_() string {",
		// A script names the operation as IDL does.
		`rt.ToCallbackInterface[A, aCallback]("invoke")`,
		`rt.ToCallbackInterface[B, bCallback]("tryInvoke")`,
		`rt.ToCallbackInterface[C, cCallback]("ctx")`,
		`rt.ToCallbackInterface[D, dCallback]("callback")`,
	)
	runGeneratedJS(t, cath156RuntimeNamesIDL, `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct{}

func (*fakeDoc) All(a A, b B, c C, d D) string {
	n, err := b.TryInvoke_(2)
	return fmt.Sprintf("%d %d %v %s %s", a.Invoke_(1), n, err != nil, c.Ctx_(), d.Callback_())
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	holds(t, vm, "doc.all({ invoke(n) { return n + 10 } }, { tryInvoke(n) { return n + 20 } }, { ctx() { return 'c' } }, { callback() { return 'd' } }) === '11 22 false c d'")
	holds(t, vm, "doc.all(function () { return 1 }, { tryInvoke() { throw 5 } }, function () { return 'c' }, function () { return 'd' }) === '1 0 true c d'")
}
`+"\n")
}

// The names that give way are the ones the embedded rt.Callback gives the
// bindings' type: its exported methods, and its own name as the field.
func TestCATH156_TheRuntimesNamesAreTheCallbacksOwn(t *testing.T) {
	typ := reflect.TypeFor[*jsbinding.Callback]()
	want := []string{typ.Elem().Name()}
	for i := range typ.NumMethod() {
		want = append(want, typ.Method(i).Name)
	}
	// A field a struct embedding it would have too, were there one.
	for i := range typ.Elem().NumField() {
		if field := typ.Elem().Field(i); field.IsExported() {
			want = append(want, field.Name)
		}
	}
	slices.Sort(want)
	if got := codegen.CallbackTypeNames(); !slices.Equal(got, want) {
		t.Errorf("the generator takes %v for the names of the bindings' type for a callback, and rt.Callback gives it %v", got, want)
	}
}

// What the engine passes an operation of a callback interface is converted as
// a result of the argument's type is, and what the script returns as an
// argument of the operation's type is: an interface is its binding's object
// and the engine's own again, a DOMException the runtime's, and a buffer an
// object of the type declared (the note on the ticket from CATH-157's review).
const cath156TypesIDL = domExceptionIDL + `
[Exposed=Window] interface Node {};
callback interface Visitor { Node? visit(Node n, DOMException why); };
callback interface Chunks { Uint8Array? handle(ArrayBuffer a, optional DataView d); };
[Exposed=Window] interface Doc {
  DOMString visit(Visitor v);
  DOMString chunks(Chunks c);
};
`

func TestCATH156_WhatACallbackInterfaceIsPassedAndReturns(t *testing.T) {
	wantSource(t, normalizeSpaces(generateAndBuild(t, mustIR(t, cath156TypesIDL))),
		normalizeSpaces("type Visitor interface {\n\tVisit(N Node, Why DOMException) Node\n}\n"),
		normalizeSpaces("type Chunks interface {\n\tHandle(A Buffer, D Buffer) *Buffer\n}\n"),
		normalizeSpaces(`func (f *chunksCallback) Handle(a0 Buffer, a1 Buffer) *Buffer {
	return rt.Nullable(rt.ToBuffer[Buffer]("Uint8Array"))(f.Ctx(), f.Invoke(rt.WrapBufferAs(f.Ctx(), a0, "ArrayBuffer"), rt.WrapBufferAs(f.Ctx(), a1, "DataView")))
}`),
	)
	runGeneratedJS(t, cath156TypesIDL, `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)
`+fakeExceptionSrc+`
type fakeNode struct{}

func (*fakeNode) InterfaceName() string { return "Node" }

type fakeDoc struct{ node *fakeNode }

// Visit says whether the visitor gave back the engine's own node, or none.
func (d *fakeDoc) Visit(v Visitor) string {
	switch got := v.Visit(d.node, &fakeException{"AbortError", "stopped"}); got {
	case nil:
		return "none"
	case Node(d.node):
		return "the node"
	default:
		return fmt.Sprintf("%T", got)
	}
}

func (d *fakeDoc) Chunks(c Chunks) string {
	got := c.Handle(Buffer{Bytes: []byte{1, 2}}, Buffer{Bytes: []byte{3}})
	if got == nil {
		return "none"
	}
	return fmt.Sprint(got.Kind, got.Bytes)
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{node: &fakeNode{}}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	vm.Set("node", ctx.Wrap(doc.node, func() goja.DynamicObject { return newNodeBinding(ctx, doc.node) }))

	for _, js := range []string{
		"(function () { var got; var said = doc.visit({ visit(n, why) { got = [n === node, why instanceof DOMException, why.name, arguments.length].join(); return n } }); return got === 'true,true,AbortError,2' && said === 'the node' })()",
		"doc.visit({ visit() { return null } }) === 'none'",
		"doc.visit(function () {}) === 'none'",
		"(function () { var got; var said = doc.chunks({ handle(a, d) { got = [a instanceof ArrayBuffer, a.byteLength, d instanceof DataView, d.getUint8(0)].join(); return new Uint8Array([8, 9]) } }); return got === 'true,2,true,3' && said === 'Uint8Array[8 9]' })()",
		"doc.chunks({ handle() { return null } }) === 'none'",
	} {
		holds(t, vm, js)
	}
	for _, js := range []string{
		// What is no value of the operation's type is refused, as an
		// argument of it is.
		"doc.visit({ visit() { return {} } })",
		"doc.visit({ visit() { return 5 } })",
		"doc.chunks({ handle() { return 5 } })",
		"doc.chunks({ handle() { return new Uint16Array(1) } })",
		"doc.chunks({ handle(a) { return a } })",
	} {
		throwsTypeError(t, vm, js)
	}
}
`+"\n")
}
