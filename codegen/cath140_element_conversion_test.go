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
		"b.impl.Nodes(rt.Sequence(rt.Coerce[Node])(b.ctx, call.Argument(0)))",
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

	for _, row := range []struct{ js, want string }{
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
		{"k.nodes([b, a, null])", "nodes([b a nil])"},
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
	} {
		taker.log = nil
		got, err := vm.RunString("(function () { 'use strict'; try { " + row.js + "; return '' } catch (e) { return e instanceof TypeError ? 'TypeError' : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		said := strings.Join(taker.log, " ") + got.String()
		if said != row.want {
			t.Errorf("%s: %q, want %q", row.js, said, row.want)
		}
	}
}
`

func TestCATH140_ElementConversionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath140IDL, cath140Runner)
}
