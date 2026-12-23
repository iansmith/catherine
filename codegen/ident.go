package codegen

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// IdentSanitize converts a WebIDL identifier name into a valid, exported Go
// identifier. name is expected to contain only ASCII letters, digits, hyphens,
// and underscores — the character set the WebIDL tokenizer produces; other
// runes pass through unfiltered and may produce invalid identifiers.
// PascalCase output can never equal a lowercase Go keyword or predeclared
// identifier, so no reserved-word check is needed.
func IdentSanitize(name string) string {
	segments := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_'
	})

	if len(segments) == 0 {
		return "X"
	}

	// Capitalize the first rune of each segment to produce PascalCase. The first
	// segment's first rune therefore always becomes uppercase, so the result can
	// never start with a lowercase letter.
	var sb strings.Builder
	for _, seg := range segments {
		runes := []rune(seg)
		runes[0] = unicode.ToUpper(runes[0])
		sb.WriteString(string(runes))
	}
	result := sb.String()

	// Go identifiers cannot start with a digit; prefix one that does.
	if firstRune := []rune(result)[0]; unicode.IsDigit(firstRune) {
		result = "X" + result
	}

	return result
}

// packageNames is who has each package-level Go identifier of one generated
// package, layer 1's file and the bindings' file together. A definition has
// the identifier that is its name. The generators make up more by adding to
// those (NewFoo, FooBinding, ColorRed), and a name made up may be one that is
// taken: it then has an underscore after it, as many as it takes, and a
// warning says so. No definition's Go name has an underscore in it
// (IdentSanitize), so a definition never gives way.
//
// The order is fixed, so every run gives every name to the same owner:
//
//  1. the definitions
//  2. the func type of each callback interface that is declared as one, then
//     what the two files both name: Register, ExposedBindings and Entry, then
//     each regular interface's binding type and its constants, in the order of
//     ir.All(). These are settled in newPackageNames, before either generator
//     runs, so that each file has the names the other expects
//  3. what layer 1 alone names, as it comes to each: an enum's values and its
//     parser, constructors, static functions
//
// A nil *packageNames checks nothing and gives every name as it was asked
// for: the exported constructors build one definition and have no IR.
type packageNames struct {
	owner   map[string]string   // identifier → what has it, as a warning says it
	settled map[any]settledName // what newPackageNames named, by what the generators ask for it by
	clashes []string            // definitions that have one Go name between them
	buffers bool                // a type was mapped to the struct of a buffer source (bufferName)
}

// settledName is a name newPackageNames gave, and the warning that it is not
// the name asked for, if it is not.
type settledName struct{ name, warning string }

// constantOf is the key of an interface's constant among the settled names:
// the interface's IDL name, and the Go name the constant asks for. The
// constant itself will not do: one a mixin declares is a member of every
// interface that includes the mixin.
type constantOf struct{ iface, goName string }

// funcTypeOf is the key of a callback interface's func type among the settled
// names.
type funcTypeOf struct{ def *webidl.MergedDef }

// isFuncType reports whether def is declared as a func type: a callback
// interface with one operation. The name the type asks for (goTypeName) is
// then one made up from the interface's.
func isFuncType(def *webidl.MergedDef) bool {
	iface, ok := def.Primary.(*webidl.Interface)
	return ok && iface.Variant == webidl.IfaceCallback && len(callbackOps(def.Members)) == 1
}

// The names the generators write whatever the IR holds.
const (
	registerFunc = "Register"
	manifestVar  = "ExposedBindings"
	entryType    = "Entry"
	// bufferType is the struct layer 1 declares for a buffer source
	// (BufferTypeDecl), and bufferKindType the type of its Kind.
	bufferType     = "Buffer"
	bufferKindType = "BufferKind"
	// scriptExceptionType is the engine's object for a DOMException it did not
	// make (scriptExceptionDecl). No definition has the name: those begin
	// with a capital letter, a binding's maker with "new", a namespace's
	// type ends in Type, a dictionary's converter in FromJS, and the type of
	// a callback function that calls a script's in Callback.
	scriptExceptionType = "scriptDOMException"
	// scriptExceptionCode is the Go type it keeps the exception's code as,
	// and the entry's Adopt is given it as: Web IDL's unsigned short.
	scriptExceptionCode = "uint16"
)

func bindingGoName(typeName string) string { return typeName + "Binding" }

// bindingMaker is the name of the generated function that makes a value of the
// binding type named, with its parent's binding. It needs no settling against
// the other names of the package: no two binding types have one name, and the
// only other package-level names that begin with a small letter are a
// namespace's type, which ends in Type, a dictionary's converter
// (dictionaryConverter), which ends in FromJS, and a callback function's type
// (callbackAdapter), which ends in Callback, where this ends in Binding or an
// underscore; and scriptExceptionType, which does not begin with "new".
func bindingMaker(bindingType string) string { return "new" + bindingType }

// unexported is the exported name given, with a small first letter.
func unexported(name string) string { return strings.ToLower(name[:1]) + name[1:] }

func newPackageNames(ir *webidl.IR) *packageNames {
	n := &packageNames{owner: map[string]string{}, settled: map[any]settledName{}}
	defs := ir.All()
	// bothNamed is the error for a second definition that asks for a name.
	bothNamed := func(first string, def *webidl.MergedDef, name string) {
		n.clashes = append(n.clashes, fmt.Sprintf("%s and %s are both named %q in Go", first, definitionLabel(def), name))
	}
	for _, def := range defs {
		name := declaredName(def)
		if name == "" {
			continue
		}
		// Two definitions of one Go name (Foo and foo) cannot both be
		// declared, and neither is made up: it is an error, not a renaming.
		if first := n.owner[name]; first != "" {
			bothNamed(first, def, name)
			continue
		}
		n.owner[name] = definitionLabel(def)
	}
	// A callback interface's func type is a name made up from its own, and
	// gives way to a definition's. Two of one name are two definitions of
	// one name all the same, and no underscore tells them apart.
	funcTypeOwner := map[string]string{}
	for _, def := range defs {
		if !isFuncType(def) {
			continue
		}
		name := goTypeName(def)
		if first := funcTypeOwner[name]; first != "" {
			bothNamed(first, def, name)
			continue
		}
		funcTypeOwner[name] = definitionLabel(def)
		n.settle(funcTypeOf{def}, name, definitionLabel(def), "func type")
	}
	for _, fixed := range []struct{ name, what string }{
		{registerFunc, "the function that registers the bindings"},
		{manifestVar, "the list of exposed bindings"},
		{entryType, "the entry type of a pair async iterable"},
		{bufferType, "the type of a buffer source"},
		{bufferKindType, "the type of a buffer source's kind"},
	} {
		n.settle(fixed.name, fixed.name, "", fixed.what)
	}
	for _, def := range defs {
		iface, ok := def.Primary.(*webidl.Interface)
		if !ok || iface.Variant != webidl.IfaceRegular {
			continue
		}
		typeName, label := goTypeName(def), definitionLabel(def)
		n.settle(def, bindingGoName(typeName), label, "binding type")
		for _, mem := range def.Members {
			c, ok := mem.(*webidl.Constant)
			if !ok {
				continue
			}
			// A second constant of one Go name is dropped where the
			// constants are resolved (resolveConstants): it has no name.
			key := constantOf{iface.Name, constGoName(typeName, c.Name)}
			if _, done := n.settled[key]; !done {
				n.settle(key, key.goName, label, fmt.Sprintf("constant %q", c.Name))
			}
		}
	}
	return n
}

// declaredName is the package-level Go identifier that is def's own name, or
// "" where def has none: a mixin, which is declared as nothing, and a
// callback interface declared as a func type, whose name is made up.
func declaredName(def *webidl.MergedDef) string {
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		if p.Variant == webidl.IfaceMixin || isFuncType(def) {
			return ""
		}
	case *webidl.Namespace:
		return IdentSanitize(p.Name)
	}
	return goTypeName(def)
}

// definitionLabel names def, which is declared as something, as a diagnostic
// does: its kind and its IDL name.
func definitionLabel(def *webidl.MergedDef) string {
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		if p.Variant == webidl.IfaceCallback {
			return fmt.Sprintf("callback interface %q", p.Name)
		}
		return interfaceLabel(p.Name)
	case *webidl.Enum:
		return enumLabel(p.Name)
	case *webidl.Dictionary:
		return fmt.Sprintf("dictionary %q", p.Name)
	case *webidl.Typedef:
		return fmt.Sprintf("typedef %q", p.Name)
	case *webidl.CallbackFunction:
		return fmt.Sprintf("callback %q", p.Name)
	case *webidl.Namespace:
		return fmt.Sprintf("namespace %q", p.Name)
	}
	return fmt.Sprintf("%T", def.Primary)
}

func interfaceLabel(idlName string) string { return fmt.Sprintf("interface %q", idlName) }
func enumLabel(idlName string) string      { return fmt.Sprintf("enum %q", idlName) }

// take gives want to thing, which belongs to owner ("" for what belongs to no
// definition), or the nearest name to it that nothing has. It returns the name
// and, where that is not want, the warning that says whose want is.
func (n *packageNames) take(want, owner, thing string) settledName {
	name := want
	for n.owner[name] != "" {
		name += "_"
	}
	what, whose := thing, thing
	if owner != "" {
		what, whose = owner+": "+thing, thing+" of "+owner
	}
	var warning string
	if name != want {
		warning = fmt.Sprintf("%s is named %q in Go — %q is %s", what, name, want, n.owner[want])
	}
	n.owner[name] = whose
	return settledName{name, warning}
}

// settle names, before the generators run, something both files name. key is
// what the generators ask for it by (nameOf, declare).
func (n *packageNames) settle(key any, want, owner, thing string) {
	n.settled[key] = n.take(want, owner, thing)
}

// nameOf is the name settled for key, which asked for want.
func (n *packageNames) nameOf(key any, want string) string {
	if n == nil {
		return want
	}
	if s, ok := n.settled[key]; ok {
		return s.name
	}
	return want
}

// declare is nameOf for the generator that declares the name: it also
// reports, to diag, that the name is not the one asked for, if it is not.
func (n *packageNames) declare(key any, want string, diag *Diagnostics) string {
	if n != nil && n.settled[key].warning != "" {
		diag.Add("warning", n.settled[key].warning)
	}
	return n.nameOf(key, want)
}

// typeName is the name of the Go type generated for def: the one it asks for
// (goTypeName), but for a callback interface's func type, whose name may have
// given way. It is the mapper's source for the type a name refers to, so it
// agrees with what each generator declares.
func (n *packageNames) typeName(def *webidl.MergedDef) string {
	return n.nameOf(funcTypeOf{def}, goTypeName(def))
}

// mapper is the mapper of ir for the package: each definition by the name it
// has here, and a buffer source by the struct layer 1 declares for one.
func (n *packageNames) mapper(ir *webidl.IR) typemap.Mapper {
	return typemap.For(ir, n.typeName).WithBuffer(n.bufferName)
}

// bufferName is the name of the struct of a buffer source. The mapper asks
// for it each time a type maps to it, which is how layer 1 knows to declare
// it (buffers).
func (n *packageNames) bufferName() string {
	n.buffers = true
	return n.nameOf(bufferType, bufferType)
}

// bindingType is the name of the binding type of the regular interface def.
func (n *packageNames) bindingType(def *webidl.MergedDef) string {
	return n.nameOf(def, bindingGoName(goTypeName(def)))
}

// invent names something layer 1 alone names, as it comes to it, and reports
// the name if it is not want.
func (n *packageNames) invent(want, owner, thing string, diag *Diagnostics) string {
	if n == nil {
		return want
	}
	s := n.take(want, owner, thing)
	if s.warning != "" {
		diag.Add("warning", s.warning)
	}
	return s.name
}

// reportClashes reports the definitions that have one Go name between them.
// Each generator does: neither can declare both.
func (n *packageNames) reportClashes(diag *Diagnostics) {
	for _, c := range n.clashes {
		diag.Add("error", c)
	}
}
