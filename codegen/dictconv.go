package codegen

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// A dictionary is converted member by member (Web IDL's "convert a JavaScript
// value to dictionary"). The bindings file gives each dictionary's struct a
// method, dictionaryMethod, that sets its fields from an object: its inherited
// dictionary's first, then its own in the order of the members' names, each
// read by the name IDL gives it and converted as its type is. The conversion
// to the dictionary type is the runtime's rt.ToDictionary, which calls it.

// dictionaryMethod is the method of a dictionary's struct that sets its
// members from an object. No field has the name unless a member is written so
// (convertsByMembers).
const dictionaryMethod = "FromJS"

// dictionaryOf is the dictionary the type u names, itself or through
// typedefs, where the dictionary is converted member by member: nil for any
// other type, and for a dictionary that is not (convertsByMembers).
func dictionaryOf(u *webidl.IDLType, tm typemap.Mapper) *webidl.MergedDef {
	def, _ := tm.Definition(u)
	if def == nil || !convertsByMembers(def) {
		return nil
	}
	return def
}

// convertsByMembers reports whether def is a dictionary whose struct can have
// the method: none of its members is a field of the method's name, which Go
// allows no type to have beside it. One that cannot is left to reflection, as
// every dictionary was, and newDictConverter says so.
func convertsByMembers(def *webidl.MergedDef) bool {
	if _, ok := def.Primary.(*webidl.Dictionary); !ok {
		return false
	}
	return !slices.ContainsFunc(def.Members, func(m webidl.Member) bool {
		f, ok := m.(*webidl.Field)
		return ok && IdentSanitize(f.Name) == dictionaryMethod
	})
}

// dictConverterDecl declares the method for one dictionary.
type dictConverterDecl struct {
	typeName string
	parent   string // the Go type of the dictionary it inherits from, where that one has the method; "" for none
	members  []string
}

func (d *dictConverterDecl) declName() string { return d.typeName + "." + dictionaryMethod }

func (d *dictConverterDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s sets the members of the dictionary from obj, each converted as its\n// type is: see rt.ToDictionary. obj is nil for the dictionary with nothing given.\n", dictionaryMethod)
	fmt.Fprintf(&sb, "func (d *%s) %s(c *rt.Ctx, obj *goja.Object) {\n", d.typeName, dictionaryMethod)
	if d.parent != "" {
		fmt.Fprintf(&sb, "\td.%s.%s(c, obj)\n", d.parent, dictionaryMethod)
	}
	for _, m := range d.members {
		sb.WriteString("\t" + m + "\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}

// newDictConverter is the declaration of the method for the dictionary p,
// which def declares: nil, with a warning, where its struct cannot have one.
//
// The members are those the struct has a field for (dispatchDict): one whose
// type has no Go type, or whose name is no Go identifier of its own, has none
// and is not read.
func newDictConverter(p *webidl.Dictionary, def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) Decl {
	if !convertsByMembers(def) {
		diag.Add("warning", fmt.Sprintf("dictionary %q: a member is named as the method %s is — the dictionary is not converted member by member", p.Name, dictionaryMethod))
		return nil
	}
	// What layer 1 reported of the struct is layer 1's to report.
	layer1 := dispatchDict(p, def, tm, NewDiagnostics())[0].(*DictDecl)
	decl := &dictConverterDecl{typeName: layer1.typeName}
	if def.Parent != nil && convertsByMembers(def.Parent) {
		decl.parent = layer1.parentGoName
	}
	fields := slices.Clone(layer1.fields)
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
		// The null of a nullable type, and of `any`, is nil in Go.
		if nullable || heldAsAny(held) {
			return "nil", false
		}
	case webidl.CVDictionary:
		if convertsUndefined(f.IDLType, tm) {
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
	lit, _ := defaultLit(&webidl.Argument{IDLType: f.IDLType, Default: f.Default}, tm)
	if lit == "" {
		diag.Add("warning", fmt.Sprintf("dictionary %q: member %q: its default is not a value of %s the generator can write — the member is unset where it is not given", p.Name, f.Name, f.IDLType))
	}
	return lit, false
}

// convertsUndefined reports whether the conversion to t makes of undefined
// what the default {} is: t is a dictionary that is converted member by
// member, which undefined is the one with nothing given of, or a union that
// has one as a member and neither a nullable type nor undefined, which
// undefined would be instead.
func convertsUndefined(t *webidl.IDLType, tm typemap.Mapper) bool {
	a := argTypeOf(t, tm)
	return !a.nullable && !a.has(catUndefined) && slices.ContainsFunc(a.members, func(m memberType) bool {
		return m.dictionary && dictionaryOf(m.of, tm) != nil
	})
}
