package codegen

import "fmt"

// callbackParam is one parameter of a callback function: of the method of its
// interface, named as that names it.
type callbackParam struct {
	ifaceParam
	// as is what the parameter's IDL type says of how the bindings make a
	// JavaScript value of one (wrapResult).
	as resultAs
}

// newCallbackDecl is the declaration of a callback's Go interface, typeName,
// with its one method: callbackCall for a callback function, the operation
// for a callback interface.
func newCallbackDecl(typeName, method string, params []callbackParam, returnType string, raisesException bool) *CallbackFuncDecl {
	ifaceParams := make([]ifaceParam, len(params))
	for i, p := range params {
		ifaceParams[i] = p.ifaceParam
	}
	return &CallbackFuncDecl{
		typeName:        typeName,
		method:          method,
		params:          ifaceParams,
		returnType:      returnType,
		raisesException: raisesException,
	}
}

// NewCallbackFuncDecl creates a CallbackFuncDecl for a WebIDL callback function,
// which is declared as an interface with the method callbackCall.
// idlName is the WebIDL callback name; params is its parameters;
// returnType is "" for void; raisesException controls whether an error return is added.
// diag may be nil; a fresh Diagnostics is used in that case.
func NewCallbackFuncDecl(idlName string, params []callbackParam, returnType string, raisesException bool, diag *Diagnostics) *CallbackFuncDecl {
	if diag == nil {
		diag = NewDiagnostics()
	}
	if !hasAlnum(idlName) {
		diag.Add("error", fmt.Sprintf("callback name %q has no letter or digit content", idlName))
	}
	return newCallbackDecl(IdentSanitize(idlName), callbackCall, params, returnType, raisesException)
}
