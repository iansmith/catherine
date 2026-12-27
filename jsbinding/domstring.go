package jsbinding

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// A DOMString is a sequence of UTF-16 code units, and a surrogate in it need
// not be half of a pair. The Go string of one is UTF-8, and has such a
// surrogate as the three bytes UTF-8 would give its number: generalized UTF-8
// (https://simonsapin.github.io/wtf-8/). So two DOMStrings that differ are two
// Go strings, and WrapString gives the script back what it gave. An engine that
// needs valid UTF-8 calls USVString. One that puts the two halves of a pair
// together has the character for the script, but not Go's string for it.

// surrogateLen is how many bytes a surrogate that is not half of a pair is.
const surrogateLen = 3

// domString is the Go string of v, a primitive value that is no Symbol, as a
// DOMString.
func domString(v goja.Value) string {
	text := v.String()
	// goja puts U+FFFD in place of each unpaired surrogate.
	units, ok := v.(goja.String)
	if !ok || !strings.Contains(text, string(utf8.RuneError)) {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < units.Length(); i++ {
		unit := rune(units.CharAt(i))
		if !utf16.IsSurrogate(unit) {
			out = utf8.AppendRune(out, unit)
			continue
		}
		if i+1 < units.Length() {
			if pair := utf16.DecodeRune(unit, rune(units.CharAt(i+1))); pair != utf8.RuneError {
				out = utf8.AppendRune(out, pair)
				i++
				continue
			}
		}
		out = append(out, 0xE0|byte(unit>>12), 0x80|byte(unit>>6&0x3F), 0x80|byte(unit&0x3F))
	}
	return string(out)
}

// USVString is s, the Go string of a DOMString, as a USVString: with U+FFFD in
// place of each surrogate that is not half of a pair, and so valid UTF-8.
func USVString(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return fromBytes(s).String()
}

// WrapString is the script's string for s, the Go string of a DOMString. A
// byte that is part of no character and no surrogate is U+FFFD.
func (c *Ctx) WrapString(s string) goja.Value { return stringValue(c.vm, s) }

// stringValue is WrapString, of the runtime vm.
func stringValue(vm *goja.Runtime, s string) goja.Value {
	if utf8.ValidString(s) {
		return vm.ToValue(s)
	}
	return fromBytes(s)
}

// fromBytes is the script's string for s, which is no valid UTF-8.
func fromBytes(s string) goja.String {
	units := make([]uint16, 0, len(s))
	for len(s) > 0 {
		if surrogate, ok := leadingSurrogate(s); ok {
			units, s = append(units, surrogate), s[surrogateLen:]
			continue
		}
		r, size := utf8.DecodeRuneInString(s)
		units, s = utf16.AppendRune(units, r), s[size:]
	}
	return goja.StringFromUTF16(units)
}

// leadingSurrogate is the surrogate s begins with the three bytes of, if it
// does.
func leadingSurrogate(s string) (uint16, bool) {
	if len(s) < surrogateLen || s[0] != 0xED || s[1]&0xE0 != 0xA0 || s[2]&0xC0 != 0x80 {
		return 0, false
	}
	return 0xD000 | uint16(s[1]&0x3F)<<6 | uint16(s[2]&0x3F), true
}

// defineKeyProgram makes the function a Ctx defines a property with whose name
// is not one goja takes from Go, where a name is UTF-8.
var defineKeyProgram = goja.MustCompile("definekey.js", `(function () {
	var define = Object.defineProperty
	return function (obj, key, value) {
		define(obj, key, { __proto__: null, value: value, writable: true, enumerable: true, configurable: true })
	}
})()`, true)

// defineKey is defineOwn, of a property whose name is a DOMString.
func (c *Ctx) defineKey(obj *goja.Object, name string, v goja.Value) {
	if utf8.ValidString(name) {
		defineOwn(obj, name, v)
		return
	}
	_, err := c.defineAny(goja.Undefined(), obj, c.WrapString(name), v)
	must(err)
}
