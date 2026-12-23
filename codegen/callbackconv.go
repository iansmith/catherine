package codegen

import (
	"fmt"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// A callback function is a Go interface with the method callbackCall, and is
// converted to it by the runtime (rt.ToCallback), which makes a value of a
// type the bindings file has for it: a struct that embeds rt.Callback, the
// script's function, and has the method. The method converts each of its
// arguments as a result of the argument's type is, calls the function with no
// this value, and converts what it returns as an argument of the callback's
// return type is.

// callbackCall is the method of a callback function's Go interface.
const callbackCall = "Call"

// callbackAdapter is the name of the type the bindings file has for the
// callback function whose Go type is typeName: the one that is a typeName
// calling a script's function. It needs no settling against the other names
// of the package: two callbacks with one type name are an error already, and
// the only other package-level names that begin with a small letter are a
// namespace's type, which ends in Type, a binding's maker, which ends in
// Binding or an underscore, a dictionary's conversion, which ends in FromJS,
// and scriptExceptionType, which does not end in Callback.
func callbackAdapter(typeName string) string { return unexported(typeName) + "Callback" }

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

// callbackAdapterDecl declares the type for one callback function, and its
// method.
type callbackAdapterDecl struct {
	typeName   string // the callback's Go interface
	params     []callbackParam
	returnType string     // "" for a callback that returns nothing
	result     conversion // of what the function returns, to returnType
	raises     bool       // the method returns an error: what the function throws
}

func (d *callbackAdapterDecl) declName() string { return callbackAdapter(d.typeName) }

func (d *callbackAdapterDecl) declSource() string {
	// The arguments as the call gives them, or as the list a variadic one
	// makes them: its values come after the others. They are named apart from
	// the receiver, whatever IDL names them.
	const ctx = "f.Ctx()"
	named := make([]ifaceParam, len(d.params))
	var given []string
	spread := ""
	for i, p := range d.params {
		name := fmt.Sprintf("a%d", i)
		named[i] = ifaceParam{goName: name, goType: p.goType, variadic: p.variadic}
		if p.variadic {
			spread = fmt.Sprintf("\targs := []goja.Value{%s}\n\tfor _, a := range %s {\n\t\targs = append(args, %s)\n\t}\n",
				strings.Join(given, ", "), name, wrapResult(ctx, "a", p.goType, p.nilIsNull))
			given = []string{"args..."}
			break
		}
		given = append(given, wrapResult(ctx, name, p.goType, p.nilIsNull))
	}
	adapter := callbackAdapter(d.typeName)
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s is a %s that calls a script's function: see rt.ToCallback.\n", adapter, d.typeName)
	fmt.Fprintf(&sb, "type %s struct{ rt.Callback }\n\n", adapter)
	fmt.Fprintf(&sb, "func (f *%s) %s(", adapter, callbackCall)
	writeParams(&sb, named)
	sb.WriteString(")")
	writeCallbackResults(&sb, d.returnType, d.raises)
	sb.WriteString(" {\n" + spread)
	args := strings.Join(given, ", ")
	switch {
	case d.returnType != "" && d.raises:
		// What the function throws and a result that is no value of the type
		// are the error alike.
		fmt.Fprintf(&sb, "\treturn rt.TryCallAs(%s)\n", strings.Join(append([]string{"&f.Callback", string(d.result)}, given...), ", "))
	case d.returnType != "":
		fmt.Fprintf(&sb, "\treturn %s\n", d.result.of(ctx, fmt.Sprintf("f.Invoke(%s)", args)))
	case d.raises:
		fmt.Fprintf(&sb, "\t_, err := f.TryInvoke(%s)\n\treturn err\n", args)
	default:
		fmt.Fprintf(&sb, "\tf.Invoke(%s)\n", args)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// newCallbackAdapter is the declaration of the type for the callback function
// p. Its method is the one layer 1 declares for the interface
// (dispatchCallback), by the same parameters and result.
func newCallbackAdapter(p *webidl.CallbackFunction, tm typemap.Mapper) Decl {
	// What layer 1 reported of the type is layer 1's to report.
	silent := NewDiagnostics()
	decl := &callbackAdapterDecl{
		typeName:   IdentSanitize(p.Name),
		params:     buildCallbackParams(p.Arguments, tm, silent, p.Name),
		returnType: buildReturnType(p.ReturnType, tm, silent, ""),
		raises:     ParseExtAttrs(p.ExtAttrs, nil).RaisesException,
	}
	if decl.returnType != "" {
		decl.result = conversionOf(p.ReturnType, nil, tm).kept()
	}
	return decl
}
