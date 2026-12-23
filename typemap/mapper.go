package typemap

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/iansmith/catherine/webidl"
)

// GoType is a resolved Go type expression produced by the TypeMapper.
// PkgPath is the import path of the package that declares the type ("" for
// predeclared / built-in types). Name is the unqualified type name. Pointer
// indicates the type should be written as *Name in generated source.
//
// Unresolved is true when the mapper could not find an explicit Go type for
// the IDL base — either an unimplemented generic or a name the mapper was not
// told about (see For). Such a type maps to any. Intentional mappings (scalars,
// string types, IDL any/object/undefined/void, and every name the IR defines)
// always have Unresolved=false. UnresolvedNames says which names were at fault.
type GoType struct {
	PkgPath    string
	Name       string
	Pointer    bool
	Unresolved bool
	// Annotation carries IDL extended-attribute modifiers that affect codegen
	// semantics but not the Go type name (e.g. "Clamp", "EnforceRange",
	// "AllowShared"). Empty when no modifier applies.
	Annotation string
}

// String returns the Go source representation of the type — the form that
// would appear directly in generated code. For predeclared types (PkgPath=="")
// this is just the name, optionally pointer-prefixed. For package-scoped types
// this uses the last path segment of PkgPath as the package qualifier, e.g.
// PkgPath="net/http", Name="Request" → "http.Request".
//
// A zero-value GoType (Name=="") returns "".
func (g GoType) String() string {
	if g.Name == "" {
		return ""
	}
	prefix := ""
	if g.Pointer {
		prefix = "*"
	}
	if g.PkgPath == "" {
		return prefix + g.Name
	}
	return prefix + pkgQualifier(g.PkgPath) + "." + g.Name
}

// Mapper translates *webidl.IDLType values from the resolved IR into GoType
// expressions. All codegen sub-packages call into Mapper rather than producing
// Go type strings directly.
//
// The zero value (Mapper{}) is ready to use and knows only the types Web IDL
// itself defines: every other name maps to any, Unresolved. For returns a
// Mapper that also knows the names an IR defines.
type Mapper struct {
	ir     *webidl.IR
	goName func(*webidl.MergedDef) string
	// buffer gives the name of the Go type of a buffer source: nil where
	// there is none (WithBuffer).
	buffer func() string
}

// For returns a Mapper that resolves the names ir defines, each to the Go type
// generated for it:
//
//	interface                     → the Go interface
//	callback interface            → the Go func type, or the Go interface if
//	                                it has more than one operation
//	enum                          → the Go string type
//	dictionary                    → the Go struct
//	typedef                       → the Go alias
//	callback function             → the Go interface, whose one method
//	                                calls the function
//
// goName gives the name of the Go type generated for a definition; it is only
// asked about the five kinds above. An interface mixin and a namespace are not
// types, so their names stay unresolved, like a name ir does not define.
func For(ir *webidl.IR, goName func(*webidl.MergedDef) string) Mapper {
	return Mapper{ir: ir, goName: goName}
}

// WithBuffer returns m, knowing also Web IDL's buffer source types
// (webidl.BufferSourceTypes: ArrayBuffer, DataView and the typed arrays), and
// a union of nothing but them (ArrayBufferView, BufferSource), each as the one
// Go type buffer names. A value of that type is a value type: a nullable
// buffer source is a pointer to it. buffer is asked each time a type is mapped
// to it, so that whoever declares the type knows that something names it.
//
// Without it they have no Go type: each maps to any, Unresolved, and a union
// of them to any, as every union does.
func (m Mapper) WithBuffer(buffer func() string) Mapper {
	m.buffer = buffer
	return m
}

// BufferSource reports whether t is a buffer source type, itself or through
// typedefs, nullable or not: one of webidl.BufferSourceTypes, or a union of
// nothing but them. types is the types a value of it is of, in the order they
// are written and each once. It is false of every type for a Mapper that has
// no Go type for one (WithBuffer).
func (m Mapper) BufferSource(t *webidl.IDLType) (types []string, ok bool) {
	u, _ := m.NonNull(t)
	if u == nil || u.Nullable {
		return nil, false
	}
	return m.bufferTypes(u, nil)
}

// isBufferName reports whether base is a buffer source type that has a Go
// type: one of Web IDL's, for a Mapper that was given the type's name.
func (m Mapper) isBufferName(base string) bool {
	return m.buffer != nil && slices.Contains(webidl.BufferSourceTypes, base)
}

// bufferTypes is BufferSource of u, its own being nullable left aside: u is
// what its typedefs lead to. within is the unions it is inside of, so that
// one that holds itself ends.
func (m Mapper) bufferTypes(u *webidl.IDLType, within []*webidl.IDLType) (types []string, ok bool) {
	switch {
	case u == nil || u.Generic != "":
		return nil, false
	case !u.Union:
		if !m.isBufferName(u.Base) {
			return nil, false
		}
		return []string{u.Base}, true
	case slices.Contains(within, u):
		return nil, false
	}
	for _, sub := range u.Subtypes {
		// A nullable member makes the union nullable, which the struct is
		// not: it is a union like any other.
		member := m.Underlying(sub)
		if member == nil || member.Nullable {
			return nil, false
		}
		of, ok := m.bufferTypes(member, append(within, u))
		if !ok {
			return nil, false
		}
		for _, name := range of {
			if !slices.Contains(types, name) {
				types = append(types, name)
			}
		}
	}
	return types, len(types) > 0
}

// MapType maps a single IDLType to a GoType. Returns an error if t is nil,
// if t has both Union and Generic set (malformed node), or if t carries no
// recognisable type information (Union=false, Generic="", Base=""). Union types
// map to intentional any (Unresolved:false); all generic families are handled
// (sequences, record, Promise).
//
// Note: a nil error does not guarantee a fully-resolved type. Unrecognised base
// types and unrecognised generics return GoType{Name:"any", Unresolved:true}
// with no error. Intentional mappings (including union→any) return
// Unresolved:false. Check GoType.Unresolved before emitting code to avoid
// silently producing any for unmapped names.
func (m Mapper) MapType(t *webidl.IDLType) (GoType, error) {
	if t == nil {
		return GoType{}, fmt.Errorf("MapType: nil IDLType")
	}

	var got GoType
	switch {
	case t.Union && t.Generic != "":
		return GoType{}, fmt.Errorf("MapType: IDLType has both Union and Generic set (malformed node)")
	case t.Union:
		if _, buffer := m.BufferSource(t); buffer {
			got = GoType{Name: m.buffer()}
		} else {
			got = unionToAny(t)
		}
	case t.Generic != "":
		var genErr error
		got, genErr = m.mapGeneric(t)
		if genErr != nil {
			return GoType{}, genErr
		}
	case t.Base != "":
		got = m.mapBase(t)
		got.Annotation = extAttrAnnotation(t.ExtAttrs)
	default:
		return GoType{}, fmt.Errorf("MapType: IDLType has neither Union, Generic, nor Base set")
	}

	// Nullable post-processing: T? → *T for value types. Reference types are
	// already nil-able, so they are left unchanged.
	if t.Nullable && m.isValueType(t, nil) {
		got.Pointer = true
	}

	return got, nil
}

// ---------------------------------------------------------------------------
// Generic and union resolution
// ---------------------------------------------------------------------------

// unionToAny maps all IDL union types to Go's any. This is an intentional
// design decision: union→any loses static type information but is the
// simplest mapping that unblocks codegen. Callers that need per-member
// typing narrow with type assertions. Unresolved is false because this is
// a deliberate choice, not an unimplemented stub.
func unionToAny(_ *webidl.IDLType) GoType { return GoType{Name: "any"} }

// mapGeneric resolves IDLType nodes with a non-empty Generic field. The three
// IDL sequence-like generics (sequence, FrozenArray, ObservableArray) map to Go
// slices; async_sequence is IDL-to-JS only and returns an error. record maps to
// map[string]V; Promise maps to any (see case "Promise" for the rationale).
// Other generics remain as Unresolved stubs until a follow-on ticket implements them.
//
// FrozenArray and ObservableArray are both mapped to plain []T. FrozenArray is
// immutable in WebIDL — callers must not mutate the returned slice. ObservableArray
// mutation side effects (platform observer hooks) are out of scope.
func (m Mapper) mapGeneric(t *webidl.IDLType) (GoType, error) {
	if t.IsSequenceLike() {
		if len(t.Subtypes) == 0 {
			return GoType{}, fmt.Errorf("MapType: %s has no type parameter", t.Generic)
		}
		elem, err := m.MapType(t.Subtypes[0])
		if err != nil {
			return GoType{}, fmt.Errorf("%s element: %w", t.Generic, err)
		}
		return GoType{Name: "[]" + elem.String(), Unresolved: elem.Unresolved}, nil
	}
	switch t.Generic {
	case "async_sequence":
		return GoType{}, fmt.Errorf("MapType: async_sequence is IDL-to-JS only and should have been rejected by validate.go")
	case "record":
		if len(t.Subtypes) != 2 {
			return GoType{}, fmt.Errorf("MapType: record requires exactly 2 type parameters, got %d", len(t.Subtypes))
		}
		// WebIDL §3.2.26 restricts record key types to DOMString, USVString, or
		// ByteString. Use webidl.StringTypes (the parser's authoritative list) rather
		// than nonScalarGoTypes, which also contains CSSOMString and would silently
		// accept an invalid key.
		if t.Subtypes[0] == nil {
			return GoType{}, fmt.Errorf("MapType: record key type is nil")
		}
		if !isRecordKeyType(t.Subtypes[0].Base) {
			return GoType{}, fmt.Errorf("MapType: record key type must be DOMString, USVString, or ByteString, got %q", t.Subtypes[0].Base)
		}
		val, err := m.MapType(t.Subtypes[1])
		if err != nil {
			return GoType{}, fmt.Errorf("record value: %w", err)
		}
		return GoType{Name: "map[string]" + val.String(), Unresolved: val.Unresolved}, nil
	case "Promise":
		// Promise<T> is mapped to any (intentional punt, not an unresolved stub).
		// Go cannot faithfully represent single-resolution Promise semantics at the
		// type level without a dedicated runtime type. Mapping to any unblocks codegen;
		// callers that need typed resolution narrow with type assertions. This is
		// revisable once the codegen layer has a clearer picture of Promise call sites.
		if len(t.Subtypes) != 1 {
			return GoType{}, fmt.Errorf("MapType: Promise requires exactly 1 type parameter, got %d", len(t.Subtypes))
		}
		// Validate the type parameter even though its resolved GoType is discarded.
		// This surfaces errors in T (e.g. async_sequence, which is IDL-to-JS only)
		// rather than silently accepting Promise<invalid>.
		if _, err := m.MapType(t.Subtypes[0]); err != nil {
			return GoType{}, fmt.Errorf("Promise type parameter: %w", err)
		}
		return GoType{Name: "any"}, nil
	default:
		// Other generics remain as stubs until a follow-on ticket implements them.
		return GoType{Name: "any", Unresolved: true}, nil
	}
}

// isRecordKeyType reports whether base is a valid WebIDL record key type.
// Only DOMString, USVString, and ByteString are permitted (WebIDL §3.2.26).
// Uses webidl.StringTypes as the single source of truth, matching the parser.
func isRecordKeyType(base string) bool {
	return slices.Contains(webidl.StringTypes, base)
}

// extAttrAnnotation scans a list of IDL extended attributes and returns the
// name of the first recognised type-modifier attribute ("Clamp",
// "EnforceRange", "AllowShared"). Returns "" when none is present or when
// all attributes are unrecognised — unknown attributes are silently ignored.
func extAttrAnnotation(attrs []*webidl.ExtAttr) string {
	for _, a := range attrs {
		switch a.Name {
		case webidl.ExtAttrClamp, webidl.ExtAttrEnforceRange, webidl.ExtAttrAllowShared:
			return a.Name
		}
	}
	return ""
}

// scalarGoTypes maps IDL primitive scalar base names to their Go predeclared
// type names. "octet" is the WebIDL unsigned-byte primitive (the IDL keyword;
// not "unsigned byte" as sometimes written in prose).
var scalarGoTypes = map[string]string{
	"boolean":             "bool",
	"byte":                "int8",
	"octet":               "uint8",
	"short":               "int16",
	"unsigned short":      "uint16",
	"long":                "int32",
	"unsigned long":       "uint32",
	"long long":           "int64",
	"unsigned long long":  "uint64",
	"float":               "float32",
	"unrestricted float":  "float32",
	"double":              "float64",
	"unrestricted double": "float64",
}

// nonScalarGoTypes maps WebIDL string and special/sentinel type bases to Go
// predeclared type names.
//
// String types all collapse to bare string; semantic distinctions (UTF-16 vs.
// UTF-8, byte-range validity) are caller responsibility. ByteString maps to
// string rather than []byte — the IDL model treats it as a string, and
// callers who need byte access convert with []byte(s).
//
// undefined and void ("no value") map to any because the mapper cannot know
// return vs. argument position. The codegen layer (CATH-46+) decides whether
// to emit a return type.
var nonScalarGoTypes = map[string]string{
	// string types
	"ByteString":  "string",
	"CSSOMString": "string", // CSS Object Model string; recognized by webidl/validate.go
	"DOMString":   "string",
	"USVString":   "string",
	// special / sentinel types
	"any":       "any",
	"object":    "any",
	"undefined": "any",
	"void":      "any",
}

// mapBase resolves an IDLType with a non-empty Base field to a GoType. Scalar
// primitive types are mapped via scalarGoTypes; string and special/sentinel
// types via nonScalarGoTypes; a name the IR defines to the Go type generated
// for it. Any other base falls back to GoType{Name: "any", Unresolved: true}.
func (m Mapper) mapBase(t *webidl.IDLType) GoType {
	if name, ok := builtinGoType(t.Base); ok {
		return GoType{Name: name}
	}
	if def := m.typeDef(t.Base); def != nil {
		return GoType{Name: m.goName(def)}
	}
	if m.isBufferName(t.Base) {
		return GoType{Name: m.buffer()}
	}
	return GoType{Name: "any", Unresolved: true}
}

// builtinGoType is the Go type of a base name Web IDL itself defines.
func builtinGoType(base string) (string, bool) {
	if name, ok := scalarGoTypes[base]; ok {
		return name, true
	}
	name, ok := nonScalarGoTypes[base]
	return name, ok
}

// typeDef returns the definition a base name refers to, or nil when the IR
// does not define the name or defines it as something that is not a type. A
// name Web IDL gives a Go type of its own refers to that type and to no
// definition, whatever the IR defines the name as (mapBase).
func (m Mapper) typeDef(base string) *webidl.MergedDef {
	if _, builtin := builtinGoType(base); builtin {
		return nil
	}
	def := m.ir.Lookup(base)
	if def == nil {
		return nil
	}
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		if p.Variant != webidl.IfaceMixin {
			return def
		}
	case *webidl.Enum, *webidl.Dictionary, *webidl.Typedef, *webidl.CallbackFunction:
		return def
	}
	return nil
}

// Underlying follows t through the typedefs that name it and returns the type
// they lead to. A nullable type, a union and a generic are each what they are,
// whatever they are made of, and so is a typedef that leads back to itself.
func (m Mapper) Underlying(t *webidl.IDLType) *webidl.IDLType {
	return m.follow(t, nil)
}

// follow is Underlying. each, if there is one, is called with every type on
// the way: t, the type each typedef names, the last of which is returned.
func (m Mapper) follow(t *webidl.IDLType, each func(*webidl.IDLType)) *webidl.IDLType {
	var seen []*webidl.Typedef
	for t != nil {
		if each != nil {
			each(t)
		}
		if t.Nullable || t.Union || t.Generic != "" {
			break
		}
		def := m.typeDef(t.Base)
		if def == nil {
			break
		}
		td, isTypedef := def.Primary.(*webidl.Typedef)
		if !isTypedef || slices.Contains(seen, td) {
			break
		}
		seen = append(seen, td)
		t = td.IDLType
	}
	return t
}

// NonNull returns the type of a value of t that is not null, and whether t is
// nullable: t followed through the typedefs that name it (Underlying), with
// its being nullable set aside, once, and the typedefs of what is left
// followed in their turn.
func (m Mapper) NonNull(t *webidl.IDLType) (u *webidl.IDLType, nullable bool) {
	return m.nonNull(t, nil)
}

// nonNull is NonNull. each, if there is one, is called with every type on the
// way, as follow calls it: a nullable type both as it is and as the type of
// what is not null.
func (m Mapper) nonNull(t *webidl.IDLType, each func(*webidl.IDLType)) (u *webidl.IDLType, nullable bool) {
	u = m.follow(t, each)
	if u != nil && u.Nullable {
		inner := *u
		inner.Nullable = false
		u, nullable = m.follow(&inner, each), true
	}
	return u, nullable
}

// TypeExtAttrs returns the extended attributes of the type t: its own, and
// those of every type NonNull goes through to say what a value of t is. The
// [Clamp] of `typedef [Clamp] octet Channel` is an attribute of every Channel,
// and of every `Channel?`.
func (m Mapper) TypeExtAttrs(t *webidl.IDLType) []*webidl.ExtAttr {
	var attrs []*webidl.ExtAttr
	m.nonNull(t, func(on *webidl.IDLType) {
		for _, attr := range on.ExtAttrs {
			if !slices.Contains(attrs, attr) { // a nullable type is seen twice
				attrs = append(attrs, attr)
			}
		}
	})
	return attrs
}

// Definition returns the definition t names, itself or through typedefs, and
// whether the type is nullable. There is no definition for a union or a
// generic, or for a name the IR does not define as a type.
func (m Mapper) Definition(t *webidl.IDLType) (def *webidl.MergedDef, nullable bool) {
	u, nullable := m.NonNull(t)
	if u == nil || u.Nullable || u.Union || u.Generic != "" {
		return nil, false
	}
	if def = m.typeDef(u.Base); def == nil {
		return nil, false
	}
	return def, nullable
}

// Interface returns the regular interface t names, itself or through
// typedefs, and whether the type is nullable: a value of it may be null in
// place of an object. There is no interface for a union or a generic, for a
// name the IR does not define, or for one that is anything else.
func (m Mapper) Interface(t *webidl.IDLType) (def *webidl.MergedDef, nullable bool) {
	def, nullable = m.Definition(t)
	if def == nil {
		return nil, false
	}
	if iface, ok := def.Primary.(*webidl.Interface); !ok || iface.Variant != webidl.IfaceRegular {
		return nil, false
	}
	return def, nullable
}

// Enum reports whether t names an enum, itself or through typedefs, nullable
// or not: a value of it that is not null is one of the enum's strings.
func (m Mapper) Enum(t *webidl.IDLType) bool {
	def, _ := m.Definition(t)
	if def == nil {
		return false
	}
	_, ok := def.Primary.(*webidl.Enum)
	return ok
}

// Primitive reports whether the Go type of t is a boolean, a number or a
// string: one of Web IDL's primitive types, or a typedef that leads to one.
// These are the types a Go constant can have. A nullable one is a pointer, so
// it is not.
func (m Mapper) Primitive(t *webidl.IDLType) bool {
	u := m.Underlying(t)
	if u == nil || u.Nullable || u.Union || u.Generic != "" {
		return false
	}
	name, ok := builtinGoType(u.Base)
	return ok && valueTypeNames[name]
}

// NamesItself reports whether the Go type of typedef td would have td's own
// name in it: td is defined as itself, as another typedef that leads back to
// it, or as a sequence or record of either. A union and a Promise end the
// chain, since each is any whatever it is made of.
func (m Mapper) NamesItself(td *webidl.Typedef) bool {
	var reaches func(t *webidl.IDLType, seen []*webidl.Typedef) bool
	reaches = func(t *webidl.IDLType, seen []*webidl.Typedef) bool {
		if t == nil || t.Union || t.Generic == "Promise" {
			return false
		}
		for _, sub := range t.Subtypes {
			if reaches(sub, seen) {
				return true
			}
		}
		def := m.typeDef(t.Base)
		if def == nil {
			return false
		}
		next, isTypedef := def.Primary.(*webidl.Typedef)
		if !isTypedef || slices.Contains(seen, next) {
			return false
		}
		return next == td || reaches(next.IDLType, append(seen, next))
	}
	return reaches(td.IDLType, nil)
}

// UnresolvedNames returns the type names in t that have no Go type, in the
// order they appear and each once: a name the mapper was not told about (see
// For), or one of Web IDL's own types that is not mapped (bigint, symbol, and
// ArrayBuffer and the other buffer source types unless WithBuffer gave them a
// type). It looks inside unions, Promise and
// the other generics, whose Go types hide the names they were written with.
func (m Mapper) UnresolvedNames(t *webidl.IDLType) []string {
	var out []string
	var walk func(t *webidl.IDLType)
	walk = func(t *webidl.IDLType) {
		if t == nil {
			return
		}
		for _, sub := range t.Subtypes {
			walk(sub)
		}
		if t.Base == "" || slices.Contains(out, t.Base) {
			return
		}
		if _, ok := builtinGoType(t.Base); ok || m.typeDef(t.Base) != nil {
			return
		}
		if !m.isBufferName(t.Base) {
			out = append(out, t.Base)
		}
	}
	walk(t)
	return out
}

// valueTypeNames lists the predeclared Go types that are value types: a
// nullable IDL type maps to a pointer (*T) for these, since reference types
// (interfaces, slices, maps, funcs) are already nil-able and must not gain an
// extra pointer layer. See isValueType for the types an IR defines.
var valueTypeNames = map[string]bool{
	"bool": true,
	// "byte" is intentionally absent: mapBase never emits Name="byte"
	// (IDL "byte"→int8, IDL "octet"→uint8). If you add a path that emits
	// Name="byte", add it here too or nullable promotion will be silently skipped.
	"rune":    true,
	"int":     true,
	"int8":    true,
	"int16":   true,
	"int32":   true,
	"int64":   true,
	"uint":    true,
	"uint8":   true,
	"uint16":  true,
	"uint32":  true,
	"uint64":  true,
	"uintptr": true,
	"float32": true,
	"float64": true,
	"string":  true,
}

// isValueType reports whether the Go type of t, leaving t's own "?" aside, is
// a value type. A typedef is one when the type it names is; seen holds the
// typedefs already followed, so typedefs that name each other end.
func (m Mapper) isValueType(t *webidl.IDLType, seen []*webidl.Typedef) bool {
	// A buffer source is a struct, and so is a union of nothing but them.
	if _, buffer := m.bufferTypes(t, nil); buffer {
		return true
	}
	if t.Union || t.Generic != "" {
		return false
	}
	if name, ok := builtinGoType(t.Base); ok {
		return valueTypeNames[name]
	}
	def := m.typeDef(t.Base)
	if def == nil {
		return false
	}
	switch p := def.Primary.(type) {
	case *webidl.Enum, *webidl.Dictionary:
		return true
	case *webidl.Typedef:
		// A nullable target is already a pointer or a reference type.
		if p.IDLType == nil || p.IDLType.Nullable || slices.Contains(seen, p) {
			return false
		}
		return m.isValueType(p.IDLType, append(seen, p))
	}
	return false
}

// pkgQualifier derives the Go package qualifier (the short name written in
// source code) from a Go import path. It handles two versioned-module patterns
// that path.Base alone gets wrong:
//
//   - gopkg.in/yaml.v3  → last segment "yaml.v3"; strips after the first dot → "yaml"
//   - github.com/u/r/v2 → last segment "v2" (a bare major-version dir); uses the
//     preceding segment → "r"
//
// For unversioned paths (net/http, github.com/iansmith/catherine/webidl) the result
// is the same as path.Base.
func pkgQualifier(importPath string) string {
	seg := path.Base(importPath)
	if isMajorVersionSegment(seg) {
		seg = path.Base(path.Dir(importPath))
	}
	if i := strings.Index(seg, "."); i != -1 {
		seg = seg[:i]
	}
	return seg
}

// isMajorVersionSegment reports whether s is a bare Go major-version directory
// name ("v2", "v3", …). These are not valid package qualifiers on their own.
func isMajorVersionSegment(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, c := range s[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
