package codegen_test

import "testing"

// CATH-140: the elements of a sequence and the values of a record a script
// passes are each converted by the rule of their own IDL type, as CATH-99
// converts a number or a string that is passed by itself. A ByteString
// refuses a character that is no byte. They went by the Go type, which has
// lost the rule: `sequence<[Clamp] octet>` was not clamped, `sequence<double>`
// took NaN, a null in a `sequence<DOMString>` was "", and what is no sequence
// at all was an empty one.

const cath140IDL = `
typedef sequence<[Clamp] octet> Bytes;
typedef [EnforceRange] long Strict;
enum Speed { "fast", "slow" };

[Exposed=Window] interface Node {};

[Exposed=Window] interface Taker {
  constructor(sequence<[Clamp] octet> bytes, optional record<ByteString, [EnforceRange] long> named = {});

  undefined clamped(sequence<[Clamp] octet> a);
  undefined doubles(sequence<double> a);
  undefined loose(sequence<unrestricted double> a);
  undefined strings(sequence<DOMString> a);
  undefined legacy(sequence<[LegacyNullToEmptyString] DOMString> a);
  undefined nested(sequence<sequence<long>> a);
  undefined maybe(sequence<long?> a);
  undefined orNull(sequence<long>? a);
  undefined viaTypedef(Bytes a);
  undefined strict(sequence<Strict> a);
  undefined frozen(FrozenArray<unsigned short> a);
  undefined speeds(sequence<Speed> a);
  undefined nodes(sequence<Node> a);
  undefined anything(sequence<any> a);
  undefined opt(optional sequence<DOMString> a = []);
  undefined rest(sequence<long>... lists);

  undefined counts(record<DOMString, [Clamp] octet> r);
  undefined bag(record<ByteString, sequence<USVString>> r);
  undefined orNoRecord(record<DOMString, long>? r);

  undefined header(ByteString name, USVString value);
  undefined maybeBytes(ByteString? a);

  attribute FrozenArray<[Clamp] octet> levels;
  attribute ByteString method;
};
`

// The conversion of a sequence or a record is built from the conversion of
// what it holds.
func TestCATH140_ConversionIsBuiltFromTheElementType(t *testing.T) {
	_, diags := both(t, cath140IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, bindingSource(t, cath140IDL),
		"b.impl.Clamped(rt.Sequence(rt.ToIntegerClamp[uint8])(b.ctx, call.Argument(0)))",
		"b.impl.Doubles(rt.Sequence(rt.ToFloat[float64])(b.ctx, call.Argument(0)))",
		"b.impl.Loose(rt.Sequence(rt.ToUnrestrictedFloat[float64])(b.ctx, call.Argument(0)))",
		"b.impl.Strings(rt.Sequence(rt.ToDOMString[string])(b.ctx, call.Argument(0)))",
		"b.impl.Legacy(rt.Sequence(rt.ToDOMStringNullEmpty[string])(b.ctx, call.Argument(0)))",
		"b.impl.Nested(rt.Sequence(rt.Sequence(rt.ToInteger[int32]))(b.ctx, call.Argument(0)))",
		"b.impl.Maybe(rt.Sequence(rt.Nullable(rt.ToInteger[int32]))(b.ctx, call.Argument(0)))",
		"b.impl.OrNull(rt.Nilable(rt.Sequence(rt.ToInteger[int32]))(b.ctx, call.Argument(0)))",
		// A typedef's sequence, and a typedef's element.
		"b.impl.ViaTypedef(rt.Sequence(rt.ToIntegerClamp[uint8])(b.ctx, call.Argument(0)))",
		"b.impl.Strict(rt.Sequence(rt.ToIntegerEnforceRange[int32])(b.ctx, call.Argument(0)))",
		"b.impl.Frozen(rt.Sequence(rt.ToInteger[uint16])(b.ctx, call.Argument(0)))",
		// What has no rule of its own yet is converted by its Go type, one
		// element at a time.
		"b.impl.Speeds(rt.Sequence(rt.Coerce[Speed])(b.ctx, call.Argument(0)))",
		`b.impl.Nodes(rt.Sequence(rt.ToInterface[Node]("Node"))(b.ctx, call.Argument(0)))`,
		"b.impl.Anything(rt.Sequence(rt.Coerce[any])(b.ctx, call.Argument(0)))",
		"b.impl.Opt(rt.Optional(b.ctx, call.Argument(0), rt.Sequence(rt.ToDOMString[string])))",
		"b.impl.Rest(rt.ConvertArgs(b.ctx, call.Arguments, 0, rt.Sequence(rt.ToInteger[int32]))...)",
		"b.impl.Counts(rt.Record(rt.ToDOMString[string], rt.ToIntegerClamp[uint8])(b.ctx, call.Argument(0)))",
		"b.impl.Bag(rt.Record(rt.ToByteString[string], rt.Sequence(rt.ToDOMString[string]))(b.ctx, call.Argument(0)))",
		"b.impl.OrNoRecord(rt.Nilable(rt.Record(rt.ToDOMString[string], rt.ToInteger[int32]))(b.ctx, call.Argument(0)))",
		"b.impl.Header(rt.ToByteString[string](b.ctx, call.Argument(0)), rt.ToDOMString[string](b.ctx, call.Argument(1)))",
		"b.impl.MaybeBytes(rt.Nullable(rt.ToByteString[string])(b.ctx, call.Argument(0)))",
		"b.impl.SetLevelsAttr(rt.Sequence(rt.ToIntegerClamp[uint8])(b.ctx, val))",
		"b.impl.SetMethodAttr(rt.ToByteString[string](b.ctx, val))",
		`env.Construct("Taker", []any{rt.Sequence(rt.ToIntegerClamp[uint8])(ctx, call.Argument(0)), rt.Optional(ctx, call.Argument(1), rt.Record(rt.ToByteString[string], rt.ToIntegerEnforceRange[int32]))})`,
	)
}

const cath140Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// fakeTaker writes down each method called on it, with what it was given.
type fakeTaker struct{ log []string }

func (k *fakeTaker) say(format string, a ...any) { k.log = append(k.log, fmt.Sprintf(format, a...)) }

` + cath99At + `
// each is what each of ps points at.
func each[T any](ps []*T) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = at(p)
	}
	return out
}

// isNil says whether a slice or a map that prints as empty is nil.
func isNil(is bool) string {
	if is {
		return "nil"
	}
	return "set"
}

type fakeNode struct{ tag string }

func (k *fakeTaker) Clamped(a []uint8)       { k.say("clamped(%v)", a) }
func (k *fakeTaker) Doubles(a []float64)     { k.say("doubles(%v)", a) }
func (k *fakeTaker) Loose(a []float64)       { k.say("loose(%v)", a) }
func (k *fakeTaker) Strings(a []string)      { k.say("strings(%q)", a) }
func (k *fakeTaker) Legacy(a []string)       { k.say("legacy(%q)", a) }
func (k *fakeTaker) Nested(a [][]int32)      { k.say("nested(%v)", a) }
func (k *fakeTaker) Maybe(a []*int32)        { k.say("maybe(%v)", each(a)) }
func (k *fakeTaker) OrNull(a []int32)        { k.say("orNull(%v,%s)", a, isNil(a == nil)) }
func (k *fakeTaker) ViaTypedef(a Bytes)      { k.say("viaTypedef(%v)", a) }
func (k *fakeTaker) Strict(a []Strict)       { k.say("strict(%v)", a) }
func (k *fakeTaker) Frozen(a []uint16)       { k.say("frozen(%v)", a) }
func (k *fakeTaker) Speeds(a []Speed)        { k.say("speeds(%v)", a) }
func (k *fakeTaker) Anything(a []any) {
	types := make([]string, len(a))
	for i, x := range a {
		types[i] = fmt.Sprintf("%T", x)
	}
	k.say("anything(%v)", types)
}
func (k *fakeTaker) Opt(a []string)          { k.say("opt(%q,%s)", a, isNil(a == nil)) }
func (k *fakeTaker) Rest(lists ...[]int32)   { k.say("rest(%v)", lists) }
func (k *fakeTaker) Nodes(a []Node) {
	tags := make([]string, len(a))
	for i, n := range a {
		tags[i] = "nil"
		if n != nil {
			tags[i] = n.(*fakeNode).tag
		}
	}
	k.say("nodes(%v)", tags)
}

func (k *fakeTaker) Counts(r map[string]uint8)    { k.say("counts(%v)", r) }
func (k *fakeTaker) Bag(r map[string][]string)    { k.say("bag(%q)", r) }
func (k *fakeTaker) OrNoRecord(r map[string]int32) { k.say("orNoRecord(%v,%s)", r, isNil(r == nil)) }

func (k *fakeTaker) Header(name, value string) { k.say("header(%q,%q)", name, value) }
func (k *fakeTaker) MaybeBytes(a *string)      { k.say("maybeBytes(%s)", at(a)) }

func (k *fakeTaker) LevelsAttr() []uint8      { return nil }
func (k *fakeTaker) SetLevelsAttr(v []uint8)  { k.say("levels=%v", v) }
func (k *fakeTaker) MethodAttr() string       { return "" }
func (k *fakeTaker) SetMethodAttr(v string)   { k.say("method=%q", v) }

// takerEnv is an engine that writes down what it is asked to construct, with
// the Go type of each argument it is given.
type takerEnv struct {
	e2eEnv
	taker *fakeTaker
}

func (e takerEnv) Construct(name string, args []any) any {
	said := make([]string, len(args))
	for i, arg := range args {
		said[i] = fmt.Sprintf("%T:%v", arg, arg)
	}
	e.taker.say("new %s(%s)", name, strings.Join(said, ","))
	return e.taker
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	taker := &fakeTaker{}
	ctx := Register(vm, takerEnv{taker: taker})
	vm.Set("k", ctx.Wrap(taker, func() goja.DynamicObject { return newTakerBinding(ctx, taker) }))
	for _, tag := range []string{"a", "b"} {
		n := &fakeNode{tag}
		vm.Set(tag, ctx.Wrap(n, func() goja.DynamicObject { return newNodeBinding(ctx, n) }))
	}

	said(t, vm, &taker.log, []saidRow{
		// Each element is converted by the rule of the element's type.
		{"k.clamped([300, -5, 2.5, '7'])", "clamped([255 0 2 7])"},
		{"k.clamped([])", "clamped([])"},
		{"k.clamped(new Set([1, 999]))", "clamped([1 255])"},
		{"k.doubles([1.5, '2'])", "doubles([1.5 2])"},
		{"k.doubles([NaN])", "TypeError"},
		{"k.doubles([1, Infinity])", "TypeError"},
		{"k.loose([NaN, -Infinity])", "loose([NaN -Inf])"},
		{"k.strings([null, undefined, 5, 's'])", ` + "`strings([\"null\" \"undefined\" \"5\" \"s\"])`" + `},
		{"k.strings([1, , 3])", ` + "`strings([\"1\" \"undefined\" \"3\"])`" + `},
		{"k.strings([Symbol()])", "TypeError"},
		{"k.legacy([null, undefined])", ` + "`legacy([\"\" \"undefined\"])`" + `},
		{"k.nested([[1, 2.9], [], ['3']])", "nested([[1 2] [] [3]])"},
		{"k.nested([[1], 2])", "TypeError"},
		{"k.maybe([1, null, undefined, '4'])", "maybe([1 nil nil 4])"},
		{"k.viaTypedef([256, 1])", "viaTypedef([255 1])"},
		{"k.strict([1, 2])", "strict([1 2])"},
		{"k.strict([1, 2147483648])", "TypeError"},
		{"k.frozen([65537, -1])", "frozen([1 65535])"},
		// What has no rule of its own yet is converted as it was, one
		// element at a time.
		{"k.speeds(['fast', 'slow'])", "speeds([fast slow])"},
		{"k.anything([1, 's', a, null])", "anything([int64 string *gen.fakeNode <nil>])"},

		// What is no object, or has no iterator, is no sequence, and nothing
		// is called.
		{"k.clamped(5)", "TypeError"},
		{"k.clamped('12')", "TypeError"},
		{"k.clamped(null)", "TypeError"},
		{"k.clamped(undefined)", "TypeError"},
		{"k.clamped({})", "TypeError"},
		{"k.clamped({ length: 1, 0: 7 })", "TypeError"},
		{"k.nodes(a)", "TypeError"},
		// An interface's elements are objects of it, and null is not one.
		{"k.nodes([b, a])", "nodes([b a])"},
		{"k.nodes([b, a, null])", "TypeError"},
		// A nullable sequence is nil for null and for undefined, and nothing
		// else that is no sequence.
		{"k.orNull(null)", "orNull([],nil)"},
		{"k.orNull(undefined)", "orNull([],nil)"},
		{"k.orNull([])", "orNull([],set)"},
		{"k.orNull([1])", "orNull([1],set)"},
		{"k.orNull(5)", "TypeError"},
		// An optional one that is not given is not converted.
		{"k.opt()", "opt([],nil)"},
		{"k.opt(undefined)", "opt([],nil)"},
		{"k.opt([null])", ` + "`opt([\"null\"],set)`" + `},
		{"k.opt(null)", "TypeError"},
		// Each value of a variadic argument is a sequence.
		{"k.rest()", "rest([])"},
		{"k.rest([1.9], [], ['2', 3])", "rest([[1] [] [2 3]])"},
		{"k.rest([1], 2)", "TypeError"},

		// Each value of a record is converted by the rule of its type, and
		// each key by the rule of the key's.
		{"k.counts({ a: 300, b: -1, c: '7' })", "counts(map[a:255 b:0 c:7])"},
		{"k.counts({})", "counts(map[])"},
		{"k.counts(5)", "TypeError"},
		{"k.counts(null)", "TypeError"},
		{"k.counts(undefined)", "TypeError"},
		{"k.counts({ a: Symbol() })", "TypeError"},
		{"k.bag({ accept: ['a', null], 'x-\\u00e9': [] })", ` + "`bag(map[\"accept\":[\"a\" \"null\"] \"x-é\":[]])`" + `},
		{"k.bag({ '\\u0100': [] })", "TypeError"},
		{"k.bag({ a: 'no' })", "TypeError"},
		{"k.orNoRecord(null)", "orNoRecord(map[],nil)"},
		{"k.orNoRecord({})", "orNoRecord(map[],set)"},
		{"k.orNoRecord({ n: 1.5 })", "orNoRecord(map[n:1],set)"},

		// A ByteString holds nothing above U+00FF. A USVString holds no
		// surrogate that is not half of a pair.
		{"k.header('content-type', 'text/plain')", ` + "`header(\"content-type\",\"text/plain\")`" + `},
		{"k.header('caf\\u00e9', 'a\\ud800b')", ` + "`header(\"café\",\"a�b\")`" + `},
		{"k.header('\\u0100', 'v')", "TypeError"},
		{"k.header('\\ud83d\\ude00', 'v')", "TypeError"},
		{"k.header(null, 5)", ` + "`header(\"null\",\"5\")`" + `},
		{"k.maybeBytes(null)", "maybeBytes(nil)"},
		{"k.maybeBytes('ok')", "maybeBytes(ok)"},
		{"k.maybeBytes('\\u20ac')", "TypeError"},

		// Assignment converts as an argument does, and a value that is
		// refused is not assigned.
		{"k.levels = [1, 300]", "levels=[1 255]"},
		{"k.levels = 5", "TypeError"},
		{"k.method = 'GET'", ` + "`method=\"GET\"`" + `},
		{"k.method = '\\u2603'", "TypeError"},

		// A constructor's arguments are converted too.
		{"new Taker([1, 300])", "new Taker([]uint8:[1 255],map[string]int32:map[])"},
		{"new Taker([], { a: 1, '\\u00ff': 2 })", "new Taker([]uint8:[],map[string]int32:map[a:1 ÿ:2])"},
		{"new Taker([], { a: 2147483648 })", "TypeError"},
		{"new Taker([], { '\\u0100': 1 })", "TypeError"},
		{"new Taker(7)", "TypeError"},
	})
}
`

func TestCATH140_ElementConversionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath140IDL, cath140Runner)
}

// An interface with an indexed property getter is iterated as an Array is
// (Web IDL, "define the iteration methods"), so an object of one is a
// sequence: a NodeList is a sequence<Node>.
const cath140ListsIDL = `
[Exposed=Window] interface Node {};

[Exposed=Window] interface NodeList {
  getter Node? item(unsigned long index);
  readonly attribute unsigned long length;
  iterable<Node>;
};

[Exposed=Window] interface Names {
  getter DOMString (unsigned long index);
  readonly attribute unsigned long length;
};

[Exposed=Window] interface MoreNames : Names {
  readonly attribute DOMString extra;
};

[Exposed=Window] interface Keeper {
  undefined nodes(sequence<Node> a);
  undefined strings(sequence<DOMString> a);
  attribute FrozenArray<DOMString> kept;

  undefined over(sequence<DOMString> a);
  undefined over(DOMString a);
};
`

func TestCATH140_TheRegistrySaysWhichInterfacesAreIndexed(t *testing.T) {
	src := bindingSource(t, cath140ListsIDL)
	wantSource(t, src,
		`{Name: "NodeList", Indexed: true, `,
		`{Name: "Names", Indexed: true, `,
		// One that inherits the getter has it.
		`{Name: "MoreNames", Parent: "Names", Indexed: true, `,
	)
	wantCounts(t, src, map[string]int{"Indexed: true": 3})
}

const cath140ListsRunner = `package gen

import (
	"fmt"
	"iter"
	"slices"
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{ tag string }

type fakeNodeList struct{ nodes []Node }

func (l *fakeNodeList) Item(i uint32) Node         { return l.nodes[i] }
func (l *fakeNodeList) Index(i uint32) Node        { return l.nodes[i] }
func (l *fakeNodeList) LengthAttr() uint32         { return uint32(len(l.nodes)) }
func (l *fakeNodeList) Values() iter.Seq[Node]     { return slices.Values(l.nodes) }
func (l *fakeNodeList) Keys() iter.Seq[uint32]     { return func(func(uint32) bool) {} }
func (l *fakeNodeList) Entries() iter.Seq2[uint32, Node] { return func(func(uint32, Node) bool) {} }
func (l *fakeNodeList) ForEach(func(Node, uint32)) {}

type fakeNames struct{ names []string }

func (n *fakeNames) Index(i uint32) string { return n.names[i] }
func (n *fakeNames) LengthAttr() uint32    { return uint32(len(n.names)) }
func (n *fakeNames) ExtraAttr() string     { return "extra" }

// fakeMore says which interface it is an object of, so that the context can
// wrap it by the registry.
type fakeMore struct{ fakeNames }

func (*fakeMore) InterfaceName() string { return "MoreNames" }

type fakeKeeper struct{ log []string }

func (k *fakeKeeper) say(format string, a ...any) { k.log = append(k.log, fmt.Sprintf(format, a...)) }

func (k *fakeKeeper) Nodes(a []Node) {
	tags := make([]string, len(a))
	for i, n := range a {
		tags[i] = n.(*fakeNode).tag
	}
	k.say("nodes(%v)", tags)
}
func (k *fakeKeeper) Strings(a []string)        { k.say("strings(%q)", a) }
func (k *fakeKeeper) KeptAttr() []string        { return nil }
func (k *fakeKeeper) SetKeptAttr(v []string)    { k.say("kept=%q", v) }
func (k *fakeKeeper) Over1Sequence(a []string)  { k.say("over(sequence %q)", a) }
func (k *fakeKeeper) Over1String(a string)      { k.say("over(string %q)", a) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	keeper := &fakeKeeper{}
	vm.Set("k", ctx.Wrap(keeper, func() goja.DynamicObject { return newKeeperBinding(ctx, keeper) }))
	a, b := &fakeNode{"a"}, &fakeNode{"b"}
	vm.Set("a", ctx.Wrap(a, func() goja.DynamicObject { return newNodeBinding(ctx, a) }))
	list := &fakeNodeList{nodes: []Node{a, b}}
	vm.Set("list", ctx.Wrap(list, func() goja.DynamicObject { return newNodeListBinding(ctx, list) }))
	names := &fakeNames{names: []string{"x", "y"}}
	vm.Set("names", ctx.Wrap(names, func() goja.DynamicObject { return newNamesBinding(ctx, names) }))
	// One the context wraps itself, by the registry.
	vm.Set("more", ctx.WrapAny(&fakeMore{fakeNames{names: []string{"p"}}}))

	holds(t, vm, "[...list].length === 2 && [...list][0] === a")
	holds(t, vm, "list[Symbol.iterator] === Array.prototype.values")
	holds(t, vm, "[...names].join() === 'x,y'")
	holds(t, vm, "more.extra === 'extra' && [...more].join() === 'p'")
	holds(t, vm, "Object.getOwnPropertySymbols(names).length === 0")
	holds(t, vm, "a[Symbol.iterator] === undefined && k[Symbol.iterator] === undefined")

	said(t, vm, &keeper.log, []saidRow{
		{"k.nodes(list)", "nodes([a b])"},
		{"k.strings(names)", "strings([\"x\" \"y\"])"},
		{"k.strings(more)", "strings([\"p\"])"},
		{"k.kept = names", "kept=[\"x\" \"y\"]"},
		// An object of an interface with no indexed getter is no sequence.
		{"k.nodes(a)", "TypeError"},
		{"k.kept = a", "TypeError"},
		// It is the sequence it is to the choice between overloads too.
		{"k.over(names)", "over(sequence [\"x\" \"y\"])"},
		{"k.over('s')", "over(string \"s\")"},
	})
}
`

func TestCATH140_AnIndexedInterfaceIsASequenceEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath140ListsIDL, cath140ListsRunner)
}
