package codegen

import (
	"fmt"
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
func conversionOf(t *webidl.IDLType, on []*webidl.ExtAttr, tm typemap.Mapper) conversion {
	goType := goTypeOf(t, tm)
	if heldAsAny(goType) {
		return ""
	}
	u, nullable := tm.NonNull(t)
	held, rule := goTypeOf(u, tm), ""
	says := ParseExtAttrs(slices.Concat(on, tm.TypeExtAttrs(t)), nil)
	switch {
	case held == "string":
		rule = "ToDOMString"
		if says.LegacyNullToEmptyString {
			rule = "ToDOMStringNullEmpty"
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
		// rest (an enum, a dictionary, an interface, a sequence) go by the
		// Go type, as goja converts to it: theirs are CATH-89's and CATH-140's.
		return conversion("rt.Coerce[" + goType + "]")
	}
	fn := fmt.Sprintf("rt.%s[%s]", rule, held)
	if nullable {
		fn = "rt.Nullable(" + fn + ")"
	}
	return conversion(fn)
}

// floatGoTypes is the Go types of Web IDL's floating point numbers.
var floatGoTypes = map[string]bool{"float32": true, "float64": true}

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
func defaultLit(arg *webidl.Argument, tm typemap.Mapper) string {
	u, nullable := tm.NonNull(arg.IDLType)
	if arg.Default == nil || u == nil {
		return ""
	}
	held, lit := goTypeOf(u, tm), ""
	switch arg.Default.Kind {
	case webidl.CVString:
		if held == "string" || tm.Enum(u) {
			lit = strconv.Quote(arg.Default.String)
		}
	case webidl.CVBoolean:
		if held == "bool" {
			lit = strconv.FormatBool(arg.Default.Bool)
		}
	case webidl.CVNumber:
		if numericGoTypes[held] {
			lit = arg.Default.Number
		}
	case webidl.CVInfinity:
		if floatGoTypes[held] {
			lit = fmt.Sprintf("rt.Infinity[%s](%t)", held, arg.Default.Negative)
		}
	case webidl.CVNaN:
		if floatGoTypes[held] {
			lit = fmt.Sprintf("rt.NaN[%s]()", held)
		}
	}
	if lit != "" && nullable {
		return fmt.Sprintf("new(%s(%s))", held, lit)
	}
	return lit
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
