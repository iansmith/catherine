package codegen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// enumEntry holds one const's Go identifier and the original IDL string value.
type enumEntry struct {
	constName string
	idlValue  string
}

// EnumDecl is a Decl that emits a Go named-string type, a const block, a
// Parse helper and a Valid method from a WebIDL enum definition.
type EnumDecl struct {
	typeName  string
	parseName string // the Parse helper's name
	entries   []enumEntry
}

// NewEnumDecl creates an EnumDecl from a WebIDL enum's name and string values.
// Sanitization collisions are reported to diag (first value wins).
// diag must not be nil.
func NewEnumDecl(idlName string, idlValues []string, diag *Diagnostics) *EnumDecl {
	return newEnumDecl(idlName, idlValues, nil, diag)
}

// newEnumDecl is NewEnumDecl for an enum of an IR, whose constants and Parse
// helper are named for the package (names).
func newEnumDecl(idlName string, idlValues []string, names *packageNames, diag *Diagnostics) *EnumDecl {
	if diag == nil {
		diag = NewDiagnostics()
	}

	// Reject names with no letter or digit content — they produce the fallback
	// identifier "X", which is valid Go but almost certainly a caller bug.
	if !hasAlnum(idlName) {
		diag.Add("error", fmt.Sprintf("enum name %q has no letter or digit content; cannot produce a valid Go type name", idlName))
	}

	return enumDeclNamed(enumIdent(idlName), enumLabel(idlName), idlValues, names, diag)
}

// enumDeclNamed is the EnumDecl of the Go type typeName, with a constant for
// each of idlValues. label is what a message calls the type: an enum of the
// IDL's, or a type the generator declares of itself, whose name may have
// given way to a definition's and so is not asked of an IDL name again.
func enumDeclNamed(typeName, label string, idlValues []string, names *packageNames, diag *Diagnostics) *EnumDecl {
	seen := make(map[string]bool)
	var entries []enumEntry
	for _, v := range idlValues {
		suffix := enumValueSanitize(v)
		constName := typeName + suffix
		if seen[constName] {
			diag.Add("error", fmt.Sprintf("%s: const name collision for %q (maps to %q; first value wins)", label, v, constName))
			continue
		}
		seen[constName] = true
		constName = names.invent(constName, label, fmt.Sprintf("value %q", v), diag)
		entries = append(entries, enumEntry{constName: constName, idlValue: v})
	}

	parseName := names.invent("Parse"+typeName, label, "parser", diag)
	return &EnumDecl{typeName: typeName, parseName: parseName, entries: entries}
}

func (e *EnumDecl) declName() string { return e.typeName }

// declSource implements Decl. It emits:
//
//	type T string
//
//	const (
//	    TFoo T = "foo"
//	    TBar T = "bar"
//	)
//
//	func ParseT(s string) (T, bool) { ... }
//
//	func (e T) Valid() bool { ... }
func (e *EnumDecl) declSource() string {
	var sb strings.Builder

	sb.WriteString("type ")
	sb.WriteString(e.typeName)
	sb.WriteString(" string\n")

	if len(e.entries) > 0 {
		sb.WriteString("\nconst (\n")
		for _, entry := range e.entries {
			sb.WriteString("\t")
			sb.WriteString(entry.constName)
			sb.WriteString(" ")
			sb.WriteString(e.typeName)
			sb.WriteString(" = ")
			sb.WriteString(strconv.Quote(entry.idlValue))
			sb.WriteString("\n")
		}
		sb.WriteString(")\n")
	}

	// When "" is a valid IDL value, the not-found return ("", false) compares
	// equal to the Empty const. Generate a warning comment so callers know
	// to always check the bool.
	if empty := slices.IndexFunc(e.entries, func(entry enumEntry) bool { return entry.idlValue == "" }); empty >= 0 {
		sb.WriteString("\n// ")
		sb.WriteString(e.parseName)
		sb.WriteString(" returns the ")
		sb.WriteString(e.typeName)
		sb.WriteString(" constant for s and true if s is a valid IDL value.\n")
		sb.WriteString("// Note: the not-found return equals ")
		sb.WriteString(e.entries[empty].constName)
		sb.WriteString(" because \"\" is a valid member; always check the bool.\n")
	}
	sb.WriteString("\nfunc ")
	sb.WriteString(e.parseName)
	sb.WriteString("(s string) (")
	sb.WriteString(e.typeName)
	sb.WriteString(", bool) {\n")
	if len(e.entries) > 0 {
		sb.WriteString("\tswitch s {\n\tcase ")
		for i, entry := range e.entries {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(strconv.Quote(entry.idlValue))
		}
		sb.WriteString(":\n\t\treturn ")
		sb.WriteString(e.typeName)
		sb.WriteString("(s), true\n\t}\n")
	}
	sb.WriteString("\treturn \"\", false\n}\n")

	// The question a conversion asks of the type (rt.Enum), which the parser
	// answers: the values are listed once.
	fmt.Fprintf(&sb, "\n// Valid reports whether e is one of the enumeration's values.\nfunc (e %s) Valid() bool {\n\t_, ok := %s(string(e))\n\treturn ok\n}\n", e.typeName, e.parseName)
	return sb.String()
}

// enumIdent normalises a WebIDL string (an enum name or value, which may
// contain characters outside the set IdentSanitize handles) into a valid
// exported Go identifier. Every rune that is not [A-Za-z0-9-_] becomes an
// underscore, which IdentSanitize then treats as a segment separator.
func enumIdent(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
	}
	return IdentSanitize(sb.String())
}

// enumValueSanitize converts a WebIDL enum string value to a Go identifier
// suffix. An empty value maps to "Empty"; all others go through enumIdent.
func enumValueSanitize(v string) string {
	if v == "" {
		return "Empty"
	}
	return enumIdent(v)
}
