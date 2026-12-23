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
// being the Go type. It is "" for a value held as `any`, which is unwrapped to
// the object behind it (rt.Ctx.Unwrap).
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
	u, nullable := tm.NonNull(t)
	if u != nil && u.Union {
		return unionConversion(t, tm)
	}
	goType := goTypeOf(t, tm)
	if heldAsAny(goType) {
		return ""
	}
	// What has nil for null in Go, a sequence, a record and an interface, is
	// made nullable by rt.Nilable; what has not, by rt.Nullable, a pointer to
	// it.
	orNull := func(by, fn string) conversion {
		if nullable {
			fn = fmt.Sprintf("rt.%s(%s)", by, fn)
		}
		return conversion(fn)
	}
	switch {
	case u.IsSequenceLike():
		return orNull("Nilable", fmt.Sprintf("rt.Sequence(%s)", conversionOf(u.Subtypes[0], nil, tm).kept()))
	case u.Generic == "record":
		return orNull("Nilable", fmt.Sprintf("rt.Record(%s, %s)",
			conversionOf(u.Subtypes[0], nil, tm), conversionOf(u.Subtypes[1], nil, tm).kept()))
	}
	held, rule := goTypeOf(u, tm), ""
	// The runtime's own interface is left to goja until an exception a script
	// made can be told from any other object (CATH-143).
	if def, _ := tm.Interface(u); def != nil {
		if name := def.Primary.(*webidl.Interface).Name; name != runtimeDOMException {
			return orNull("Nilable", fmt.Sprintf("rt.ToInterface[%s](%q)", held, name))
		}
	}
	says := ParseExtAttrs(slices.Concat(on, tm.TypeExtAttrs(t)), nil)
	switch {
	case tm.Enum(u):
		rule = "ToEnum"
	case held == "string":
		switch {
		case u.Base == "ByteString":
			rule = "ToByteString"
		case says.LegacyNullToEmptyString:
			rule = "ToDOMStringNullEmpty"
		default:
			// A USVString's too: a Go string holds no unpaired surrogate.
			rule = "ToDOMString"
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
		// rest (a dictionary, a callback) go by the Go type, as goja
		// converts to it: theirs are CATH-89's.
		return conversion("rt.Coerce[" + goType + "]")
	}
	return orNull("Nullable", fmt.Sprintf("rt.%s[%s]", rule, held))
}

// unionConversion is the conversion to the union type t, a typedef of one or
// a nullable one: a function that asks what the value is and converts it as
// the member that is the type of such a value. The Go value is held as `any`,
// and is the member's own Go value.
//
// What is asked, and in what order, is what overload resolution asks to tell
// apart overloads that each take one of the members (resolutionTests): Web
// IDL's two algorithms ask the same things of a value, but that to a union a
// buffer is of the one buffer type it is. A value no member is the type of is
// refused.
func unionConversion(t *webidl.IDLType, tm typemap.Mapper) conversion {
	a := argTypeOf(t, tm)
	var sw strings.Builder
	// Null and undefined are null where the union includes a nullable type,
	// and undefined is itself where undefined is a member. Either is nil.
	var takers []overloadSig
	undefined := false
	for _, m := range a.members {
		if m.cat == catUndefined {
			undefined = true
			continue
		}
		takers = append(takers, overloadSig{types: []argType{{members: []memberType{m}}}, required: 1, decl: len(takers)})
	}
	switch {
	case a.nullable:
		sw.WriteString("case goja.IsNull(v) || goja.IsUndefined(v):\nreturn nil\n")
	case undefined:
		sw.WriteString("case goja.IsUndefined(v):\nreturn nil\n")
	}
	// A member that is itself held as `any` (a buffer source type, which has
	// no Go type yet, `object`, a name nothing defines) stays what goja makes
	// of it, as a union with a name was before it had a conversion: the engine
	// object behind a wrapper, a typed array's elements, a plain object's
	// properties.
	converted := func(s overloadSig) string {
		m := s.types[0].members[0]
		return conversionOf(m.of, m.on, tm).kept().of("c", "v")
	}
	// Tests one after another that lead to one conversion are one case: the
	// buffer source types, each its own member, are all converted alike.
	tests, otherwise := resolutionTests("c", takers, 0, true)
	for _, run := range groupRuns(tests, func(t overloadTest) string { return converted(t.sig) }) {
		var conds []string
		for _, test := range run {
			conds = append(conds, test.conds...)
		}
		fmt.Fprintf(&sw, "case %s:\nreturn %s\n", strings.Join(conds, ", "), converted(run[0].sig))
	}
	body := ""
	if sw.Len() > 0 {
		body = "switch {\n" + sw.String() + "}\n"
	}
	if otherwise != nil {
		body += "return " + converted(*otherwise) + "\n"
	} else {
		body += fmt.Sprintf("rt.ThrowType(c.VM(), %q)\nreturn nil\n", "the value is of no type of the union "+t.String())
	}
	return conversion("func(c *rt.Ctx, v goja.Value) any {\n" + body + "}")
}

// floatGoTypes is the Go types of Web IDL's floating point numbers.
var floatGoTypes = map[string]bool{"float32": true, "float64": true}

// kept is c, except that a value held as `any` stays what goja makes of it (a
// string is a string), where as an operation's argument it is unwrapped to
// the object behind it and is nil for anything else. It is how the value
// assigned through a setter and the arguments of the members maplike and
// setlike add were converted before there were conversions, and CATH-89's to
// settle.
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

// each is the expression for the arguments of a call from position from on,
// each converted: what a variadic argument is given, as a slice.
func (c conversion) each(ctx string, from int) string {
	if c == "" {
		c = "(*rt.Ctx).Unwrap"
	}
	return fmt.Sprintf("rt.ConvertArgs(%s, call.Arguments, %d, %s)", ctx, from, c)
}

// callArgs is the expressions for the values a call gives params, each
// converted from the argument at its position (undefined where the call has
// none). ctx is the expression for the runtime context.
//
// An optional argument that is not given, or is given as undefined, is not
// converted: it is the default it declares, or the zero value of its type. A
// variadic one (always the last in Web IDL) is a slice of every argument from
// its position on.
func callArgs(ctx string, params []ifaceParam) []string {
	args := make([]string, len(params))
	for i, p := range params {
		v := fmt.Sprintf("call.Argument(%d)", i)
		switch {
		case p.variadic:
			args[i] = p.conv.each(ctx, i)
		case !p.optional || p.conv == "":
			// What is unwrapped is nil when it is not given, and has no
			// default the generator can write (a union's, or any's).
			args[i] = p.conv.of(ctx, v)
		case p.deflt == "":
			args[i] = fmt.Sprintf("rt.Optional(%s, %s, %s)", ctx, v, p.conv)
		default:
			args[i] = fmt.Sprintf("rt.OptionalOr(%s, %s, %s, %s)", ctx, v, p.conv, p.deflt)
		}
	}
	return args
}

// defaultLit is the Go expression for the default value arg declares, where
// it is one a Go value of the argument's type can be written as: a number for
// a number, a string for a string or an enum, a boolean for a boolean. For a
// nullable type it is a pointer to one. There is none ("") for null, [] and
// {}, which are each the zero value of the type they are a default for.
//
// valid is false for a number that is not a value of the argument's numeric
// type (256 for an octet, 1.5 for a long), which IDL does not allow: there is
// no expression for it either.
//
// A union's default is a value of the member it is written as, held as `any`:
// the first member the default is a value of. There a default of [] or {} is
// written too, as an empty value of the sequence or the dictionary member,
// since nil is what null is.
func defaultLit(arg *webidl.Argument, tm typemap.Mapper) (lit string, valid bool) {
	u, nullable := tm.NonNull(arg.IDLType)
	if arg.Default == nil || u == nil {
		return "", true
	}
	if u.Union {
		return unionDefaultLit(arg.Default, argTypeOf(arg.IDLType, tm), tm)
	}
	held := goTypeOf(u, tm)
	lit, valid = scalarLit(arg.Default, u, held, tm)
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
func unionDefaultLit(d *webidl.ConstValue, a argType, tm typemap.Mapper) (lit string, valid bool) {
	for _, m := range a.members {
		if m.of == nil {
			continue
		}
		held := goTypeOf(m.of, tm)
		switch {
		case d.Kind == webidl.CVSequence && m.cat == catSequence, d.Kind == webidl.CVDictionary && m.dictionary:
			return fmt.Sprintf("any(%s{})", held), true
		case d.Kind == webidl.CVSequence, d.Kind == webidl.CVDictionary:
			continue
		}
		lit, valid := scalarLit(d, m.of, held, tm)
		switch {
		case !valid:
			return "", false
		case lit == "":
		case held == "string", held == "bool":
			// The constant is of the type as it stands.
			return fmt.Sprintf("any(%s)", lit), true
		default:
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

// requiredCount is how many of args a call has to give: those neither
// optional nor variadic.
func requiredCount(args []*webidl.Argument) int {
	n := 0
	for _, arg := range args {
		if !arg.Optional && !arg.Variadic {
			n++
		}
	}
	return n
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
