package codegen

import (
	"fmt"
	"go/constant"
	"go/token"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// conversion is how the binding makes the Go value of one IDL type from what a
// script passes for it: an expression for a func(*rt.Ctx, goja.Value) T, T
// being the Go type. It is "" for a value whose own type is a promise or a
// name with no Go type, which is unwrapped to the object behind it
// (rt.Ctx.Unwrap). `any`, `object` and a union are held as a Go `any` too, and
// have a conversion (scriptValue, unionConversion).
//
// It is chosen from the IDL type, not from the Go type the value ends up as:
// the Go type has lost what tells `[Clamp] octet` from `octet`, and `float`
// from `unrestricted float`.
type conversion string

// conversionOf is the conversion to the IDL type t. on is the extended
// attributes of what is being given a value, an argument or an attribute:
// `[Clamp] octet a` puts [Clamp] on the argument. Those the type itself has,
// and those of each typedef that names it, count as well.
//
// A sequence's and a record's are built from the conversion of what it holds,
// so that each element is converted by the rule of its own type.
func conversionOf(t *webidl.IDLType, on []*webidl.ExtAttr, tm typemap.Mapper) conversion {
	return conversionWithin(t, on, tm, nil)
}

// conversionWithin is conversionOf for a type met while the conversion of a
// union is being built: within is the unions it is inside of, each known by
// its first member (see argType.add), so that one that holds itself comes to
// an end.
func conversionWithin(t *webidl.IDLType, on []*webidl.ExtAttr, tm typemap.Mapper, within []*webidl.IDLType) conversion {
	u, nullable := tm.NonNull(t)
	kinds, isBuffer := tm.BufferSource(t)
	if u != nil && u.Union && !isBuffer {
		return unionConversion(t, u, tm, within)
	}
	if fn := scriptValue(u); fn != "" {
		if nullable {
			fn = fmt.Sprintf("rt.Nilable(%s)", fn)
		}
		return conversion(fn)
	}
	goType := goTypeOf(t, tm)
	if heldAsAny(goType) {
		return ""
	}
	// What has nil for null in Go, a sequence, a record, an interface and a
	// callback function, is made nullable by rt.Nilable; what has not, by
	// rt.Nullable, a pointer to it.
	orNull := func(by, fn string) conversion {
		if nullable {
			fn = fmt.Sprintf("rt.%s(%s)", by, fn)
		}
		return conversion(fn)
	}
	switch {
	case isBuffer:
		// One of the buffer source types, or a union of nothing but them,
		// which is no union to Go: the struct of any of them.
		return orNull("Nullable", bufferConversion(goTypeOf(u, tm), kinds))
	case u.IsSequenceLike():
		return orNull("Nilable", fmt.Sprintf("rt.Sequence(%s)", conversionWithin(u.Subtypes[0], nil, tm, within).kept()))
	case u.Generic == "record":
		return orNull("Nilable", fmt.Sprintf("rt.Record(%s, %s)",
			conversionWithin(u.Subtypes[0], nil, tm, within), conversionWithin(u.Subtypes[1], nil, tm, within).kept()))
	}
	held, rule := goTypeOf(u, tm), ""
	if dictionaryOf(u, tm) != nil {
		return orNull("Nullable", dictionaryConverter(held))
	}
	if callbackFunctionOf(u, tm) != nil {
		// Only a function, whatever the callback is declared: the rule of
		// [LegacyTreatNonObjectAsNull] is an attribute's (assigned).
		return orNull("Nilable", fmt.Sprintf("rt.ToCallback[%s, %s]", held, callbackAdapter(held)))
	}
	if op := callbackOperationOf(u, tm); op != nil {
		// Any object, and the operation is what a script names it by.
		return orNull("Nilable", fmt.Sprintf("rt.ToCallbackInterface[%s, %s](%q)", held, callbackAdapter(held), op.Name))
	}
	if def, _ := tm.Interface(u); def != nil {
		return orNull("Nilable", fmt.Sprintf("rt.ToInterface[%s](%q)", held, def.Primary.(*webidl.Interface).Name))
	}
	says := ParseExtAttrs(slices.Concat(on, tm.TypeExtAttrs(t)), nil)
	switch {
	case tm.Enum(u):
		rule = "ToEnum"
	case held == "string":
		switch {
		case u.Base == "ByteString":
			rule = "ToByteString"
		case u.Base == "USVString":
			rule = "ToUSVString"
		default:
			rule = "ToDOMString"
		}
		if says.LegacyNullToEmptyString && u.Base != "ByteString" {
			rule += "NullEmpty"
		}
	case floatGoTypes[held]:
		rule = "ToFloat"
		if strings.HasPrefix(u.Base, "unrestricted ") {
			rule = "ToUnrestrictedFloat"
		}
	case numericGoTypes[held]:
		switch {
		case says.EnforceRange:
			rule = "ToIntegerEnforceRange"
		case says.Clamp:
			rule = "ToIntegerClamp"
		default:
			rule = "ToInteger"
		}
	default:
		// A boolean is ToBoolean, which is what goja does for a bool. The
		// rest (a callback interface with more than one operation) go by
		// the Go type, as goja converts to it.
		return conversion("rt.Coerce[" + goType + "]")
	}
	return orNull("Nullable", fmt.Sprintf("rt.%s[%s]", rule, held))
}

// scriptValue is the conversion to u where that is `any` or `object`, whose
// value is the script's own, not converted: "" for any other type.
func scriptValue(u *webidl.IDLType) string {
	if u == nil {
		return ""
	}
	switch u.Base { // empty for a generic type and a union
	case "any":
		return "rt.ToAny"
	case "object":
		return "rt.ToObject"
	}
	return ""
}

// unionConversion is the conversion to the union type t, a typedef of one or
// a nullable one, u being the union itself: a function that asks what the
// value is and converts it as the member that is the type of such a value.
// The Go value is held as `any`, and is the member's own Go value.
//
// What is asked, and in what order, is what overload resolution asks to tell
// apart overloads that each take one of the members (resolutionTests): Web
// IDL's two algorithms ask the same things of a value, but for two. To a union
// a buffer is of the one buffer type it is. And where a union has a numeric
// type and bigint and no string type, what is left once every other member
// has been asked for is made a Number or a BigInt (rt.ToNumeric) and is the
// member it then is, where overload resolution takes it for the number. A
// value no member is the type of is refused.
//
// A dictionary member is converted as the dictionary is anywhere
// (dictionaryConverter): null and undefined are the dictionary with nothing
// given, where the union has no nullable type, and of an object only the
// dictionary's members are read.
//
// A union met inside itself (within), in a sequence or a record it holds, is
// left as goja makes it: the conversion is written where it is used, and
// cannot call itself.
func unionConversion(t, u *webidl.IDLType, tm typemap.Mapper, within []*webidl.IDLType) conversion {
	if len(u.Subtypes) == 0 || slices.Contains(within, u.Subtypes[0]) {
		return "rt.Coerce[any]"
	}
	within = append(slices.Clip(within), u.Subtypes[0])
	a := argTypeOf(t, tm)

	// One taker for the members that are converted alike, gives[i] being what
	// takers[i] makes of the value: the buffer source types, each its own
	// member, are one question and one conversion.
	var takers []overloadSig
	var gives []string
	taker := func(give string) int {
		i := slices.Index(gives, give)
		if i < 0 {
			i = len(takers)
			gives = append(gives, give)
			takers = append(takers, overloadSig{types: make([]argType, 1), optional: make([]bool, 1), decl: i})
		}
		return i
	}
	// Null and undefined are null where the union includes a nullable type,
	// and undefined is itself where undefined is a member: nil either way.
	// Asked as an overload's are, of one that takes null, and that declares
	// its argument optional where undefined is a member.
	if undefined := a.has(catUndefined); a.nullable || undefined {
		null := &takers[taker("nil")]
		null.types[0].nullable = a.nullable
		if undefined {
			null.optional[0] = true
		}
	}
	for _, m := range a.members {
		if m.cat == catUndefined {
			continue
		}
		// A member with no Go type (a name nothing defines) stays what goja
		// makes of it, as a union with a name was before it had a conversion:
		// the engine object behind a wrapper, a plain object's properties.
		var give conversion
		if _, isBuffer := tm.BufferSource(m.of); isBuffer {
			// What is asked says the value is of one of the union's buffer
			// source types: they are converted alike, by one taker.
			give = conversion(bufferConversion(goTypeOf(m.of, tm), nil))
		} else {
			give = conversionWithin(m.of, m.on, tm, within).kept()
		}
		i := taker(give.of("c", "v"))
		takers[i].types[0].members = append(takers[i].types[0].members, m)
	}

	var body strings.Builder
	tests, otherwise := resolutionTests("c", takers, 0, true)
	for _, test := range tests {
		fmt.Fprintf(&body, "case %s:\nreturn %s\n", strings.Join(test.conds, ", "), gives[test.sig.decl])
	}
	last := fmt.Sprintf("rt.ThrowType(c.VM(), %q)\nreturn nil\n", "the value is of no type of the union "+t.String())
	if otherwise != nil {
		last = "return " + gives[otherwise.decl] + "\n"
		// What is left is the number, unless the value it is made is a BigInt.
		if bigint := takerOf(takers, catBigInt); bigint >= 0 && otherwise.types[0].has(catNumeric) {
			last = fmt.Sprintf("v = rt.ToNumeric(c, v)\nif c.ArgKind(v) == rt.KindBigInt {\nreturn %s\n}\n", gives[bigint]) + last
		}
	}
	if body.Len() > 0 {
		last = "switch {\n" + body.String() + "}\n" + last
	}
	return conversion("func(c *rt.Ctx, v goja.Value) any {\n" + last + "}")
}

// bufferConversion is the conversion to held, the struct of a buffer source,
// of an object of one of the types named: of any, which is rt.ToBuffer with
// none named, where none is named here or those named are every type there
// are objects of (goja has no shared buffer).
func bufferConversion(held string, types []string) string {
	for _, name := range webidl.BufferSourceTypes {
		if len(types) > 0 && name != "SharedArrayBuffer" && !slices.Contains(types, name) {
			return fmt.Sprintf("rt.ToBuffer[%s](%s)", held, quotedList(types))
		}
	}
	return fmt.Sprintf("rt.ToBuffer[%s]()", held)
}

// takerOf is the index of the first of takers that has a member of the
// category cat, or -1.
func takerOf(takers []overloadSig, cat typeCategory) int {
	return slices.IndexFunc(takers, func(s overloadSig) bool { return s.types[0].has(cat) })
}

// floatGoTypes is the Go types of Web IDL's floating point numbers.
var floatGoTypes = map[string]bool{"float32": true, "float64": true}

// kept is c, except that a value of a type with no conversion stays what goja
// makes of it (a string is a string), where as an operation's argument it is
// unwrapped to the object behind it and is nil for anything else. It is how
// the value assigned through a setter and the arguments of the members maplike
// and setlike add were converted before there were conversions, and CATH-89's
// to settle.
func (c conversion) kept() conversion {
	if c == "" {
		return "rt.Coerce[any]"
	}
	return c
}

// of is the expression for v, a goja.Value expression, converted. ctx is the
// expression for the runtime context.
func (c conversion) of(ctx, v string) string {
	if c == "" {
		return fmt.Sprintf("%s.Unwrap(%s)", ctx, v)
	}
	return fmt.Sprintf("%s(%s, %s)", c, ctx, v)
}

// orUnwrap is the conversion as a func to pass on: what unwraps, for none.
func (c conversion) orUnwrap() conversion {
	if c == "" {
		return "(*rt.Ctx).Unwrap"
	}
	return c
}

// each is the expression for the arguments of a call from position from on,
// each converted: what a variadic argument is given, as a slice.
func (c conversion) each(ctx string, from int) string {
	return fmt.Sprintf("rt.ConvertArgs(%s, call.Arguments, %d, %s)", ctx, from, c.orUnwrap())
}

// callArgs is the expressions for the values a call gives params, each
// converted from the argument at its position (undefined where the call has
// none). ctx is the expression for the runtime context.
//
// An optional argument that is not given, or is given as undefined, is not
// converted: it is the default it declares, and where it declares none, nil
// for one that is a pointer (absentAsPointer) and the zero value of its type
// for any other.
// One whose default is {} for a type that makes that of undefined is not
// optional here (buildParams), and is converted whatever is given. A variadic
// one (always the last in Web IDL) is a slice of every argument from its
// position on.
func callArgs(ctx string, params []ifaceParam) []string {
	args := make([]string, len(params))
	for i, p := range params {
		v := fmt.Sprintf("call.Argument(%d)", i)
		switch {
		case p.variadic:
			args[i] = p.conv.each(ctx, i)
		case p.pointer:
			args[i] = fmt.Sprintf("rt.Given(%s, %s, %s)", ctx, v, p.conv.orUnwrap())
		case !p.optional || p.conv == "":
			// What is unwrapped is nil when it is not given, and has no
			// default the generator can write.
			args[i] = p.conv.of(ctx, v)
		case p.deflt == "":
			args[i] = fmt.Sprintf("rt.Optional(%s, %s, %s)", ctx, v, p.conv)
		default:
			args[i] = fmt.Sprintf("rt.OptionalOr(%s, %s, %s, %s)", ctx, v, p.conv, p.deflt)
		}
	}
	return args
}

// defaultLit is the Go expression for the default value d that an argument or
// a dictionary member of type t declares, where it is one a Go value of the
// type can be written as: a number for
// a number, a string for a string or an enum, a boolean for a boolean. For a
// nullable type it is a pointer to one. There is none ("") for null, [] and
// {}, which are each the zero value of the type they are a default for, but
// that null is goja's for `any`.
//
// valid is false for a number that is not a value of the argument's numeric
// type (256 for an octet, 1.5 for a long), which IDL does not allow: there is
// no expression for it either.
//
// A union's default is a value of the member it is written as, held as `any`:
// the first member the default is a value of. There a default of [] or {} is
// written too, as an empty value of the sequence or the dictionary member,
// since nil is what null is.
func defaultLit(t *webidl.IDLType, d *webidl.ConstValue, tm typemap.Mapper) (lit string, valid bool) {
	u, nullable := tm.NonNull(t)
	if d == nil || u == nil {
		return "", true
	}
	if u.Union {
		return unionDefaultLit(d, argTypeOf(t, tm), tm)
	}
	held := goTypeOf(u, tm)
	lit, valid = scalarLit(d, u, held, tm)
	if lit != "" && nullable {
		return fmt.Sprintf("new(%s(%s))", held, lit), true
	}
	return lit, valid
}

// scalarLit is the Go expression for the default d as a value of u, a type
// that is not nullable and whose Go type is held: "" where d is not a value
// of such a type, and valid false where it is a number the type cannot hold.
func scalarLit(d *webidl.ConstValue, u *webidl.IDLType, held string, tm typemap.Mapper) (lit string, valid bool) {
	switch d.Kind {
	case webidl.CVNull:
		// The null of `any` is a value a script can give. That of a nullable
		// type is the zero value of its Go type.
		if u.Base == "any" {
			lit = "any(goja.Null())"
		}
	case webidl.CVString:
		if held == "string" || tm.Enum(u) {
			lit = strconv.Quote(d.String)
		}
	case webidl.CVBoolean:
		if held == "bool" {
			lit = strconv.FormatBool(d.Bool)
		}
	case webidl.CVNumber:
		if numericGoTypes[held] {
			if lit = numberLit(d.Number, held); lit == "" {
				return "", false
			}
		}
	case webidl.CVInfinity:
		if floatGoTypes[held] {
			lit = fmt.Sprintf("rt.Infinity[%s](%t)", held, d.Negative)
		}
	case webidl.CVNaN:
		if floatGoTypes[held] {
			lit = fmt.Sprintf("rt.NaN[%s]()", held)
		}
	}
	return lit, true
}

// unionDefaultLit is the Go expression for the default d of an argument whose
// type is the union a: see defaultLit.
func unionDefaultLit(d *webidl.ConstValue, a argType, tm typemap.Mapper) (string, bool) {
	for _, m := range a.members {
		held := goTypeOf(m.of, tm)
		// [] is a sequence with no element, and {} a record with no entry or
		// a dictionary: one that undefined is not converted to, or the
		// argument would be converted instead (convertsUndefined).
		empty := d.Kind == webidl.CVSequence && m.cat == catSequence ||
			d.Kind == webidl.CVDictionary && (m.dictionary || m.of.Generic == "record")
		if empty {
			return fmt.Sprintf("any(%s{})", held), true
		}
		if lit, valid := scalarLit(d, m.of, held, tm); !valid {
			return "", false
		} else if lit != "" {
			return fmt.Sprintf("any(%s(%s))", held, lit), true
		}
	}
	return "", true
}

// numberLit is the Go expression for the number IDL writes as text, as a
// value of the Go numeric type held: "" where it is not a value of that type.
// IDL writes an integer as Go does (decimal, 0x hexadecimal, octal with a
// leading 0) and a decimal as Go does, so the text itself is the expression,
// except for a zero written with a minus sign for a floating point type.
//
// Whether the text is a value of the type is the Go compiler's own ruling
// (go/constant), since it is the compiler that is given the expression. IDL
// is the stricter in one thing: a decimal is no integer, whatever its value.
func numberLit(text, held string) string {
	digits, negative := strings.CutPrefix(text, "-")
	isFloat := floatGoTypes[held]
	x := constant.MakeFromLiteral(digits, token.INT, 0)
	if x.Kind() == constant.Unknown && isFloat {
		x = constant.MakeFromLiteral(digits, token.FLOAT, 0)
	}
	if x.Kind() == constant.Unknown {
		return ""
	}
	bits := uint(64)
	switch held {
	case "int8", "uint8":
		bits = 8
	case "int16", "uint16":
		bits = 16
	case "int32", "uint32", "float32":
		bits = 32
	}
	if isFloat {
		f, _ := constant.Float64Val(x)
		if bits == 32 {
			f32, _ := constant.Float32Val(x)
			f = float64(f32)
		}
		switch {
		case math.IsInf(f, 0):
			return ""
		case f == 0 && negative:
			return fmt.Sprintf("rt.NegativeZero[%s]()", held)
		}
		return text
	}
	// How far from zero the type reaches: one further below it than above,
	// where it has a sign, and not below it at all where it has none.
	reach, isZero := constant.Shift(constant.MakeInt64(1), token.SHL, bits), constant.Sign(x) == 0
	if !strings.HasPrefix(held, "u") {
		reach = constant.Shift(reach, token.SHR, 1)
	} else if negative && !isZero {
		return ""
	}
	if constant.Compare(x, token.LSS, reach) || negative && constant.Compare(x, token.EQL, reach) {
		return text
	}
	return ""
}

// fewestRequired is the fewest arguments any of overloads requires, which is
// how many the function for them says it takes: args is the arguments one
// declares. There is at least one overload.
func fewestRequired[T any](overloads []T, args func(T) []*webidl.Argument) int {
	fewest := webidl.RequiredCount(args(overloads[0]))
	for _, o := range overloads[1:] {
		fewest = min(fewest, webidl.RequiredCount(args(o)))
	}
	return fewest
}

// operationArgs and constructorArgs are what fewestRequired is given.
func operationArgs(op *webidl.Operation) []*webidl.Argument    { return op.Arguments }
func constructorArgs(c *webidl.Constructor) []*webidl.Argument { return c.Arguments }

// refuseWith is how a function of the bindings refuses a call no overload
// accepts (overloadSwitch): the statements that throw the TypeError whose
// message they are given, and return result, which nothing reads.
func refuseWith(result string) func(msg string) string {
	return func(msg string) string {
		return fmt.Sprintf("rt.ThrowType(ctx.VM(), %q)\nreturn %s\n", msg, result)
	}
}

// requireArgs is the statement that refuses a call with fewer arguments than
// required, as what names the callee in the TypeError. It is nothing where no
// argument is required.
func requireArgs(ctx string, required int, what string) string {
	if required == 0 {
		return ""
	}
	return fmt.Sprintf("%s.RequireArgs(len(call.Arguments), %d, %q)\n", ctx, required, what)
}
