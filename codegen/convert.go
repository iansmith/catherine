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
// script passes for it. It is chosen from the IDL type, not from the Go type
// the value ends up as: the Go type has lost what tells `[Clamp] octet` from
// `octet`, and `float` from `unrestricted float`.
type conversion struct {
	// fn is an expression for a func(*rt.Ctx, goja.Value) T, T being goType.
	// It is "" for a value held as `any`, which is unwrapped to the object
	// behind it (rt.Ctx.Unwrap).
	fn     string
	goType string
	// ruled says fn is the rule Web IDL has for the type (a number or a
	// string), and not goja's conversion to the Go type (rt.Coerce).
	ruled bool
	// pointer says the type is nullable, and the conversion makes nil of
	// undefined: an optional argument with no default needs nothing more.
	pointer bool
}

// conversionOf is the conversion to the IDL type t. on is the extended
// attributes of what is being given a value, an argument or an attribute:
// `[Clamp] octet a` puts [Clamp] on the argument. Those the type itself has,
// and those of each typedef that names it, count as well.
func conversionOf(t *webidl.IDLType, on []*webidl.ExtAttr, tm typemap.Mapper) conversion {
	goType := goTypeOf(t, tm)
	u, nullable := tm.NonNull(t)
	if u == nil || heldAsAny(goType) {
		return conversionTo(goType)
	}
	says := ParseExtAttrs(append(slices.Clone(on), tm.TypeExtAttrs(t)...), nil)
	rule := ""
	switch held := goTypeOf(u, tm); {
	case held == "string":
		rule = "ToDOMString"
		if says.LegacyNullToEmptyString {
			rule = "ToDOMStringNullEmpty"
		}
	case held == "float32" || held == "float64":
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
		// rest (an enum, a dictionary, an interface, a sequence) are
		// CATH-89's.
		return conversionTo(goType)
	}
	c := conversion{fn: fmt.Sprintf("rt.%s[%s]", rule, goTypeOf(u, tm)), goType: goType, ruled: true, pointer: nullable}
	if nullable {
		c.fn = "rt.Nullable(" + c.fn + ")"
	}
	return c
}

// conversionTo is the conversion that goes by the Go type alone: a value held
// as `any` is unwrapped to the impl behind it, and anything else is what goja
// makes of it for the type (rt.Coerce).
func conversionTo(goType string) conversion {
	if heldAsAny(goType) {
		return conversion{goType: goType}
	}
	return conversion{fn: "rt.Coerce[" + goType + "]", goType: goType}
}

// of is the expression for v, a goja.Value expression, converted. ctx is the
// expression for the runtime context.
func (c conversion) of(ctx, v string) string {
	if c.fn == "" {
		return fmt.Sprintf("%s.Unwrap(%s)", ctx, v)
	}
	return fmt.Sprintf("%s(%s, %s)", c.fn, ctx, v)
}

// each is the expression for the arguments of a call from position from on,
// each converted: what a variadic argument is given, as a slice.
func (c conversion) each(ctx string, from int) string {
	fn := c.fn
	if fn == "" {
		fn = "(*rt.Ctx).Unwrap"
	}
	return fmt.Sprintf("rt.ConvertArgs(%s, call.Arguments, %d, %s)", ctx, from, fn)
}

// conversion is how a value for p is made. A parameter that is not an
// argument of the IDL (the key of a getter, say) goes by its Go type.
func (p ifaceParam) conversion() conversion {
	if p.conv.goType == "" {
		return conversionTo(p.goType)
	}
	return p.conv
}

// argument is the expression for p's value in a call, converted from v, the
// goja.Value expression for the argument at p's position (undefined where the
// call has none). An optional argument that is not given is not converted: it
// is the default it declares, or the zero value. Only where the conversion
// would make something else of undefined does that need saying: a string
// ("undefined") or a number that must be finite, and any type with a default.
func (p ifaceParam) argument(ctx, v string) string {
	c := p.conversion()
	switch {
	case !p.optional || c.fn == "":
		return c.of(ctx, v)
	case p.deflt != "":
		return fmt.Sprintf("rt.OptionalOr(%s, %s, %s, %s)", ctx, v, c.fn, p.deflt)
	case c.ruled && !c.pointer:
		return fmt.Sprintf("rt.Optional(%s, %s, %s)", ctx, v, c.fn)
	}
	return c.of(ctx, v)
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
	float := held == "float32" || held == "float64"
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
		if float {
			lit = fmt.Sprintf("rt.Infinity[%s](%t)", held, arg.Default.Negative)
		}
	case webidl.CVNaN:
		if float {
			lit = fmt.Sprintf("rt.NaN[%s]()", held)
		}
	}
	if lit != "" && nullable {
		return fmt.Sprintf("rt.Ptr[%s](%s)", held, lit)
	}
	return lit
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
