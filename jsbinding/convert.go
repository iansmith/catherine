package jsbinding

import (
	"fmt"
	"math"
	"unsafe"

	"github.com/dop251/goja"
)

// The conversions of a JavaScript value to a Web IDL primitive type, as the
// spec's "JavaScript type mapping" has them. Each is a func(*Ctx, goja.Value) T,
// so that Nullable, Optional, OptionalOr and ConvertArgs take any of them, and
// Coerce[T] for a type that has no rule here. The generated binding chooses one
// from the IDL type: the Go type does not say whether an octet is [Clamp] or a
// float32 is unrestricted.
//
// What a script throws while its value is converted (from a valueOf or a
// toString) is thrown on to the script, and so is the TypeError for a value
// that has no conversion, a Symbol for one.

// Integer is the Go types of Web IDL's integer types, and any named for one.
type Integer interface {
	~int8 | ~int16 | ~int32 | ~int64 | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// Float is the Go types of Web IDL's floating point types.
type Float interface{ ~float32 | ~float64 }

// maxSafeInteger is 2^53 - 1, the largest integer below which every integer is
// a number of its own. A 64-bit type is held to it where a value is checked or
// saturated, whatever more the type could hold.
const maxSafeInteger = 1<<53 - 1

// two64 is 2^64, which every integer type's values wrap around at or below.
const two64 = 1 << 64

// number is ToNumber(v). A value that was not given is undefined.
func number(v goja.Value) float64 {
	if v == nil {
		return math.NaN()
	}
	return v.ToFloat()
}

// said is x as a script writes a number, for the TypeError that refuses the
// value it was converted from. The value itself is not asked again: writing it
// would run its toString, after the conversion to a number that Web IDL does
// once.
func (c *Ctx) said(x float64) string { return c.vm.ToValue(x).String() }

// bounds is the least and the greatest value an integer type has, as a number.
func bounds[T Integer]() (lower, upper float64) {
	var zero T
	bits := int(unsafe.Sizeof(zero)) * 8
	signed := ^zero < 0
	switch {
	case bits == 64 && signed:
		return -maxSafeInteger, maxSafeInteger
	case bits == 64:
		return 0, maxSafeInteger
	case signed:
		return -math.Ldexp(1, bits-1), math.Ldexp(1, bits-1) - 1
	}
	return 0, math.Ldexp(1, bits) - 1
}

// ToInteger converts v to an integer type that has neither [Clamp] nor
// [EnforceRange]: the whole part of the number, modulo 2 to the power of the
// type's width. A number that is not finite is 0.
func ToInteger[T Integer](c *Ctx, v goja.Value) T {
	x := number(v)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	// The remainder is exact, and has no more than 64 bits. A narrower type
	// keeps the low bits of it, which is the remainder at its own width, read
	// as two's complement by a signed one.
	x = math.Mod(math.Trunc(x), two64)
	if x < 0 {
		return T(-uint64(-x))
	}
	return T(uint64(x))
}

// ToIntegerClamp converts v to a [Clamp] integer type: the value of the type
// nearest to the number, a half going to the even one. NaN is 0.
func ToIntegerClamp[T Integer](c *Ctx, v goja.Value) T {
	x := number(v)
	if math.IsNaN(x) {
		return 0
	}
	lower, upper := bounds[T]()
	return T(math.RoundToEven(min(max(x, lower), upper)))
}

// ToIntegerEnforceRange converts v to an [EnforceRange] integer type: the
// whole part of the number. One that is outside the type, or not finite, is a
// TypeError.
func ToIntegerEnforceRange[T Integer](c *Ctx, v goja.Value) T {
	x := number(v)
	whole := math.Trunc(x)
	lower, upper := bounds[T]()
	if math.IsNaN(whole) || whole < lower || whole > upper {
		ThrowType(c.vm, fmt.Sprintf("%s is outside the range %s to %s", c.said(x), c.said(lower), c.said(upper)))
	}
	return T(whole)
}

// narrowed is x as a T: the float nearest to it, where T is float32, and an
// infinity for a number no float is near (one at or past 2^128 - 2^103, the
// midpoint between the largest float and 2^128).
func narrowed[T Float](x float64) T {
	var zero T
	if unsafe.Sizeof(zero) == 4 && math.Abs(x) >= 0x1.ffffffp127 {
		return T(math.Inf(int(math.Copysign(1, x))))
	}
	return T(x)
}

// ToFloat converts v to float or double: a finite number. NaN, an infinity and
// a number too large for the type are a TypeError.
func ToFloat[T Float](c *Ctx, v goja.Value) T {
	x := number(v)
	y := narrowed[T](x)
	if f := float64(y); math.IsNaN(f) || math.IsInf(f, 0) {
		ThrowType(c.vm, c.said(x)+" is not a finite floating-point value")
	}
	return y
}

// ToUnrestrictedFloat converts v to unrestricted float or unrestricted double:
// the number, NaN and the infinities among them.
func ToUnrestrictedFloat[T Float](c *Ctx, v goja.Value) T {
	return narrowed[T](number(v))
}

// Infinity is the infinity of a floating point type, for an argument's
// default value: the positive one, or the negative.
func Infinity[T Float](negative bool) T {
	if negative {
		return T(math.Inf(-1))
	}
	return T(math.Inf(1))
}

// NaN is the NaN of a floating point type, for an argument's default value.
func NaN[T Float]() T { return T(math.NaN()) }

// NegativeZero is the -0 of a floating point type, for an argument's default
// value: Go has no constant for it.
func NegativeZero[T Float]() T { return T(math.Copysign(0, -1)) }

// toStringProgram makes the function a Ctx converts an object to a string
// with: a template converts as ToString does, and is not a property a script
// can replace.
var toStringProgram = goja.MustCompile("tostring.js", "(function (v) { return `${v}` })", true)

// toNumericProgram makes the function a Ctx makes a value a Number or a BigInt
// with. Negating a value converts it as ToNumeric does, an object being asked
// for its value once, and negating what that gives is the value again. It is
// no property a script can replace.
var toNumericProgram = goja.MustCompile("tonumeric.js", "(function (v) { return -(-v) })", true)

// ToNumeric makes v a Number or a BigInt, as the language does (ToNumeric): a
// BigInt is itself, as is the primitive value of an object where that is one,
// and anything else is the Number it converts to. It is how a value is
// converted to a union that has both a numeric type and bigint. A Symbol is a
// TypeError, and what an object's own conversion throws is thrown on. No script
// runs for a value that is one of the two already.
func ToNumeric(c *Ctx, v goja.Value) goja.Value {
	switch c.ArgKind(v) {
	case KindNumber, KindBigInt:
		return v
	case KindUndefined:
		v = goja.Undefined()
	}
	n, err := c.toNumeric(goja.Undefined(), v)
	if err != nil {
		panic(err)
	}
	return n
}

// ToDOMString converts v to a string type: ToString of it, so that null is
// "null" and undefined is "undefined". A surrogate that is not half of a pair is
// kept, and the Go string is then no valid UTF-8 (WrapString is the way back).
func ToDOMString[T ~string](c *Ctx, v goja.Value) T {
	if v == nil {
		v = goja.Undefined()
	}
	// goja gives a Symbol's description for its string, where ToString throws,
	// and gives it for an object whose primitive value is a Symbol too.
	switch v.(type) {
	case *goja.Symbol:
		ThrowType(c.vm, "cannot convert a Symbol to a string")
	case *goja.Object:
		s, err := c.toString(goja.Undefined(), v)
		if err != nil {
			// What the object's own conversion threw, or the TypeError.
			panic(err)
		}
		return T(domString(s))
	}
	return T(domString(v))
}

// ToDOMStringNullEmpty converts v to a [LegacyNullToEmptyString] string type:
// the empty string for null, and ToString of anything else.
func ToDOMStringNullEmpty[T ~string](c *Ctx, v goja.Value) T {
	if v != nil && goja.IsNull(v) {
		return ""
	}
	return ToDOMString[T](c, v)
}

// ToUSVString converts v to a USVString: ToString of it, with U+FFFD in place of
// each surrogate that is not half of a pair, so the Go string is valid UTF-8.
func ToUSVString[T ~string](c *Ctx, v goja.Value) T {
	return T(USVString(string(ToDOMString[T](c, v))))
}

// ToUSVStringNullEmpty is ToDOMStringNullEmpty, to a USVString.
func ToUSVStringNullEmpty[T ~string](c *Ctx, v goja.Value) T {
	return T(USVString(string(ToDOMStringNullEmpty[T](c, v))))
}

// ToByteString converts v to a ByteString: ToString of it, which is a
// TypeError if a character of it is above U+00FF, as an unpaired surrogate is.
// The Go string holds the characters, as a DOMString's does, each of them the
// value of one byte; it is not those bytes.
func ToByteString[T ~string](c *Ctx, v goja.Value) T {
	s := ToDOMString[T](c, v)
	for _, r := range string(s) {
		if r > 0xFF {
			ThrowType(c.vm, fmt.Sprintf("a ByteString cannot hold the character %U", r))
		}
	}
	return s
}

// ToAny is the conversion to `any`: the script's value itself, a goja.Value,
// null and undefined too, as Blink takes a ScriptValue. An engine that wants
// the object behind a wrapper asks for it (Ctx.Unwrap), and one that gives the
// value back gives back what it was given.
func ToAny(_ *Ctx, v goja.Value) any {
	if v == nil {
		return goja.Undefined()
	}
	return v
}

// ToObject is the conversion to `object`: the script's object itself, as ToAny
// gives it, and a TypeError for a value that is none.
func ToObject(c *Ctx, v goja.Value) any {
	if _, ok := v.(*goja.Object); !ok {
		ThrowType(c.vm, "the value is not an object")
	}
	return v
}

// Nullable is the conversion to a nullable type whose Go type is a pointer:
// nil for null and for undefined, and convert's value of anything else.
func Nullable[T any](convert func(*Ctx, goja.Value) T) func(*Ctx, goja.Value) *T {
	return func(c *Ctx, v goja.Value) *T {
		if nullish(v) {
			return nil
		}
		out := convert(c, v)
		return &out
	}
}

// Enum is an enum type as layer 1 generates one: a string type that says
// whether it is one of the enumeration's values.
type Enum interface {
	~string
	Valid() bool
}

// EnumValue converts v to an enum type as an attribute of that type is
// assigned to: ToString of it, and whether that is one of the enumeration's
// values. An assignment of what is none does nothing.
func EnumValue[T Enum](c *Ctx, v goja.Value) (value T, ok bool) {
	value = ToDOMString[T](c, v)
	return value, value.Valid()
}

// ToEnum converts v to an enum type: ToString of it, which has to be one of
// the enumeration's values. Anything else is a TypeError.
func ToEnum[T Enum](c *Ctx, v goja.Value) T {
	value, ok := EnumValue[T](c, v)
	if !ok {
		ThrowType(c.vm, fmt.Sprintf("%q is not a value of the enumeration", USVString(string(value))))
	}
	return value
}

// Nilable is the conversion to a nullable type whose Go type has nil for null,
// a sequence, a record, an interface or an object: the zero value for null and for
// undefined, and convert's value of anything else.
func Nilable[T any](convert func(*Ctx, goja.Value) T) func(*Ctx, goja.Value) T {
	return func(c *Ctx, v goja.Value) T {
		if nullish(v) {
			var zero T
			return zero
		}
		return convert(c, v)
	}
}

// Sequence is the conversion to a sequence type, a frozen array's included:
// what the value's iterator yields, each converted by convert, the conversion
// of the element's type. A value that is no object, or has no Symbol.iterator
// method, is a TypeError. The slice is not nil, which is what a nullable
// sequence is for null (Nilable).
//
// The iterator is run to its end before the first element is converted, where
// Web IDL converts each as it is yielded: a script can tell only by what its
// own iterator and its own valueOf do in between.
func Sequence[T any](convert func(*Ctx, goja.Value) T) func(*Ctx, goja.Value) []T {
	return func(c *Ctx, v goja.Value) []T {
		// The iterator is asked for once, here: a getter gives one answer.
		var values []goja.Value
		ok := false
		if obj, isObject := v.(*goja.Object); isObject {
			if iter := obj.GetSymbol(goja.SymIterator); !nullish(iter) {
				values, ok = c.yielded(obj, iter)
			}
		}
		if !ok {
			ThrowType(c.vm, "the value is not a sequence: it is not an object that can be iterated")
		}
		out := make([]T, len(values))
		for i, value := range values {
			out[i] = convert(c, value)
		}
		return out
	}
}

// Record is the conversion to a record type: an entry for each own enumerable
// property of the value, in the object's own order, the key converted by key
// and what the property holds by value, the conversions of the record's two
// types. Each property is asked for in its turn, so that what reading one
// removes is no entry, and of two keys that convert to one the later is the
// entry. A value that is no object is a TypeError, and so is a property whose
// key is a Symbol, which no string type has a conversion for. The map is not
// nil, which is what a nullable record is for null (Nilable).
func Record[K ~string, V any](key func(*Ctx, goja.Value) K, value func(*Ctx, goja.Value) V) func(*Ctx, goja.Value) map[K]V {
	return func(c *Ctx, v goja.Value) map[K]V {
		obj, isObject := v.(*goja.Object)
		if !isObject {
			ThrowType(c.vm, "the value is not a record: it is not an object")
		}
		out := map[K]V{}
		var k K
		c.eachProperty(obj,
			func(name goja.Value) { k = key(c, name) },
			func(held goja.Value) { out[k] = value(c, held) })
		return out
	}
}

// Given converts v, the value of an optional argument that declares no
// default, where every value of T is one a script can give: nil if the argument
// was not given, or given as undefined, and a pointer to convert's value
// otherwise. null is a value.
func Given[T any](c *Ctx, v goja.Value, convert func(*Ctx, goja.Value) T) *T {
	if v == nil || goja.IsUndefined(v) {
		return nil
	}
	out := convert(c, v)
	return &out
}

// Optional converts v, the value of an optional argument whose default is the
// zero value of T, or that declares none where the zero value is none a script
// can give: the zero value if the argument was not given, or given as
// undefined, and convert's value otherwise.
func Optional[T any](c *Ctx, v goja.Value, convert func(*Ctx, goja.Value) T) T {
	var zero T
	return OptionalOr(c, v, convert, zero)
}

// OptionalOr converts v, the value of an optional argument whose default is
// def: def if the argument was not given, or given as undefined, and
// convert's value otherwise. null is a value.
func OptionalOr[T any](c *Ctx, v goja.Value, convert func(*Ctx, goja.Value) T, def T) T {
	if v == nil || goja.IsUndefined(v) {
		return def
	}
	return convert(c, v)
}

// ConvertArgs converts the arguments of a call from index from on, each with
// convert: the values of a variadic argument. It is nil where there are none.
func ConvertArgs[T any](c *Ctx, args []goja.Value, from int, convert func(*Ctx, goja.Value) T) []T {
	if from >= len(args) {
		return nil
	}
	out := make([]T, 0, len(args)-from)
	for _, a := range args[from:] {
		out = append(out, convert(c, a))
	}
	return out
}

// RequireArgs throws a TypeError unless a call of what, which was given a
// number of arguments, was given as many as it requires. The generated binding
// calls it before it converts any of them.
func (c *Ctx) RequireArgs(given, required int, what string) {
	if given < required {
		ThrowType(c.vm, fmt.Sprintf("%s: %d argument(s) required, but only %d present", what, required, given))
	}
}
