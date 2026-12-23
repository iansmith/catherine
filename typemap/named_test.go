package typemap

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iansmith/catherine/webidl"
)

// namedIDL defines one name of every kind a type can refer to, and two kinds
// (a mixin, a namespace) that are never types.
const namedIDL = `
[Exposed=Window] interface Element {};
callback interface EventListener { undefined handleEvent(Element e); };
enum Mode { "open", "closed" };
dictionary Init { DOMString a; };
typedef unsigned long GLenum;
typedef (Element or DOMString) Either;
typedef Element ElementAlias;
typedef GLenum GLenumAlias;
typedef long? MaybeLong;
callback Handler = undefined (Element e);
interface mixin Mix {};
[Exposed=Window] namespace Tools {};
`

// namedMapper returns a Mapper that knows the names in namedIDL. Go names get
// a "Go" prefix so a test can tell the mapper asked for them.
func namedMapper(t *testing.T, src string) Mapper {
	t.Helper()
	defs, err := webidl.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ir, errs := webidl.Merge(defs)
	if len(errs) != 0 {
		t.Fatalf("merge: %v", errs)
	}
	return For(ir, func(def *webidl.MergedDef) string {
		switch p := def.Primary.(type) {
		case *webidl.Interface:
			return "Go" + p.Name
		case *webidl.Enum:
			return "Go" + p.Name
		case *webidl.Dictionary:
			return "Go" + p.Name
		case *webidl.Typedef:
			return "Go" + p.Name
		case *webidl.CallbackFunction:
			return "Go" + p.Name
		}
		t.Errorf("goName asked about %T, which is not a type", def.Primary)
		return ""
	})
}

// parseType parses the type written as src, e.g. "sequence<Element>?".
func parseType(t *testing.T, src string) *webidl.IDLType {
	t.Helper()
	defs, err := webidl.Parse("typedef " + src + " Probe;")
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	return defs[0].(*webidl.Typedef).IDLType
}

// mapSource maps the type written as src.
func mapSource(t *testing.T, m Mapper, src string) GoType {
	t.Helper()
	gt, err := m.MapType(parseType(t, src))
	if err != nil {
		t.Fatalf("MapType(%q): %v", src, err)
	}
	return gt
}

func TestNamedTypes(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL)
	for _, tc := range []struct{ idl, want string }{
		// One per kind, then the same name nullable. Interfaces and callbacks
		// are already nil-able in Go; enums and dictionaries are not.
		{"Element", "GoElement"},
		{"Element?", "GoElement"},
		{"EventListener", "GoEventListener"},
		{"EventListener?", "GoEventListener"},
		{"Handler", "GoHandler"},
		{"Handler?", "GoHandler"},
		{"Mode", "GoMode"},
		{"Mode?", "*GoMode"},
		{"Init", "GoInit"},
		{"Init?", "*GoInit"},
		// A typedef is as nil-able as what it names.
		{"GLenum", "GoGLenum"},
		{"GLenum?", "*GoGLenum"},
		{"GLenumAlias?", "*GoGLenumAlias"},
		{"Either?", "GoEither"},
		{"ElementAlias?", "GoElementAlias"},
		{"MaybeLong?", "GoMaybeLong"},
		// Inside generics.
		{"sequence<Element>", "[]GoElement"},
		{"sequence<Mode?>", "[]*GoMode"},
		{"record<DOMString, Init>", "map[string]GoInit"},
		{"FrozenArray<GLenum>", "[]GoGLenum"},
	} {
		got := mapSource(t, m, tc.idl)
		if got.String() != tc.want || got.Unresolved {
			t.Errorf("%s: got %q (unresolved=%v), want %q resolved", tc.idl, got.String(), got.Unresolved, tc.want)
		}
	}
}

// A name the IR does not define, and a name that is defined but is not a type,
// stay any and are flagged.
func TestNamedTypesUnresolved(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL)
	for _, idl := range []string{"Nowhere", "Nowhere?", "Mix", "Tools", "sequence<Nowhere>"} {
		got := mapSource(t, m, idl)
		if !got.Unresolved || !strings.HasSuffix(got.String(), "any") {
			t.Errorf("%s: got %q (unresolved=%v), want any, unresolved", idl, got.String(), got.Unresolved)
		}
	}
}

// The zero Mapper knows no names: every one is any and flagged, as before.
func TestZeroMapperKnowsNoNames(t *testing.T) {
	t.Parallel()
	for _, idl := range []string{"Element", "Mode?", "GLenum"} {
		got := mapSource(t, Mapper{}, idl)
		if got.String() != "any" || !got.Unresolved {
			t.Errorf("%s: got %q (unresolved=%v), want any, unresolved", idl, got.String(), got.Unresolved)
		}
	}
}

// Typedefs that name each other must not hang the mapper.
func TestNamedTypedefCycle(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, "typedef B A;\ntypedef A B;\n")
	if got := mapSource(t, m, "A?").String(); got != "GoA" {
		t.Errorf("A?: got %q, want GoA", got)
	}
}

// An escaped identifier names the same definition as the plain one.
func TestNamedEscapedIdentifier(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL)
	if got := mapSource(t, m, "_Element").String(); got != "GoElement" {
		t.Errorf("_Element: got %q, want GoElement", got)
	}
}

// UnresolvedNames lists what MapType turned into any for want of a Go type:
// names nothing defines and Web IDL types not mapped yet, wherever they sit.
func TestUnresolvedNames(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL)
	for idl, want := range map[string][]string{
		"Element":         nil,
		"sequence<Mode?>": nil,
		"(Element or DOMString or sequence<long>)": nil,
		"Nowhere":            {"Nowhere"},
		"Mix":                {"Mix"},
		"sequence<Nowhere>?": {"Nowhere"},
		"(Element or Nowhere or sequence<Other>)": {"Nowhere", "Other"},
		"Promise<Nowhere>":                        {"Nowhere"},
		"record<DOMString, (Nowhere or Nowhere)>": {"Nowhere"},
		"ArrayBuffer":                             {"ArrayBuffer"},
		"(Float32Array or bigint)":                {"Float32Array", "bigint"},
	} {
		if got := m.UnresolvedNames(parseType(t, idl)); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", idl, got, want)
		}
	}
	if got := (Mapper{}).UnresolvedNames(nil); got != nil {
		t.Errorf("nil type: got %q, want none", got)
	}
}

// A primitive is what a Go constant can be: a boolean, a number or a string,
// under whatever typedef names. Nothing else is, and nothing nullable.
func TestPrimitive(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL+`
typedef Nowhere Lost;
typedef Loop1 Loop2;
typedef Loop2 Loop1;
`)
	// Typedefs that name each other must end, not be followed for ever.
	looped := make(chan bool, 1)
	go func() { looped <- m.Primitive(parseType(t, "Loop1")) }()
	select {
	case got := <-looped:
		if got {
			t.Errorf("Primitive(Loop1) = true, want false")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Primitive(Loop1) did not return")
	}
	for src, want := range map[string]bool{
		"long": true, "unsigned long long": true, "double": true, "boolean": true, "DOMString": true,
		"GLenum": true, "GLenumAlias": true,
		"long?": false, "MaybeLong": false, "GLenum?": false,
		"Either": false, "(long or DOMString)": false, "any": false, "object": false,
		"Element": false, "ElementAlias": false, "Mode": false, "Init": false, "Handler": false,
		"sequence<long>": false, "Promise<long>": false,
		"Nowhere": false, "Lost": false, "ArrayBuffer": false,
	} {
		if got := m.Primitive(parseType(t, src)); got != want {
			t.Errorf("Primitive(%s) = %v, want %v", src, got, want)
		}
	}
	if (Mapper{}).Primitive(nil) {
		t.Errorf("a nil type is not a primitive")
	}
	if !(Mapper{}).Primitive(parseType(t, "long")) || (Mapper{}).Primitive(parseType(t, "GLenum")) {
		t.Errorf("the zero Mapper knows the built-in primitives and no typedef")
	}
}

// Underlying is the type a chain of typedefs leads to, and the type itself
// when nothing leads anywhere.
func TestUnderlying(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL+`
typedef Loop1 Loop2;
typedef Loop2 Loop1;
`)
	for src, want := range map[string]string{
		"long": "long", "GLenum": "unsigned long", "GLenumAlias": "unsigned long",
		"Element": "Element", "ElementAlias": "Element", "Nowhere": "Nowhere",
	} {
		if got := m.Underlying(parseType(t, src)); got.Base != want || got.Nullable {
			t.Errorf("Underlying(%s) = %+v, want %s", src, got, want)
		}
	}
	// What a nullable type, a union and a generic are made of is not looked at.
	for _, src := range []string{"GLenum?", "(GLenum or DOMString)", "sequence<GLenum>"} {
		in := parseType(t, src)
		if got := m.Underlying(in); got != in {
			t.Errorf("Underlying(%s) = %+v, want the type itself", src, got)
		}
	}
	// A typedef of a nullable type leads to it, and no further.
	if got := m.Underlying(parseType(t, "MaybeLong")); got.Base != "long" || !got.Nullable {
		t.Errorf("Underlying(MaybeLong) = %+v, want long?", got)
	}
	if got := m.Underlying(parseType(t, "Either")); !got.Union {
		t.Errorf("Underlying(Either) = %+v, want the union", got)
	}
	if got := m.Underlying(parseType(t, "Loop1")); got == nil || (got.Base != "Loop1" && got.Base != "Loop2") {
		t.Errorf("Underlying(Loop1) = %+v, want one of the two typedefs", got)
	}
	if m.Underlying(nil) != nil {
		t.Errorf("Underlying(nil) is not nil")
	}
}

// A typedef names itself when its Go alias would have its own name in it.
func TestNamesItself(t *testing.T) {
	t.Parallel()
	const src = `
typedef Self Self;
typedef Two One; typedef One Two;
typedef sequence<sequence<Deep>> Deep;
typedef record<DOMString, Bag?> Bag;
typedef FrozenArray<Frozen> Frozen;
typedef One Outside;
typedef (long or sequence<Json>) Json;
typedef Promise<Later> Later;
typedef sequence<Promise<Mixed>> Mixed;
typedef Node NodeAlias;
dictionary Node { NodeAlias next; };
typedef unsigned long Plain;
`
	m := namedMapper(t, src)
	want := map[string]bool{
		"Self": true, "One": true, "Two": true, "Deep": true, "Bag": true, "Frozen": true,
		// Outside leads into a cycle it is not part of; a union and a Promise
		// are any whatever they hold; a dictionary is a named type of its own.
		"Outside": false, "Json": false, "Later": false, "Mixed": false, "NodeAlias": false, "Plain": false,
	}
	checked := 0
	for _, def := range m.ir.All() {
		td, ok := def.Primary.(*webidl.Typedef)
		if !ok {
			continue
		}
		checked++
		if got := m.NamesItself(td); got != want[td.Name] {
			t.Errorf("NamesItself(%s) = %v, want %v", td.Name, got, want[td.Name])
		}
	}
	if checked != len(want) {
		t.Errorf("checked %d typedefs, want %d", checked, len(want))
	}
	if (Mapper{}).NamesItself(&webidl.Typedef{Name: "Empty"}) {
		t.Errorf("a typedef with no type does not name itself")
	}
}

// NonNull is what a type is made of, through typedefs and one nullable, and
// Enum whether that is an enum.
func TestNonNullAndEnum(t *testing.T) {
	m := namedMapper(t, `
		interface Loc {};
		enum Mode { "a", "b" };
		typedef Mode Way;
		typedef Way? MaybeWay;
		typedef long Size;
		typedef Size? MaybeSize;
		typedef MaybeSize Count;
	`)
	// What a value that is not null is, and whether there may be a null.
	for src, want := range map[string]struct {
		base     string
		nullable bool
	}{
		"long": {"long", false}, "long?": {"long", true},
		"Size": {"long", false}, "Size?": {"long", true}, "MaybeSize": {"long", true}, "Count": {"long", true},
		"Loc": {"Loc", false}, "Loc?": {"Loc", true},
		"Way": {"Mode", false}, "MaybeWay": {"Mode", true},
	} {
		u, nullable := m.NonNull(parseType(t, src))
		if u == nil || u.Base != want.base || u.Nullable || nullable != want.nullable {
			t.Errorf("NonNull(%s) = %+v, nullable %v; want %s, nullable %v", src, u, nullable, want.base, want.nullable)
		}
	}
	// A union and a generic are what they are, nullable or not.
	if u, nullable := m.NonNull(parseType(t, "sequence<long>?")); u == nil || u.Generic != "sequence" || !nullable {
		t.Errorf("NonNull(sequence<long>?) = %+v, nullable %v; want the sequence, nullable", u, nullable)
	}
	if u, nullable := m.NonNull(nil); u != nil || nullable {
		t.Errorf("NonNull(nil) = %+v, nullable %v; want nothing", u, nullable)
	}

	for src, want := range map[string]bool{
		"Mode": true, "Mode?": true, "Way": true, "MaybeWay": true, "Way?": true,
		"Loc": false, "long": false, "Size": false, "DOMString": false, "Nowhere": false,
		"sequence<Mode>": false, "(Mode or long)": false,
	} {
		if got := m.Enum(parseType(t, src)); got != want {
			t.Errorf("Enum(%s) = %v, want %v", src, got, want)
		}
	}
	if m.Enum(nil) {
		t.Error("Enum(nil) = true, want false")
	}
}

// Interface is the regular interface a type names, itself or through
// typedefs, and nothing for any other type.
func TestInterface(t *testing.T) {
	m := namedMapper(t, `
		interface Loc {};
		interface mixin Mix {};
		callback interface Listener { undefined handle(); };
		dictionary Opts { long x; };
		typedef Loc Place;
		typedef Place Spot;
		typedef Loc? MaybeLoc;
		interface CSSOMString {};
	`)
	for src, wantNullable := range map[string]bool{
		"Loc": false, "Place": false, "Spot": false,
		"Loc?": true, "MaybeLoc": true, "Place?": true,
	} {
		def, nullable := m.Interface(parseType(t, src))
		if def == nil || def.Primary.(*webidl.Interface).Name != "Loc" || nullable != wantNullable {
			t.Errorf("Interface(%s) = %v, nullable %v; want the interface Loc, nullable %v", src, def, nullable, wantNullable)
		}
	}
	// CSSOMString is a string in Go whatever the IR says the name is.
	for _, src := range []string{"Mix", "Listener", "Opts", "Opts?", "Nowhere", "long", "long?", "sequence<Loc>", "(Loc or long)", "CSSOMString"} {
		if def, nullable := m.Interface(parseType(t, src)); def != nil || nullable {
			t.Errorf("Interface(%s) = %v, nullable %v; want no interface", src, def, nullable)
		}
	}
	if def, nullable := m.Interface(nil); def != nil || nullable {
		t.Errorf("Interface(nil) = %v, nullable %v; want no interface", def, nullable)
	}
	// A typedef of an interface included.
	m = namedMapper(t, `
		interface Loc {};
		typedef Loc CSSOMString;
		typedef CSSOMString Str;
	`)
	for _, src := range []string{"CSSOMString", "CSSOMString?", "Str"} {
		if def, nullable := m.Interface(parseType(t, src)); def != nil || nullable {
			t.Errorf("Interface(%s) = %v, nullable %v; want no interface", src, def, nullable)
		}
	}
}
