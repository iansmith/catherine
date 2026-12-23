package codegen_test

import "testing"

// CATH-155, from the review of PR #167.

// A callback function has a conversion though nothing is exposed for it to
// be an argument of: the file it is in imports what it uses and no more.
func TestCATH155_ACallbackWithNoExposedInterfaceCompiles(t *testing.T) {
	for name, idl := range map[string]string{
		"alone":             `callback Done = undefined (DOMString what);`,
		"with a dictionary": `callback Done = undefined (DOMString what); dictionary Opts { long depth; };`,
		"exposed elsewhere": `callback Done = undefined (DOMString what); [Exposed=Worker] interface W { undefined f(Done d); };`,
	} {
		t.Run(name, func(t *testing.T) { generateAndBuild(t, mustIR(t, idl)) })
	}
}

const cath155ReviewIDL = `
[LegacyTreatNonObjectAsNull] callback H = any (DOMString e);
[RaisesException] callback Quiet = undefined (DOMString a);
[RaisesException] callback Count = long (DOMString a);
callback Lists = undefined (sequence<long>? l, sequence<long> m);

[Exposed=Window] interface Doc {
  undefined legacyArg(H h);
  undefined legacyNullArg(H? h);
  undefined legacySeq(sequence<H> hs);
  attribute H ony;
  attribute H? onz;
  DOMString fire();
  DOMString quiet(Quiet q);
  DOMString count(Count c);
  undefined lists(Lists l);
};
`

// [LegacyTreatNonObjectAsNull] is a rule of what is assigned to an attribute
// whose type is the callback, nullable, and of nothing else: an argument, an
// element and an attribute that is not nullable take only a function.
func TestCATH155_TheLegacyRuleIsOfANullableAttributeOnly(t *testing.T) {
	src, diag := bindingsOf(t, cath155ReviewIDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, src,
		`b.impl.LegacyArg(rt.ToCallback[H, hCallback](b.ctx, call.Argument(0)))`,
		`b.impl.LegacyNullArg(rt.Nilable(rt.ToCallback[H, hCallback])(b.ctx, call.Argument(0)))`,
		`b.impl.LegacySeq(rt.Sequence(rt.ToCallback[H, hCallback])(b.ctx, call.Argument(0)))`,
		`b.impl.SetOnyAttr(rt.ToCallback[H, hCallback](b.ctx, val))`,
		`b.impl.SetOnzAttr(rt.ToCallbackOrNull[H, hCallback](b.ctx, val))`,
		// A callback whose Go type returns an error has what the function
		// throws, and a result of the wrong type, for it.
		`return rt.TryCallAs(&f.Callback, rt.ToInteger[int32], f.Ctx().VM().ToValue(a0))`,
		"_, err := f.TryInvoke(f.Ctx().VM().ToValue(a0))\n\treturn err",
	)
	wantCounts(t, src, map[string]int{"rt.ToCallbackOrNull[": 1})
}

const cath155ReviewRunner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct {
	calls    int
	ony, onz H
}

func (d *fakeDoc) LegacyArg(h H)     { d.calls++ }
func (d *fakeDoc) LegacyNullArg(h H) { d.calls++ }
func (d *fakeDoc) LegacySeq(hs []H)  { d.calls++ }
func (d *fakeDoc) OnyAttr() H        { return d.ony }
func (d *fakeDoc) SetOnyAttr(h H)    { d.calls++; d.ony = h }
func (d *fakeDoc) OnzAttr() H        { return d.onz }
func (d *fakeDoc) SetOnzAttr(h H)    { d.onz = h }
func (d *fakeDoc) Fire() string {
	if d.onz == nil {
		return "none"
	}
	return fmt.Sprint(d.onz.Call("e"))
}

// What the function throws, and a result that is no value of the callback's
// return type, are the error of a callback whose Go type returns one.
func (d *fakeDoc) Quiet(q Quiet) string {
	if err := q.Call("a"); err != nil {
		return "error"
	}
	return "ok"
}
func (d *fakeDoc) Count(c Count) string {
	n, err := c.Call("a")
	return fmt.Sprintf("%d:%v", n, err != nil)
}
func (d *fakeDoc) Lists(l Lists) { l.Call(nil, nil) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))

	// Only a function is the callback where it is no nullable attribute, and
	// the engine is not called.
	for _, js := range []string{
		"doc.legacyArg(5)", "doc.legacyArg(null)", "doc.legacyArg(undefined)", "doc.legacyArg({})",
		"doc.legacyNullArg(5)", "doc.legacyNullArg({})", "doc.legacyNullArg('f')",
		"doc.legacySeq([function () {}, 5])", "doc.legacySeq([null])", "doc.legacySeq([{}])",
		"doc.ony = 5", "doc.ony = null", "doc.ony = {}",
	} {
		throwsTypeError(t, vm, js)
	}
	if doc.calls != 0 {
		t.Errorf("the engine was called %d times for values that were refused", doc.calls)
	}
	for _, js := range []string{
		"doc.legacyArg(function () {}) === undefined",
		"doc.legacyNullArg(null) === undefined",
		"doc.legacyNullArg(function () {}) === undefined",
		"doc.legacySeq([function () {}]) === undefined",
		"(function () { doc.ony = function () {}; return true })()",
		// The nullable attribute takes anything.
		"(function () { doc.onz = 5; return doc.fire() === 'none' })()",
		"(function () { doc.onz = function (e) { return e + '!' }; return doc.fire() === 'e!' })()",
		"(function () { doc.onz = {}; return doc.fire() === '<nil>' })()",
		"(function () { doc.onz = null; return doc.fire() === 'none' })()",

		"doc.quiet(function () {}) === 'ok'",
		"doc.quiet(function () { throw new RangeError('boom') }) === 'error'",
		"doc.count(function () { return '7' }) === '7:false'",
		"doc.count(function () { throw 5 }) === '0:true'",
		"doc.count(function () { return Symbol() }) === '0:true'",

		// A nullable sequence with nothing in it is null to the function, and
		// one that is not nullable an array of nothing.
		"(function () { var got; doc.lists(function (l, m) { got = (l === null) + ':' + Array.isArray(m) + ':' + m.length }); return got === 'true:true:0' })()",
	} {
		holds(t, vm, js)
	}
	if doc.calls != 5 {
		t.Errorf("the engine was called %d times, want 5", doc.calls)
	}
}
` + "\n"

func TestCATH155_TheLegacyRuleAndACallbacksErrorEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath155ReviewIDL, cath155ReviewRunner)
}
