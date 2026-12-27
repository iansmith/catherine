package codegen

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// ---------------------------------------------------------------------------
// Internal representation
// ---------------------------------------------------------------------------

// ifaceMethod describes one method in a Go interface.
type ifaceMethod struct {
	goName     string
	params     []ifaceParam
	returnType string // "" for void
	comment    string // a line above the method; "" for none
}

// ifaceParam is one parameter in a method or function signature.
type ifaceParam struct {
	goName   string
	goType   string
	variadic bool
	// What the binding needs to give the parameter a value from a call, for a
	// parameter that is an argument of the IDL (buildParams).
	conv     conversion // how a script's value becomes one; unwrapped, for a parameter that is no argument
	optional bool       // undefined is not converted: a call need not give it, and what it is then is not what conv makes of undefined
	pointer  bool       // the parameter is a pointer to a goType, nil where a call does not give it (absentAsPointer)
	deflt    string     // the Go expression for the default it declares; "" for none (defaultLit)
}

// declaredType is the parameter's type as a signature declares it.
func (p ifaceParam) declaredType() string {
	if p.pointer {
		return "*" + p.goType
	}
	return p.goType
}

// ---------------------------------------------------------------------------
// InterfaceDecl
// ---------------------------------------------------------------------------

// InterfaceDecl is a Decl that emits a Go interface type from a WebIDL interface.
type InterfaceDecl struct {
	typeName   string
	parentName string // "" means no parent embedding
	methods    []ifaceMethod
}

// uses reports whether a method the interface declares names a type of the
// package pkg: "iter" for iter.Seq and iter.Seq2, "context" for
// context.Context.
func (d *InterfaceDecl) uses(pkg string) bool {
	for _, m := range d.methods {
		if strings.HasPrefix(m.returnType, pkg+".") {
			return true
		}
		for _, p := range m.params {
			if strings.HasPrefix(p.goType, pkg+".") {
				return true
			}
		}
	}
	return false
}

func (d *InterfaceDecl) declName() string { return d.typeName }

// declSource emits:
//
//	type Foo interface {
//	    ParentName        // only when parentName != ""
//	    Method(Param T) R
//	}
func (d *InterfaceDecl) declSource() string {
	var sb strings.Builder
	sb.WriteString("type ")
	sb.WriteString(d.typeName)
	sb.WriteString(" interface {\n")
	if d.parentName != "" {
		sb.WriteString("\t")
		sb.WriteString(d.parentName)
		sb.WriteString("\n")
	}
	for _, m := range d.methods {
		if m.comment != "" {
			sb.WriteString("\t// " + m.comment + "\n")
		}
		sb.WriteString("\t")
		sb.WriteString(m.goName)
		sb.WriteString("(")
		writeParams(&sb, m.params)
		sb.WriteString(")")
		if m.returnType != "" {
			sb.WriteString(" ")
			sb.WriteString(m.returnType)
		}
		sb.WriteString("\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// ConstBlockDecl
// ---------------------------------------------------------------------------

type constEntry struct {
	goName string
	goType string
	value  string // Go literal
}

// ConstBlockDecl is a Decl that emits a package-level const block for constants
// that belong to a specific WebIDL interface.
type ConstBlockDecl struct {
	constants []constEntry
}

// declName is the first constant's name: the block itself has none, and is
// never empty (buildConstBlock).
func (d *ConstBlockDecl) declName() string { return d.constants[0].goName }

// declSource emits:
//
//	const (
//	    InterfaceNameConst GoType = value
//	)
func (d *ConstBlockDecl) declSource() string {
	var sb strings.Builder
	sb.WriteString("const (\n")
	for _, c := range d.constants {
		sb.WriteString("\t")
		sb.WriteString(c.goName)
		sb.WriteString(" ")
		sb.WriteString(c.goType)
		sb.WriteString(" = ")
		sb.WriteString(c.value)
		sb.WriteString("\n")
	}
	sb.WriteString(")\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// ConstructorDecl
// ---------------------------------------------------------------------------

// ConstructorDecl is a Decl that emits a factory function stub for a WebIDL
// interface constructor.
type ConstructorDecl struct {
	funcName  string // e.g. "NewEventTarget"
	ifaceName string // the return type (the Go interface name)
	params    []ifaceParam
}

func (d *ConstructorDecl) declName() string { return d.funcName }

// declSource emits:
//
//	func NewFoo(Param T) Foo {
//	    panic("NewFoo: not implemented")
//	}
func (d *ConstructorDecl) declSource() string {
	var sb strings.Builder
	sb.WriteString("func ")
	sb.WriteString(d.funcName)
	sb.WriteString("(")
	writeParams(&sb, d.params)
	sb.WriteString(") ")
	sb.WriteString(d.ifaceName)
	sb.WriteString(" {\n\tpanic(\"")
	sb.WriteString(d.funcName)
	sb.WriteString(": not implemented\")\n}\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// StaticFuncDecl
// ---------------------------------------------------------------------------

// StaticFuncDecl is a Decl that emits a package-level function stub for a
// WebIDL static operation or static attribute accessor.
type StaticFuncDecl struct {
	funcName   string
	params     []ifaceParam
	returnType string // "" for void
}

func (d *StaticFuncDecl) declName() string { return d.funcName }

// declSource emits:
//
//	func FooBar(Param T) R {
//	    panic("FooBar: not implemented")
//	}
func (d *StaticFuncDecl) declSource() string {
	var sb strings.Builder
	sb.WriteString("func ")
	sb.WriteString(d.funcName)
	sb.WriteString("(")
	writeParams(&sb, d.params)
	sb.WriteString(")")
	if d.returnType != "" {
		sb.WriteString(" ")
		sb.WriteString(d.returnType)
	}
	sb.WriteString(" {\n\tpanic(\"")
	sb.WriteString(d.funcName)
	sb.WriteString(": not implemented\")\n}\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// CallbackFuncDecl
// ---------------------------------------------------------------------------

// CallbackFuncDecl is a Decl for a callback's Go type: an interface with one
// method, so that two values of it can be compared and the runtime can say
// which script's function or object one is (CATH-168). The method of a
// callback function is callbackCall, and that of a callback interface with
// one operation is the operation (CATH-156). When raisesException is true the
// signature includes an error return (or an additional error in a tuple
// return).
type CallbackFuncDecl struct {
	typeName        string
	method          string // the interface's one method
	params          []ifaceParam
	returnType      string // "" = void
	raisesException bool
}

func (d *CallbackFuncDecl) declName() string { return d.typeName }

// declSource emits an interface whose one method has one of these signatures:
//
//	Call(A T1, B T2)               void, no exception
//	Call(A T1, B T2) error         void, raises exception
//	Call(A T1, B T2) R             non-void, no exception
//	Call(A T1, B T2) (R, error)    non-void, raises exception
func (d *CallbackFuncDecl) declSource() string {
	method := ifaceMethod{goName: d.method, params: d.params, returnType: callbackResults(d.returnType, d.raisesException)}
	return (&InterfaceDecl{typeName: d.typeName, methods: []ifaceMethod{method}}).declSource()
}

// callbackResults is what a callback's method returns, as Go writes
// it: "" for one that returns nothing. raises says it returns an error, which
// is what the function throws.
func callbackResults(returnType string, raises bool) string {
	switch {
	case returnType != "" && raises:
		return fmt.Sprintf("(%s, error)", returnType)
	case raises:
		return "error"
	}
	return returnType
}

// writeCallbackResults writes callbackResults after the parameters of a
// method.
func writeCallbackResults(sb *strings.Builder, returnType string, raises bool) {
	if results := callbackResults(returnType, raises); results != "" {
		sb.WriteString(" " + results)
	}
}

// ---------------------------------------------------------------------------
// EntryTypeDecl
// ---------------------------------------------------------------------------

// EntryTypeDecl is a Decl that emits the generic Entry[K, V any] struct used
// as the element type of async_iterable<K, V> pair iterators. Add it to a
// File at most once — File.Render rejects duplicate declNames.
type EntryTypeDecl struct {
	name string // the type's name; "" is Entry
}

func (d *EntryTypeDecl) declName() string {
	if d.name == "" {
		return entryType
	}
	return d.name
}

// declSource emits:
//
//	type Entry[K, V any] struct { Key K; Value V }
func (d *EntryTypeDecl) declSource() string {
	return "type " + d.declName() + "[K, V any] struct {\n\tKey   K\n\tValue V\n}\n"
}

// ---------------------------------------------------------------------------
// NewInterfaceDecls — entry point
// ---------------------------------------------------------------------------

// NewInterfaceDecls produces all Decl values needed for a single WebIDL
// interface definition. The returned order is always:
//  1. InterfaceDecl (or CallbackFuncDecl for single-method callbacks)
//  2. ConstBlockDecl (only when the interface has constants)
//  3. ConstructorDecl values (one per constructor)
//  4. StaticFuncDecl values (one per static operation or attribute accessor)
//  5. EntryTypeDecl (only when a pair async_iterable is present)
//
// Returns nil for IfaceMixin (already merged by IR; transparent to codegen).
// Returns nil for zero-method callback interfaces (error added to diag).
// diag must not be nil.
func NewInterfaceDecls(def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	return newInterfaceDecls(def, newMethodSets(tm, nil), diag)
}

// newInterfaceDecls is NewInterfaceDecls with the method sets of the run, so
// that an ancestor's methods are worked out once for all that inherit them.
func newInterfaceDecls(def *webidl.MergedDef, ms *methodSets, diag *Diagnostics) []Decl {
	tm := ms.tm
	if diag == nil {
		diag = NewDiagnostics()
	}
	if def == nil {
		return nil
	}
	iface, ok := def.Primary.(*webidl.Interface)
	if !ok {
		return nil
	}
	switch iface.Variant {
	case webidl.IfaceMixin:
		return nil
	case webidl.IfaceCallback:
		return buildCallbackDecls(def, tm, diag)
	default:
		return buildRegularDecls(iface, def, ms, diag)
	}
}

// ---------------------------------------------------------------------------
// Callback path
// ---------------------------------------------------------------------------

// buildCallbackDecls declares a callback interface: an interface under its own
// name either way. One with one operation has that for its method, declared
// as a callback function's is, and is converted as one (callbackOperation);
// one with more has each as an operation of a regular interface is declared,
// and is not converted.
func buildCallbackDecls(def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	if callbackWithoutOperations(def, diag) {
		return nil
	}
	idlName := def.Primary.(*webidl.Interface).Name
	op := callbackOperation(def)
	if op == nil {
		methods := buildOpsAsMethods(callbackOps(def.Members), tm, diag, idlName)
		return []Decl{&InterfaceDecl{typeName: goTypeName(def), methods: methods}}
	}
	method := callbackMethod(op.Name)
	if asked := opGoName(op.Name); method != asked {
		diag.Add("warning", fmt.Sprintf("callback interface %q: operation %q is named %q in Go — the type the bindings have for it has %q already (rt.Callback)", idlName, op.Name, method, asked))
	}
	return []Decl{newCallbackDecl(
		goTypeName(def),
		method,
		buildCallbackParams(op.Arguments, tm, diag, idlName),
		buildReturnType(op.ReturnType, tm, diag, operationUser(idlName, op.Name)),
		ParseExtAttrs(op.ExtAttrs, nil).RaisesException,
	)}
}

// ---------------------------------------------------------------------------
// Regular interface path
// ---------------------------------------------------------------------------

func buildRegularDecls(iface *webidl.Interface, def *webidl.MergedDef, ms *methodSets, diag *Diagnostics) []Decl {
	tm := ms.tm
	idlName := iface.Name
	typeName := IdentSanitize(idlName)

	if !hasAlnum(idlName) {
		diag.Add("error", fmt.Sprintf("interface name %q has no letter or digit content; cannot produce a valid Go type name", idlName))
		return nil
	}

	// The methods were worked out without this run's diagnostics, perhaps for
	// an interface that inherits them: what that reported is reported here.
	set := ms.of(def)
	for _, e := range set.diag.entries {
		diag.Add(e.Severity, e.Message)
	}
	idecl := &InterfaceDecl{typeName: typeName, parentName: parentTypeName(def), methods: set.declared}

	var decls []Decl
	decls = append(decls, idecl)

	if cb := buildConstBlock(typeName, def.Members, tm, ms.names, diag, idlName); cb != nil {
		decls = append(decls, cb)
	}
	decls = append(decls, buildConstructorDecls(typeName, def.Members, tm, ms.names, diag, idlName)...)
	decls = append(decls, buildStaticDecls(typeName, def.Members, tm, ms.names, diag, idlName)...)
	if set.needsEntry {
		decls = append(decls, &EntryTypeDecl{})
	}
	return decls
}

// ownMethods builds the layer-1 methods that the members of the regular
// interface def ask for, each under its usual name: what the interface would
// declare if it inherited nothing (see methodSets.of). needsEntry reports a
// pair async iterable, which needs the Entry type.
func ownMethods(def *webidl.MergedDef, tm typemap.Mapper, names *packageNames, diag *Diagnostics) (methods []ifaceMethod, needsEntry bool) {
	idlName := def.Primary.(*webidl.Interface).Name
	idecl := &InterfaceDecl{}
	seenMethods := make(map[string]bool)
	aliases := resolveAttrAliases(def.Members, tm, diag, idlName)

	// Overloaded operations (same name, >1 signature) declare one method per
	// overload (CATH-65 D6) instead of the first-wins drop; the binding dispatches
	// into exactly these. Detect them up front so the walk skips the duplicates.
	overloads := groupOverloads(def.Members)
	emittedOverload := make(map[string]bool)

	for _, mem := range def.Members {
		switch m := mem.(type) {
		case *webidl.Attribute:
			if m.Special == "static" || aliases.skip[m] {
				continue
			}
			addAttrMethods(idecl, m, tm, diag, idlName, seenMethods)
		case *webidl.Operation:
			if m.Special == "static" {
				continue
			}
			if grp, multi := overloads[m.Name]; multi && overloadable(m) {
				if !emittedOverload[m.Name] {
					emittedOverload[m.Name] = true
					addOverloadMethods(idecl, m.Name, grp, tm, diag, idlName, seenMethods)
				}
				if m.Special == "" {
					continue
				}
				// A getter, setter or deleter among the overloads still declares
				// its own method, below.
			}
			addOpMethod(idecl, m, tm, diag, idlName, seenMethods)
		case *webidl.IterableLike:
			if m.Kind == webidl.IterAsyncIterable && len(m.Types) >= 2 {
				needsEntry = true
			}
			addIterMethods(idecl, m, tm, names, diag, idlName, seenMethods, def.Members)
		}
	}
	return idecl.methods, needsEntry
}

// ---------------------------------------------------------------------------
// Attribute methods
// ---------------------------------------------------------------------------

func addAttrMethods(idecl *InterfaceDecl, attr *webidl.Attribute, tm typemap.Mapper, diag *Diagnostics, idlName string, seen map[string]bool) {
	// [Reflect] attrs are reflected end-to-end by the binding over the attribute
	// store (CATH-65 D1), so layer-1 declares NO method for them. Trimmed via the
	// shared reflectedAttr gate — the same predicate binding.go emits on — so the
	// two backends agree on exactly which attrs have a layer-1 method.
	if _, _, ok := reflectedAttr(attr, tm); ok {
		return
	}
	goBaseName := IdentSanitize(attr.Name)
	if !validGoIdentBase(goBaseName) {
		diag.Add("error", fmt.Sprintf("interface %q: attribute %q sanitizes to invalid Go identifier %q; skipping", idlName, attr.Name, goBaseName))
		return
	}
	getterName := attrGetterName(attr.Name)
	typeStr, ok := mapType(attr.IDLType, tm, diag, fmt.Sprintf("%q attribute %q", idlName, attr.Name))
	if !ok {
		return
	}

	if seen[getterName] {
		diag.Add("error", fmt.Sprintf("interface %q: attribute getter %q dropped — collision (first wins)", idlName, attr.Name))
		return
	}
	seen[getterName] = true
	idecl.methods = append(idecl.methods, ifaceMethod{goName: getterName, returnType: typeStr})

	// Stringifier attribute also provides String() string
	if attr.Special == "stringifier" && !seen["String"] {
		seen["String"] = true
		idecl.methods = append(idecl.methods, ifaceMethod{goName: "String", returnType: "string"})
	}

	if attr.Readonly {
		return
	}
	setterName := attrSetterName(attr.Name)
	if seen[setterName] {
		diag.Add("error", fmt.Sprintf("interface %q: attribute setter %q dropped — collision (first wins)", idlName, attr.Name))
		return
	}
	seen[setterName] = true
	idecl.methods = append(idecl.methods, ifaceMethod{
		goName: setterName,
		params: []ifaceParam{{goName: "V", goType: typeStr}},
	})
}

// ---------------------------------------------------------------------------
// Operation methods
// ---------------------------------------------------------------------------

func addOpMethod(idecl *InterfaceDecl, op *webidl.Operation, tm typemap.Mapper, diag *Diagnostics, idlName string, seen map[string]bool) {
	// Stringifier: named or unnamed, with or without return type
	if op.Special == "stringifier" {
		if !seen["String"] {
			seen["String"] = true
			idecl.methods = append(idecl.methods, ifaceMethod{goName: "String", returnType: "string"})
		}
		return
	}

	// Special operations keyed by an index or by a name. An identifier one of
	// them has (`getter Item? item(unsigned long index)`) names the same method
	// from JavaScript; it is not a second layer-1 method.
	switch op.Special {
	case "getter", "setter", "deleter":
		sp, ok := resolveSpecialOp(op, tm, diag, idlName)
		if !ok {
			return
		}
		// A name is a property only while the object has it, so an interface
		// with a named getter also says which names it has.
		if addSpecialMethod(idecl, sp.goName, sp.params, sp.returnType, seen, diag, idlName) && sp.named && op.Special == "getter" {
			addSpecialMethod(idecl, supportedNamesGoName, nil, "[]string", seen, diag, idlName)
		}
		return
	}

	// Regular named operation
	if op.Name == "" {
		return // anonymous with no known special — skip
	}
	goName := opGoName(op.Name)
	if !validGoIdentBase(goName) {
		diag.Add("error", fmt.Sprintf("interface %q: operation %q sanitizes to invalid Go identifier %q; skipping", idlName, op.Name, goName))
		return
	}
	if seen[goName] {
		diag.Add("error", fmt.Sprintf("interface %q: operation %q dropped — name collision (first wins)", idlName, op.Name))
		return
	}
	seen[goName] = true
	if IdentSanitize(op.Name) == scriptWrappableMethod {
		diag.Add("warning", fmt.Sprintf("interface %q: operation %q is named %q in Go — %q is the method an object tells the runtime its interface with (rt.ScriptWrappable)", idlName, op.Name, goName, scriptWrappableMethod))
	}
	params := buildParams(op.Arguments, tm, diag, idlName)
	retType := buildReturnType(op.ReturnType, tm, diag, operationUser(idlName, op.Name))
	idecl.methods = append(idecl.methods, ifaceMethod{goName: goName, params: params, returnType: retType})
}

// addOverloadMethods declares one layer-1 method per overload of an operation
// name, using the shared resolveOverloads (members.go) so the binding dispatches
// into exactly these methods (CATH-65 D6).
func addOverloadMethods(idecl *InterfaceDecl, name string, ops []*webidl.Operation, tm typemap.Mapper, diag *Diagnostics, idlName string, seen map[string]bool) {
	for _, s := range resolveOverloads(name, ops, tm, diag, ownerInterface, idlName) {
		if s.special {
			continue // declared as the special operation it is
		}
		if seen[s.goName] {
			diag.Add("error", fmt.Sprintf("interface %q: overloaded operation %q → method %q dropped — name collision (first wins)", idlName, name, s.goName))
			continue
		}
		seen[s.goName] = true
		idecl.methods = append(idecl.methods, ifaceMethod{goName: s.goName, params: s.params, returnType: s.returnType})
	}
}

// addSpecialMethod declares the method for a special operation and reports
// whether it did: a second one of a kind, or one whose name a member has
// taken, is an error.
func addSpecialMethod(idecl *InterfaceDecl, goName string, params []ifaceParam, retType string, seen map[string]bool, diag *Diagnostics, idlName string) bool {
	if seen[goName] {
		diag.Add("error", specialOpAlreadyDefined(idlName, goName))
		return false
	}
	seen[goName] = true
	idecl.methods = append(idecl.methods, ifaceMethod{goName: goName, params: params, returnType: retType})
	return true
}

// ---------------------------------------------------------------------------
// IterableLike methods
// ---------------------------------------------------------------------------

func addIterMethods(idecl *InterfaceDecl, it *webidl.IterableLike, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string, seen map[string]bool, members []webidl.Member) {
	// resolveIterMethods (members.go) is the single source of truth for the
	// per-kind method set, readonly gating, and key/value arity — shared with the
	// binding backend so the two cannot drift. Here we just declare each method,
	// keeping the layer-1 first-wins collision rule.
	for _, m := range resolveIterMethods(it, tm, names, diag, idlName, members) {
		if m.goName == "" {
			continue
		}
		if seen[m.goName] {
			diag.Add("warning", fmt.Sprintf("interface %q: iterable method %q conflicts with existing member — skipped", idlName, m.goName))
			continue
		}
		seen[m.goName] = true
		idecl.methods = append(idecl.methods, ifaceMethod{goName: m.goName, params: m.params, returnType: m.returnType})
	}
}

// ---------------------------------------------------------------------------
// Const, constructor, and static helpers
// ---------------------------------------------------------------------------

func buildConstBlock(typeName string, members []webidl.Member, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string) *ConstBlockDecl {
	rcs := resolveConstants(typeName, members, tm, names, diag, idlName)
	if len(rcs) == 0 {
		return nil
	}
	entries := make([]constEntry, len(rcs))
	for i, rc := range rcs {
		entries[i] = constEntry{
			goName: rc.goName,
			goType: rc.goType,
			value:  constValueLit(rc.value),
		}
	}
	return &ConstBlockDecl{constants: entries}
}

// buildConstructorDecls declares a function for each constructor among
// members, named as constructorFuncName has it (CATH-94).
func buildConstructorDecls(typeName string, members []webidl.Member, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string) []Decl {
	ctors := constructorsOf(members)
	decls := make([]Decl, len(ctors))
	for i, c := range ctors {
		decls[i] = &ConstructorDecl{
			funcName:  names.invent(constructorFuncName(typeName, i, len(ctors)), interfaceLabel(idlName), "constructor", diag),
			ifaceName: typeName,
			params:    buildParams(c.Arguments, tm, diag, idlName),
		}
	}
	return decls
}

func buildStaticDecls(typeName string, members []webidl.Member, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string) []Decl {
	seen := make(map[string]bool)
	var decls []Decl
	byName := operationsByName(members, staticOperation)
	// declare adds one static function, named funcName unless something of
	// another definition has that name. An earlier member of this interface
	// that has it is a collision: the function is left out, and reported as
	// dropped.
	declare := func(funcName, thing, dropped string, d *StaticFuncDecl) {
		if seen[funcName] {
			diag.Add("error", fmt.Sprintf("interface %q: %s dropped — collision (first wins)", idlName, dropped))
			return
		}
		seen[funcName] = true
		d.funcName = names.invent(funcName, interfaceLabel(idlName), thing, diag)
		decls = append(decls, d)
	}
	for _, mem := range members {
		switch m := mem.(type) {
		case *webidl.Operation:
			if !staticOperation(m) {
				continue
			}
			// A function for each signature, named for the interface and the
			// Go name the operation has.
			thing := fmt.Sprintf("static operation %q", m.Name)
			for _, s := range operationSigs(m, byName[m.Name], tm, diag, ownerInterface, idlName) {
				funcName, dropped := typeName+s.goName, thing
				if len(byName[m.Name]) > 1 {
					dropped = fmt.Sprintf("overloaded static operation %q → function %q", m.Name, funcName)
				}
				declare(funcName, thing, dropped, &StaticFuncDecl{params: s.params, returnType: s.returnType})
			}

		case *webidl.Attribute:
			if m.Special != "static" {
				continue
			}
			typeStr, _ := mapType(m.IDLType, tm, diag, fmt.Sprintf("%q attribute %q", idlName, m.Name))
			getter := fmt.Sprintf("getter of static attribute %q", m.Name)
			declare(typeName+"Get"+IdentSanitize(m.Name), getter, getter, &StaticFuncDecl{returnType: typeStr})
			if !m.Readonly {
				setter := fmt.Sprintf("setter of static attribute %q", m.Name)
				declare(typeName+"Set"+IdentSanitize(m.Name), setter, setter, &StaticFuncDecl{params: []ifaceParam{{goName: "V", goType: typeStr}}})
			}
		}
	}
	return decls
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// buildOpsAsMethods converts a slice of *webidl.Operation to []ifaceMethod.
// Used for multi-method callback interfaces. The engine calls these: an
// optional argument is its own to give, and is of its plain type, as a callback
// function's is.
func buildOpsAsMethods(ops []*webidl.Operation, tm typemap.Mapper, diag *Diagnostics, idlName string) []ifaceMethod {
	seen := make(map[string]bool)
	idecl := &InterfaceDecl{}
	for _, op := range ops {
		addOpMethod(idecl, op, tm, diag, idlName, seen)
	}
	for _, m := range idecl.methods {
		for i := range m.params {
			m.params[i].pointer = false
		}
	}
	return idecl.methods
}

// buildParams converts a slice of *webidl.Argument to []ifaceParam.
func buildParams(args []*webidl.Argument, tm typemap.Mapper, diag *Diagnostics, idlName string) []ifaceParam {
	var params []ifaceParam
	names := argNames(args)
	for i, arg := range args {
		argGoName := names[i]
		user := fmt.Sprintf("%q argument %q", idlName, arg.Name)
		typeStr, _ := mapType(arg.IDLType, tm, diag, user)
		deflt, valid := defaultLit(arg.IDLType, arg.Default, tm)
		if !valid {
			diag.Add("warning", fmt.Sprintf("%s: the default %s is not a value of %s — the argument is given none", user, arg.Default.Number, arg.IDLType))
		}
		if u, _ := tm.NonNull(arg.IDLType); arg.Default != nil && deflt == "" && u != nil && u.Base == "any" {
			diag.Add("warning", fmt.Sprintf("%s: its default is not a value of any the generator can write — the argument is given none", user))
		}
		// A default of {} for a dictionary is what undefined is converted to,
		// its members' defaults with it: the argument is converted, given or
		// not.
		converted := arg.Default != nil && arg.Default.Kind == webidl.CVDictionary && convertsUndefined(arg.IDLType, tm)
		params = append(params, ifaceParam{
			goName: argGoName, goType: typeStr, variadic: arg.Variadic,
			conv: conversionOf(arg.IDLType, arg.ExtAttrs, tm), optional: arg.Optional && !converted, deflt: deflt,
			pointer: arg.Optional && arg.Default == nil && absentAsPointer(arg.IDLType, tm),
		})
	}
	return params
}

// absentAsPointer reports whether an optional argument of type t that declares
// no default has to be a pointer in Go for the engine to tell that it was not
// given: whether every value of the Go type of t is one a script can give. Not
// so for an interface, a callback, a sequence, a record and a union, whose nil
// is no value of the type, and a buffer, whose zero value is of no Kind. It is
// for each of them where t is nullable: nil is null then.
func absentAsPointer(t *webidl.IDLType, tm typemap.Mapper) bool {
	u, nullable := tm.NonNull(t)
	if u == nil || nullable {
		return true
	}
	if _, isBuffer := tm.BufferSource(u); isBuffer || u.IsSequenceLike() || u.Generic == "record" {
		return false
	}
	if u.Union {
		// Null is a value of a union with a nullable member too.
		return argTypeOf(u, tm).nullable
	}
	def, _ := tm.Definition(u)
	if def == nil {
		return true
	}
	switch def.Primary.(type) {
	case *webidl.Interface, *webidl.CallbackFunction: // a callback interface too
		return false
	}
	return true
}

// argNames is the names of args in Go, as the parameters of an operation's
// method or of a callback's: each as IdentSanitize gives it, which is never
// nothing, with an underscore after it, as many as it takes, where an
// argument before it has the name (a_b and aB are both AB).
func argNames(args []*webidl.Argument) []string {
	names := make([]string, len(args))
	for i, arg := range args {
		name := IdentSanitize(arg.Name)
		for slices.Contains(names[:i], name) {
			name += "_"
		}
		names[i] = name
	}
	return names
}

// buildReturnType maps an IDLType to a Go return-type string. Returns "" for
// nil receivers (anonymous stringifier body-less form) and for undefined/void.
// of says what returns it, for a diagnostic: see operationUser.
func buildReturnType(t *webidl.IDLType, tm typemap.Mapper, diag *Diagnostics, of string) string {
	if isVoidReturn(t) {
		return ""
	}
	goType, _ := mapType(t, tm, diag, of+" return type")
	return goType
}

// operationUser names an operation in a diagnostic: `"Node" operation "x"`, or
// just the owner when the operation has no name (a callback function).
func operationUser(idlName, opName string) string {
	if opName == "" {
		return fmt.Sprintf("%q", idlName)
	}
	return fmt.Sprintf("%q operation %q", idlName, opName)
}

// constValueLit renders a *webidl.ConstValue as a Go literal string.
func constValueLit(cv *webidl.ConstValue) string {
	if cv == nil {
		return "0"
	}
	switch cv.Kind {
	case webidl.CVNumber:
		return cv.Number
	case webidl.CVBoolean:
		if cv.Bool {
			return "true"
		}
		return "false"
	case webidl.CVNull:
		return "nil"
	case webidl.CVInfinity:
		if cv.Negative {
			return "math.Inf(-1)"
		}
		return "math.Inf(1)"
	case webidl.CVNaN:
		return "math.NaN()"
	default:
		return "0"
	}
}

// writeParams writes a comma-separated parameter list into sb.
func writeParams(sb *strings.Builder, params []ifaceParam) {
	for i, p := range params {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(p.goName)
		sb.WriteString(" ")
		if p.variadic {
			sb.WriteString("...")
		}
		sb.WriteString(p.declaredType())
	}
}

// writeParamTypes writes the types of a parameter list into sb, without the
// names: what a method's signature is compared by.
func writeParamTypes(sb *strings.Builder, params []ifaceParam) {
	for i, p := range params {
		if i > 0 {
			sb.WriteString(", ")
		}
		if p.variadic {
			sb.WriteString("...")
		}
		sb.WriteString(p.declaredType())
	}
}

// hasAlnum reports whether s contains at least one letter or digit. A name
// without one sanitizes to the fallback identifier "X", which is valid Go but
// almost certainly a caller bug.
func hasAlnum(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	})
}
