package codegen_test

import (
	"strings"
	"testing"
)

// Findings of the review of CATH-157.

// cath157Hidden is IDL that names a buffer source type once each, where the Go
// type of what names it does not say so: a union with another type is any, and
// so is a Promise. The conversion of each still makes the struct.
var cath157Hidden = []string{
	`[Exposed=Window] interface A1 { attribute (ArrayBuffer or DOMString) data; };`,
	`typedef (ArrayBuffer or DOMString) T2; [Exposed=Window] interface A2 { attribute T2 a; };`,
	`[Exposed=Window] interface A3 { attribute (Uint8Array or DOMString)? a; };`,
	`dictionary D4 { (ArrayBuffer or DOMString) body; }; [Exposed=Window] interface A4 { undefined f(optional D4 d = {}); D4 g(); };`,
	`dictionary D5 { required (sequence<Uint8Array> or DOMString) a; }; [Exposed=Window] interface A5 { undefined f(D5 d); };`,
	`callback C6 = (Uint8Array or DOMString) (); [Exposed=Window] interface A6 { undefined f(C6 c); };`,
	`[Exposed=Window] interface A7 { Promise<DataView> later(); };`,
	`[Exposed=Window] interface A8 { constructor((ArrayBuffer or long) a); };`,
	`[Exposed=Window] interface A9 { maplike<DOMString, (Uint8Array or DOMString)>; };`,
	`[Exposed=Window] interface A10 { setlike<(ArrayBuffer or DOMString)>; };`,
	`[Exposed=Window] namespace N11 { undefined f((ArrayBuffer or DOMString) a); };`,
	`[Exposed=Window] interface A12 { static undefined f(record<DOMString, (DataView or DOMString)> r); };`,
	`[Exposed=Window] interface A13 { readonly attribute FrozenArray<(ArrayBuffer or DOMString)> frozen; };`,
	`callback C14 = undefined (sequence<(Uint8Array or long)> a); [Exposed=Window] interface A14 { undefined f(C14 c); };`,
	`interface mixin M15 { attribute (ArrayBuffer or DOMString) m; }; [Exposed=Window] interface A15 {}; A15 includes M15;`,
	`callback interface L16 { undefined handle((ArrayBuffer or DOMString) a); }; [Exposed=Window] interface A16 { undefined f(L16 l); };`,
	`[Exposed=Window] interface A17 { getter (Uint8Array or DOMString) item(unsigned long i); };`,
}

// The struct is declared wherever the IDL names a buffer source type, however
// deep inside another type, so what the bindings convert to is there.
func TestCATH157Review_ABufferNamedOnlyInsideAnotherType(t *testing.T) {
	for _, idl := range cath157Hidden {
		out, _ := both(t, idl)
		if n := strings.Count(out, "type Buffer struct"); n != 1 {
			t.Errorf("%s\nlayer 1 declares the struct %d times, want once", idl, n)
		}
	}
	generateAndBuild(t, mustIR(t, strings.Join(cath157Hidden, "\n")))
}

// The type of the struct's Kind gives way to a definition of the IDL's that
// has its name, as the struct does.
func TestCATH157Review_TheKindGivesWayToTheIDLsOwn(t *testing.T) {
	const uses = ` [Exposed=Window] interface Doc { Uint8Array f(ArrayBuffer a, optional BufferKind k); };`
	for _, own := range []struct{ idl, what string }{
		{`enum BufferKind { "a", "ArrayBuffer" };`, "enum"},
		{`[Exposed=Window] interface BufferKind {};`, "interface"},
		{`dictionary BufferKind { long a; };`, "dictionary"},
		{`typedef long BufferKind;`, "typedef"},
	} {
		out, diags := both(t, own.idl+uses)
		wantSource(t, out, normalizeSpaces("type Buffer struct {\n\tBytes []byte\n\tKind BufferKind_\n}\n"), "type BufferKind_ string\n",
			normalizeSpaces(`BufferKind_Uint8Array BufferKind_ = "Uint8Array"`))
		wantMessages(t, "layer 1", diags["layer 1"],
			`warning: the type of a buffer source's kind is named "BufferKind_" in Go — "BufferKind" is `+own.what+` "BufferKind"`)
		generateAndBuild(t, mustIR(t, own.idl+uses))
	}
}
