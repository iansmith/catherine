package codegen

import "fmt"

// callbackParam is one parameter of a callback function: of the method of its
// interface, named as that names it.
type callbackParam struct {
	ifaceParam
	// nilIsNull is what nilIsNull says of the parameter's IDL type: how the
	// bindings make a JavaScript value of one (wrapResult).
	nilIsNull bool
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
	ifaceParams := make([]ifaceParam, len(params))
	for i, p := range params {
		ifaceParams[i] = p.ifaceParam
	}
	return &CallbackFuncDecl{
		typeName:        IdentSanitize(idlName),
		method:          callbackCall,
		params:          ifaceParams,
		returnType:      returnType,
		raisesException: raisesException,
	}
}
