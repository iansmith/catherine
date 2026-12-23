package codegen

import (
	"fmt"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// A callback function is converted to its Go func type by the runtime
// (rt.ToCallback), which asks the type for the func: the bindings file gives
// each callback function's type a method, callbackMethod, that makes it a
// func calling the JavaScript function given. The func converts each of its
// arguments as a result of the argument's type is, calls the function with no
// this value, and converts what it returns as an argument of the callback's
// return type is.

// callbackMethod is the method of a callback function's type that makes it
// call a function. A func type has no fields for it to be the name of.
const callbackMethod = "FromJS"

// callbackFunctionOf is the callback function the type u names, itself or
// through typedefs: nil for any other type.
func callbackFunctionOf(u *webidl.IDLType, tm typemap.Mapper) *webidl.CallbackFunction {
	def, _ := tm.Definition(u)
	if def == nil {
		return nil
	}
	cb, _ := def.Primary.(*webidl.CallbackFunction)
	return cb
}

// treatsNonObjectAsNull reports whether cb is declared
// [LegacyTreatNonObjectAsNull]: a value that is no object is null, and none
// is refused (rt.ToCallbackOrNull).
func treatsNonObjectAsNull(cb *webidl.CallbackFunction) bool {
	for _, attr := range cb.ExtAttrs {
		if attr.Name == "LegacyTreatNonObjectAsNull" {
			return true
		}
	}
	return false
}

// callbackConverterDecl declares the method for one callback function.
type callbackConverterDecl struct {
	typeName   string
	params     []callbackArg
	returnType string     // "" for a callback that returns nothing
	result     conversion // of what the function returns, to returnType
	raises     bool       // the Go type returns an error: what the function throws
}

// callbackArg is an argument the func is called with.
type callbackArg struct {
	goType   string
	variadic bool
	wrap     func(expr string) string // the JavaScript value of the Go expression
}

func (d *callbackConverterDecl) declName() string { return d.typeName + "." + callbackMethod }

func (d *callbackConverterDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s makes the callback one that calls fn: see rt.ToCallback.\n", callbackMethod)
	fmt.Fprintf(&sb, "func (f *%s) %s(c *rt.Ctx, fn goja.Callable) {\n\t*f = func(", d.typeName, callbackMethod)
	// The arguments as the call gives them, or as the list a variadic one
	// makes them: its values come after the others.
	var given []string
	spread := ""
	for i, p := range d.params {
		name := fmt.Sprintf("a%d", i)
		if i > 0 {
			sb.WriteString(", ")
		}
		if p.variadic {
			fmt.Fprintf(&sb, "%s ...%s", name, p.goType)
			spread = fmt.Sprintf("\t\targs := []goja.Value{%s}\n\t\tfor _, a := range %s {\n\t\t\targs = append(args, %s)\n\t\t}\n",
				strings.Join(given, ", "), name, p.wrap("a"))
			given = []string{"args..."}
			break
		}
		fmt.Fprintf(&sb, "%s %s", name, p.goType)
		given = append(given, p.wrap(name))
	}
	sb.WriteString(")")
	switch {
	case d.returnType != "" && d.raises:
		fmt.Fprintf(&sb, " (%s, error)", d.returnType)
	case d.returnType != "":
		sb.WriteString(" " + d.returnType)
	case d.raises:
		sb.WriteString(" error")
	}
	sb.WriteString(" {\n" + spread)
	call := func(invoke string) string {
		return fmt.Sprintf("c.%s(%s)", invoke, strings.Join(append([]string{"fn", "goja.Undefined()"}, given...), ", "))
	}
	switch {
	case d.returnType != "" && d.raises:
		fmt.Fprintf(&sb, "\t\tv, err := %s\n\t\tif err != nil {\n\t\t\tvar none %s\n\t\t\treturn none, err\n\t\t}\n\t\treturn %s, nil\n",
			call("TryInvoke"), d.returnType, d.result.of("c", "v"))
	case d.returnType != "":
		fmt.Fprintf(&sb, "\t\treturn %s\n", d.result.of("c", call("Invoke")))
	case d.raises:
		fmt.Fprintf(&sb, "\t\t_, err := %s\n\t\treturn err\n", call("TryInvoke"))
	default:
		fmt.Fprintf(&sb, "\t\t%s\n", call("Invoke"))
	}
	sb.WriteString("\t}\n}\n")
	return sb.String()
}

// newCallbackConverter is the declaration of the method for the callback
// function p. The func is of the type layer 1 declares (dispatchCallback): an
// argument whose type has no Go type is not one of its parameters, and is not
// given to the function.
func newCallbackConverter(p *webidl.CallbackFunction, tm typemap.Mapper) Decl {
	// What layer 1 reported of the type is layer 1's to report.
	silent := NewDiagnostics()
	decl := &callbackConverterDecl{
		typeName:   IdentSanitize(p.Name),
		returnType: buildReturnType(p.ReturnType, tm, silent, ""),
		raises:     ParseExtAttrs(p.ExtAttrs, nil).RaisesException,
	}
	if decl.returnType != "" {
		decl.result = conversionOf(p.ReturnType, nil, tm).kept()
	}
	for _, a := range p.Arguments {
		goType, ok := mapType(a.IDLType, tm, silent, "")
		if !ok {
			continue
		}
		null := nilIsNull(a.IDLType, tm)
		decl.params = append(decl.params, callbackArg{
			goType: goType, variadic: a.Variadic,
			wrap: func(expr string) string { return wrapResult("c", expr, goType, null) },
		})
	}
	return decl
}
