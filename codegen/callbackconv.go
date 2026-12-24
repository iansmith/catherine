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
//
// A callback interface with one operation is the same, its method the
// operation (callbackMethod) and its conversion rt.ToCallbackInterface, which
// takes any object: what the method calls is the runtime's to find
// (rt.Callback.Invoke), the object or the property of it a script names the
// operation by.

// callbackCall is the method of a callback function's Go interface.
const callbackCall = "Call"

// callbackTypeNames is what the bindings' type for a callback has from the
// rt.Callback it embeds: its methods, and the field. An operation of a
// callback interface cannot be a method of that name.
var callbackTypeNames = map[string]bool{"Callback": true, "Ctx": true, "Invoke": true, "TryInvoke": true}

// callbackMethod is the Go method of the one operation of a callback
// interface, in its interface and in the bindings' type for it: the name any
// operation has (opGoName), with an underscore after it where the bindings'
// type has that name already.
func callbackMethod(idlName string) string {
	name := opGoName(idlName)
	if callbackTypeNames[name] {
		name += "_"
	}
	return name
}

// callbackOperation is the one operation of def, a callback interface that
// declares one and no more: the method of its Go interface, and what is
// called of a script's object. It is nil for anything else, a callback
// interface of more operations among them, and one whose operation has no
// name or is a special one.
func callbackOperation(def *webidl.MergedDef) *webidl.Operation {
	iface, ok := def.Primary.(*webidl.Interface)
	if !ok || iface.Variant != webidl.IfaceCallback {
		return nil
	}
	ops := callbackOps(def.Members)
	if len(ops) != 1 || ops[0].Name == "" || ops[0].Special != "" {
		return nil
	}
	return ops[0]
}

// callbackOperationOf is callbackOperation of the definition the type u
// names, itself or through typedefs.
func callbackOperationOf(u *webidl.IDLType, tm typemap.Mapper) *webidl.Operation {
	def, _ := tm.Definition(u)
	if def == nil {
		return nil
	}
	return callbackOperation(def)
}

// callbackAdapter is the name of the type the bindings file has for the
// callback whose Go type is typeName: the one that is a typeName calling a
// script's function or object. It needs no settling against the other names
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

// callbackAdapterDecl declares the type for one callback, and its method.
type callbackAdapterDecl struct {
	typeName   string // the callback's Go interface
	method     string // its one method
	calls      string // what of a script's the method calls, and the conversion that says how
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
		named[i] = p.ifaceParam
		named[i].goName = name
		if p.variadic {
			spread = fmt.Sprintf("\targs := []goja.Value{%s}\n\tfor _, a := range %s {\n\t\targs = append(args, %s)\n\t}\n",
				strings.Join(given, ", "), name, wrapResult(ctx, "a", p.goType, p.as))
			given = []string{"args..."}
			break
		}
		given = append(given, wrapResult(ctx, name, p.goType, p.as))
	}
	adapter := callbackAdapter(d.typeName)
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s is a %s that calls a script's %s.\n", adapter, d.typeName, d.calls)
	fmt.Fprintf(&sb, "type %s struct{ rt.Callback }\n\n", adapter)
	fmt.Fprintf(&sb, "func (f *%s) %s(", adapter, d.method)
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

// newCallbackAdapter is the declaration of the type for the callback def: a
// callback function, or a callback interface with one operation. It is nil
// for any other definition. Its method is the one layer 1 declares for the
// interface (dispatchCallback, buildCallbackDecls), by the same parameters
// and result.
func newCallbackAdapter(def *webidl.MergedDef, tm typemap.Mapper) Decl {
	decl := &callbackAdapterDecl{typeName: goTypeName(def)}
	var args []*webidl.Argument
	var returns *webidl.IDLType
	var ext []*webidl.ExtAttr
	if p, ok := def.Primary.(*webidl.CallbackFunction); ok {
		decl.method, decl.calls = callbackCall, "function: see rt.ToCallback"
		args, returns, ext = p.Arguments, p.ReturnType, p.ExtAttrs
	} else if op := callbackOperation(def); op != nil {
		decl.method, decl.calls = callbackMethod(op.Name), "object: see rt.ToCallbackInterface"
		args, returns, ext = op.Arguments, op.ReturnType, op.ExtAttrs
	} else {
		return nil
	}
	// What layer 1 reported of the type is layer 1's to report.
	silent := NewDiagnostics()
	decl.params = buildCallbackParams(args, tm, silent, "")
	decl.returnType = buildReturnType(returns, tm, silent, "")
	decl.raises = ParseExtAttrs(ext, nil).RaisesException
	if decl.returnType != "" {
		decl.result = conversionOf(returns, nil, tm).kept()
	}
	return decl
}
