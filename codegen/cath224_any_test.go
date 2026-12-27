package codegen_test

import "testing"

// CATH-224: a value of type any or object reached the engine as nil, unless it
// was a wrapper, or as goja's copy of it (a Go map, a Go func), so an engine
// that keeps one, as CustomEvent does its detail, could not give it back. Blink
// takes a ScriptValue and a ScriptObject, which are the value itself.

const cath224IDL = `
callback Pick = any (any v);
callback Shape = object ();
typedef any Whatever;
dictionary Init {
  any detail = null;
  any plain;
  object? data = null;
  object thing;
  sequence<any> list;
};
[Exposed=Window] interface Node {};
[Exposed=Window] interface S {
  attribute any held;
  attribute object obj;
  undefined take(any v);
  undefined alias(Whatever v);
  undefined opt(optional any v);
  undefined orNull(optional any v = null);
  undefined takeObject(object v);
  undefined takeObjectOrNull(object? v);
  undefined each(any... v);
  undefined list(sequence<any> v);
  undefined rec(record<DOMString, any> v);
  undefined either((object or DOMString) v);
  undefined init(optional Init init = {}, optional DOMString member = "detail");
  undefined pick(Pick f, any v);
  undefined shape(Shape f);
  static undefined still(any v);
  Node node();
};
[Exposed=Window] interface M { maplike<DOMString, any>; };
`

const cath224Runner = `package gen

import (
	"iter"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeNode struct{}

func (*fakeNode) InterfaceName() string { return "Node" }

var theNode = &fakeNode{}

// fakeS keeps what it is given, and gives it back as held.
type fakeS struct {
	S
	held  any
	given int
}

func (s *fakeS) InterfaceName() string { return "S" }
func (s *fakeS) HeldAttr() any         { return s.held }
func (s *fakeS) SetHeldAttr(v any)     { s.held = v }
func (s *fakeS) ObjAttr() any          { return s.held }
func (s *fakeS) SetObjAttr(v any)      { s.held = v }
func (s *fakeS) Take(v any)            { s.held = v }
func (s *fakeS) Alias(v Whatever)      { s.held = v }
func (s *fakeS) Opt(v *any) {
	if s.held = "not given"; v != nil {
		s.held = *v
	}
}
func (s *fakeS) OrNull(v any) {
	if s.held = v; v == nil {
		s.held = "nil"
	}
}
func (s *fakeS) TakeObject(v any)       { s.held = v }
func (s *fakeS) TakeObjectOrNull(v any) { s.held = v == nil; if v != nil { s.held = v } }
func (s *fakeS) Each(v ...any)          { s.held = v }
func (s *fakeS) List(v []any)           { s.held = v }
func (s *fakeS) Rec(v map[string]any)   { s.held = v }
func (s *fakeS) Either(v any)           { s.held = v }
func (s *fakeS) Pick(f Pick, v any)     { s.held = f.Call(v) }
func (s *fakeS) Shape(f Shape)          { s.held = f.Call() }
func (s *fakeS) Node() Node             { return theNode }
func (s *fakeS) Init(init Init, member string) {
	s.held = "unset"
	switch member {
	case "detail":
		if s.held = "nil"; *init.Detail != nil {
			s.held = *init.Detail
		}
	case "plain":
		if init.Plain != nil {
			s.held = *init.Plain
		}
	case "data":
		s.held = *init.Data
	case "thing":
		if init.Thing != nil {
			s.held = *init.Thing
		}
	case "list":
		s.held = *init.List
	}
}

type fakeM struct {
	M
	key string
	val any
}

func (m *fakeM) InterfaceName() string  { return "M" }
func (m *fakeM) Set(k string, v any)    { m.key, m.val = k, v }
func (m *fakeM) Get(string) any         { return m.val }
func (m *fakeM) Entries() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) { yield(m.key, m.val) }
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	s := &fakeS{}
	vm.Set("s", jsbinding.WrapAs[S](ctx, s))
	vm.Set("m", jsbinding.WrapAs[M](ctx, &fakeM{}))
	vm.Set("engineHas", func(what string) bool {
		if what == "node" {
			v, ok := s.held.(goja.Value)
			return ok && ctx.Unwrap(v) == any(theNode)
		}
		_, ok := s.held.(goja.Value)
		return ok
	})
	if _, err := vm.RunString(` + "`" + `
		var node = s.node(), symbol = Symbol('y');
		var values = [{a: 1}, [1], function () {}, new Date(0), /x/, symbol, node, new Proxy({}, {}), 5, -0, NaN, 'str', '\ud800', true, null, undefined, 10n];
		var objects = values.filter(function (v) { return v !== null && (typeof v === 'object' || typeof v === 'function') });
		function show(v) { return typeof v === 'symbol' ? 'a symbol' : v === node ? 'node' : Object.prototype.toString.call(v) + typeof v }
		// same is the values that do not come back from through as they are.
		function same(of, through) { return of.filter(function (v) { return !Object.is(through(v), v) || !engineHas('') }).map(show).join() }
		function thrown(f) { try { f(); return 'nothing' } catch (e) { return e.name } }
	` + "`" + `); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ js, want string }{
		{"same(values, function (v) { s.take(v); return s.held })", ""},
		{"same(values, function (v) { s.alias(v); return s.held })", ""},
		{"same(values, function (v) { s.held = v; return s.held })", ""},
		{"same(values, function (v) { s.pick(function (x) { return x }, v); return s.held })", ""},
		// Undefined is an argument that is not given, and any other value is.
		{"same(values.filter(function (v) { return v !== undefined }), function (v) { s.opt(v); return s.held })", ""},
		{"s.opt(); var a = s.held; s.opt(undefined); [a, s.held].join()", "not given,not given"},
		{"same(values.filter(function (v) { return v !== undefined }), function (v) { s.orNull(v); return s.held })", ""},
		{"s.orNull(); var a = s.held; s.orNull(undefined); [a === null, s.held === null].join()", "true,true"},
		// Inside another value.
		{"s.each.apply(s, values); [s.held.length, values.every(function (v, i) { return Object.is(s.held[i], v) })].join()", "17,true"},
		{"s.list(values); [s.held.length, values.every(function (v, i) { return Object.is(s.held[i], v) })].join()", "17,true"},
		{"s.rec({a: node, b: objects[0]}); [s.held.a === node, s.held.b === objects[0]].join()", "true,true"},
		{"objects.every(function (v) { m.set('k', v); return m.get('k') === v })", "true"},
		{"same(objects, function (v) { s.init({detail: v}); return s.held })", ""},
		{"same(objects, function (v) { s.init({plain: v}, 'plain'); return s.held })", ""},
		{"s.init({}); var a = s.held; s.init({detail: null}); [a === null, s.held === null].join()", "true,true"},
		{"s.init({}, 'plain'); s.held", "unset"},
		{"s.init({list: objects}, 'list'); objects.every(function (v, i) { return s.held[i] === v })", "true"},
		// The engine asks for the object behind a wrapper itself.
		{"s.take(node); engineHas('node')", "true"},
		// An object, and nothing else.
		{"same(objects, function (v) { s.takeObject(v); return s.held })", ""},
		{"same(objects, function (v) { s.obj = v; return s.obj })", ""},
		{"same(objects, function (v) { s.either(v); return s.held })", ""},
		{"s.either('x'); s.held", "x"},
		{"same(objects, function (v) { s.shape(function () { return v }); return s.held })", ""},
		{"same(objects, function (v) { s.init({thing: v}, 'thing'); return s.held })", ""},
		{"[5, 'str', true, symbol, null, undefined].map(function (v) { return thrown(function () { s.takeObject(v) }) }).join()", "TypeError,TypeError,TypeError,TypeError,TypeError,TypeError"},
		{"[thrown(function () { s.obj = 5 }), thrown(function () { s.shape(function () { return 5 }) }), thrown(function () { s.init({thing: null}) })].join()", "TypeError,TypeError,TypeError"},
		{"same(objects, function (v) { s.takeObjectOrNull(v); return s.held })", ""},
		{"s.takeObjectOrNull(null); var a = s.held; s.takeObjectOrNull(undefined); [a, s.held, thrown(function () { s.takeObjectOrNull(5) })].join()", "true,true,TypeError"},
		{"s.init({}, 'data'); var a = s.held; s.init({data: objects[0]}, 'data'); [a === null, s.held === objects[0]].join()", "true,true"},
	} {
		v, err := vm.RunString(row.js)
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
		} else if v.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, v, row.want)
		}
	}
}
`

func TestCATH224_AnyIsTheScriptsValue(t *testing.T) {
	runGeneratedJS(t, cath224IDL, cath224Runner)
}

// A default of any but null has no Go expression: it is reported, not dropped
// in silence.
func TestCATH224_AnyDefaultReported(t *testing.T) {
	_, diags := both(t, `[Exposed=Window] interface S { undefined f(optional any a = 5, optional any b = null); };`)
	wantMessages(t, "layer 1", diags["layer 1"],
		`warning: "S" argument "a": its default is not a value of any the generator can write — the argument is given none`)
}
