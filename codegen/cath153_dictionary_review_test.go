package codegen_test

import (
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-153, from the review of PR #165.

const cath153ReviewIDL = `
dictionary Inner { long depth = 1; DOMString name; };
dictionary Req { required DOMString id; Inner inner; };

// Names the conversion's own name was in the way of.
dictionary FromJS { long a = 1; };
dictionary D2 : FromJS { long b = 2; };
dictionary BadParent { long fromJS = 5; long p = 1; };
dictionary GoodChild : BadParent { long q = 2; };
dictionary None {};
dictionary NoneOfItsOwn : Inner {};

dictionary Defaults {
  record<DOMString, DOMString> names = {};
  (Inner or long) count = 5;
};

// One that can hold another of itself.
dictionary Cond { Cond not; sequence<Cond> anyOf; DOMString url; };

// With a callback function (CATH-155): what one returns, what one is given,
// and one that is a member.
callback Make = Inner ();
callback Seen = undefined (Inner i);
dictionary Hooks { Seen seen; long n = 1; };

[Exposed=Window] interface Doc {
  Inner give();
  Inner? keep();
  Req giveReq();
  DOMString take(optional Inner i = {});
  DOMString takeReq(Req r);
  DOMString d2(optional D2 d = {});
  DOMString goodChild(optional GoodChild g = {});
  DOMString none(None n, NoneOfItsOwn o);
  DOMString defaults(optional Defaults d = {});
  DOMString either(optional (Inner or long) u = 5);
  DOMString made(Make m);
  long cond(Cond c);
  undefined hooks(optional Hooks h = {});
};
`

// A dictionary's conversion is a function of the package and no method of
// the struct: a struct with a method is an object with it to a script the
// struct reaches, and a field could not have the method's name.
func TestCATH153_ADictionarysConversionIsNoMethodOfItsStruct(t *testing.T) {
	src, diag := bindingsOf(t, cath153ReviewIDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, normalizeSpaces(src),
		normalizeSpaces(`func innerFromJS(c *rt.Ctx, v goja.Value) (d Inner) {
			obj := rt.DictionaryObject(c, v, "Inner")
			d.Depth = rt.MemberOr(c, obj, "depth", rt.ToInteger[int32], 1)
			d.Name = rt.Member(c, obj, "name", rt.ToDOMString[string])
			return d
}`),
		// The inherited dictionary's members are read first, by its own
		// conversion.
		normalizeSpaces(`func d2FromJS(c *rt.Ctx, v goja.Value) (d D2) {
			obj := rt.DictionaryObject(c, v, "D2")
			d.FromJS = fromJSFromJS(c, v)
			d.B = rt.MemberOr(c, obj, "b", rt.ToInteger[int32], 2)
			return d
}`),
		`d.FromJS = rt.MemberOr(c, obj, "fromJS", rt.ToInteger[int32], 5)`,
		// One with no member of its own reads none.
		normalizeSpaces(`func noneFromJS(c *rt.Ctx, v goja.Value) (d None) {
			rt.DictionaryObject(c, v, "None")
			return d
}`),
		normalizeSpaces(`func noneOfItsOwnFromJS(c *rt.Ctx, v goja.Value) (d NoneOfItsOwn) {
			rt.DictionaryObject(c, v, "NoneOfItsOwn")
			d.Inner = innerFromJS(c, v)
			return d
}`),
		`b.impl.Take(innerFromJS(b.ctx, call.Argument(0)))`,
		`d.Inner = rt.Member(c, obj, "inner", innerFromJS)`,
		// The default {} of a record is the record with nothing in it, and a
		// default that is not {} is the argument's where none is given.
		`d.Names = rt.MemberOr(c, obj, "names", rt.Record(rt.ToDOMString[string], rt.ToDOMString[string]), map[string]string{})`,
		`}, any(int32(5)))`,
		// A dictionary a callback returns is converted as one anywhere, and a
		// callback that is a member as a callback anywhere.
		`return innerFromJS(c, c.Invoke(fn, goja.Undefined()))`,
		`d.Seen = rt.Member(c, obj, "seen", rt.ToCallback[Seen])`,
	)
	// No struct of a dictionary has a method (a callback function's type has
	// one, CATH-155, which is what the two are).
	wantCounts(t, src, map[string]int{") FromJS(": 2, "func (d *": 0, "rt.ToDictionary": 0, "rt.Coerce[Inner]": 0})
}

const cath153ReviewRunner = `package gen

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dop251/goja"
)

func num(p *int32) string {
	if p == nil {
		return "unset"
	}
	return fmt.Sprint(*p)
}

func str(p *string) string {
	if p == nil {
		return "unset"
	}
	return *p
}

func inner(i Inner) string { return num(i.Depth) + "/" + str(i.Name) }

type fakeDoc struct {
	kept  Inner
	conds int // how often cond reached the engine
}

func (d *fakeDoc) Give() Inner    { return Inner{Depth: new(int32(4)), Name: new("n")} }
func (d *fakeDoc) Keep() *Inner   { return &d.kept }
func (d *fakeDoc) GiveReq() Req   { return Req{Id: "r", Inner: new(d.Give())} }
func (d *fakeDoc) Take(i Inner) string { return inner(i) }
func (d *fakeDoc) TakeReq(r Req) string {
	if r.Inner == nil {
		return r.Id + " unset"
	}
	return r.Id + " " + inner(*r.Inner)
}
func (d *fakeDoc) D2(v D2) string { return num(v.A) + " " + num(v.B) }
func (d *fakeDoc) GoodChild(g GoodChild) string {
	return num(g.FromJS) + " " + num(g.P) + " " + num(g.Q)
}
func (d *fakeDoc) None(n None, o NoneOfItsOwn) string { return inner(o.Inner) }
func (d *fakeDoc) Defaults(v Defaults) string {
	return fmt.Sprintf("%v %T:%v", *v.Names, *v.Count, *v.Count)
}
func (d *fakeDoc) Either(u any) string { return fmt.Sprintf("%T:%v", u, u) }
func (d *fakeDoc) Made(m Make) string  { return inner(m()) }
func (d *fakeDoc) Cond(c Cond) int32 {
	d.conds++
	n := int32(1)
	for c.Not != nil {
		c, n = *c.Not, n+1
	}
	return n
}
func (d *fakeDoc) Hooks(h Hooks) {
	if h.Seen != nil {
		(*h.Seen)(d.Give())
	}
}

func TestE2E(t *testing.T) {
	// A dictionary's struct has no method for a script to find and call.
	for _, typ := range []reflect.Type{
		reflect.TypeFor[*Inner](), reflect.TypeFor[*Req](), reflect.TypeFor[*D2](), reflect.TypeFor[*GoodChild](), reflect.TypeFor[*None](),
	} {
		if n := typ.NumMethod(); n != 0 {
			t.Errorf("%s has %d methods, want none", typ, n)
		}
	}

	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{kept: Inner{Depth: new(int32(2))}}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))

	for _, js := range []string{
		// A dictionary the engine returned is one a script can hand back, and
		// the engine's own is not the script's to write.
		"Object.keys(doc.give()).join() === 'depth,name'",
		"doc.take(doc.give()) === '4/n'",
		"doc.takeReq(doc.giveReq()) === 'r 4/n'",
		"(function () { var k = doc.keep(); k.depth = 99; return doc.take(doc.keep()) === '2/unset' })()",
		"doc.take() === '1/unset'",

		// A dictionary named as the conversion is, one with a member named so,
		// and the dictionaries that inherit from them.
		"doc.d2() === '1 2'",
		"doc.d2({a: 7, b: 8}) === '7 8'",
		"doc.goodChild() === '5 1 2'",
		"doc.goodChild({fromJS: 9, p: 5, q: 6}) === '9 5 6'",
		"doc.none({}, {depth: 3}) === '3/unset'",
		"doc.none(null, undefined) === '1/unset'",

		"doc.defaults() === 'map[] int32:5'",
		"doc.defaults({names: {a: 'b'}, count: {depth: 2}}).indexOf('map[a:b] gen.Inner:') === 0",
		"doc.either() === 'int32:5'",
		"doc.either(7) === 'int32:7'",

		// A dictionary a callback returns, and one a callback that is a
		// member is given.
		"doc.made(function () { return {depth: 6, name: 'x'} }) === '6/x'",
		"doc.made(function () {}) === '1/unset'",
		"(function () { var got; doc.hooks({seen: function (i) { got = i.depth + '/' + i.name }}); return got === '4/n' })()",
		"doc.hooks() === undefined",
	} {
		holds(t, vm, js)
	}
	// A script's object that holds itself has no end as a dictionary that can
	// hold another of itself: a RangeError, and the engine is not called.
	holds(t, vm, "doc.cond({not: {not: {url: 'u'}}}) === 3")
	for _, js := range []string{
		"var c = {}; c.not = c; doc.cond(c)",
		"var c = {}; c.anyOf = [c]; doc.cond(c)",
	} {
		holds(t, vm, "(function () { try { "+js+" } catch (e) { return e instanceof RangeError } return false })()")
	}
	if doc.conds != 1 {
		t.Errorf("the engine was called %d times, want once", doc.conds)
	}
	for _, js := range []string{
		"doc.none(5, {})", "doc.none({}, 5)", "doc.takeReq({})", "doc.d2(5)",
		"doc.made(function () { return 5 })", "doc.hooks({seen: 5})",
	} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

func TestCATH153_ADictionaryGoesOutAndComesBack(t *testing.T) {
	runGeneratedJS(t, cath153ReviewIDL, cath153ReviewRunner)
}

// A dictionary with nothing exposed beside it has its conversion all the
// same, in a file that imports what it uses.
func TestCATH153_ADictionaryWithNoExposedInterfaceCompiles(t *testing.T) {
	generateAndBuild(t, mustIR(t, `dictionary Opts { long depth = 1; DOMString name; }; dictionary More : Opts { required boolean on; };`))
}

// A dictionary whose member's default {} is a dictionary that has it for a
// default {} in turn has no end: IDL allows no such dictionary, and the member
// is left unset where it is not given, with a warning, where the conversion
// would call itself for ever.
func TestCATH153_ADefaultThatHoldsItsOwnDictionary(t *testing.T) {
	const idl = `
dictionary A { B b = {}; long n = 1; };
dictionary B { A a = {}; };
dictionary Self { Self me = {}; };
dictionary Parent { Child kid = {}; };
dictionary Child : Parent {};
dictionary ByUnion { (ByUnion or long) u = {}; };
// One that ends: its default is a dictionary that is not inside itself.
dictionary Outer { A a = {}; };
[Exposed=Window] interface Doc { DOMString a(optional A a = {}); DOMString outer(optional Outer o = {}); };
`
	src, diag := bindingsOf(t, idl)
	unset := func(dict, member string) string {
		return `warning: dictionary "` + dict + `": member "` + member + `": its default {} is a dictionary that has ` + dict + ` for a default in turn, which has no end — the member is unset where it is not given`
	}
	wantMessages(t, "bindings", diag,
		unset("A", "b"), unset("B", "a"), unset("ByUnion", "u"), unset("Parent", "kid"), unset("Self", "me"))
	wantSource(t, src,
		`d.B = rt.Member(c, obj, "b", bFromJS)`,
		`d.A = rt.Member(c, obj, "a", aFromJS)`,
		`d.Me = rt.Member(c, obj, "me", selfFromJS)`,
		`d.A = rt.MemberOrEmpty(c, obj, "a", aFromJS)`,
	)
	runGeneratedJS(t, idl, `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct{}

func (d *fakeDoc) A(a A) string { return fmt.Sprintf("%v %d", a.B == nil, *a.N) }
func (d *fakeDoc) Outer(o Outer) string {
	return fmt.Sprintf("%v %d", o.A.B == nil, *o.A.N)
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	for _, js := range []string{
		"doc.a() === 'true 1'",
		"doc.a({b: {a: {n: 2}}}) === 'false 1'",
		"doc.outer() === 'true 1'",
	} {
		holds(t, vm, js)
	}
}
`+"\n")
}

// Two dictionaries with one name in Go are an error the diagnostics have, and
// the bindings file renders with the first of them's conversion all the same.
func TestCATH153_TwoDictionariesWithOneGoName(t *testing.T) {
	f, diag := codegen.BuildBindings(mustIR(t, `dictionary FooBar { long a; }; dictionary foo_bar { long b; };`), codegen.Options{PackageName: "gen"})
	if len(diag.Errors()) == 0 {
		t.Errorf("no error for two dictionaries named alike:\n%s", diag.Format())
	}
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantCounts(t, string(src), map[string]int{"func fooBarFromJS(": 1})
}

// The default {} is what undefined converts to only where undefined converts
// to the dictionary: not for a nullable dictionary, where it is null, nor for
// a union that has undefined, where it is undefined. Those are given nothing
// (the first with a warning) or a default written out, and are not converted
// from undefined.
func TestCATH153_ADefaultThatUndefinedIsNot(t *testing.T) {
	src, diag := bindingsOf(t, `
dictionary Inner { long depth = 1; };
dictionary Odd { Inner? maybe = {}; (Inner or undefined) orNot = {}; };
[Exposed=Window] interface Doc {
  undefined a(optional Inner? i = {});
  undefined b(optional (Inner or undefined) u = {});
};`)
	wantMessages(t, "bindings", diag,
		`warning: dictionary "Odd": member "maybe": its default is not a value of Inner? the generator can write — the member is unset where it is not given`)
	wantSource(t, src,
		`d.Maybe = rt.Member(c, obj, "maybe", rt.Nullable(innerFromJS))`,
		`d.OrNot = rt.MemberOr(c, obj, "orNot", func(c *rt.Ctx, v goja.Value) any {`,
		`b.impl.A(rt.Optional(b.ctx, call.Argument(0), rt.Nullable(innerFromJS)))`,
		`b.impl.B(rt.OptionalOr(b.ctx, call.Argument(0), func(c *rt.Ctx, v goja.Value) any {`,
	)
	wantCounts(t, src, map[string]int{"rt.MemberOrEmpty(": 0})
}
