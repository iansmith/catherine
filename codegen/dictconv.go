package codegen

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// A dictionary is converted member by member (Web IDL's "convert a JavaScript
// value to dictionary"). The bindings file has a function for each dictionary
// (dictionaryConverter) that makes its struct of a value: the members of the
// dictionary it inherits from first, by that one's function, then its own in
// the order of the members' names, each read by the name IDL gives it and
// converted as its type is. The function is the conversion to the dictionary
// type, wherever a value of the type is.
//
// A function, and no method of the struct: a struct with a method is, to a
// script it reaches, an object with that method to call, and no field of the
// struct could have the method's name.

// dictionaryConverter is the name of the function that converts a value to
// the dictionary whose Go type is typeName. It needs no settling against the
// other names of the package: two dictionaries with one type name are an
// error already, and the only other package-level names that begin with a
// small letter are a namespace's type, which ends in Type, a binding's maker,
// which ends in Binding or an underscore, a callback function's type
// (callbackAdapter), which ends in Callback, and scriptExceptionType, which
// does not end in FromJS.
func dictionaryConverter(typeName string) string { return unexported(typeName) + "FromJS" }

// dictionaryOf is the dictionary the type u names, itself or through
// typedefs: nil for any other type.
func dictionaryOf(u *webidl.IDLType, tm typemap.Mapper) *webidl.MergedDef {
	def, _ := tm.Definition(u)
	if def == nil {
		return nil
	}
	if _, ok := def.Primary.(*webidl.Dictionary); !ok {
		return nil
	}
	return def
}

// dictConverterDecl declares the function for one dictionary.
type dictConverterDecl struct {
	idlName  string
	typeName string
	parent   string // the Go type of the dictionary it inherits from; "" for none
	members  []string
}

func (d *dictConverterDecl) declName() string { return dictionaryConverter(d.typeName) }

func (d *dictConverterDecl) declSource() string {
	var sb strings.Builder
	name := dictionaryConverter(d.typeName)
	fmt.Fprintf(&sb, "// %s converts v to the dictionary %s, member by member: see\n// rt.DictionaryObject.\n", name, d.idlName)
	fmt.Fprintf(&sb, "func %s(c *rt.Ctx, v goja.Value) (d %s) {\n", name, d.typeName)
	// The value is seen to be one a dictionary can be of before any member
	// is read, the inherited ones too.
	obj := "obj := "
	if len(d.members) == 0 {
		obj = ""
	}
	fmt.Fprintf(&sb, "\t%srt.DictionaryObject(c, v, %q)\n", obj, d.idlName)
	if d.parent != "" {
		fmt.Fprintf(&sb, "\td.%s = %s(c, v)\n", d.parent, dictionaryConverter(d.parent))
	}
	for _, m := range d.members {
		sb.WriteString("\t" + m + "\n")
	}
	sb.WriteString("\treturn d\n}\n")
	return sb.String()
}

// newDictConverter is the declaration of the function for the dictionary p,
// which def declares.
//
// The members are those the struct has a field for (dispatchDict): one whose
// type has no Go type, or whose name is no Go identifier of its own, has none
// and is not read.
func newDictConverter(p *webidl.Dictionary, def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) *dictConverterDecl {
	// What layer 1 reported of the struct is layer 1's to report.
	layer1 := newDictDeclFor(p, def, tm, NewDiagnostics())
	decl := &dictConverterDecl{idlName: p.Name, typeName: layer1.typeName}
	if def.Parent != nil {
		if _, ok := def.Parent.Primary.(*webidl.Dictionary); ok {
			decl.parent = layer1.parentGoName
		}
	}
	fields := layer1.fields
	slices.SortFunc(fields, func(a, b dictField) int { return strings.Compare(a.idlName, b.idlName) })
	for _, field := range fields {
		f := memberNamed(def, field.idlName)
		conv := conversionOf(f.IDLType, f.ExtAttrs, tm).kept()
		set := fmt.Sprintf("d.%s = rt.", field.goName)
		switch otherwise, empty := memberDefault(p, f, tm, diag); {
		case f.Required:
			set += fmt.Sprintf("RequiredMember(c, obj, %q, %q, %s)", p.Name, f.Name, conv)
		case empty:
			set += fmt.Sprintf("MemberOrEmpty(c, obj, %q, %s)", f.Name, conv)
		case otherwise != "":
			set += fmt.Sprintf("MemberOr(c, obj, %q, %s, %s)", f.Name, conv, otherwise)
		default:
			set += fmt.Sprintf("Member(c, obj, %q, %s)", f.Name, conv)
		}
		decl.members = append(decl.members, set)
	}
	return decl
}

// memberNamed is the member of the dictionary def that IDL names name.
func memberNamed(def *webidl.MergedDef, name string) *webidl.Field {
	for _, m := range def.Members {
		if f, ok := m.(*webidl.Field); ok && f.Name == name {
			return f
		}
	}
	return nil
}

// memberDefault is the default of the member f of the dictionary p, for where
// a script gives it nothing: otherwise, the Go expression for it as a value of
// the member's Go type, or empty, where the default is {} for a type that
// converts undefined to it (a dictionary: its own members' defaults go with
// it). Neither, for a member that declares no default, a required one, and a
// default there is no expression for, which is reported: the member is then
// unset where it is not given.
func memberDefault(p *webidl.Dictionary, f *webidl.Field, tm typemap.Mapper, diag *Diagnostics) (otherwise string, empty bool) {
	if f.Default == nil || f.Required {
		return "", false
	}
	u, nullable := tm.NonNull(f.IDLType)
	held := goTypeOf(f.IDLType, tm)
	switch f.Default.Kind {
	case webidl.CVNull:
		// The null of a nullable type is nil in Go, and so is that of a
		// union. That of `any` is the script's (scalarLit).
		if nullable || heldAsAny(held) && scriptValue(u) == "" {
			return "nil", false
		}
	case webidl.CVDictionary:
		if next := emptyDefault(f.IDLType, tm); next != nil {
			// IDL allows no dictionary inside itself by defaults. Written as
			// it stands, the conversion of one would call itself for ever.
			if defaultReaches(next, p.Name, tm, map[string]bool{}) {
				diag.Add("warning", fmt.Sprintf("dictionary %q: member %q: its default {} is a dictionary that has %s for a default in turn, which has no end — the member is unset where it is not given", p.Name, f.Name, p.Name))
				return "", false
			}
			return "", true
		}
		if u != nil && u.Generic == "record" {
			return held + "{}", false
		}
	case webidl.CVSequence:
		if u != nil && u.IsSequenceLike() {
			return held + "{}", false
		}
	}
	lit, _ := defaultLit(f.IDLType, f.Default, tm)
	if lit == "" {
		diag.Add("warning", fmt.Sprintf("dictionary %q: member %q: its default is not a value of %s the generator can write — the member is unset where it is not given", p.Name, f.Name, f.IDLType))
	}
	return lit, false
}

// emptyDefault is the dictionary the default {} of a value of type t is, where
// the conversion to t makes that of undefined: t is a dictionary, which
// undefined is the one with nothing given of, or a union that has one as a
// member and neither a nullable type nor undefined, which undefined would be
// instead. nil for any other type.
func emptyDefault(t *webidl.IDLType, tm typemap.Mapper) *webidl.MergedDef {
	a := argTypeOf(t, tm)
	if a.nullable || a.has(catUndefined) {
		return nil
	}
	for _, m := range a.members {
		if m.dictionary {
			if def := dictionaryOf(m.of, tm); def != nil {
				return def
			}
		}
	}
	return nil
}

// convertsUndefined reports whether the conversion to t makes of undefined
// what the default {} is (emptyDefault).
func convertsUndefined(t *webidl.IDLType, tm typemap.Mapper) bool {
	return emptyDefault(t, tm) != nil
}

// defaultReaches reports whether the conversion of undefined to the
// dictionary from reads the members of the dictionary named: from is that
// dictionary or inherits from it, or a member of from, its own or inherited,
// has for its default {} a dictionary that does. seen is the dictionaries
// asked already.
func defaultReaches(from *webidl.MergedDef, name string, tm typemap.Mapper, seen map[string]bool) bool {
	for d := from; d != nil; d = d.Parent {
		dict, ok := d.Primary.(*webidl.Dictionary)
		if !ok || seen[dict.Name] {
			break
		}
		if dict.Name == name {
			return true
		}
		seen[dict.Name] = true
		for _, m := range d.Members {
			f, ok := m.(*webidl.Field)
			if !ok || f.Required || f.Default == nil || f.Default.Kind != webidl.CVDictionary {
				continue
			}
			if next := emptyDefault(f.IDLType, tm); next != nil && defaultReaches(next, name, tm, seen) {
				return true
			}
		}
	}
	return false
}
