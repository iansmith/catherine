package typemap

import (
	"slices"
	"strings"
	"testing"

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
