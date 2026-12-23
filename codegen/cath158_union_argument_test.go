package codegen_test

import "testing"

// CATH-158: a value of a union type is converted as the member it matches. A
// union is `any` in Go, and what is held as `any` was unwrapped: the engine
// object behind a wrapper, and nil for every string, number and list.

const cath158IDL = `
enum Mode { "open", "closed" };
dictionary Opts { long depth; };
typedef (long or DOMString) LongOrString;
typedef (LongOrString or sequence<long>) Nested;
typedef (Uint8Array or ArrayBuffer) Bytes;

[Exposed=Window] interface Node {};
[Exposed=Window] interface Element : Node {};
[Exposed=Window] interface Other {};

[Exposed=Window] interface S {
  constructor((Node or DOMString) first);

  undefined num((long or DOMString) a);
  undefined node((Node or DOMString) a);
  undefined seq((sequence<long> or DOMString) a);
  undefined clamp(([Clamp] octet or boolean) a);
  undefined maybe((long or DOMString)? a);
  undefined inner((long? or DOMString) a);
  undefined dict((Opts or long) a);
  undefined enumOr((Mode or long) a);
  undefined only((Node or sequence<long>) a);
  undefined shared((SharedArrayBuffer or DOMString) a);
  undefined bytes(Bytes a);

  undefined opt(optional (long or DOMString) a = 5);
  undefined optStr(optional (long or DOMString) a = "five");
  undefined optMode(optional (Mode or long) a = "closed");
  undefined optBool(optional (boolean or DOMString) a = true);
  undefined optList(optional (sequence<long> or DOMString) a = []);
  undefined optNone(optional (long or DOMString) a);
  undefined optNull(optional (long or DOMString)? a = null);

  undefined each(sequence<(long or DOMString)> a);
  undefined named(record<DOMString, (long or DOMString)> a);
  undefined rest((Node or DOMString)... a);
  undefined viaTypedef(LongOrString a);
  undefined nested(Nested a);

  attribute (long or DOMString) both;
  attribute (Node or DOMString)? either;
};
`

func TestCATH158_AUnionIsConvertedAsTheMemberTheValueMatches(t *testing.T) {
	src, diag := bindingsOf(t, cath158IDL)
	wantMessages(t, "bindings", diag)
	src = normalizeSpaces(src)
	wantSource(t, src,
		// What the value is says which member it is of, in the order the
		// algorithm asks, and the member's own conversion makes it.
		normalizeSpaces(`b.impl.Num(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case c.ArgKind(v) == rt.KindNumber:
				return rt.ToInteger[int32](c, v)
			}
			return rt.ToDOMString[string](c, v)
		}(b.ctx, call.Argument(0)))`),
		// An object is of an interface member by what it implements.
		normalizeSpaces(`b.impl.Node(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case rt.Implements[Node](c, v, "Node"):`),
		// A member's extended attributes are its conversion's.
		normalizeSpaces(`b.impl.Clamp(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case c.ArgKind(v) == rt.KindBoolean:
				return rt.Coerce[bool](c, v)
			}
			return rt.ToIntegerClamp[uint8](c, v)
		}(b.ctx, call.Argument(0)))`),
		// Null is asked for first where the union, or a member, is nullable;
		// the member is converted as what it is when it is not null.
		normalizeSpaces(`b.impl.Inner(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case goja.IsNull(v) || goja.IsUndefined(v):
				return nil
			case c.ArgKind(v) == rt.KindNumber:
				return rt.ToInteger[int32](c, v)
			}
			return rt.ToDOMString[string](c, v)
		}(b.ctx, call.Argument(0)))`),
		// No member takes what is left: it is refused.
		normalizeSpaces(`case rt.IsIterable(v):
				return rt.Sequence(rt.ToInteger[int32])(c, v)
			}
			rt.ThrowType(c.VM(), "the value is of no type of the union (Node or sequence<long>)")
			return nil
		}(b.ctx, call.Argument(0)))`),
		// A buffer is of the buffer type it is, and of no other: to a union
		// the two buffer types are two questions, where to overloads they
		// are one.
		// It has no Go type yet, and is what goja makes of it (CATH-157).
		normalizeSpaces(`case c.IsBufferSource(v, "SharedArrayBuffer"):
				return rt.Coerce[any](c, v)`),
		normalizeSpaces(`case c.IsBufferSource(v, "Uint8Array", "ArrayBuffer"):
				return rt.Coerce[any](c, v)`),
		// A default is a value of the member it is written as.
		`rt.OptionalOr(b.ctx, call.Argument(0), func(c *rt.Ctx, v goja.Value) any {`,
		`, any(int32(5))))`,
		`, any(string("five"))))`,
		`, any(Mode("closed"))))`,
		`, any(bool(true))))`,
		`, any([]int32{})))`,
		// Inside a sequence, and as each value of a variadic argument.
		`b.impl.Each(rt.Sequence(func(c *rt.Ctx, v goja.Value) any {`,
		`b.impl.Rest(rt.ConvertArgs(b.ctx, call.Arguments, 0, func(c *rt.Ctx, v goja.Value) any {`,
		`b.impl.SetBothAttr(func(c *rt.Ctx, v goja.Value) any {`,
		`env.Construct("S", []any{func(c *rt.Ctx, v goja.Value) any {`,
	)
	// Nothing of a union is unwrapped, or left to goja, any more, but for a
	// buffer.
	wantCounts(t, src, map[string]int{".Unwrap(": 0, `"SharedArrayBuffer", "ArrayBuffer"`: 0, "rt.Coerce[any]": 2, "rt.Coerce[LongOrString]": 0, "rt.Coerce[Nested]": 0})
}

const cath158Runner = `package gen

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{ tag string }

// show is a value as the engine was given it: nil, a node by its tag, a
// dictionary as one, a list of unions member by member, and anything else by
// its Go type and its value.
func show(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case *fakeNode:
		return x.tag
	case Opts:
		return "Opts"
	case goja.ArrayBuffer:
		return fmt.Sprintf("ArrayBuffer:%v", x.Bytes())
	case []any:
		each := make([]string, len(x))
		for i, e := range x {
			each[i] = show(e)
		}
		return "[" + strings.Join(each, " ") + "]"
	case map[string]any:
		var each []string
		for k, e := range x {
			each = append(each, k+"="+show(e))
		}
		sort.Strings(each)
		return "{" + strings.Join(each, " ") + "}"
	}
	return fmt.Sprintf("%T:%v", v, v)
}

// fakeS writes down each method called on it, with what it was given.
type fakeS struct{ log []string }

func (s *fakeS) say(format string, a ...any) { s.log = append(s.log, fmt.Sprintf(format, a...)) }

func (s *fakeS) Num(a any)        { s.say("num(%s)", show(a)) }
func (s *fakeS) Node(a any)       { s.say("node(%s)", show(a)) }
func (s *fakeS) Seq(a any)        { s.say("seq(%s)", show(a)) }
func (s *fakeS) Clamp(a any)      { s.say("clamp(%s)", show(a)) }
func (s *fakeS) Maybe(a any)      { s.say("maybe(%s)", show(a)) }
func (s *fakeS) Inner(a any)      { s.say("inner(%s)", show(a)) }
func (s *fakeS) Dict(a any)       { s.say("dict(%s)", show(a)) }
func (s *fakeS) EnumOr(a any)     { s.say("enumOr(%s)", show(a)) }
func (s *fakeS) Only(a any)       { s.say("only(%s)", show(a)) }
func (s *fakeS) Shared(a any)     { s.say("shared(%s)", show(a)) }
func (s *fakeS) Bytes(a any)      { s.say("bytes(%s)", show(a)) }
func (s *fakeS) Opt(a any)        { s.say("opt(%s)", show(a)) }
func (s *fakeS) OptStr(a any)     { s.say("optStr(%s)", show(a)) }
func (s *fakeS) OptMode(a any)    { s.say("optMode(%s)", show(a)) }
func (s *fakeS) OptBool(a any)    { s.say("optBool(%s)", show(a)) }
func (s *fakeS) OptList(a any)    { s.say("optList(%s)", show(a)) }
func (s *fakeS) OptNone(a any)    { s.say("optNone(%s)", show(a)) }
func (s *fakeS) OptNull(a any)    { s.say("optNull(%s)", show(a)) }
func (s *fakeS) Each(a []any)     { s.say("each(%s)", show(a)) }
func (s *fakeS) Named(a map[string]any) { s.say("named(%s)", show(a)) }
func (s *fakeS) Rest(a ...any)    { s.say("rest(%s)", show(a)) }
func (s *fakeS) ViaTypedef(a any) { s.say("viaTypedef(%s)", show(a)) }
func (s *fakeS) Nested(a any)     { s.say("nested(%s)", show(a)) }
func (s *fakeS) BothAttr() any    { return nil }
func (s *fakeS) SetBothAttr(a any)   { s.say("both=%s", show(a)) }
func (s *fakeS) EitherAttr() any  { return nil }
func (s *fakeS) SetEitherAttr(a any) { s.say("either=%s", show(a)) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	s := &fakeS{}
	ctx := Register(vm, sayingEnv{say: s.say, made: s})
	vm.Set("s", ctx.Wrap(s, func() goja.DynamicObject { return newSBinding(ctx, s) }))
	node, el, other := &fakeNode{"node"}, &fakeNode{"el"}, &fakeNode{"other"}
	vm.Set("node", ctx.Wrap(node, func() goja.DynamicObject { return newNodeBinding(ctx, node) }))
	vm.Set("el", ctx.Wrap(el, func() goja.DynamicObject { return newElementBinding(ctx, el) }))
	vm.Set("other", ctx.Wrap(other, func() goja.DynamicObject { return newOtherBinding(ctx, other) }))

	said(t, vm, &s.log, []saidRow{
		// A number is the numeric member, converted as that type is; anything
		// else that no member is the type of is the string member.
		{"s.num(5)", "num(int32:5)"},
		{"s.num(2.5)", "num(int32:2)"},
		{"s.num(4294967297)", "num(int32:1)"},
		{"s.num('x')", "num(string:x)"},
		{"s.num('5')", "num(string:5)"},
		{"s.num(true)", "num(string:true)"},
		{"s.num({})", "num(string:[object Object])"},
		{"s.num([1, 2])", "num(string:1,2)"},
		{"s.num(null)", "num(string:null)"},
		{"s.num(undefined)", "num(string:undefined)"},

		// An object of an interface member is that object.
		{"s.node(node)", "node(node)"},
		{"s.node(el)", "node(el)"},
		{"s.node('x')", "node(string:x)"},
		{"s.node(5)", "node(string:5)"},
		{"new S(node)", "new S(*gen.fakeNode:&{node})"},
		{"new S('x')", "new S(string:x)"},

		// What can be iterated is the sequence member, each element by the
		// rule of its type. A string is no object.
		{"s.seq([1.5, '2'])", "seq([]int32:[1 2])"},
		{"s.seq([])", "seq([]int32:[])"},
		{"s.seq(new Set([7]))", "seq([]int32:[7])"},
		{"s.seq('ab')", "seq(string:ab)"},
		{"s.seq(5)", "seq(string:5)"},
		{"s.seq({})", "seq(string:[object Object])"},
		{"s.seq([{}])", "seq([]int32:[0])"},
		{"s.seq([Symbol()])", "TypeError"},

		// A member's extended attributes are its own; with no string member,
		// what is left is the number.
		{"s.clamp(300)", "clamp(uint8:255)"},
		{"s.clamp(true)", "clamp(bool:true)"},
		{"s.clamp('7')", "clamp(uint8:7)"},
		{"s.clamp(null)", "clamp(uint8:0)"},

		// Null and undefined are null to a nullable union and to one with a
		// nullable member, whose value is otherwise what the member is.
		{"s.maybe(null)", "maybe(nil)"},
		{"s.maybe(undefined)", "maybe(nil)"},
		{"s.maybe(3)", "maybe(int32:3)"},
		{"s.maybe('s')", "maybe(string:s)"},
		{"s.inner(null)", "inner(nil)"},
		{"s.inner(undefined)", "inner(nil)"},
		{"s.inner(4)", "inner(int32:4)"},
		{"s.inner('s')", "inner(string:s)"},

		// A dictionary member takes null, undefined and any other object.
		{"s.dict(null)", "dict(Opts)"},
		{"s.dict(undefined)", "dict(Opts)"},
		{"s.dict({})", "dict(Opts)"},
		{"s.dict([])", "dict(Opts)"},
		{"s.dict(function () {})", "dict(Opts)"},
		{"s.dict(7)", "dict(int32:7)"},
		{"s.dict('8')", "dict(int32:8)"},

		// An enum is the string member, and has to be one of its values.
		{"s.enumOr('open')", "enumOr(gen.Mode:open)"},
		{"s.enumOr(3)", "enumOr(int32:3)"},
		{"s.enumOr('bogus')", "TypeError"},
		{"s.enumOr(true)", "TypeError"},

		// A value no member takes is refused, and the engine is not called.
		{"s.only(el)", "only(el)"},
		{"s.only([1])", "only([]int32:[1])"},
		{"s.only(other)", "TypeError"},
		{"s.only(5)", "TypeError"},
		{"s.only('x')", "TypeError"},
		{"s.only({})", "TypeError"},
		{"s.only(null)", "TypeError"},
		{"s.only(undefined)", "TypeError"},

		// An ArrayBuffer is no SharedArrayBuffer: it is the string member.
		{"s.shared(new ArrayBuffer(4))", "shared(string:[object ArrayBuffer])"},
		{"s.shared('x')", "shared(string:x)"},
		// A buffer or a view of one reaches the engine as it did where the
		// union had a name: what goja makes of it, until it has a Go type of
		// its own (CATH-157). One of a type that is no member is refused.
		{"s.bytes(new Uint8Array([1, 2]))", "bytes([]uint8:[1 2])"},
		{"s.bytes(new Uint8Array([3]).buffer)", "bytes(ArrayBuffer:[3])"},
		{"s.bytes(new Int8Array(1))", "TypeError"},
		{"s.bytes('x')", "TypeError"},
		{"s.bytes({})", "TypeError"},

		// An optional one that is not given is its default, as a value of the
		// member the default is written as.
		{"s.opt()", "opt(int32:5)"},
		{"s.opt(undefined)", "opt(int32:5)"},
		{"s.opt('x')", "opt(string:x)"},
		{"s.opt(null)", "opt(string:null)"},
		{"s.optStr()", "optStr(string:five)"},
		{"s.optMode()", "optMode(gen.Mode:closed)"},
		{"s.optBool()", "optBool(bool:true)"},
		{"s.optList()", "optList([]int32:[])"},
		{"s.optNone()", "optNone(nil)"},
		{"s.optNone(1)", "optNone(int32:1)"},
		{"s.optNull()", "optNull(nil)"},
		{"s.optNull(null)", "optNull(nil)"},
		{"s.optNull(2)", "optNull(int32:2)"},

		// Each element of a sequence, each value of a record, and each value
		// of a variadic argument.
		{"s.each([1, 'a', 2.9])", "each([int32:1 string:a int32:2])"},
		{"s.each([])", "each([])"},
		{"s.each(5)", "TypeError"},
		{"s.named({ a: 1, b: 'z' })", "named({a=int32:1 b=string:z})"},
		{"s.rest(node, 'text', 5)", "rest([node string:text string:5])"},
		{"s.rest()", "rest([])"},

		// A typedef of a union is the union, and a union in a union is its
		// members.
		{"s.viaTypedef(1)", "viaTypedef(int32:1)"},
		{"s.viaTypedef('s')", "viaTypedef(string:s)"},
		{"s.nested([1])", "nested([]int32:[1])"},
		{"s.nested(2)", "nested(int32:2)"},
		{"s.nested('s')", "nested(string:s)"},

		// What is assigned to an attribute.
		{"s.both = 2.5", "both=int32:2"},
		{"s.both = 'x'", "both=string:x"},
		{"s.either = null", "either=nil"},
		{"s.either = node", "either=node"},
		{"s.either = 's'", "either=string:s"},
	})
}
`

func TestCATH158_UnionArgumentsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath158IDL, cath158Runner)
}

// A union may hold itself, in a sequence or a record. Where it comes to itself
// again the value is left as goja makes it: a conversion written in place
// cannot call itself.
const cath158RecursiveIDL = `
typedef (long or DOMString or sequence<JSONish> or record<DOMString, JSONish>) JSONish;
[Exposed=Window] interface J {
  undefined put(JSONish v);
  attribute JSONish held;
};
`

func TestCATH158_AUnionThatHoldsItselfComesToAnEnd(t *testing.T) {
	src, diag := bindingsOf(t, cath158RecursiveIDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, normalizeSpaces(src), normalizeSpaces(`b.impl.Put(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case rt.IsIterable(v):
				return rt.Sequence(rt.Coerce[any])(c, v)
			case c.ArgKind(v) == rt.KindObject:
				return rt.Record(rt.ToDOMString[string], rt.Coerce[any])(c, v)
			case c.ArgKind(v) == rt.KindNumber:
				return rt.ToInteger[int32](c, v)
			}
			return rt.ToDOMString[string](c, v)
		}(b.ctx, call.Argument(0)))`))
}

const cath158RecursiveRunner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

type fakeJ struct{ log []string }

func (j *fakeJ) say(format string, a ...any) { j.log = append(j.log, fmt.Sprintf(format, a...)) }
func (j *fakeJ) Put(v any)                   { j.say("put(%T:%v)", v, v) }
func (j *fakeJ) HeldAttr() any               { return nil }
func (j *fakeJ) SetHeldAttr(v any)           { j.say("held=%T:%v", v, v) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	j := &fakeJ{}
	ctx := Register(vm, e2eEnv{})
	vm.Set("j", ctx.Wrap(j, func() goja.DynamicObject { return newJBinding(ctx, j) }))
	said(t, vm, &j.log, []saidRow{
		{"j.put(5.5)", "put(int32:5)"},
		{"j.put('x')", "put(string:x)"},
		// Inside itself a value is what goja makes of it.
		{"j.put([1, 'a', [2]])", "put([]interface {}:[1 a [2]])"},
		{"j.put({ k: [1] })", "put(map[string]interface {}:map[k:[1]])"},
		{"j.held = [true]", "held=[]interface {}:[true]"},
	})
}
`

func TestCATH158_AUnionThatHoldsItselfEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath158RecursiveIDL, cath158RecursiveRunner)
}

// From the review.
//
// A dictionary has no conversion of its own yet, and reads no member a script
// writes (CATH-153). So a dictionary member of a union is the object's
// properties, as a union with a name gave them before it had a conversion:
// converted as the dictionary it was an empty one, whatever the object held.
//
// Where a union has a numeric type and bigint and no string type, what is
// neither a Number nor a BigInt is made one of the two first (ToNumeric) and
// is the member it then is: the algorithm has a step for it that overload
// resolution has not.
const cath158ReviewIDL = `
dictionary Opts { long depth; };
typedef (Opts or sequence<double>) DictOrSeq;
typedef octet Oct;

[Exposed=Window] interface S {
  undefined named(DictOrSeq a);
  undefined inline((Opts or long) a);
  undefined optDict(optional (Opts or long) a = {});
  undefined clampRef(([Clamp] Oct or DOMString) a);
  undefined undef((undefined or long) a);
  undefined optUndef(optional (undefined or DOMString) a);
  undefined big((bigint or long) a);
  undefined bigStr((bigint or long or DOMString) a);
};
`

func TestCATH158_Review_DictionaryMembersAndBigInt(t *testing.T) {
	src, diag := bindingsOf(t, cath158ReviewIDL)
	wantMessages(t, "bindings", diag)
	src = normalizeSpaces(src)
	wantSource(t, src,
		normalizeSpaces(`b.impl.Named(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case goja.IsNull(v) || goja.IsUndefined(v):
				return rt.ToDictionary[Opts](c, v)
			case rt.IsIterable(v):
				return rt.Sequence(rt.ToFloat[float64])(c, v)
			case c.ArgKind(v) == rt.KindObject:
				return rt.ToDictionary[Opts](c, v)
			}
			rt.ThrowType(c.VM(), "the value is of no type of the union DictOrSeq")
			return nil
		}(b.ctx, call.Argument(0)))`),
		// A default that is a dictionary is what undefined is converted to.
		normalizeSpaces(`b.impl.OptDict(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case goja.IsNull(v) || goja.IsUndefined(v), c.ArgKind(v) == rt.KindObject:
				return rt.ToDictionary[Opts](c, v)
			}
			return rt.ToInteger[int32](c, v)
		}(b.ctx, call.Argument(0)))`),
		// The attributes of a member that is a typedef's name are the
		// conversion's.
		normalizeSpaces(`b.impl.ClampRef(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case c.ArgKind(v) == rt.KindNumber:
				return rt.ToIntegerClamp[uint8](c, v)
			}
			return rt.ToDOMString[string](c, v)
		}(b.ctx, call.Argument(0)))`),
		// Undefined is itself where it is a member: nil, and null is not it.
		normalizeSpaces(`b.impl.Undef(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case goja.IsUndefined(v):
				return nil
			}
			return rt.ToInteger[int32](c, v)
		}(b.ctx, call.Argument(0)))`),
		// What is neither a Number nor a BigInt is made one of them.
		normalizeSpaces(`b.impl.Big(func(c *rt.Ctx, v goja.Value) any {
			switch {
			case c.ArgKind(v) == rt.KindBigInt:
				return rt.Coerce[any](c, v)
			}
			v = rt.ToNumeric(c, v)
			if c.ArgKind(v) == rt.KindBigInt {
				return rt.Coerce[any](c, v)
			}
			return rt.ToInteger[int32](c, v)
		}(b.ctx, call.Argument(0)))`),
	)
	// With a string type the value is a string before that step is reached.
	wantCounts(t, src, map[string]int{"rt.ToNumeric(c, v)": 1, "rt.Coerce[Opts]": 0})
}

const cath158ReviewRunner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

// show is a value as the engine was given it: the dictionary by its member,
// and anything else by its Go type and its value.
func show(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case Opts:
		if x.Depth == nil {
			return "{}"
		}
		return fmt.Sprintf("{depth=%d}", *x.Depth)
	}
	return fmt.Sprintf("%T:%v", v, v)
}

type fakeS struct{ log []string }

func (s *fakeS) say(format string, a ...any) { s.log = append(s.log, fmt.Sprintf(format, a...)) }

func (s *fakeS) Named(a any)    { s.say("named(%s)", show(a)) }
func (s *fakeS) Inline(a any)   { s.say("inline(%s)", show(a)) }
func (s *fakeS) OptDict(a any)  { s.say("optDict(%s)", show(a)) }
func (s *fakeS) ClampRef(a any) { s.say("clampRef(%s)", show(a)) }
func (s *fakeS) Undef(a any)    { s.say("undef(%s)", show(a)) }
func (s *fakeS) OptUndef(a any) { s.say("optUndef(%s)", show(a)) }
func (s *fakeS) Big(a any)      { s.say("big(%s)", show(a)) }
func (s *fakeS) BigStr(a any)   { s.say("bigStr(%s)", show(a)) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	s := &fakeS{}
	ctx := Register(vm, e2eEnv{})
	vm.Set("s", ctx.Wrap(s, func() goja.DynamicObject { return newSBinding(ctx, s) }))

	said(t, vm, &s.log, []saidRow{
		// A dictionary member of a union with a name is the dictionary,
		// converted member by member (CATH-153).
		{"s.named({ depth: 2 })", "named({depth=2})"},
		{"s.named({ depth: 2, other: 'x' })", "named({depth=2})"},
		{"s.named({})", "named({})"},
		{"s.named(null)", "named({})"},
		{"s.named(undefined)", "named({})"},
		{"s.named([1.5])", "named([]float64:[1.5])"},
		{"s.named(5)", "TypeError"},
		// And of one written where it is used.
		{"s.inline({ depth: 2 })", "inline({depth=2})"},
		{"s.inline(7)", "inline(int32:7)"},
		{"s.optDict()", "optDict({})"},
		{"s.optDict({ depth: 3 })", "optDict({depth=3})"},

		{"s.clampRef(300)", "clampRef(uint8:255)"},
		{"s.clampRef(-1)", "clampRef(uint8:0)"},
		{"s.clampRef('x')", "clampRef(string:x)"},

		{"s.undef(undefined)", "undef(nil)"},
		{"s.undef(5)", "undef(int32:5)"},
		{"s.undef(null)", "undef(int32:0)"},
		{"s.undef('6')", "undef(int32:6)"},
		{"s.optUndef()", "optUndef(nil)"},
		{"s.optUndef(undefined)", "optUndef(nil)"},
		{"s.optUndef('x')", "optUndef(string:x)"},
		{"s.optUndef(null)", "optUndef(string:null)"},

		{"s.big(7n)", "big(*big.Int:7)"},
		{"s.big(5)", "big(int32:5)"},
		{"s.big(2.5)", "big(int32:2)"},
		// Made a number or a BigInt first, and then the member it is.
		{"s.big({ valueOf() { return 7n } })", "big(*big.Int:7)"},
		{"s.big({ valueOf() { return 8 } })", "big(int32:8)"},
		{"s.big('9')", "big(int32:9)"},
		{"s.big(true)", "big(int32:1)"},
		{"s.big(null)", "big(int32:0)"},
		{"s.big(Symbol())", "TypeError"},
		// The object is asked for its value once.
		{"(function () { var asked = 0; s.big({ valueOf() { asked++; return 7n } }); if (asked !== 1) throw new Error('asked ' + asked) })()", "big(*big.Int:7)"},
		// With a string type, what is neither is a string.
		{"s.bigStr(7n)", "bigStr(*big.Int:7)"},
		{"s.bigStr(5)", "bigStr(int32:5)"},
		{"s.bigStr({ valueOf() { return 7n } })", "bigStr(string:[object Object])"},
	})
}
`

func TestCATH158_Review_DictionaryMembersAndBigIntEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath158ReviewIDL, cath158ReviewRunner)
}
