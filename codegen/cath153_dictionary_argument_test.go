package codegen_test

import "testing"

// CATH-153: a dictionary argument is converted member by member, as Web IDL
// converts one: each member read from the object by the name IDL gives it,
// converted as its type is, given its default where it is not there, and
// refused where it is required and not there. The argument was converted by
// reflection on the Go struct, which matched a property to a field by the
// field's Go name: no member a script wrote was read, and every dictionary
// reached the engine as the zero struct.

const cath153IDL = domExceptionIDL + `
enum Mode { "open", "closed" };
[Exposed=Window] interface Node {
  readonly attribute long depth;
  readonly attribute DOMString other;
};

dictionary Inner { long depth = 1; };
dictionary Base {
  DOMString tag = "base";
  required boolean on;
};
dictionary Derived : Base { long extra; };
dictionary Opts {
  required DOMString name;
  [Clamp] octet level = 3;
  Mode mode = "open";
  Node? node;
  sequence<double> nums;
  Inner inner;
  any data;
  DOMString? label = null;
  sequence<long> list = [];
  Inner filled = {};
};
dictionary Words {
  long type;
  boolean default;
  DOMString func = "f";
};
dictionary ErrInit { required DOMException error; };
dictionary Wrap {
  (Inner or long) either = {};
  (sequence<long> or record<DOMString, DOMString>) pairs = {};
};

[Exposed=Window] interface Doc {
  undefined opts(Opts o);
  undefined optOpts(optional Opts o = {});
  undefined optInner(optional Inner i = {});
  undefined maybe(Inner? i);
  undefined derived(Derived d);
  undefined list(sequence<Inner> l);
  undefined rec(record<DOMString, Inner> r);
  undefined words(Words w);
  undefined err(ErrInit e);
  undefined uni((Inner or long) u);
  undefined optUni(optional (Inner or DOMString) u = {});
  undefined wrap(Wrap w);
};
`

// Each dictionary has a function that converts a value to it: the members of
// the dictionary it inherits from first and then its own in the order of
// their names. A dictionary type is converted by it wherever a value of the
// type is.
func TestCATH153_ADictionaryHasAConversion(t *testing.T) {
	src, diag := bindingsOf(t, cath153IDL)
	wantMessages(t, "bindings", diag,
		`warning: interface "DOMException": the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered`)
	wantSource(t, normalizeSpaces(src),
		normalizeSpaces(`func optsFromJS(c *rt.Ctx, v goja.Value) (d Opts) {
			obj := rt.DictionaryObject(c, v, "Opts")
			d.Data = rt.Member(c, obj, "data", rt.Coerce[any])
			d.Filled = rt.MemberOrEmpty(c, obj, "filled", innerFromJS)
			d.Inner = rt.Member(c, obj, "inner", innerFromJS)
			d.Label = rt.MemberOr(c, obj, "label", rt.Nullable(rt.ToDOMString[string]), nil)
			d.Level = rt.MemberOr(c, obj, "level", rt.ToIntegerClamp[uint8], 3)
			d.List = rt.MemberOr(c, obj, "list", rt.Sequence(rt.ToInteger[int32]), []int32{})
			d.Mode = rt.MemberOr(c, obj, "mode", rt.ToEnum[Mode], "open")
			d.Name = rt.RequiredMember(c, obj, "Opts", "name", rt.ToDOMString[string])
			d.Node = rt.Member(c, obj, "node", rt.Nilable(rt.ToInterface[Node]("Node")))
			d.Nums = rt.Member(c, obj, "nums", rt.Sequence(rt.ToFloat[float64]))
			return d
}`),
		// The inherited dictionary's members are read first.
		normalizeSpaces(`func derivedFromJS(c *rt.Ctx, v goja.Value) (d Derived) {
			obj := rt.DictionaryObject(c, v, "Derived")
			d.Base = baseFromJS(c, v)
			d.Extra = rt.Member(c, obj, "extra", rt.ToInteger[int32])
			return d
}`),
		// A member is read by the name IDL gives it, whatever its field is.
		`d.Default = rt.Member(c, obj, "default", rt.Coerce[bool])`,
		`d.Type = rt.Member(c, obj, "type", rt.ToInteger[int32])`,
		// An argument, a nullable one, an element and a record's value.
		`b.impl.Opts(optsFromJS(b.ctx, call.Argument(0)))`,
		`b.impl.Maybe(rt.Nullable(innerFromJS)(b.ctx, call.Argument(0)))`,
		`b.impl.List(rt.Sequence(innerFromJS)(b.ctx, call.Argument(0)))`,
		`b.impl.Rec(rt.Record(rt.ToDOMString[string], innerFromJS)(b.ctx, call.Argument(0)))`,
		// An argument whose default is {} is the dictionary of nothing, its
		// members' defaults with it: converted, given or not.
		`b.impl.OptInner(innerFromJS(b.ctx, call.Argument(0)))`,
		`b.impl.OptOpts(optsFromJS(b.ctx, call.Argument(0)))`,
		// A member of a union is converted as any dictionary is: null and
		// undefined are the dictionary where the union has no nullable type,
		// and so the default {} is.
		normalizeSpaces(`b.impl.Uni(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case goja.IsNull(v) || goja.IsUndefined(v), c.ArgKind(v) == rt.KindObject:
				return innerFromJS(c, v)
			}
			return rt.ToInteger[int32](c, v)
			}(b.ctx, call.Argument(0)))`),
		`d.Error = rt.RequiredMember(c, obj, "ErrInit", "error", rt.ToInterface[DOMException]("DOMException"))`,
		`d.Either = rt.MemberOrEmpty(c, obj, "either", func(c *rt.Ctx, v goja.Value) any {`,
		// The default {} of a union with a record is the record with nothing
		// in it.
		`}, any(map[string]string{}))`,
	)
	// No dictionary is converted by reflection.
	wantCounts(t, src, map[string]int{
		"rt.Coerce[Opts]": 0, "rt.Coerce[Inner]": 0, "rt.Coerce[Derived]": 0, "rt.Coerce[Words]": 0,
		"rt.Optional(b.ctx, call.Argument(0), innerFromJS": 0, "rt.Optional(b.ctx, call.Argument(0), optsFromJS": 0,
		// Nor is one in a union the object's properties, or its default a
		// dictionary no member of which has its default.
		"rt.Coerce[map[string]any]": 0, "map[string]any{}": 0, "Inner{}": 0,
		"rt.OptionalOr(b.ctx, call.Argument(0), func": 0,
	})
	generateAndBuild(t, mustIR(t, cath153IDL))
}

const cath153Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct {
	tag    string
	others int // how often its attribute other was read
}

func (n *fakeNode) DepthAttr() int32 { return 9 }
func (n *fakeNode) OtherAttr() string {
	n.others++
	return "o"
}

// opt is an optional member as the engine has it: "unset" where the script
// gave none and there is no default, and else what show makes of its value.
func opt[T any](p *T, show func(T) string) string {
	if p == nil {
		return "unset"
	}
	return show(*p)
}

func plain[T any](v T) string { return fmt.Sprint(v) }

func inner(i Inner) string { return "{depth=" + opt(i.Depth, plain[int32]) + "}" }

func node(n Node) string {
	if n == nil {
		return "null"
	}
	return n.(*fakeNode).tag
}

func label(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func data(v any) string { return fmt.Sprintf("%T:%v", v, v) }

// union is a value of a union with the dictionary Inner as a member.
func union(v any) string {
	if i, ok := v.(Inner); ok {
		return inner(i)
	}
	return data(v)
}

func opts(o Opts) string {
	return strings.Join([]string{
		"name=" + o.Name,
		"level=" + opt(o.Level, plain[uint8]),
		"mode=" + opt(o.Mode, plain[Mode]),
		"node=" + opt(o.Node, node),
		"nums=" + opt(o.Nums, plain[[]float64]),
		"inner=" + opt(o.Inner, inner),
		"data=" + opt(o.Data, data),
		"label=" + opt(o.Label, label),
		"list=" + opt(o.List, plain[[]int32]),
		"filled=" + opt(o.Filled, inner),
	}, " ")
}

type fakeDoc struct{ log []string }

func (d *fakeDoc) say(format string, a ...any) { d.log = append(d.log, fmt.Sprintf(format, a...)) }

func (d *fakeDoc) Opts(o Opts)     { d.say("%s", opts(o)) }
func (d *fakeDoc) OptOpts(o Opts)  { d.say("%s", opts(o)) }
func (d *fakeDoc) OptInner(i Inner) { d.say("%s", inner(i)) }
func (d *fakeDoc) Maybe(i *Inner) {
	if i == nil {
		d.say("null")
		return
	}
	d.say("%s", inner(*i))
}
func (d *fakeDoc) Derived(v Derived) {
	d.say("tag=%s on=%v extra=%s", opt(v.Tag, plain[string]), v.On, opt(v.Extra, plain[int32]))
}
func (d *fakeDoc) List(l []Inner) {
	each := make([]string, len(l))
	for i, e := range l {
		each[i] = inner(e)
	}
	d.say("[%s]", strings.Join(each, " "))
}
func (d *fakeDoc) Rec(r map[string]Inner) { d.say("a=%s", inner(r["a"])) }
func (d *fakeDoc) Words(w Words) {
	d.say("type=%s default=%s func=%s", opt(w.Type, plain[int32]), opt(w.Default, plain[bool]), opt(w.Func, plain[string]))
}
func (d *fakeDoc) Err(e ErrInit) {
	d.say("%s:%s:%d", e.Error.NameAttr(), e.Error.MessageAttr(), e.Error.CodeAttr())
}
func (d *fakeDoc) Uni(u any)    { d.say("%s", union(u)) }
func (d *fakeDoc) OptUni(u any) { d.say("%s", union(u)) }
func (d *fakeDoc) Wrap(w Wrap) {
	d.say("either=%s pairs=%s", opt(w.Either, union), opt(w.Pairs, data))
}

// rest is what opts says of a dictionary that was given a name and nothing
// else, after the name.
const rest = " level=3 mode=open node=unset nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"

func TestE2E(t *testing.T) {
	vm := goja.New()
	doc := &fakeDoc{}
	ctx := Register(vm, e2eEnv{})
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	n := &fakeNode{tag: "n1"}
	vm.Set("node", ctx.Wrap(n, func() goja.DynamicObject { return newNodeBinding(ctx, n) }))

	said(t, vm, &doc.log, []saidRow{
		// A member is read by its name; one that is not there is its
		// default, or unset where it has none.
		{"doc.opts({ name: 'x' })", "name=x" + rest},
		{"doc.opts({ name: 5 })", "name=5" + rest},
		{"doc.opts({ name: 'x', unknown: 1 })", "name=x" + rest},
		// Each member is converted as an argument of its type is, with its
		// extended attributes.
		{"doc.opts({ name: 'x', level: 300 })", "name=x level=255 mode=open node=unset nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', level: null })", "name=x level=0 mode=open node=unset nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', level: undefined })", "name=x" + rest},
		{"doc.opts({ name: 'x', mode: 'closed' })", "name=x level=3 mode=closed node=unset nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', mode: 'bogus' })", "TypeError"},
		{"doc.opts({ name: 'x', node: node })", "name=x level=3 mode=open node=n1 nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', node: null })", "name=x level=3 mode=open node=null nums=unset inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', node: {} })", "TypeError"},
		{"doc.opts({ name: 'x', nums: [1, '2.5'] })", "name=x level=3 mode=open node=unset nums=[1 2.5] inner=unset data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', nums: [1, NaN] })", "TypeError"},
		{"doc.opts({ name: 'x', nums: 5 })", "TypeError"},
		{"doc.opts({ name: 'x', data: 'd' })", "name=x level=3 mode=open node=unset nums=unset inner=unset data=string:d label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', label: 'l', list: [1.9] })", "name=x level=3 mode=open node=unset nums=unset inner=unset data=unset label=l list=[1] filled={depth=1}"},
		// A member that is a dictionary is converted the same way.
		{"doc.opts({ name: 'x', inner: {} })", "name=x level=3 mode=open node=unset nums=unset inner={depth=1} data=unset label=null list=[] filled={depth=1}"},
		{"doc.opts({ name: 'x', inner: { depth: '4' }, filled: { depth: 9 } })", "name=x level=3 mode=open node=unset nums=unset inner={depth=4} data=unset label=null list=[] filled={depth=9}"},
		{"doc.opts({ name: 'x', inner: 5 })", "TypeError"},

		// A required member that is not there, or is undefined, is refused.
		{"doc.opts({})", "TypeError"},
		{"doc.opts({ name: undefined })", "TypeError"},
		// Null and undefined are the dictionary with nothing given.
		{"doc.opts(null)", "TypeError"},
		{"doc.opts(undefined)", "TypeError"},
		{"doc.optOpts()", "TypeError"},
		{"doc.optOpts({ name: 'y' })", "name=y" + rest},
		{"doc.optInner()", "{depth=1}"},
		{"doc.optInner(undefined)", "{depth=1}"},
		{"doc.optInner(null)", "{depth=1}"},
		{"doc.optInner({})", "{depth=1}"},
		{"doc.optInner({ depth: 7 })", "{depth=7}"},
		// Any object is one a dictionary can be read from.
		{"doc.optInner([])", "{depth=1}"},
		{"doc.optInner(function () {})", "{depth=1}"},
		{"doc.optInner(Object.assign(function () {}, { depth: 2 }))", "{depth=2}"},
		{"doc.optInner(Object.create({ depth: 3 }))", "{depth=3}"},
		// What is no object is refused.
		{"doc.optInner(5)", "TypeError"},
		{"doc.optInner('x')", "TypeError"},
		{"doc.optInner(true)", "TypeError"},
		{"doc.optInner(Symbol())", "TypeError"},
		{"doc.opts(5)", "TypeError"},

		// A nullable dictionary, one in a sequence and one in a record.
		{"doc.maybe(null)", "null"},
		{"doc.maybe(undefined)", "null"},
		{"doc.maybe({})", "{depth=1}"},
		{"doc.maybe(5)", "TypeError"},
		{"doc.list([{ depth: 2 }, {}, null])", "[{depth=2} {depth=1} {depth=1}]"},
		{"doc.list([5])", "TypeError"},
		{"doc.rec({ a: { depth: 3 } })", "a={depth=3}"},
		{"doc.rec({ a: 'x' })", "TypeError"},

		// An inherited dictionary's members are the dictionary's too.
		{"doc.derived({ on: true })", "tag=base on=true extra=unset"},
		{"doc.derived({ on: 0, tag: 't', extra: 2.9 })", "tag=t on=false extra=2"},
		{"doc.derived({ extra: 1 })", "TypeError"},

		// A member is read by the name IDL gives it.
		{"doc.words({ type: 1, default: true })", "type=1 default=true func=f"},
		{"doc.words({ Type: 1, Default: true, Func: 'g' })", "type=unset default=unset func=f"},

		// A member that is an exception a script made (CATH-143).
		{"doc.err({ error: new DOMException('m', 'AbortError') })", "AbortError:m:20"},
		{"doc.err({})", "TypeError"},
		{"doc.err({ error: {} })", "TypeError"},

		// A dictionary that is a member of a union is converted as any is.
		{"doc.uni({ depth: 2 })", "{depth=2}"},
		{"doc.uni({ depth: 2, other: 'x' })", "{depth=2}"},
		{"doc.uni({})", "{depth=1}"},
		{"doc.uni(null)", "{depth=1}"},
		{"doc.uni(undefined)", "{depth=1}"},
		{"doc.uni(7)", "int32:7"},
		{"doc.uni({ depth: {} })", "{depth=0}"},
		// A platform object is an object: the member is read from it by its
		// name, and nothing else of it is.
		{"doc.uni(node)", "{depth=9}"},
		{"doc.optUni()", "{depth=1}"},
		{"doc.optUni(undefined)", "{depth=1}"},
		{"doc.optUni({ depth: 4 })", "{depth=4}"},
		{"doc.optUni('s')", "string:s"},
		{"doc.wrap({})", "either={depth=1} pairs=map[string]string:map[]"},
		{"doc.wrap({ either: 3 })", "either=int32:3 pairs=map[string]string:map[]"},
		{"doc.wrap({ either: { depth: 5 }, pairs: { a: 'b' } })", "either={depth=5} pairs=map[string]string:map[a:b]"},
		{"doc.wrap({ pairs: [1] })", "either={depth=1} pairs=[]int32:[1]"},

		// What a getter throws is thrown to the script.
		{"doc.opts({ get name() { throw new RangeError('no') } })", "threw RangeError: no"},
	})

	// The members are read in the order of their names, an inherited
	// dictionary's before the dictionary's own, and none after one that throws.
	const reads = "(function (call, names, throwsAt) { var seen = [], o = {}; names.forEach(function (k) { Object.defineProperty(o, k, { get: function () { seen.push(k); if (k === throwsAt) throw new RangeError(k); return k === 'on' ? true : k === 'name' ? 'x' : undefined } }) }); try { call(o) } catch (e) {} return seen.join(',') })"
	holds(t, vm, reads+"(function (o) { doc.opts(o) }, ['name', 'level', 'mode', 'node', 'nums', 'inner', 'data', 'label', 'list', 'filled']) === 'data,filled,inner,label,level,list,mode,name,node,nums'")
	holds(t, vm, reads+"(function (o) { doc.derived(o) }, ['extra', 'tag', 'on']) === 'on,tag,extra'")
	holds(t, vm, reads+"(function (o) { doc.opts(o) }, ['name', 'level', 'mode', 'node', 'nums', 'inner', 'data', 'label', 'list', 'filled'], 'level') === 'data,filled,inner,label,level'")
	if n.others != 0 {
		t.Errorf("an attribute the dictionary has no member for was read %d times", n.others)
	}
	// The engine is not called for a dictionary that is refused.
	doc.log = nil
	throwsTypeError(t, vm, "doc.opts({ name: 'x', mode: 'bogus' })")
	if len(doc.log) != 0 {
		t.Errorf("the engine was called for a dictionary that was refused: %v", doc.log)
	}
}
` + "\n"

func TestCATH153_DictionaryArgumentsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath153IDL, cath153Runner)
}
