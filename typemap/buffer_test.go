package typemap

import (
	"slices"
	"testing"
)

// CATH-157: the buffer source types are one Go type, which the mapper is
// given the name of, and so is a union of nothing but them.

const bufferIDL = `
typedef (Int8Array or Uint8Array or DataView) View;
typedef View? MaybeView;
typedef (View or ArrayBuffer or Uint8Array) Source;
typedef ArrayBuffer Plain;
`

func TestWithBuffer(t *testing.T) {
	t.Parallel()
	asked := 0
	m := namedMapper(t, namedIDL+bufferIDL).WithBuffer(func() string { asked++; return "Buf" })
	for idl, want := range map[string]string{
		"ArrayBuffer":               "Buf",
		"SharedArrayBuffer":         "Buf",
		"DataView":                  "Buf",
		"Float64Array":              "Buf",
		"ArrayBuffer?":              "*Buf",
		"(Uint8Array or DataView)":  "Buf",
		"(Uint8Array or DataView)?": "*Buf",
		"(View or ArrayBuffer)":     "Buf",
		// A typedef is its alias, and a value type where what it names is.
		"View":       "GoView",
		"View?":      "*GoView",
		"Plain?":     "*GoPlain",
		"MaybeView":  "GoMaybeView",
		"MaybeView?": "GoMaybeView",
		// A union with anything else in it is a union.
		"(ArrayBuffer or DOMString)":  "any",
		"(ArrayBuffer? or DataView)":  "any",
		"(View or Element)":           "any",
		"(ArrayBuffer or DOMString)?": "any",
		// Inside a generic.
		"sequence<ArrayBuffer>":         "[]Buf",
		"sequence<View>?":               "[]GoView",
		"record<DOMString, Uint8Array>": "map[string]Buf",
		"Promise<ArrayBuffer>":          "any",
	} {
		got, err := m.MapType(parseType(t, idl))
		if err != nil || got.String() != want || got.Unresolved {
			t.Errorf("%s: got %q (unresolved %v, err %v), want %q", idl, got.String(), got.Unresolved, err, want)
		}
	}
	if asked == 0 {
		t.Error("the name of the buffer type was not asked for")
	}

	for idl, want := range map[string][]string{
		"ArrayBuffer":               {"ArrayBuffer"},
		"Uint8Array?":               {"Uint8Array"},
		"View":                      {"Int8Array", "Uint8Array", "DataView"},
		"MaybeView":                 {"Int8Array", "Uint8Array", "DataView"},
		"Source":                    {"Int8Array", "Uint8Array", "DataView", "ArrayBuffer"},
		"(Uint8Array or DataView)?": {"Uint8Array", "DataView"},
		"Plain":                     {"ArrayBuffer"},
		// What is no buffer source type.
		"(ArrayBuffer or DOMString)": nil,
		"(ArrayBuffer? or DataView)": nil,
		"sequence<ArrayBuffer>":      nil,
		"Element":                    nil,
		"DOMString":                  nil,
		"Either":                     nil,
	} {
		got, ok := m.BufferSource(parseType(t, idl))
		if !slices.Equal(got, want) || ok != (want != nil) {
			t.Errorf("BufferSource of %s: got %q, %v, want %q", idl, got, ok, want)
		}
	}

	for idl, want := range map[string][]string{
		"ArrayBuffer":              nil,
		"(Float32Array or bigint)": {"bigint"},
		"sequence<View>":           nil,
	} {
		if got := m.UnresolvedNames(parseType(t, idl)); !slices.Equal(got, want) {
			t.Errorf("UnresolvedNames of %s: got %q, want %q", idl, got, want)
		}
	}
}

// A mapper that was given no name for it has no Go type for a buffer source,
// as before.
func TestWithoutBuffer(t *testing.T) {
	t.Parallel()
	m := namedMapper(t, namedIDL+bufferIDL)
	for _, idl := range []string{"ArrayBuffer", "Uint8Array?"} {
		got, err := m.MapType(parseType(t, idl))
		if err != nil || got.String() != "any" || !got.Unresolved {
			t.Errorf("%s: got %q (unresolved %v, err %v), want any, unresolved", idl, got.String(), got.Unresolved, err)
		}
		if types, ok := m.BufferSource(parseType(t, idl)); ok || types != nil {
			t.Errorf("BufferSource of %s: got %q, %v, want none", idl, types, ok)
		}
	}
	if got, _ := m.MapType(parseType(t, "(Uint8Array or DataView)")); got.String() != "any" || got.Unresolved {
		t.Errorf("a union of buffer source types: got %q (unresolved %v), want any", got.String(), got.Unresolved)
	}
}
