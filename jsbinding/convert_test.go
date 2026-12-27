package jsbinding_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// CATH-99: a value a script passes is converted as Web IDL says (the spec's
// "JavaScript type mapping"), not as goja's ExportTo happens to: an integer
// wraps, saturates or is refused by its type's rule, a float that is not
// finite is refused unless the type is unrestricted, and a string is what
// ToString gives.

// row is a JavaScript expression and what converting its value gives: the Go
// value as fmt prints it, or "TypeError".
type row struct{ js, want string }

// checkConversion converts the value of each row's expression with convert,
// called from JavaScript as generated code calls it, so that what it throws is
// thrown to the script.
func checkConversion[T any](t *testing.T, what string, convert func(*jsbinding.Ctx, goja.Value) T, rows ...row) {
	t.Helper()
	checkConversionIn(t, newCtx(), what, convert, rows...)
}

// checkConversionIn is checkConversion in a context the test has made, whose
// runtime has what the rows' expressions name.
func checkConversionIn[T any](t *testing.T, ctx *jsbinding.Ctx, what string, convert func(*jsbinding.Ctx, goja.Value) T, rows ...row) {
	t.Helper()
	vm := ctx.VM()
	vm.Set("convert", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(printed(convert(ctx, call.Argument(0))))
	})
	for _, r := range rows {
		got, err := vm.RunString(`(function () {
			try { return convert(` + r.js + `) }
			catch (e) { return e instanceof TypeError ? "TypeError" : "threw " + e }
		})()`)
		if err != nil {
			t.Errorf("%s of %s: %v", what, r.js, err)
			continue
		}
		if got.String() != r.want {
			t.Errorf("%s of %s is %s, want %s", what, r.js, got, r.want)
		}
	}
}

// printed is v as fmt prints it, and what a pointer points at, or "nil".
func printed(v any) string {
	switch p := v.(type) {
	case *int32:
		if p == nil {
			return "nil"
		}
		return fmt.Sprint("&", *p)
	case *string:
		if p == nil {
			return "nil"
		}
		return fmt.Sprintf("&%q", *p)
	case *mode:
		if p == nil {
			return "nil"
		}
		return fmt.Sprintf("&%q", *p)
	case string:
		return fmt.Sprintf("%q", p)
	case []*int32:
		each := make([]string, len(p))
		for i, e := range p {
			each[i] = printed(e)
		}
		return fmt.Sprint(each)
	}
	return fmt.Sprint(v)
}

// What every integer type makes of a value that is no number, or not a whole
// one, whatever its width.
var anyInteger = []row{
	{"0", "0"}, {"-0", "0"}, {"1", "1"}, {"3.7", "3"}, {"0.9", "0"},
	{"NaN", "0"}, {"Infinity", "0"}, {"-Infinity", "0"},
	{"'42'", "42"}, {"' 0x10 '", "16"}, {"'abc'", "0"}, {"''", "0"},
	{"null", "0"}, {"undefined", "0"}, {"true", "1"}, {"false", "0"},
	{"({ valueOf: function () { return 7 } })", "7"},
	{"[]", "0"}, {"[9]", "9"}, {"({})", "0"},
	{"Symbol()", "TypeError"},
	{"({ valueOf: function () { throw new RangeError('no') } })", "threw RangeError: no"},
}

// An integer without [Clamp] or [EnforceRange] is the whole part of the
// number, modulo 2 to the power of its width.
func TestToInteger_WrapsAround(t *testing.T) {
	checkConversion(t, "byte", jsbinding.ToInteger[int8], append(anyInteger,
		row{"127", "127"}, row{"128", "-128"}, row{"-128", "-128"}, row{"-129", "127"},
		row{"255", "-1"}, row{"256", "0"}, row{"257", "1"}, row{"-1", "-1"}, row{"-3.7", "-3"})...)
	checkConversion(t, "octet", jsbinding.ToInteger[uint8], append(anyInteger,
		row{"255", "255"}, row{"256", "0"}, row{"257", "1"}, row{"-1", "255"},
		row{"-256", "0"}, row{"-3.7", "253"})...)
	checkConversion(t, "short", jsbinding.ToInteger[int16], append(anyInteger,
		row{"32767", "32767"}, row{"32768", "-32768"}, row{"-32768", "-32768"}, row{"-32769", "32767"},
		row{"65535", "-1"}, row{"65536", "0"}, row{"-3.7", "-3"})...)
	checkConversion(t, "unsigned short", jsbinding.ToInteger[uint16], append(anyInteger,
		row{"65535", "65535"}, row{"65536", "0"}, row{"65537", "1"}, row{"-1", "65535"}, row{"-3.7", "65533"})...)
	checkConversion(t, "long", jsbinding.ToInteger[int32], append(anyInteger,
		row{"2147483647", "2147483647"}, row{"2147483648", "-2147483648"},
		row{"-2147483648", "-2147483648"}, row{"-2147483649", "2147483647"},
		row{"4294967295", "-1"}, row{"4294967296", "0"}, row{"4294967297", "1"}, row{"-3.7", "-3"},
		row{"1e30", "0"})...)
	checkConversion(t, "unsigned long", jsbinding.ToInteger[uint32], append(anyInteger,
		row{"4294967295", "4294967295"}, row{"4294967296", "0"}, row{"4294967297", "1"},
		row{"-1", "4294967295"}, row{"-3.7", "4294967293"})...)
	checkConversion(t, "long long", jsbinding.ToInteger[int64], append(anyInteger,
		row{"9007199254740991", "9007199254740991"}, row{"-9007199254740991", "-9007199254740991"},
		row{"9223372036854775808", "-9223372036854775808"}, // 2^63
		row{"-9223372036854775808", "-9223372036854775808"},
		row{"-9223372036854777856", "9223372036854773760"}, // -2^63 - 2048
		row{"18446744073709551616", "0"},                   // 2^64
		row{"18446744073709555712", "4096"},                // 2^64 + 4096
		row{"-1", "-1"}, row{"-3.7", "-3"})...)
	checkConversion(t, "unsigned long long", jsbinding.ToInteger[uint64], append(anyInteger,
		row{"9007199254740991", "9007199254740991"},
		row{"9223372036854775808", "9223372036854775808"}, // 2^63
		row{"18446744073709551616", "0"},                  // 2^64
		row{"18446744073709555712", "4096"},               // 2^64 + 4096
		row{"-1", "18446744073709551615"}, row{"-3.7", "18446744073709551613"})...)
}

// With [Clamp] it is the nearest value the type has, a half going to the even
// one, and NaN is 0. A 64-bit type has the bounds of a number that is exact:
// 2^53 - 1 either way.
func TestToIntegerClamp_Saturates(t *testing.T) {
	rounds := []row{
		{"0", "0"}, {"-0", "0"}, {"NaN", "0"}, {"'abc'", "0"}, {"undefined", "0"}, {"null", "0"},
		{"0.5", "0"}, {"1.5", "2"}, {"2.5", "2"}, {"3.5", "4"}, {"2.4", "2"}, {"2.6", "3"},
		{"Symbol()", "TypeError"},
	}
	checkConversion(t, "[Clamp] byte", jsbinding.ToIntegerClamp[int8], append(rounds,
		row{"127", "127"}, row{"128", "127"}, row{"1e9", "127"}, row{"Infinity", "127"},
		row{"-128", "-128"}, row{"-129", "-128"}, row{"-Infinity", "-128"},
		row{"-2.5", "-2"}, row{"-3.5", "-4"}, row{"-0.5", "0"})...)
	checkConversion(t, "[Clamp] octet", jsbinding.ToIntegerClamp[uint8], append(rounds,
		row{"255", "255"}, row{"256", "255"}, row{"Infinity", "255"}, row{"254.5", "254"}, row{"253.5", "254"},
		row{"-1", "0"}, row{"-0.5", "0"}, row{"-Infinity", "0"})...)
	checkConversion(t, "[Clamp] short", jsbinding.ToIntegerClamp[int16], append(rounds,
		row{"32767", "32767"}, row{"32768", "32767"}, row{"-32768", "-32768"}, row{"-32769", "-32768"})...)
	checkConversion(t, "[Clamp] unsigned short", jsbinding.ToIntegerClamp[uint16], append(rounds,
		row{"65535", "65535"}, row{"65536", "65535"}, row{"-1", "0"})...)
	checkConversion(t, "[Clamp] long", jsbinding.ToIntegerClamp[int32], append(rounds,
		row{"2147483647", "2147483647"}, row{"2147483648", "2147483647"}, row{"Infinity", "2147483647"},
		row{"-2147483648", "-2147483648"}, row{"-2147483649", "-2147483648"}, row{"-Infinity", "-2147483648"})...)
	checkConversion(t, "[Clamp] unsigned long", jsbinding.ToIntegerClamp[uint32], append(rounds,
		row{"4294967295", "4294967295"}, row{"4294967296", "4294967295"}, row{"-1", "0"})...)
	checkConversion(t, "[Clamp] long long", jsbinding.ToIntegerClamp[int64], append(rounds,
		row{"9007199254740991", "9007199254740991"}, row{"9007199254740992", "9007199254740991"},
		row{"1e30", "9007199254740991"}, row{"Infinity", "9007199254740991"},
		row{"-9007199254740991", "-9007199254740991"}, row{"-9007199254740992", "-9007199254740991"},
		row{"-Infinity", "-9007199254740991"})...)
	checkConversion(t, "[Clamp] unsigned long long", jsbinding.ToIntegerClamp[uint64], append(rounds,
		row{"9007199254740991", "9007199254740991"}, row{"9007199254740992", "9007199254740991"},
		row{"Infinity", "9007199254740991"}, row{"-1", "0"}, row{"-Infinity", "0"})...)
}

// With [EnforceRange] it is the whole part of the number, and a TypeError if
// that is outside the type, or the number is not finite.
func TestToIntegerEnforceRange_Refuses(t *testing.T) {
	refused := []row{
		{"0", "0"}, {"-0", "0"}, {"3.9", "3"}, {"-0.9", "0"}, {"'12'", "12"}, {"null", "0"}, {"true", "1"},
		{"NaN", "TypeError"}, {"Infinity", "TypeError"}, {"-Infinity", "TypeError"},
		{"undefined", "TypeError"}, {"'abc'", "TypeError"}, {"Symbol()", "TypeError"},
	}
	checkConversion(t, "[EnforceRange] byte", jsbinding.ToIntegerEnforceRange[int8], append(refused,
		row{"127", "127"}, row{"127.9", "127"}, row{"128", "TypeError"},
		row{"-128", "-128"}, row{"-128.9", "-128"}, row{"-129", "TypeError"})...)
	checkConversion(t, "[EnforceRange] octet", jsbinding.ToIntegerEnforceRange[uint8], append(refused,
		row{"255", "255"}, row{"255.9", "255"}, row{"256", "TypeError"}, row{"-1", "TypeError"})...)
	checkConversion(t, "[EnforceRange] short", jsbinding.ToIntegerEnforceRange[int16], append(refused,
		row{"32767", "32767"}, row{"32768", "TypeError"}, row{"-32768", "-32768"}, row{"-32769", "TypeError"})...)
	checkConversion(t, "[EnforceRange] unsigned short", jsbinding.ToIntegerEnforceRange[uint16], append(refused,
		row{"65535", "65535"}, row{"65536", "TypeError"}, row{"-1", "TypeError"})...)
	checkConversion(t, "[EnforceRange] long", jsbinding.ToIntegerEnforceRange[int32], append(refused,
		row{"2147483647", "2147483647"}, row{"2147483648", "TypeError"},
		row{"-2147483648", "-2147483648"}, row{"-2147483649", "TypeError"})...)
	checkConversion(t, "[EnforceRange] unsigned long", jsbinding.ToIntegerEnforceRange[uint32], append(refused,
		row{"4294967295", "4294967295"}, row{"4294967296", "TypeError"}, row{"-1", "TypeError"})...)
	checkConversion(t, "[EnforceRange] long long", jsbinding.ToIntegerEnforceRange[int64], append(refused,
		row{"9007199254740991", "9007199254740991"}, row{"9007199254740992", "TypeError"},
		row{"-9007199254740991", "-9007199254740991"}, row{"-9007199254740992", "TypeError"})...)
	checkConversion(t, "[EnforceRange] unsigned long long", jsbinding.ToIntegerEnforceRange[uint64], append(refused,
		row{"9007199254740991", "9007199254740991"}, row{"9007199254740992", "TypeError"}, row{"-1", "TypeError"})...)
}

// A typedef of an integer is an alias in Go, and a Go type of the engine's own
// that is one underneath converts as that integer does.
func TestToInteger_ANamedIntegerType(t *testing.T) {
	type size uint16
	checkConversion(t, "a named unsigned short", jsbinding.ToInteger[size],
		row{"65535", "65535"}, row{"65536", "0"}, row{"-1", "65535"})
}

// float and double are finite: NaN and the infinities are a TypeError, and so
// is a number too large for a float. The unrestricted types take them.
func TestToFloat(t *testing.T) {
	finite := []row{
		{"0", "0"}, {"1.5", "1.5"}, {"-2.25", "-2.25"}, {"'2.5'", "2.5"}, {"null", "0"}, {"true", "1"},
		{"NaN", "TypeError"}, {"Infinity", "TypeError"}, {"-Infinity", "TypeError"},
		{"undefined", "TypeError"}, {"'abc'", "TypeError"}, {"({})", "TypeError"}, {"Symbol()", "TypeError"},
	}
	checkConversion(t, "float", jsbinding.ToFloat[float32], append(finite,
		row{"0.1", "0.1"}, // the float nearest to it
		row{"3.4028234663852886e38", "3.4028235e+38"}, row{"-3.4028234663852886e38", "-3.4028235e+38"},
		row{"3.5e38", "TypeError"}, row{"-3.5e38", "TypeError"}, row{"1e300", "TypeError"},
		row{"1e-50", "0"})...)
	checkConversion(t, "double", jsbinding.ToFloat[float64], append(finite,
		row{"0.1", "0.1"}, row{"1e300", "1e+300"}, row{"-1e300", "-1e+300"},
		row{"1.7976931348623157e308", "1.7976931348623157e+308"}, row{"5e-324", "5e-324"})...)

	unrestricted := []row{
		{"0", "0"}, {"1.5", "1.5"}, {"'2.5'", "2.5"}, {"null", "0"},
		{"NaN", "NaN"}, {"Infinity", "+Inf"}, {"-Infinity", "-Inf"},
		{"undefined", "NaN"}, {"'abc'", "NaN"}, {"Symbol()", "TypeError"},
	}
	checkConversion(t, "unrestricted float", jsbinding.ToUnrestrictedFloat[float32], append(unrestricted,
		row{"3.5e38", "+Inf"}, row{"-3.5e38", "-Inf"}, row{"0.1", "0.1"})...)
	checkConversion(t, "unrestricted double", jsbinding.ToUnrestrictedFloat[float64], append(unrestricted,
		row{"1e300", "1e+300"}, row{"0.1", "0.1"})...)
}

// A string is what ToString gives: "null" for null and "undefined" for
// undefined. With [LegacyNullToEmptyString], null is the empty string.
func TestToDOMString(t *testing.T) {
	texts := []row{
		{"'abc'", `"abc"`}, {"''", `""`}, {"42", `"42"`}, {"-0", `"0"`}, {"1.5", `"1.5"`},
		{"true", `"true"`}, {"undefined", `"undefined"`},
		{"({ toString: function () { return 'x' } })", `"x"`}, {"[1, 2]", `"1,2"`}, {"({})", `"[object Object]"`},
		{"Symbol()", "TypeError"},
		{"({ toString: function () { throw new RangeError('no') } })", "threw RangeError: no"},
	}
	checkConversion(t, "DOMString", jsbinding.ToDOMString[string], append(texts, row{"null", `"null"`})...)
	checkConversion(t, "[LegacyNullToEmptyString] DOMString", jsbinding.ToDOMStringNullEmpty[string],
		append(texts, row{"null", `""`})...)
}

// A nullable type is nil for null and for undefined, and its own conversion of
// anything else.
func TestNullable(t *testing.T) {
	checkConversion(t, "long?", jsbinding.Nullable(jsbinding.ToInteger[int32]),
		row{"null", "nil"}, row{"undefined", "nil"}, row{"5", "&5"}, row{"0", "&0"},
		row{"4294967297", "&1"}, row{"'x'", "&0"})
	checkConversion(t, "[EnforceRange] long?", jsbinding.Nullable(jsbinding.ToIntegerEnforceRange[int32]),
		row{"null", "nil"}, row{"5", "&5"}, row{"2147483648", "TypeError"})
	checkConversion(t, "DOMString?", jsbinding.Nullable(jsbinding.ToDOMString[string]),
		row{"null", "nil"}, row{"undefined", "nil"}, row{"''", `&""`}, row{"7", `&"7"`})
}

// An optional argument that is not given, or is given as undefined, is the
// zero value, or the default the argument declares. Anything else is
// converted: null is not "not given".
func TestOptional(t *testing.T) {
	long, str := jsbinding.ToInteger[int32], jsbinding.ToDOMString[string]
	checkConversion(t, "optional long",
		func(c *jsbinding.Ctx, v goja.Value) int32 { return jsbinding.Optional(c, v, long) },
		row{"undefined", "0"}, row{"null", "0"}, row{"7", "7"})
	checkConversion(t, "optional DOMString",
		func(c *jsbinding.Ctx, v goja.Value) string { return jsbinding.Optional(c, v, str) },
		row{"undefined", `""`}, row{"null", `"null"`}, row{"'a'", `"a"`})
	checkConversion(t, "optional long = 5",
		func(c *jsbinding.Ctx, v goja.Value) int32 { return jsbinding.OptionalOr(c, v, long, 5) },
		row{"undefined", "5"}, row{"null", "0"}, row{"7", "7"}, row{"0", "0"})
	checkConversion(t, `optional DOMString = "d"`,
		func(c *jsbinding.Ctx, v goja.Value) string { return jsbinding.OptionalOr(c, v, str, "d") },
		row{"undefined", `"d"`}, row{"''", `""`}, row{"null", `"null"`})
	checkConversion(t, "optional [EnforceRange] octet = 1",
		func(c *jsbinding.Ctx, v goja.Value) uint8 {
			return jsbinding.OptionalOr(c, v, jsbinding.ToIntegerEnforceRange[uint8], 1)
		},
		row{"undefined", "1"}, row{"256", "TypeError"}, row{"2", "2"})
}

// From the review of CATH-99: an object is converted to a string as ToString
// converts it, by way of its primitive value. One whose primitive value is a
// Symbol is a TypeError, as a Symbol itself is, and what the object's own
// conversion throws is thrown on.
func TestToDOMString_AnObjectIsConvertedByItsPrimitive(t *testing.T) {
	rows := []row{
		{`Object(Symbol("d"))`, "TypeError"},
		{`({toString() { return Symbol("e") }})`, "TypeError"},
		{`({[Symbol.toPrimitive]() { return Symbol("f") }})`, "TypeError"},
		{`({toString() { return 7 }})`, `"7"`},
		{`({valueOf() { return 1 }})`, `"[object Object]"`},
		{`({[Symbol.toPrimitive](hint) { return hint }})`, `"string"`},
		{`[1, 2]`, `"1,2"`},
		{`new String("s")`, `"s"`},
		{`({toString() { throw new RangeError("ts") }})`, "threw RangeError: ts"},
	}
	checkConversion(t, "DOMString", jsbinding.ToDOMString[string], rows...)
	checkConversion(t, "[LegacyNullToEmptyString] DOMString", jsbinding.ToDOMStringNullEmpty[string], rows...)
}

// From the review of CATH-99: a value that is refused is not converted again
// to say so. Its conversion to a number runs once, as Web IDL has it, and the
// TypeError names the number that gave.
func TestRefusal_ConvertsTheValueOnce(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	for _, c := range []struct {
		what    string
		convert func(v goja.Value)
		value   string
		want    string
	}{
		{"[EnforceRange] long", func(v goja.Value) { jsbinding.ToIntegerEnforceRange[int32](ctx, v) }, "1e100",
			"valueOf|1e+100 is outside the range -2147483648 to 2147483647"},
		{"[EnforceRange] unsigned long long", func(v goja.Value) { jsbinding.ToIntegerEnforceRange[uint64](ctx, v) }, "-1.5",
			"valueOf|-1.5 is outside the range 0 to 9007199254740991"},
		{"[EnforceRange] octet", func(v goja.Value) { jsbinding.ToIntegerEnforceRange[uint8](ctx, v) }, "NaN",
			"valueOf|NaN is outside the range 0 to 255"},
		{"double", func(v goja.Value) { jsbinding.ToFloat[float64](ctx, v) }, "-Infinity",
			"valueOf|-Infinity is not a finite floating-point value"},
		{"float", func(v goja.Value) { jsbinding.ToFloat[float32](ctx, v) }, "1e39",
			"valueOf|1e+39 is not a finite floating-point value"},
	} {
		vm.Set("convert", func(call goja.FunctionCall) goja.Value {
			c.convert(call.Argument(0))
			return goja.Undefined()
		})
		got, err := vm.RunString(`(function () {
			var log = [];
			try {
				convert({
					valueOf() { log.push("valueOf"); return ` + c.value + ` },
					toString() { log.push("toString"); return "zz" },
				});
			} catch (e) { return log.join() + "|" + (e instanceof TypeError ? e.message : "threw " + e) }
			return log.join() + "|nothing thrown";
		})()`)
		if err != nil {
			t.Errorf("%s of %s: %v", c.what, c.value, err)
			continue
		}
		if got.String() != c.want {
			t.Errorf("%s of %s: %s, want %s", c.what, c.value, got, c.want)
		}
	}
}

// NegativeZero is the one number Go has no constant for.
func TestNegativeZero(t *testing.T) {
	if z := jsbinding.NegativeZero[float64](); z != 0 || !math.Signbit(z) {
		t.Errorf("NegativeZero[float64]() is %v", z)
	}
	if z := jsbinding.NegativeZero[float32](); z != 0 || !math.Signbit(float64(z)) {
		t.Errorf("NegativeZero[float32]() is %v", z)
	}
}

// ToNumeric makes a value a Number or a BigInt: which, and what it is, as the
// kind of the value it gives and its string.
func TestToNumeric(t *testing.T) {
	checkConversion(t, "ToNumeric", func(c *jsbinding.Ctx, v goja.Value) string {
		n := jsbinding.ToNumeric(c, v)
		kinds := map[jsbinding.Kind]string{jsbinding.KindNumber: "Number", jsbinding.KindBigInt: "BigInt"}
		return kinds[c.ArgKind(n)] + " " + n.String()
	},
		row{"5", `"Number 5"`}, row{"2.5", `"Number 2.5"`}, row{"NaN", `"Number NaN"`},
		row{"1 / -0 === -Infinity ? -0 : 1", `"Number 0"`},
		row{"7n", `"BigInt 7"`}, row{"-7n", `"BigInt -7"`},
		row{"'9'", `"Number 9"`}, row{"'x'", `"Number NaN"`}, row{"true", `"Number 1"`},
		row{"null", `"Number 0"`}, row{"undefined", `"Number NaN"`},
		row{"({ valueOf() { return 7n } })", `"BigInt 7"`},
		row{"({ valueOf() { return '8' } })", `"Number 8"`},
		row{"Symbol()", "TypeError"},
		row{"({ valueOf() { throw new RangeError('no') } })", "threw RangeError: no"},
	)
	// The sign of a zero is kept.
	ctx := newCtx()
	zero, err := ctx.VM().RunString("-0")
	if err != nil {
		t.Fatal(err)
	}
	if f := jsbinding.ToNumeric(ctx, zero).ToFloat(); f != 0 || !math.Signbit(f) {
		t.Errorf("ToNumeric(-0) is %v, want -0", f)
	}
}

// CATH-224: an argument a caller has none for, a nil goja.Value, is undefined.
func TestToAny_NoValue(t *testing.T) {
	if got := jsbinding.ToAny(newCtx(), nil); got != any(goja.Undefined()) {
		t.Errorf("ToAny(nil) = %v, want undefined", got)
	}
}
