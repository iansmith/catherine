package codegen_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// CATH-135: among the overloads that accept the number of arguments a call
// gives, the one called is the one Web IDL's overload resolution algorithm
// picks for the value of the argument that tells them apart. It was the first
// overload of the value's coarse kind (a string, a number, an object), and the
// one declared last for a value of no overload's kind.

// cath135Overloads is the overloads of each operation of the test, in the
// order Fwd declares them. Rev declares each operation's in the reverse order,
// and a call of either is to reach the same one.
var cath135Overloads = [][]string{
	// null and undefined go to a nullable type, or to a dictionary.
	{"DOMString nul(long a)", "DOMString nul(DOMString? a)"},
	{"DOMString dict(long a)", "DOMString dict(Opts a)"},
	// A platform object goes to an interface it implements; an object that
	// can be iterated to a sequence; a function to a callback function; any
	// other object to a dictionary.
	{"DOMString obj(Animal a)", "DOMString obj(Rock a)", "DOMString obj(sequence<long> a)", "DOMString obj(Opts a)", "DOMString obj(Fn a)", "DOMString obj(double a)"},
	// A boolean, a number and a string each go to their own.
	{"DOMString prim(boolean a)", "DOMString prim(double a)", "DOMString prim(DOMString a)"},
	// A value of no overload's kind goes to a string, then to a number, then
	// to a boolean.
	{"DOMString toStr(boolean a)", "DOMString toStr(DOMString a)", "DOMString toStr(Animal a)"},
	{"DOMString toNum(long a)", "DOMString toNum(Animal a)"},
	{"DOMString toBool(boolean a)", "DOMString toBool(Animal a)"},
	// Where no overload takes the value there is nothing to call.
	{"DOMString none(Animal a)", "DOMString none(Rock a)"},
	// The argument that tells them apart is not always the first, and an
	// optional one that is not given says which by itself.
	{"DOMString second(long a, DOMString b)", "DOMString second(long a, Animal b)"},
	{"DOMString opt(long a, optional DOMString b)", "DOMString opt(long a, Animal b)", "DOMString opt(long a, long b, long c)"},
	{"DOMString optObj(optional Animal a)", "DOMString optObj(DOMString a)"},
	// A union takes what any of its members takes, and an enum is a string.
	{"DOMString uni((Animal or DOMString) a)", "DOMString uni(long a)"},
	{"DOMString mode(Mode a)", "DOMString mode(long a)"},
	{"DOMString anyObj(object a)", "DOMString anyObj(DOMString a)"},
}

// cath135IDL declares the overloads in the order given, or each operation's
// in the reverse of it.
func cath135IDL(reversed bool) string {
	var sb strings.Builder
	sb.WriteString(`
[Exposed=Window] interface Animal { readonly attribute long legs; };
[Exposed=Window] interface Dog : Animal { undefined bark(); };
[Exposed=Window] interface Rock { readonly attribute double weight; };
dictionary Opts { long x; };
callback Fn = undefined ();
enum Mode { "a", "b" };
[Exposed=Window] interface Over {
`)
	for _, overloads := range cath135Overloads {
		if reversed {
			overloads = slices.Clone(overloads)
			slices.Reverse(overloads)
		}
		for _, o := range overloads {
			sb.WriteString("  " + o + ";\n")
		}
	}
	sb.WriteString("};\n")
	return sb.String()
}

const cath135Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
)

// The engine's objects. An animal and a rock do not say which interface they
// are, and are told apart by what they can do. One that says is what it says,
// though it can do everything.
type animal struct{}

func (*animal) LegsAttr() int32 { return 4 }

type rock struct{}

func (*rock) WeightAttr() float64 { return 1 }

type says struct {
	animal
	rock
	iface string
}

func (s *says) InterfaceName() string { return s.iface }
func (s *says) Bark()                 {}

// over says which overload it was called as, and with what.
type over struct{}

func was(name string, args ...any) string {
	s := name + "("
	for i, a := range args {
		if i > 0 {
			s += ","
		}
		switch a := a.(type) {
		case *string:
			if a == nil {
				s += "nil"
			} else {
				s += fmt.Sprintf("&%q", *a)
			}
		case string:
			s += fmt.Sprintf("%q", a)
		default:
			s += fmt.Sprint(a)
		}
	}
	return s + ")"
}

func (over) Nul1Int32(a int32) string       { return was("Nul1Int32", a) }
func (over) Nul1DOMString(a *string) string { return was("Nul1DOMString", a) }
func (over) Dict1Int32(a int32) string      { return was("Dict1Int32", a) }
func (over) Dict1Opts(a Opts) string        { return was("Dict1Opts") }
func (over) Obj1Animal(a Animal) string     { return was("Obj1Animal", a != nil) }
func (over) Obj1Rock(a Rock) string         { return was("Obj1Rock", a != nil) }
func (over) Obj1Sequence(a []int32) string  { return was("Obj1Sequence", a) }
func (over) Obj1Opts(a Opts) string         { return was("Obj1Opts") }
func (over) Obj1Fn(a Fn) string             { return was("Obj1Fn") }
func (over) Obj1Float64(a float64) string   { return was("Obj1Float64", a) }
func (over) Prim1Bool(a bool) string        { return was("Prim1Bool", a) }
func (over) Prim1Float64(a float64) string  { return was("Prim1Float64", a) }
func (over) Prim1String(a string) string    { return was("Prim1String", a) }
func (over) ToStr1Bool(a bool) string       { return was("ToStr1Bool", a) }
func (over) ToStr1String(a string) string   { return was("ToStr1String", a) }
func (over) ToStr1Animal(a Animal) string   { return was("ToStr1Animal", a != nil) }
func (over) ToNum1Int32(a int32) string     { return was("ToNum1Int32", a) }
func (over) ToNum1Animal(a Animal) string   { return was("ToNum1Animal", a != nil) }
func (over) ToBool1Bool(a bool) string      { return was("ToBool1Bool", a) }
func (over) ToBool1Animal(a Animal) string  { return was("ToBool1Animal", a != nil) }
func (over) None1Animal(a Animal) string    { return was("None1Animal", a != nil) }
func (over) None1Rock(a Rock) string        { return was("None1Rock", a != nil) }
func (over) Second2String(a int32, b string) string { return was("Second2String", a, b) }
func (over) Second2Animal(a int32, b Animal) string { return was("Second2Animal", a, b != nil) }
func (over) Opt2String(a int32, b string) string    { return was("Opt2String", a, b) }
func (over) Opt2Animal(a int32, b Animal) string    { return was("Opt2Animal", a, b != nil) }
func (over) Opt3(a, b, c int32) string      { return was("Opt3", a, b, c) }
func (over) OptObj1Animal(a Animal) string  { return was("OptObj1Animal", a != nil) }
func (over) OptObj1String(a string) string  { return was("OptObj1String", a) }
func (over) Uni1Union(a any) string         { return was("Uni1Union") }
func (over) Uni1Int32(a int32) string       { return was("Uni1Int32", a) }
func (over) Mode1Mode(a Mode) string        { return was("Mode1Mode", string(a)) }
func (over) Mode1Int32(a int32) string      { return was("Mode1Int32", a) }
func (over) AnyObj1Object(a any) string     { return was("AnyObj1Object") }
func (over) AnyObj1String(a string) string  { return was("AnyObj1String", a) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("over", ctx.Wrap(&over{}, func() goja.DynamicObject { return newOverBinding(ctx, over{}) }))
	a, r := &animal{}, &rock{}
	vm.Set("animal", ctx.Wrap(a, func() goja.DynamicObject { return newAnimalBinding(ctx, a) }))
	vm.Set("rock", ctx.Wrap(r, func() goja.DynamicObject { return newRockBinding(ctx, r) }))
	// What each of these is, is what it says.
	dog, stone := &says{iface: "Dog"}, &says{iface: "Rock"}
	vm.Set("dog", ctx.Wrap(dog, func() goja.DynamicObject { return newDogBinding(ctx, dog) }))
	vm.Set("stone", ctx.Wrap(stone, func() goja.DynamicObject { return newRockBinding(ctx, stone) }))

	for _, c := range []struct{ js, want string }{
		// null and undefined: the nullable type, or the dictionary.
		{"over.nul(null)", "Nul1DOMString(nil)"},
		{"over.nul(undefined)", "Nul1DOMString(nil)"},
		{"over.nul(5)", "Nul1Int32(5)"},
		{"over.nul('x')", "Nul1DOMString(&\"x\")"},
		{"over.nul(true)", "Nul1DOMString(&\"true\")"},
		{"over.dict(null)", "Dict1Opts()"},
		{"over.dict(undefined)", "Dict1Opts()"},
		{"over.dict({x: 1})", "Dict1Opts()"},
		{"over.dict([1])", "Dict1Opts()"},
		{"over.dict(function () {})", "Dict1Opts()"},
		{"over.dict(animal)", "Dict1Opts()"},
		{"over.dict(5)", "Dict1Int32(5)"},
		{"over.dict('7')", "Dict1Int32(7)"},

		// An object: by the interface it implements, then whether it is a
		// function, then whether it can be iterated.
		{"over.obj(animal)", "Obj1Animal(true)"},
		{"over.obj(dog)", "Obj1Animal(true)"},
		{"over.obj(rock)", "Obj1Rock(true)"},
		{"over.obj(stone)", "Obj1Rock(true)"},
		{"over.obj([1, 2])", "Obj1Sequence([1 2])"},
		{"over.obj(new Set([3]))", "Obj1Sequence([3])"},
		{"over.obj({x: 1})", "Obj1Opts()"},
		{"over.obj(over)", "Obj1Opts()"},
		{"over.obj(function () {})", "Obj1Fn()"},
		{"over.obj(null)", "Obj1Opts()"},
		{"over.obj(undefined)", "Obj1Opts()"},
		{"over.obj(5)", "Obj1Float64(5)"},
		{"over.obj('3')", "Obj1Float64(3)"},
		{"over.obj(true)", "Obj1Float64(1)"},
		{"over.anyObj({})", "AnyObj1Object()"},
		{"over.anyObj(animal)", "AnyObj1Object()"},
		{"over.anyObj([1])", "AnyObj1Object()"},
		{"over.anyObj(function () {})", "AnyObj1Object()"},
		{"over.anyObj('s')", "AnyObj1String(\"s\")"},
		{"over.anyObj(5)", "AnyObj1String(\"5\")"},
		{"over.anyObj(null)", "AnyObj1String(\"null\")"},

		// A boolean, a number, a string: each its own, and a wrapper object
		// of one is an object.
		{"over.prim(true)", "Prim1Bool(true)"},
		{"over.prim(5)", "Prim1Float64(5)"},
		{"over.prim('s')", "Prim1String(\"s\")"},
		{"over.prim(null)", "Prim1String(\"null\")"},
		{"over.prim(undefined)", "Prim1String(\"undefined\")"},
		{"over.prim({})", "Prim1String(\"[object Object]\")"},
		{"over.prim(new Number(5))", "Prim1String(\"5\")"},
		{"over.prim(10n)", "Prim1String(\"10\")"},

		// No overload of the value's kind: a string, then a number, then a
		// boolean.
		{"over.toStr(5)", "ToStr1String(\"5\")"},
		{"over.toStr(null)", "ToStr1String(\"null\")"},
		{"over.toStr({})", "ToStr1String(\"[object Object]\")"},
		{"over.toStr(true)", "ToStr1Bool(true)"},
		{"over.toStr(animal)", "ToStr1Animal(true)"},
		{"over.toNum('2')", "ToNum1Int32(2)"},
		{"over.toNum(true)", "ToNum1Int32(1)"},
		{"over.toNum(null)", "ToNum1Int32(0)"},
		{"over.toNum({})", "ToNum1Int32(0)"},
		{"over.toNum(animal)", "ToNum1Animal(true)"},
		{"over.toBool('x')", "ToBool1Bool(true)"},
		{"over.toBool(0)", "ToBool1Bool(false)"},
		{"over.toBool(null)", "ToBool1Bool(false)"},
		{"over.toBool({})", "ToBool1Bool(true)"},
		{"over.toBool(dog)", "ToBool1Animal(true)"},
		{"over.none(animal)", "None1Animal(true)"},
		{"over.none(dog)", "None1Animal(true)"},
		{"over.none(rock)", "None1Rock(true)"},
		{"over.none(stone)", "None1Rock(true)"},

		// The argument that tells them apart, and an optional one not given.
		{"over.second(1, 's')", "Second2String(1,\"s\")"},
		{"over.second('9', 5)", "Second2String(9,\"5\")"},
		{"over.second(1, animal)", "Second2Animal(1,true)"},
		{"over.opt(1)", "Opt2String(1,\"\")"},
		{"over.opt(1, undefined)", "Opt2String(1,\"\")"},
		{"over.opt(1, 's')", "Opt2String(1,\"s\")"},
		{"over.opt(1, null)", "Opt2String(1,\"null\")"},
		{"over.opt(1, animal)", "Opt2Animal(1,true)"},
		{"over.opt(1, 2, 3)", "Opt3(1,2,3)"},
		{"over.optObj()", "OptObj1Animal(false)"},
		{"over.optObj(undefined)", "OptObj1Animal(false)"},
		{"over.optObj(animal)", "OptObj1Animal(true)"},
		{"over.optObj(null)", "OptObj1String(\"null\")"},
		{"over.optObj('s')", "OptObj1String(\"s\")"},

		// A union, and an enum.
		{"over.uni(animal)", "Uni1Union()"},
		{"over.uni('s')", "Uni1Union()"},
		{"over.uni(true)", "Uni1Union()"},
		{"over.uni(5)", "Uni1Int32(5)"},
		{"over.mode('a')", "Mode1Mode(\"a\")"},
		{"over.mode(5)", "Mode1Int32(5)"},
	} {
		v, err := vm.RunString(c.js)
		if err != nil {
			t.Errorf("%s: %v", c.js, err)
		} else if v.String() != c.want {
			t.Errorf("%s called %s, want %s", c.js, v, c.want)
		}
	}
	// Where the algorithm finds no overload the call is a TypeError, and the
	// engine is not called.
	for _, js := range []string{"over.none(5)", "over.none('x')", "over.none({})", "over.none(null)", "over.none(undefined)", "over.none(over)", "over.none([animal])"} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

// Each row of the algorithm, from JavaScript, with the overloads declared in
// one order and in the other.
func TestCATH135_ResolutionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath135IDL(false), cath135Runner)
}

func TestCATH135_ResolutionDoesNotDependOnDeclarationOrder(t *testing.T) {
	runGeneratedJS(t, cath135IDL(true), cath135Runner)
}

// cath135Constructors has the constructors of the specifications that the
// coarse kind sent to the wrong overload: MediaStream's (Stream), ImageData's
// (Pixels), PresentationRequest's (Request) and URLPattern's (Pattern). Sink's
// take a buffer source type each.
const cath135Constructors = `
[Exposed=Window] interface Track {};
[Exposed=Window] interface Stream {
  constructor();
  constructor(Stream stream);
  constructor(sequence<Track> tracks);
};
dictionary Settings { DOMString space; };
[Exposed=Window] interface Pixels {
  constructor(unsigned long sw, unsigned long sh, optional Settings settings = {});
  constructor(Uint8ClampedArray data, unsigned long sw, optional unsigned long sh, optional Settings settings = {});
};
[Exposed=Window] interface Request {
  constructor(USVString url);
  constructor(sequence<USVString> urls);
};
dictionary Init { DOMString path; };
dictionary Options { boolean ignoreCase = false; };
typedef (USVString or Init) Input;
[Exposed=Window] interface Pattern {
  constructor(Input input, USVString baseURL, optional Options options = {});
  constructor(optional Input input = {}, optional Options options = {});
};
typedef (Int8Array or Uint8Array) Bytes;
[Exposed=Window] interface Sink {
  constructor(ArrayBuffer data);
  constructor(DataView data);
  constructor(Bytes data);
  constructor(Float32Array data);
  constructor(DOMString data);
};
`

const cath135ConstructorRunner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// made is what the engine constructs, and says which interface it is of:
// none of them has a member, so nothing else tells one from another.
type made struct{ of string }

func (m *made) InterfaceName() string { return m.of }

// show is an argument the engine was given: an object by its interface, a
// list of objects or strings by what is in it. A dictionary is its name and a
// buffer source is "?": which constructor is asked for is what is tested
// here, and what the engine is given for either is not (CATH-89).
func show(arg any) string {
	switch a := arg.(type) {
	case *made:
		return "<" + a.of + ">"
	case string:
		return fmt.Sprintf("%q", a)
	case bool, int32, uint32, float64:
		return fmt.Sprint(a)
	case Settings:
		return "Settings"
	case Options:
		return "Options"
	case []Track:
		return showEach(a)
	case []string:
		return showEach(a)
	}
	return "?"
}

func showEach[T any](list []T) string {
	each := make([]string, len(list))
	for i, item := range list {
		each[i] = show(item)
	}
	return "[" + strings.Join(each, " ") + "]"
}

// engine writes down which constructor it was asked for, and with what.
type engine struct {
	e2eEnv
	asked *[]string
}

func (e engine) ConstructOverload(name string, overload int, args []any) any {
	said := make([]string, len(args))
	for i, arg := range args {
		said[i] = show(arg)
	}
	*e.asked = append(*e.asked, fmt.Sprintf("%s/%d(%s)", name, overload, strings.Join(said, ", ")))
	return &made{name}
}

func TestE2E(t *testing.T) {
	var asked []string
	vm := goja.New()
	ctx := Register(vm, engine{asked: &asked})
	track := &made{"Track"}
	vm.Set("track", ctx.Wrap(track, func() goja.DynamicObject { return newTrackBinding(ctx, track) }))
	holds(t, vm, "(globalThis.stream = new Stream(), true)")

	for _, c := range []struct{ js, want string }{
		// An object of the interface, and one that can be iterated.
		{"new Stream()", "Stream/0()"},
		{"new Stream(stream)", "Stream/1(<Stream>)"},
		{"new Stream([track])", "Stream/2([<Track>])"},
		{"new Stream([track, track])", "Stream/2([<Track> <Track>])"},
		{"new Stream(new Set([track]))", "Stream/2([<Track>])"},
		{"new Stream([])", "Stream/2([])"},

		// A string where one overload takes a number and the other a typed
		// array is the number it reads as. A typed array of another type is
		// not the one the overload takes, and is converted to a number too.
		{"new Pixels(2, 3)", "Pixels/0(2, 3, Settings)"},
		{"new Pixels('2', 3)", "Pixels/0(2, 3, Settings)"},
		{"new Pixels(new Uint8ClampedArray(4), 1)", "Pixels/1(?, 1, 0, Settings)"},
		{"new Pixels(new Uint8ClampedArray(4), 1, 2)", "Pixels/1(?, 1, 2, Settings)"},
		{"new Pixels(new Uint8Array(4), 1)", "Pixels/0(0, 1, Settings)"},
		{"new Pixels(null, 1)", "Pixels/0(0, 1, Settings)"},

		// Anything that is not iterable is a string.
		{"new Request('u')", "Request/0(\"u\")"},
		{"new Request(42)", "Request/0(\"42\")"},
		{"new Request(null)", "Request/0(\"null\")"},
		{"new Request(undefined)", "Request/0(\"undefined\")"},
		{"new Request({})", "Request/0(\"[object Object]\")"},
		{"new Request(['a', 'b'])", "Request/1([\"a\" \"b\"])"},

		// The second argument tells them apart: a dictionary for an object,
		// null and undefined, and a string for anything else.
		{"new Pattern('x', 5)", "Pattern/0(\"x\", \"5\", Options)"},
		{"new Pattern('x', 'y')", "Pattern/0(\"x\", \"y\", Options)"},
		{"new Pattern('x', {ignoreCase: true})", "Pattern/1(\"x\", Options)"},
		{"new Pattern('x', null)", "Pattern/1(\"x\", Options)"},
		{"new Pattern('x', undefined)", "Pattern/1(\"x\", Options)"},
		{"new Pattern('x', 'y', {})", "Pattern/0(\"x\", \"y\", Options)"},

		// Each buffer source type is its own, and one no overload takes is a
		// string like anything else.
		{"new Sink(new ArrayBuffer(2))", "Sink/0(?)"},
		{"new Sink(new DataView(new ArrayBuffer(2)))", "Sink/1(?)"},
		{"new Sink(new Uint8Array(2))", "Sink/2(?)"},
		{"new Sink(new Int8Array(2))", "Sink/2(?)"},
		{"new Sink(new Float32Array(2))", "Sink/3(?)"},
		{"new Sink(new Float64Array(2))", "Sink/4(\"0,0\")"},
		{"new Sink('s')", "Sink/4(\"s\")"},
		{"new Sink([1, 2])", "Sink/4(\"1,2\")"},
	} {
		asked = nil
		holds(t, vm, "typeof ("+c.js+") === 'object'")
		if got := strings.Join(asked, " "); got != c.want {
			t.Errorf("%s asked the engine for %s, want %s", c.js, got, c.want)
		}
	}
	// What no overload takes is a TypeError, and the engine is not asked.
	for _, js := range []string{"new Stream(5)", "new Stream('s')", "new Stream({})", "new Stream(null)", "new Stream(undefined)", "new Stream(track)"} {
		asked = nil
		throwsTypeError(t, vm, js)
		if len(asked) != 0 {
			t.Errorf("%s asked the engine for %v, want nothing", js, asked)
		}
	}
}
` + "\n"

// The constructors the ticket names reach the one Web IDL picks.
func TestCATH135_ConstructorsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath135Constructors, cath135ConstructorRunner)
}

// The warning is for overloads Web IDL does not tell apart, and for no others:
// each row is two types, and whether its distinguishability table tells a
// value of one from a value of the other.
func TestCATH135_WhatWebIDLTellsApart(t *testing.T) {
	cases := []struct {
		a, b string
		told bool
	}{
		// Each of the kinds a value has is told from every other.
		{"long", "DOMString", true},
		{"boolean", "long", true},
		{"boolean", "DOMString", true},
		{"bigint", "long", true},
		{"bigint", "DOMString", true},
		{"Mode", "long", true},
		{"long", "double", false},
		{"Mode", "DOMString", false},
		// An object of one kind from an object of another.
		{"Animal", "Rock", true},
		{"Animal", "sequence<long>", true},
		{"Animal", "Opts", true},
		{"Animal", "Fn", true},
		{"Animal", "Listener", true},
		{"Fn", "Opts", true},
		{"Fn", "sequence<long>", true},
		{"Opts", "sequence<long>", true},
		{"Opts", "FrozenArray<long>", true},
		{"record<DOMString, long>", "sequence<long>", true},
		{"ArrayBuffer", "Uint8Array", true},
		{"Uint8Array", "Float32Array", true},
		{"Uint8Array", "Animal", true},
		{"DataView", "Opts", true},
		// And from what is no object.
		{"Animal", "DOMString", true},
		{"Opts", "long", true},
		{"sequence<long>", "DOMString", true},
		{"object", "DOMString", true},
		{"object", "long", true},
		// Two of one kind are not, but for two interfaces no object is of
		// both.
		{"Animal", "Dog", false},
		{"Opts", "More", false},
		{"Opts", "record<DOMString, long>", false},
		{"Opts", "Listener", false},
		{"Fn", "Handler", false},
		{"sequence<long>", "FrozenArray<DOMString>", false},
		// object is every object.
		{"object", "Animal", false},
		{"object", "Opts", false},
		{"object", "Fn", false},
		{"object", "sequence<long>", false},
		{"object", "Uint8Array", false},
		// null is a value of a nullable type and of a dictionary.
		{"long?", "DOMString", true},
		{"long?", "Animal", true},
		{"long?", "DOMString?", false},
		{"long?", "Opts", false},
		{"Animal?", "Opts", false},
		// A callback that takes what is no object for null takes anything.
		{"Handler", "Opts", false},
		{"Handler", "Animal", true},
		// A union is told from a type that each of its members is told from.
		{"(Animal or DOMString)", "long", true},
		{"(Animal or DOMString)", "Rock", true},
		{"AnimalOrString", "(Rock or long)", true},
		{"AnimalOrString", "(Dog or long)", false},
		{"(Animal or DOMString)", "Mode", false},
		{"(Animal or long)", "Dog", false},
		{"(Animal or long?)", "Opts", false},
		{"AnimalOrString", "long", true},
		{"AnimalOrString", "Mode", false},
		// any and a promise are told from nothing.
		{"any", "long", false},
		{"any", "Animal", false},
		{"Promise<long>", "DOMString", false},
		// A name nothing defines is taken for an interface nothing is known
		// of: one test at run time is all there is for any of them, so two
		// are not told apart.
		{"Missing", "Absent", false},
		{"Missing", "Animal", true},
		{"Missing", "DOMString", true},
		{"Missing", "Opts", true},
		{"Missing", "Uint8Array", true},
		{"Missing", "object", false},
	}
	var idl strings.Builder
	idl.WriteString(`
[Exposed=Window] interface Animal { readonly attribute long legs; };
[Exposed=Window] interface Dog : Animal { undefined bark(); };
[Exposed=Window] interface Rock { readonly attribute double weight; };
dictionary Opts { long x; };
dictionary More { long y; };
callback Fn = undefined ();
[LegacyTreatNonObjectAsNull] callback Handler = undefined ();
callback interface Listener { undefined handle(); };
enum Mode { "a", "b" };
typedef (Animal or DOMString) AnimalOrString;
[Exposed=Window] interface Pairs {
`)
	for i, c := range cases {
		fmt.Fprintf(&idl, "  undefined p%d(%s a);\n  undefined p%d(%s a);\n", i, c.a, i, c.b)
	}
	idl.WriteString("};\n")
	_, diag := bindingsOf(t, idl.String())
	said := messages(diag)
	for i, c := range cases {
		// Two overloads that would have one Go method name are not both
		// generated (CATH-118), and then there is nothing to tell apart.
		if slices.ContainsFunc(said, func(m string) bool { return strings.Contains(m, fmt.Sprintf(`of "p%d" at 1 argument(s) dropped`, i)) }) {
			t.Errorf("%s and %s: one of the two is dropped at naming, so the row tests nothing", c.a, c.b)
			continue
		}
		warned := slices.ContainsFunc(said, func(m string) bool {
			return strings.Contains(m, fmt.Sprintf(`overloads of "p%d" called with 1 or more argument(s): Web IDL does not tell `, i))
		})
		if warned == c.told {
			t.Errorf("%s and %s: warned of as not told apart = %v, want %v", c.a, c.b, warned, !c.told)
		}
	}
}

// The dispatcher asks only what some overload has a type for, in the
// algorithm's order, and nothing that would not change which is called.
func TestCATH135_OnlyWhatAnOverloadTakesIsAsked(t *testing.T) {
	src, diag := bindingsOf(t, cath135IDL(false))
	wantMessages(t, "bindings", diag)
	method := func(name string) string {
		return sliceBetween(src, "\tcase \""+name+"\":\n", "\n\t\t})\n")
	}
	// Each step that has an overload, in order; the number is what any other
	// value is converted to, so it is not asked for.
	wantSource(t, normalizeSpaces(method("obj")), normalizeSpaces(`
				switch v := call.Argument(0); {
				case goja.IsNull(v) || goja.IsUndefined(v):
					return b.ctx.VM().ToValue(b.impl.Obj1Opts(optsFromJS(b.ctx, call.Argument(0))))
				case rt.Implements[Animal](b.ctx, v, "Animal"):
					return b.ctx.VM().ToValue(b.impl.Obj1Animal(rt.ToInterface[Animal]("Animal")(b.ctx, call.Argument(0))))
				case rt.Implements[Rock](b.ctx, v, "Rock"):
					return b.ctx.VM().ToValue(b.impl.Obj1Rock(rt.ToInterface[Rock]("Rock")(b.ctx, call.Argument(0))))
				case rt.IsCallable(v):
					return b.ctx.VM().ToValue(b.impl.Obj1Fn(rt.ToCallback[Fn, fnCallback](b.ctx, call.Argument(0))))
				case rt.IsIterable(v):
					return b.ctx.VM().ToValue(b.impl.Obj1Sequence(rt.Sequence(rt.ToInteger[int32])(b.ctx, call.Argument(0))))
				case b.ctx.ArgKind(v) == rt.KindObject:
					return b.ctx.VM().ToValue(b.impl.Obj1Opts(optsFromJS(b.ctx, call.Argument(0))))
				default:
					return b.ctx.VM().ToValue(b.impl.Obj1Float64(rt.ToFloat[float64](b.ctx, call.Argument(0))))
				}`))
	// `object` takes every object, so whether it is one is all that is asked.
	wantSource(t, normalizeSpaces(method("anyObj")), normalizeSpaces(`
				switch v := call.Argument(0); {
				case b.ctx.ArgKind(v) == rt.KindObject:
					return b.ctx.VM().ToValue(b.impl.AnyObj1Object(b.ctx.Unwrap(call.Argument(0))))
				default:`))
	wantCounts(t, method("anyObj"), map[string]int{"IsPlatformObject": 0, "IsBufferSource": 0, "IsCallable": 0})
	// The argument that tells them apart, and one that need not be given.
	wantSource(t, method("second"), "switch v := call.Argument(1); {\n")
	wantSource(t, method("optObj"), "switch v := call.Argument(0); {\n\t\t\t\tcase goja.IsUndefined(v), rt.Implements[Animal](b.ctx, v, \"Animal\"):\n")
	// Nothing is asked whose answer sends the call where it goes anyway:
	// undefined, for an optional argument of the overload every other value
	// reaches.
	wantSource(t, method("opt"), "switch v := call.Argument(1); {\n\t\t\t\tcase rt.Implements[Animal](b.ctx, v, \"Animal\"):\n")
	wantCounts(t, method("opt"), map[string]int{"goja.IsUndefined(v)": 0})
	// No overload for any other value: the call is refused.
	wantSource(t, normalizeSpaces(method("none")), normalizeSpaces(`
				default:
					rt.ThrowType(b.ctx.VM(), "Over.none: no overload takes the value given for argument 1")
					return goja.Undefined()`))
}

// cath135Siblings has interfaces whose Go types do not tell their objects
// apart: every method of A is one of B's, and Marker and Marker2 have none.
func cath135Siblings(reversed bool) string {
	sib := []string{"DOMString sib(A a);", "DOMString sib(B b);"}
	mark := []string{"DOMString mark(Marker a);", "DOMString mark(Marker2 b);"}
	if reversed {
		slices.Reverse(sib)
		slices.Reverse(mark)
	}
	return `
[Exposed=Window] interface A { undefined foo(); };
[Exposed=Window] interface B { undefined foo(); undefined bar(); };
[Exposed=Window] interface Marker {};
[Exposed=Window] interface Marker2 {};
[Exposed=Window] interface Over {
  readonly attribute B made;
  ` + strings.Join(slices.Concat(sib, mark), "\n  ") + `
};
`
}

const cath135SiblingsRunner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

// thing is every engine object of the test: it can do all any of the
// interfaces asks, and does not say which of them it is. (It has a field so
// that two of them are two objects: pointers to a type of no size can be
// equal.)
type thing struct{ id int }

func (*thing) Foo() {}
func (*thing) Bar() {}

type over struct{ made *thing }

func (o over) MadeAttr() B               { return o.made }
func (over) Sib1A(a A) string            { return "Sib1A" }
func (over) Sib1B(b B) string            { return "Sib1B" }
func (over) Mark1Marker(a Marker) string { return "Mark1Marker" }
func (over) Mark1Marker2(b Marker2) string { return "Mark1Marker2" }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	o := over{made: &thing{5}}
	vm.Set("over", ctx.Wrap(&o, func() goja.DynamicObject { return newOverBinding(ctx, o) }))
	a, b, m, m2 := &thing{1}, &thing{2}, &thing{3}, &thing{4}
	vm.Set("a", ctx.Wrap(a, func() goja.DynamicObject { return newABinding(ctx, a) }))
	vm.Set("b", ctx.Wrap(b, func() goja.DynamicObject { return newBBinding(ctx, b) }))
	vm.Set("m", ctx.Wrap(m, func() goja.DynamicObject { return newMarkerBinding(ctx, m) }))
	vm.Set("m2", ctx.Wrap(m2, func() goja.DynamicObject { return newMarker2Binding(ctx, m2) }))

	for _, c := range []struct{ js, want string }{
		// An object is of the interface it was wrapped as, by the binding it
		// was given or as the type an attribute returns it as.
		{"over.sib(a)", "Sib1A"},
		{"over.sib(b)", "Sib1B"},
		{"over.sib(over.made)", "Sib1B"},
		{"over.mark(m)", "Mark1Marker"},
		{"over.mark(m2)", "Mark1Marker2"},
	} {
		v, err := vm.RunString(c.js)
		if err != nil {
			t.Errorf("%s: %v", c.js, err)
		} else if v.String() != c.want {
			t.Errorf("%s called %s, want %s", c.js, v, c.want)
		}
	}
	// And of no other, though its Go type has every method of it.
	for _, js := range []string{"over.mark(a)", "over.mark(b)", "over.mark(over)", "over.sib(m)", "over.sib(m2)", "over.sib(over)"} {
		throwsTypeError(t, vm, js)
	}
}
` + "\n"

// Review of PR #146: an object reached the first overload declared whose Go
// interface it happened to satisfy.
func TestCATH135_AnObjectIsOfTheInterfaceItWasWrappedAs(t *testing.T) {
	runGeneratedJS(t, cath135Siblings(false), cath135SiblingsRunner)
}

func TestCATH135_AnObjectIsOfTheInterfaceItWasWrappedAs_InTheOtherOrder(t *testing.T) {
	runGeneratedJS(t, cath135Siblings(true), cath135SiblingsRunner)
}

// A case that does what the default does is not written out: two overloads
// that both accept no arguments, which Web IDL does not allow, leave the first
// declared for every count.
func TestCATH135_ACountThatDoesWhatTheRestDoIsNotACase(t *testing.T) {
	src, _ := bindingsOf(t, `[Exposed=Window] interface Doc {
  undefined ask(optional long a);
  undefined ask();
};`)
	body := sliceBetween(src, "\tcase \"ask\":\n", "\n\t\t})\n")
	wantCounts(t, body, map[string]int{"switch len(call.Arguments)": 0, "b.impl.Ask1(": 1, "b.impl.Ask0(": 0})
}

// Web IDL has one question for the two buffer types, whether the object has a
// buffer's data, and leaves which of them it is to the conversion. So an
// overload that takes either is asked for by both names, unless another takes
// the other: then each is asked for by its own, the two being types Web IDL
// tells apart, and the order they are declared in does not come into it.
const cath135BuffersIDL = `[Exposed=Window] interface Pool {
  DOMString put(SharedArrayBuffer a);
  DOMString put(ArrayBuffer a);
  DOMString tup(ArrayBuffer a);
  DOMString tup(SharedArrayBuffer a);
  DOMString only(SharedArrayBuffer a);
  DOMString only(DOMString a);
  DOMString plain(ArrayBuffer a);
  DOMString plain(DOMString a);
  DOMString mix((SharedArrayBuffer or DOMString) a);
  DOMString mix(ArrayBuffer a);
  DOMString view(Uint8Array a);
  DOMString view(ArrayBuffer a);
  DOMString count(SharedArrayBuffer a, optional long n);
  DOMString count(DOMString a);
  DOMString count(ArrayBuffer a, long n);
  DOMString same(SharedArrayBuffer a);
  DOMString same((SharedArrayBuffer or DOMString) a);
  DOMString same(long a);
};`

func TestCATH135_TheTwoBufferTypes(t *testing.T) {
	src, _ := bindingsOf(t, cath135BuffersIDL)
	method := func(name string) string {
		return sliceBetween(src, "\tcase \""+name+"\":\n", "\n\t\t})\n")
	}
	// It is the dispatcher's questions that are counted, those asked of
	// b.ctx: a union's conversion asks its own, of the context it is given.
	const shared, buffer = `b.ctx.IsBufferSource(v, "SharedArrayBuffer"):`, `b.ctx.IsBufferSource(v, "ArrayBuffer"):`
	for _, name := range []string{"put", "tup", "mix"} {
		wantCounts(t, method(name), map[string]int{shared: 1, buffer: 1})
	}
	wantSource(t, method("only"), `IsBufferSource(v, "SharedArrayBuffer", "ArrayBuffer"):`)
	wantSource(t, method("plain"), `IsBufferSource(v, "ArrayBuffer", "SharedArrayBuffer"):`)
	wantSource(t, method("view"), `IsBufferSource(v, "Uint8Array"):`, `IsBufferSource(v, "ArrayBuffer", "SharedArrayBuffer"):`)
	// The overloads that count are those a call with that many arguments can
	// reach: with one argument only one of count's takes a buffer, and with
	// two each of two takes its own.
	wantCounts(t, method("count"), map[string]int{`b.ctx.IsBufferSource(v, "SharedArrayBuffer", "ArrayBuffer"):`: 1, shared: 1, buffer: 1})
	// Two that Web IDL does not tell apart both take the type neither names,
	// so that the first declared is reached, as for any such two.
	wantCounts(t, method("same"), map[string]int{`b.ctx.IsBufferSource(v, "SharedArrayBuffer", "ArrayBuffer"):`: 2})
	// A buffer source type has a Go type (CATH-157): nothing is reported.
	_, diag := bindingsOf(t, `[Exposed=Window] interface Pool { undefined put(SharedArrayBuffer a); undefined put(DOMString a); };`)
	wantMessages(t, "bindings", diag)
}

const cath135BuffersRunner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

type pool struct{}

func (pool) Put1SharedArrayBuffer(Buffer) string  { return "Put1SharedArrayBuffer" }
func (pool) Put1ArrayBuffer(Buffer) string        { return "Put1ArrayBuffer" }
func (pool) Tup1ArrayBuffer(Buffer) string        { return "Tup1ArrayBuffer" }
func (pool) Tup1SharedArrayBuffer(Buffer) string  { return "Tup1SharedArrayBuffer" }
func (pool) Only1SharedArrayBuffer(Buffer) string { return "Only1SharedArrayBuffer" }
func (pool) Only1String(string) string         { return "Only1String" }
func (pool) Plain1ArrayBuffer(Buffer) string      { return "Plain1ArrayBuffer" }
func (pool) Plain1String(string) string        { return "Plain1String" }
func (pool) Mix1Union(any)    string              { return "Mix1Union" }
func (pool) Mix1ArrayBuffer(Buffer) string        { return "Mix1ArrayBuffer" }
func (pool) View1Uint8Array(Buffer) string        { return "View1Uint8Array" }
func (pool) View1ArrayBuffer(Buffer) string       { return "View1ArrayBuffer" }
func (pool) Count2SharedArrayBuffer(Buffer, int32) string { return "Count2SharedArrayBuffer" }
func (pool) Count1(string) string                      { return "Count1" }
func (pool) Count2ArrayBuffer(Buffer, int32) string       { return "Count2ArrayBuffer" }
func (pool) Same1SharedArrayBuffer(Buffer) string         { return "Same1SharedArrayBuffer" }
func (pool) Same1Union(any)    string                     { return "Same1Union" }
func (pool) Same1Int32(int32) string                   { return "Same1Int32" }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	p := pool{}
	vm.Set("pool", ctx.Wrap(&p, func() goja.DynamicObject { return newPoolBinding(ctx, p) }))
	for _, c := range []struct{ js, want string }{
		// Whichever is declared first.
		{"pool.put(new ArrayBuffer(1))", "Put1ArrayBuffer"},
		{"pool.tup(new ArrayBuffer(1))", "Tup1ArrayBuffer"},
		{"pool.mix(new ArrayBuffer(1))", "Mix1ArrayBuffer"},
		{"pool.mix('s')", "Mix1Union"},
		// With no overload of its own type to go to, a buffer goes to the
		// one that takes the other, as Web IDL sends it: where its
		// conversion refuses what is not of its type (CATH-157), goja having
		// no shared buffer.
		{"pool.only(new ArrayBuffer(1))", "TypeError"},
		{"pool.only('s')", "Only1String"},
		{"pool.plain(new ArrayBuffer(1))", "Plain1ArrayBuffer"},
		// A view is not a buffer.
		{"pool.view(new Uint8Array(1))", "View1Uint8Array"},
		{"pool.view(new ArrayBuffer(1))", "View1ArrayBuffer"},
		{"pool.only(new Uint8Array(1))", "Only1String"},
		// By the overloads that take the number of arguments given.
		{"pool.count(new ArrayBuffer(1))", "TypeError"},
		{"pool.count(new ArrayBuffer(1), 1)", "Count2ArrayBuffer"},
		// Two Web IDL does not tell apart: the first declared.
		{"pool.same(new ArrayBuffer(1))", "TypeError"},
	} {
		got, err := vm.RunString("(function () { try { return " + c.js + " } catch (e) { return e instanceof TypeError ? 'TypeError' : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", c.js, err)
			continue
		}
		if got.String() != c.want {
			t.Errorf("%s reached %s, want %s", c.js, got, c.want)
		}
	}
}
` + "\n"

func TestCATH135_ABufferReachesTheOverloadOfItsOwnType(t *testing.T) {
	runGeneratedJS(t, cath135BuffersIDL, cath135BuffersRunner)
}
