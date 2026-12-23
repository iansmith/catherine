package codegen

import (
	"fmt"
	"strings"
	"unicode"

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
//  2. what the two files both name: Register, ExposedBindings and Entry, then
//     each regular interface's binding type and its constants, in the order of
//     ir.All(). These are settled in newPackageNames, before either generator
//     runs, so that each file has the names the other expects
//  3. what layer 1 alone names, as it comes to each: an enum's values and its
//     parser, constructors, static functions
//
// A nil *packageNames checks nothing and gives every name as it was asked
// for: the exported constructors build one definition and have no IR.
type packageNames struct {
	owner    map[string]string // identifier → what has it, as a warning says it
	settled  map[any]string    // what newPackageNames named → its identifier
	warnings map[any]string    // the same → the warning, where it is not the name asked for
}

// constantOf is the key of an interface's constant among the settled names.
// The constant itself will not do: one a mixin declares is a member of every
// interface that includes the mixin.
type constantOf struct{ iface, constant string }

// The names the generators write whatever the IR holds.
const (
	registerFunc = "Register"
	manifestVar  = "ExposedBindings"
	entryType    = "Entry"
)

func newPackageNames(ir *webidl.IR) *packageNames {
	n := &packageNames{owner: map[string]string{}, settled: map[any]string{}, warnings: map[any]string{}}
	defs := ir.All()
	// Two definitions of one Go name (Foo and foo) are not for this type to
	// settle. The second is given nothing here, so what is made up for it has
	// the names made up for the first, and the generators report the two.
	twice := map[*webidl.MergedDef]bool{}
	for _, def := range defs {
		name := declaredName(def)
		if name == "" {
			continue
		}
		if n.owner[name] != "" {
			twice[def] = true
			continue
		}
		n.owner[name] = definitionLabel(def)
	}
	for _, fixed := range []string{registerFunc, manifestVar, entryType} {
		n.settle(fixed, fixed, "", fmt.Sprintf("%q", fixed))
	}
	for _, def := range defs {
		iface, ok := def.Primary.(*webidl.Interface)
		if !ok || iface.Variant != webidl.IfaceRegular || twice[def] {
			continue
		}
		typeName, label := goTypeName(def), definitionLabel(def)
		n.settle(def, typeName+"Binding", label, "binding type")
		// A constant declared twice is dropped where it is resolved
		// (resolveConstants), so it asks for no name here.
		asked := map[string]bool{}
		for _, mem := range def.Members {
			if c, ok := mem.(*webidl.Constant); ok && !asked[constGoName(typeName, c.Name)] {
				asked[constGoName(typeName, c.Name)] = true
				n.settle(constantOf{iface.Name, c.Name}, constGoName(typeName, c.Name), label, fmt.Sprintf("constant %q", c.Name))
			}
		}
	}
	return n
}

// declaredName is the package-level Go identifier def itself is declared as,
// or "" for a mixin, which is declared as nothing.
func declaredName(def *webidl.MergedDef) string {
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		if p.Variant == webidl.IfaceMixin {
			return ""
		}
	case *webidl.Namespace:
		return IdentSanitize(p.Name)
	}
	return goTypeName(def)
}

// definitionLabel names def as a diagnostic does: its kind and its IDL name.
func definitionLabel(def *webidl.MergedDef) string {
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		switch p.Variant {
		case webidl.IfaceMixin:
			return fmt.Sprintf("interface mixin %q", p.Name)
		case webidl.IfaceCallback:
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
func (n *packageNames) take(want, owner, thing string) (name, warning string) {
	name = want
	for n.owner[name] != "" {
		name += "_"
	}
	what, whose := thing, thing
	if owner != "" {
		what, whose = owner+": "+thing, thing+" of "+owner
	}
	if name != want {
		warning = fmt.Sprintf("%s is named %q in Go — %q is %s", what, name, want, n.owner[want])
	}
	n.owner[name] = whose
	return name, warning
}

// settle names, before the generators run, something both files name. key is
// what the generators ask for it by: nameOf, and warn for its warning.
func (n *packageNames) settle(key any, want, owner, thing string) {
	name, warning := n.take(want, owner, thing)
	n.settled[key] = name
	if warning != "" {
		n.warnings[key] = warning
	}
}

// nameOf is the name settled for key, which asked for want.
func (n *packageNames) nameOf(key any, want string) string {
	if n == nil {
		return want
	}
	if name, ok := n.settled[key]; ok {
		return name
	}
	return want
}

// warn reports that the name settled for key is not the one it asked for, if
// that is so. The generator that declares the name calls it, once.
func (n *packageNames) warn(key any, diag *Diagnostics) {
	if n == nil {
		return
	}
	if w := n.warnings[key]; w != "" {
		diag.Add("warning", w)
	}
}

// bindingType is the name of the binding type of the regular interface def.
func (n *packageNames) bindingType(def *webidl.MergedDef) string {
	return n.nameOf(def, goTypeName(def)+"Binding")
}

// invent names something layer 1 alone names, as it comes to it, and reports
// the name if it is not want.
func (n *packageNames) invent(want, owner, thing string, diag *Diagnostics) string {
	if n == nil {
		return want
	}
	name, warning := n.take(want, owner, thing)
	if warning != "" {
		diag.Add("warning", warning)
	}
	return name
}
