package jsbinding_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-140: the elements of a sequence and the values of a record are each
// converted by the rule of their own IDL type, a ByteString refuses a
// character that is no byte, and a USVString has no unpaired surrogate. They
// were converted as goja converts to the Go type, which has lost the rule.

func TestSequence_EachElementByItsRule(t *testing.T) {
	checkConversion(t, "sequence<[Clamp] octet>", jsbinding.Sequence(jsbinding.ToIntegerClamp[uint8]),
		row{"[300, -5, 7.5, '12']", "[255 0 8 12]"},
		row{"[]", "[]"},
		// A hole is undefined, as the array's iterator gives it.
		row{"[1, , 3]", "[1 0 3]"},
		row{"[Symbol()]", "TypeError"},
	)
	checkConversion(t, "sequence<double>", jsbinding.Sequence(jsbinding.ToFloat[float64]),
		row{"[1.5, '2']", "[1.5 2]"},
		row{"[NaN]", "TypeError"},
		row{"[1, Infinity]", "TypeError"},
		row{"[undefined]", "TypeError"},
	)
	checkConversion(t, "sequence<unrestricted double>", jsbinding.Sequence(jsbinding.ToUnrestrictedFloat[float64]),
		row{"[NaN, 1]", "[NaN 1]"},
	)
	checkConversion(t, "sequence<DOMString>", jsbinding.Sequence(jsbinding.ToDOMString[string]),
		row{"[null, undefined, 1, 'a']", "[null undefined 1 a]"},
		row{"[1, , 3]", "[1 undefined 3]"},
	)
	checkConversion(t, "sequence<[EnforceRange] long>", jsbinding.Sequence(jsbinding.ToIntegerEnforceRange[int32]),
		row{"[1, 2]", "[1 2]"},
		row{"[1, 2147483648]", "TypeError"},
	)
	checkConversion(t, "sequence<sequence<long>>", jsbinding.Sequence(jsbinding.Sequence(jsbinding.ToInteger[int32])),
		row{"[[1, 2.9], [], ['3']]", "[[1 2] [] [3]]"},
		row{"[[1], 2]", "TypeError"},
		row{"[null]", "TypeError"},
	)
}

func TestSequence_ANullableElement(t *testing.T) {
	ctx := newCtx()
	v, err := ctx.VM().RunString("[1, null, undefined, '4']")
	if err != nil {
		t.Fatal(err)
	}
	got := jsbinding.Sequence(jsbinding.Nullable(jsbinding.ToInteger[int32]))(ctx, v)
	if len(got) != 4 || got[0] == nil || *got[0] != 1 || got[1] != nil || got[2] != nil || got[3] == nil || *got[3] != 4 {
		t.Errorf("sequence<long?> of [1, null, undefined, '4'] is %s", printedEach(got))
	}
}

func printedEach[T any](ps []*T) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = printed(p)
	}
	return out
}

// The value is asked for its iterator once, as Web IDL asks for it, so that a
// script's getter cannot give one answer to the question whether there is an
// iterator and another to the question which.
func TestSequence_TheIteratorIsReadOnce(t *testing.T) {
	const one = `function* () { yield 1 }`
	for name, js := range map[string]string{
		"an object":                      `var n = 0, o = {}; Object.defineProperty(o, Symbol.iterator, {get() { n++; return ` + one + ` }}); o`,
		"an Array, custom then built-in": `var n = 0, a = [5, 6], values = a.values; Object.defineProperty(a, Symbol.iterator, {get() { return ++n == 1 ? ` + one + ` : values }}); a`,
		"an Array, custom then none":     `var n = 0, a = [5, 6]; Object.defineProperty(a, Symbol.iterator, {get() { return ++n == 1 ? ` + one + ` : undefined }}); a`,
	} {
		ctx := newCtx()
		v, err := ctx.VM().RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := fmt.Sprint(jsbinding.Sequence(jsbinding.ToInteger[int32])(ctx, v)); got != "[1]" {
			t.Errorf("%s: the sequence is %s, want [1]", name, got)
		}
		if n := ctx.VM().Get("n").ToInteger(); n != 1 {
			t.Errorf("%s: the iterator was read %d times, want once", name, n)
		}
	}
}

// Anything with an iterator is a sequence, and what it yields is the
// elements.
func TestSequence_FromAnIterable(t *testing.T) {
	checkConversion(t, "sequence<long>", jsbinding.Sequence(jsbinding.ToInteger[int32]),
		row{"new Set([3, 1, 3, 2])", "[3 1 2]"},
		row{"(function* () { yield 1; yield '2' })()", "[1 2]"},
		row{"({ [Symbol.iterator]: function () { return [7, 8][Symbol.iterator]() } })", "[7 8]"},
		row{"new Map([[1, 2]]).keys()", "[1]"},
		row{"new String('12')", "[1 2]"},
		row{"new Uint8Array([4, 5])", "[4 5]"},
		// What the iterator throws is thrown on.
		row{"(function* () { yield 1; throw new RangeError('stop') })()", "threw RangeError: stop"},
		row{"({ [Symbol.iterator]: function () { throw new RangeError('none') } })", "threw RangeError: none"},
	)
}

// What is no object, or has no iterator, is no sequence.
func TestSequence_WhatIsNotIterable(t *testing.T) {
	checkConversion(t, "sequence<long>", jsbinding.Sequence(jsbinding.ToInteger[int32]),
		row{"5", "TypeError"},
		row{"'12'", "TypeError"},
		row{"true", "TypeError"},
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
		row{"Symbol()", "TypeError"},
		row{"({})", "TypeError"},
		row{"({ length: 2, 0: 1, 1: 2 })", "TypeError"},
		row{"(function () {})", "TypeError"},
		row{"({ [Symbol.iterator]: null })", "TypeError"},
	)
}

// A sequence that is not given a value is not nil: nil is what a nullable one
// is for null.
func TestSequence_EmptyIsNotNil(t *testing.T) {
	ctx := newCtx()
	if got := jsbinding.Sequence(jsbinding.ToInteger[int32])(ctx, ctx.VM().NewArray()); got == nil || len(got) != 0 {
		t.Errorf("sequence<long> of [] is %#v, want an empty slice that is not nil", got)
	}
}

func TestNilable(t *testing.T) {
	seq := jsbinding.Nilable(jsbinding.Sequence(jsbinding.ToInteger[int32]))
	checkConversion(t, "sequence<long>?", seq,
		row{"null", "[]"},
		row{"undefined", "[]"},
		row{"[1]", "[1]"},
		row{"5", "TypeError"},
	)
	ctx := newCtx()
	if got := seq(ctx, goja.Null()); got != nil {
		t.Errorf("sequence<long>? of null is %#v, want nil", got)
	}
	if got := seq(ctx, nil); got != nil {
		t.Errorf("sequence<long>? of a value that was not given is %#v, want nil", got)
	}
	rec := jsbinding.Nilable(jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32]))
	if got := rec(ctx, goja.Undefined()); got != nil {
		t.Errorf("record<DOMString, long>? of undefined is %#v, want nil", got)
	}
}

func TestRecord_EachValueByItsRule(t *testing.T) {
	checkConversion(t, "record<DOMString, [Clamp] octet>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToIntegerClamp[uint8]),
		row{"({ a: 300, b: -1, c: '7' })", "map[a:255 b:0 c:7]"},
		row{"({})", "map[]"},
		// An array is an object: its indices are the keys.
		row{"[5, 6]", "map[0:5 1:6]"},
		row{"({ a: Symbol() })", "TypeError"},
	)
	checkConversion(t, "record<DOMString, double>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToFloat[float64]),
		row{"({ a: 1.5 })", "map[a:1.5]"},
		row{"({ a: NaN })", "TypeError"},
	)
	checkConversion(t, "record<DOMString, DOMString>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToDOMString[string]),
		row{"({ a: null, b: undefined, c: 1 })", "map[a:null b:undefined c:1]"},
	)
	checkConversion(t, "record<DOMString, sequence<long>>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.Sequence(jsbinding.ToInteger[int32])),
		row{"({ a: [1, 2], b: [] })", "map[a:[1 2] b:[]]"},
		row{"({ a: 1 })", "TypeError"},
	)
}

// The entries are the object's own enumerable properties, and nothing else of
// it.
func TestRecord_OwnEnumerableProperties(t *testing.T) {
	checkConversion(t, "record<DOMString, long>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32]),
		row{"Object.create({ inherited: 1 }, { own: { value: 2, enumerable: true }, hidden: { value: 3, enumerable: false } })", "map[own:2]"},
		row{"Object.defineProperty({}, 'got', { get: function () { return 9 }, enumerable: true })", "map[got:9]"},
		row{"Object.defineProperty({}, 'got', { get: function () { throw new RangeError('no') }, enumerable: true })", "threw RangeError: no"},
		// A key that is a Symbol has no conversion to a string.
		row{"({ a: 1, [Symbol('s')]: 2 })", "TypeError"},
		row{"Object.defineProperty({ a: 1 }, Symbol('s'), { value: 2, enumerable: false })", "map[a:1]"},
		row{"new Map([['k', 1]])", "map[]"},
	)
}

func TestRecord_WhatIsNoObject(t *testing.T) {
	checkConversion(t, "record<DOMString, long>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32]),
		row{"5", "TypeError"},
		row{"'ab'", "TypeError"},
		row{"true", "TypeError"},
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
		row{"Symbol()", "TypeError"},
	)
}

// The keys are converted too: a ByteString key is refused as a ByteString
// value is.
func TestRecord_KeysByTheirRule(t *testing.T) {
	checkConversion(t, "record<ByteString, long>", jsbinding.Record(jsbinding.ToByteString[string], jsbinding.ToInteger[int32]),
		row{"({ 'content-type': 1, '\\u00ff': 2 })", "map[content-type:1 ÿ:2]"},
		row{"({ ok: 1, '\\u0100': 2 })", "TypeError"},
	)
}

func TestRecord_EmptyIsNotNil(t *testing.T) {
	ctx := newCtx()
	got := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToInteger[int32])(ctx, ctx.VM().NewObject())
	if got == nil || len(got) != 0 {
		t.Errorf("record<DOMString, long> of {} is %#v, want an empty map that is not nil", got)
	}
}

// A ByteString is a string each of whose characters is a byte's value.
func TestToByteString(t *testing.T) {
	checkConversion(t, "ByteString", jsbinding.ToByteString[string],
		row{"'abc'", `"abc"`},
		row{"''", `""`},
		row{"'\\u0000\\u007f\\u0080\\u00ff'", "\"\\x00\\x7f\\u0080ÿ\""},
		row{"'\\u0100'", "TypeError"},
		row{"'ab\\u20ac'", "TypeError"},
		row{"'\\ud83d\\ude00'", "TypeError"},
		row{"'\\ud800'", "TypeError"},
		// What is no string is converted to one first.
		row{"null", `"null"`},
		row{"undefined", `"undefined"`},
		row{"5", `"5"`},
		row{"({ toString: function () { return 'x' } })", `"x"`},
		row{"({ toString: function () { return '\\u0100' } })", "TypeError"},
		row{"Symbol()", "TypeError"},
		row{"({ toString: function () { throw new RangeError('no') } })", "threw RangeError: no"},
	)
}

// A USVString has no unpaired surrogate: each is U+FFFD. A Go string holds no
// surrogate that is not half of a pair, so that is what ToDOMString gives, for
// a USVString and a DOMString alike.
func TestToDOMString_AnUnpairedSurrogateIsReplaced(t *testing.T) {
	ctx := newCtx()
	for js, want := range map[string]string{
		`"a\uD800b"`:            "a\uFFFDb",
		`"\uDC00"`:              "\uFFFD",
		`"\uD83D"`:              "\uFFFD",
		`"\uDE00\uD83D"`:        "\uFFFD\uFFFD",
		`"\uD83D\uDE00"`:        "\U0001F600",
		`new String("x\uD800")`: "x\uFFFD",
	} {
		v, err := ctx.VM().RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsbinding.ToDOMString[string](ctx, v); got != want {
			t.Errorf("USVString of %s is %q, want %q", js, got, want)
		}
	}
}

// The conversions keep the named Go type of what they convert to.
func TestSequenceAndRecord_ANamedType(t *testing.T) {
	type word string
	ctx := newCtx()
	v, err := ctx.VM().RunString("({ k: ['a', 1] })")
	if err != nil {
		t.Fatal(err)
	}
	got := jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.Sequence(jsbinding.ToDOMString[word]))(ctx, v)
	if want := (map[string][]word{"k": {"a", "1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}
