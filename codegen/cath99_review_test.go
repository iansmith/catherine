package codegen_test

import (
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-99, from the review of its pull request.

// The members maplike and setlike add take their arguments as they did before
// the conversions: a value held as `any` (any, object) stays what goja makes
// of it, a string a string, where an operation's argument of that type is
// unwrapped to the object behind it and is nil for anything else. A union is
// converted as the member the value matches, as anywhere (CATH-158).
const cath99LikeIDL = `
[Exposed=Window] interface Things { maplike<DOMString, any>; };
[Exposed=Window] interface Loose { setlike<any>; };
[Exposed=Window] interface Mixed { setlike<(DOMString or long)>; };
[Exposed=Window] interface Counts { maplike<[Clamp] octet, [EnforceRange] long>; };
`

func TestCATH99_MaplikeAndSetlikeKeepWhatIsHeldAsAny(t *testing.T) {
	wantSource(t, bindingSource(t, cath99LikeIDL),
		"b.impl.Set(rt.ToDOMString[string](b.ctx, call.Argument(0)), rt.Coerce[any](b.ctx, call.Argument(1)))",
		"b.impl.Add(rt.Coerce[any](b.ctx, call.Argument(0)))",
		"b.impl.Has(rt.Coerce[any](b.ctx, call.Argument(0)))",
		"b.impl.Delete(rt.Coerce[any](b.ctx, call.Argument(0)))",
		// Any other type is converted by its own rule, as an argument is.
		"b.impl.Set(rt.ToIntegerClamp[uint8](b.ctx, call.Argument(0)), rt.ToIntegerEnforceRange[int32](b.ctx, call.Argument(1)))",
		"b.impl.Add(func(c *rt.Ctx, v goja.Value) any {",
		"b.impl.Has(func(c *rt.Ctx, v goja.Value) any {",
		"b.impl.Delete(func(c *rt.Ctx, v goja.Value) any {",
	)
}

const cath99LikeRunner = `package gen

import (
	"fmt"
	"iter"
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeLike is the engine object behind both: it writes down what it is given.
type fakeLike struct{ log []string }

func (f *fakeLike) say(what string, v ...any) {
	s := what + "("
	for i, x := range v {
		if i > 0 {
			s += ","
		}
		s += fmt.Sprintf("%T:%v", x, x)
	}
	f.log = append(f.log, s+")")
}

func (f *fakeLike) Size() int { return 0 }
func (f *fakeLike) Clear()    { f.say("clear") }

type fakeMap struct{ fakeLike }

func (f *fakeMap) Get(k string) any                { f.say("get", k); return nil }
func (f *fakeMap) Has(k string) bool               { f.say("has", k); return false }
func (f *fakeMap) Set(k string, v any)             { f.say("set", k, v) }
func (f *fakeMap) Delete(k string)                 { f.say("delete", k) }
func (f *fakeMap) Keys() iter.Seq[string]          { return func(func(string) bool) {} }
func (f *fakeMap) Values() iter.Seq[any]           { return func(func(any) bool) {} }
func (f *fakeMap) Entries() iter.Seq2[string, any] { return func(func(string, any) bool) {} }
func (f *fakeMap) ForEach(func(any, string))       {}

type fakeSet struct{ fakeLike }

func (f *fakeSet) Has(v any) bool               { f.say("has", v); return false }
func (f *fakeSet) Add(v any)                    { f.say("add", v) }
func (f *fakeSet) Delete(v any)                 { f.say("delete", v) }
func (f *fakeSet) Keys() iter.Seq[any]          { return func(func(any) bool) {} }
func (f *fakeSet) Values() iter.Seq[any]        { return func(func(any) bool) {} }
func (f *fakeSet) Entries() iter.Seq2[any, any] { return func(func(any, any) bool) {} }
func (f *fakeSet) ForEach(func(any, any))       {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	things, loose, mixed := &fakeMap{}, &fakeSet{}, &fakeSet{}
	vm.Set("things", ctx.Wrap(things, func() goja.DynamicObject { return newThingsBinding(ctx, things) }))
	vm.Set("loose", ctx.Wrap(loose, func() goja.DynamicObject { return newLooseBinding(ctx, loose) }))
	vm.Set("mixed", ctx.Wrap(mixed, func() goja.DynamicObject { return newMixedBinding(ctx, mixed) }))

	holds(t, vm, "(things.set('k', 'x'), things.set('k', 5), things.set('k', true), things.set('k', null), true)")
	if want := []string{"set(string:k,string:x)", "set(string:k,int64:5)", "set(string:k,bool:true)", "set(string:k,<nil>:<nil>)"}; !slices.Equal(things.log, want) {
		t.Errorf("the maplike was given %v, want %v", things.log, want)
	}
	holds(t, vm, "(loose.add('x'), loose.has(7), loose.delete('y'), true)")
	if want := []string{"add(string:x)", "has(int64:7)", "delete(string:y)"}; !slices.Equal(loose.log, want) {
		t.Errorf("the setlike of any was given %v, want %v", loose.log, want)
	}
	// A union's are converted as its members are: the number is a long.
	holds(t, vm, "(mixed.add('x'), mixed.has(7.9), mixed.delete(true), true)")
	if want := []string{"add(string:x)", "has(int32:7)", "delete(string:true)"}; !slices.Equal(mixed.log, want) {
		t.Errorf("the setlike of a union was given %v, want %v", mixed.log, want)
	}
}
` + "\n"

func TestCATH99_MaplikeAndSetlikeEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath99LikeIDL, cath99LikeRunner)
}

// A default the IDL writes that is not a value of the argument's type is not
// written into the generated code, which would not compile with it: the
// argument has no default, and a warning says which and why.
func TestCATH99_ADefaultThatIsNotAValueOfTheType(t *testing.T) {
	const idl = `
typedef octet Small;
[Exposed=Window] interface Odd {
  undefined below(optional octet a = -1);
  undefined above(optional octet a = 256);
  undefined part(optional long a = 1.5);
  undefined wide(optional float a = 1e39);
  undefined past(optional long long a = 9223372036854775808);
  undefined maybe(optional octet? a = 300);
  undefined named(optional Small a = 1000);
};
`
	_, diags := both(t, idl)
	wantMessages(t, "layer 1", diags["layer 1"],
		`warning: "Odd" argument "a": the default -1 is not a value of octet — the argument is given none`,
		`warning: "Odd" argument "a": the default 256 is not a value of octet — the argument is given none`,
		`warning: "Odd" argument "a": the default 1.5 is not a value of long — the argument is given none`,
		`warning: "Odd" argument "a": the default 1e39 is not a value of float — the argument is given none`,
		`warning: "Odd" argument "a": the default 9223372036854775808 is not a value of long long — the argument is given none`,
		`warning: "Odd" argument "a": the default 300 is not a value of octet? — the argument is given none`,
		`warning: "Odd" argument "a": the default 1000 is not a value of Small — the argument is given none`,
	)
	src := generateAndBuild(t, mustIR(t, idl))
	wantCounts(t, src, map[string]int{"rt.OptionalOr(": 0})
}

// A default that is a value of the type is written as Go writes it, in every
// form IDL writes a number, and through a typedef. Go has no constant for
// negative zero, which the runtime gives.
const cath99DefaultsIDL = `
typedef unsigned long Size;
typedef [Clamp] octet? Faint;
typedef Faint Fainter;
typedef [LegacyNullToEmptyString] DOMString Text;
[Exposed=Window] interface Forms {
  undefined numbers(optional octet top = 255, optional byte low = -128, optional long hex = 0x1F,
                    optional long oct = 017, optional Size size = 7,
                    optional unsigned long long big = 18446744073709551615,
                    optional double whole = 3, optional float most = 3.4028234e38,
                    optional double nz = -0.0, optional unrestricted double nzi = -0);
  undefined typed(Faint a, Fainter b, Text c);
  getter DOMString item(DOMString name);
  setter undefined put(DOMString name, DOMString value);
  deleter undefined drop(DOMString name);
};
`

func TestCATH99_DefaultsAsGoWritesThem(t *testing.T) {
	_, diags := both(t, cath99DefaultsIDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantSource(t, bindingSource(t, cath99DefaultsIDL),
		"rt.OptionalOr(b.ctx, call.Argument(0), rt.ToInteger[uint8], 255)",
		"rt.OptionalOr(b.ctx, call.Argument(1), rt.ToInteger[int8], -128)",
		"rt.OptionalOr(b.ctx, call.Argument(2), rt.ToInteger[int32], 0x1F)",
		"rt.OptionalOr(b.ctx, call.Argument(3), rt.ToInteger[int32], 017)",
		"rt.OptionalOr(b.ctx, call.Argument(4), rt.ToInteger[uint32], 7)",
		"rt.OptionalOr(b.ctx, call.Argument(5), rt.ToInteger[uint64], 18446744073709551615)",
		"rt.OptionalOr(b.ctx, call.Argument(6), rt.ToFloat[float64], 3)",
		"rt.OptionalOr(b.ctx, call.Argument(7), rt.ToFloat[float32], 3.4028234e38)",
		"rt.OptionalOr(b.ctx, call.Argument(8), rt.ToFloat[float64], rt.NegativeZero[float64]())",
		"rt.OptionalOr(b.ctx, call.Argument(9), rt.ToUnrestrictedFloat[float64], rt.NegativeZero[float64]())",
		// What a typedef says of its type is said of an argument of it: through
		// a nullable one, through a typedef of a typedef, and for a string.
		"b.impl.Typed(rt.Nullable(rt.ToIntegerClamp[uint8])(b.ctx, call.Argument(0)), rt.Nullable(rt.ToIntegerClamp[uint8])(b.ctx, call.Argument(1)), rt.ToDOMStringNullEmpty[string](b.ctx, call.Argument(2)))",
		// A special operation called by its name requires what it declares.
		`b.ctx.RequireArgs(len(call.Arguments), 1, "Forms.item")`,
		`b.ctx.RequireArgs(len(call.Arguments), 2, "Forms.put")`,
		`b.ctx.RequireArgs(len(call.Arguments), 1, "Forms.drop")`,
	)
}

const cath99DefaultsRunner = `package gen

import (
	"fmt"
	"math"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeForms struct{ said string }

func (f *fakeForms) Numbers(top uint8, low int8, hex, oct int32, size Size, big uint64, whole float64, most float32, nz, nzi float64) {
	f.said = fmt.Sprint(top, low, hex, oct, size, big, whole, most == math.MaxFloat32, math.Signbit(nz), nz, math.Signbit(nzi), nzi)
}
func (f *fakeForms) Typed(a Faint, b Fainter, c Text) {}
func (f *fakeForms) SupportedNames() []string         { return nil }
func (f *fakeForms) Named(name string) string         { return "" }
func (f *fakeForms) SetNamed(name, value string)      {}
func (f *fakeForms) DeleteNamed(name string)          {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	forms := &fakeForms{}
	vm.Set("forms", ctx.Wrap(forms, func() goja.DynamicObject { return newFormsBinding(ctx, forms) }))

	holds(t, vm, "(forms.numbers(), true)")
	if want := "255 -128 31 15 7 18446744073709551615 3 true true -0 true -0"; forms.said != want {
		t.Errorf("the defaults reached the engine as %s, want %s", forms.said, want)
	}
	// A special operation called by its name counts its arguments as any
	// operation does.
	for _, call := range []string{"forms.item()", "forms.put('k')", "forms.drop()"} {
		throwsTypeError(t, vm, call)
	}
}
` + "\n"

func TestCATH99_DefaultsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath99DefaultsIDL, cath99DefaultsRunner)
}

// The least and the greatest value of each type are values of it, and the
// next ones out are not, in whichever base the integer is written.
func TestCATH99_ANumberAsAValueOfAGoType(t *testing.T) {
	for _, c := range []struct{ text, held, want string }{
		{"0", "uint8", "0"}, {"-0", "uint8", "-0"}, {"255", "uint8", "255"}, {"256", "uint8", ""}, {"-1", "uint8", ""},
		{"-128", "int8", "-128"}, {"-129", "int8", ""}, {"127", "int8", "127"}, {"128", "int8", ""},
		{"0xFF", "uint8", "0xFF"}, {"0x100", "uint8", ""}, {"0377", "uint8", "0377"}, {"0400", "uint8", ""},
		{"65535", "uint16", "65535"}, {"65536", "uint16", ""}, {"-32768", "int16", "-32768"}, {"32768", "int16", ""},
		{"4294967295", "uint32", "4294967295"}, {"4294967296", "uint32", ""}, {"2147483648", "int32", ""},
		{"18446744073709551615", "uint64", "18446744073709551615"}, {"18446744073709551616", "uint64", ""},
		{"9223372036854775807", "int64", "9223372036854775807"}, {"9223372036854775808", "int64", ""},
		{"-9223372036854775808", "int64", "-9223372036854775808"}, {"-9223372036854775809", "int64", ""},
		// A decimal is not an integer, whatever its value.
		{"1.5", "int32", ""}, {"1e3", "int32", ""}, {"2.0", "uint8", ""},
		// A floating point type takes an integer, in any base and of any size
		// the type reaches, and a decimal.
		{"3", "float64", "3"}, {"0x10", "float64", "0x10"}, {"010", "float32", "010"},
		{"0xFFFFFFFFFFFFFFFFFFFF", "float64", "0xFFFFFFFFFFFFFFFFFFFF"},
		{"340282346638528859811704183484516925440", "float32", "340282346638528859811704183484516925440"},
		{"340282366920938463463374607431768211456", "float32", ""},
		{".5", "float64", ".5"}, {"5.", "float64", "5."}, {"1E3", "float32", "1E3"}, {"1e-50", "float32", "1e-50"},
		{"3.4028235e38", "float32", "3.4028235e38"}, {"3.4028236e38", "float32", ""}, {"1e39", "float32", ""},
		{"1e39", "float64", "1e39"}, {"1e309", "float64", ""},
		// What the compiler would call malformed, and what is too small to be
		// anything but zero.
		{"1e-999999999999", "float64", ""}, {"1e-400", "float64", "1e-400"}, {"-1e-400", "float64", "rt.NegativeZero[float64]()"},
		{"1e-50", "float64", "1e-50"}, {"-1e-50", "float32", "rt.NegativeZero[float32]()"},
		// A zero with a minus sign is zero, of a type with no sign too.
		{"-0x0", "uint8", "-0x0"}, {"-00", "uint16", "-00"}, {"-0", "int8", "-0"}, {"-0", "uint64", "-0"},
		// Go reads -0 as 0.
		{"0.0", "float64", "0.0"}, {"-0", "float64", "rt.NegativeZero[float64]()"},
		{"-0.0", "float32", "rt.NegativeZero[float32]()"}, {"-0e5", "float64", "rt.NegativeZero[float64]()"},
	} {
		if got := codegen.NumberLit(c.text, c.held); got != c.want {
			t.Errorf("%s as a %s is %q, want %q", c.text, c.held, got, c.want)
		}
	}
}
