package jsbinding_test

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-175: an interface is an interface object and an interface prototype
// object, which has the members; an object of it is an ordinary object with
// that prototype. Each exposed object was a DynamicObject that answered for
// every member itself, so nothing was instanceof anything and no member was a
// property of a prototype.

// The engine's side: Animal, Dog : Animal, Rock and Pack, as a generated
// package would declare them.
type (
	animal interface {
		Name() string
		Legs() int32
		SetLegs(int32)
		Speak(to string) string
	}
	dog interface {
		animal
		Trick() string
		SetTrick(string)
		Fetch() string
	}
	rock interface{ Weight() int32 }
	pack interface {
		Length() uint32
		At(uint32) string
		Volume() int32
		SetVolume(int32)
		Howl() string
	}
)

// beast is an Animal or a Dog, whichever it says. One that says nothing is
// what it is held as.
type beast struct {
	iface, name, trick string
	legs               int32
}

func (b *beast) InterfaceName() string  { return b.iface }
func (b *beast) Name() string           { return b.name }
func (b *beast) Legs() int32            { return b.legs }
func (b *beast) SetLegs(n int32)        { b.legs = n }
func (b *beast) Speak(to string) string { return b.name + " to " + to }
func (b *beast) Trick() string          { return b.trick }
func (b *beast) SetTrick(s string)      { b.trick = s }
func (b *beast) Fetch() string          { return b.name + " fetches" }

type stone struct{ weight int32 }

// satellite is a Moon, which is a Rock.
type satellite struct{ stone }

func (*satellite) InterfaceName() string { return "Moon" }

// pebbleOfNoName is a rock that does not say what it is.
type pebbleOfNoName struct{}

func (pebbleOfNoName) Weight() int32 { return 1 }

func (s *stone) InterfaceName() string { return "Rock" }
func (s *stone) Weight() int32         { return s.weight }

type wolves struct {
	names  []string
	volume int32
}

func (w *wolves) InterfaceName() string { return "Pack" }
func (w *wolves) Length() uint32        { return uint32(len(w.names)) }
func (w *wolves) At(i uint32) string    { return w.names[i] }
func (w *wolves) Volume() int32         { return w.volume }
func (w *wolves) SetVolume(v int32)     { w.volume = v }
func (w *wolves) Howl() string          { return "howl" }

// cubs is a Litter, which is a Pack. noLitter says it is one and is no Pack.
type (
	cubs     struct{ wolves }
	noLitter struct{}
)

func (*cubs) InterfaceName() string     { return "Litter" }
func (*noLitter) InterfaceName() string { return "Litter" }

// packIndices is what an object of Pack answers for itself: its indices, and
// nothing else.
type packIndices struct {
	vm *goja.Runtime
	p  pack
}

func (d packIndices) index(key string) (uint32, bool) {
	i, ok := jsbinding.AsArrayIndex(key)
	return i, ok && i < d.p.Length()
}

func (d packIndices) Get(key string) goja.Value {
	if i, ok := d.index(key); ok {
		return d.vm.ToValue(d.p.At(i))
	}
	return nil
}
func (d packIndices) Set(string, goja.Value) bool { return false }
func (d packIndices) Has(key string) bool         { _, ok := d.index(key); return ok }
func (d packIndices) Delete(key string) bool      { return !d.Has(key) }
func (d packIndices) Keys() []string              { return jsbinding.IndexKeys(d.p.Length()) }

// zoo is the list a generated package would have for those interfaces, and
// how many times the code of a member ran. A child is listed before its
// parent. Puppy has no binding of its own: an object of it is a Dog. The one
// moon there is is made by Moon's constructor each time, and the constructor
// of Void makes nothing. A Litter is a Pack, and answers for its indices as
// one does.
type zoo struct {
	ran  int
	moon *satellite
	list []jsbinding.ExposedBinding
}

func newZoo() *zoo {
	z := &zoo{moon: &satellite{stone{weight: 7}}}
	str := func(c *jsbinding.Ctx, s string) goja.Value { return c.VM().ToValue(s) }
	num := func(c *jsbinding.Ctx, n int32) goja.Value { return c.VM().ToValue(n) }
	z.list = []jsbinding.ExposedBinding{
		{Name: "Puppy", Parent: "Dog"},
		{Name: "Dog", Parent: "Animal", Type: reflect.TypeFor[dog](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "trick",
				func(d dog) goja.Value { z.ran++; return str(c, d.Trick()) },
				func(d dog, v goja.Value) { z.ran++; d.SetTrick(v.String()) })
			jsbinding.Operation(i, "fetch", 0, func(d dog, call goja.FunctionCall) goja.Value { z.ran++; return str(c, d.Fetch()) })
			i.Constructor(1, func(call goja.FunctionCall) any {
				return &beast{iface: "Dog", name: call.Argument(0).String(), legs: 4}
			})
		}},
		{Name: "Animal", Type: reflect.TypeFor[animal](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "name", func(a animal) goja.Value { z.ran++; return str(c, a.Name()) }, nil)
			jsbinding.Attribute(i, "legs",
				func(a animal) goja.Value { z.ran++; return num(c, a.Legs()) },
				func(a animal, v goja.Value) { z.ran++; a.SetLegs(int32(v.ToInteger())) })
			jsbinding.Operation(i, "speak", 1, func(a animal, call goja.FunctionCall) goja.Value {
				z.ran++
				return str(c, a.Speak(call.Argument(0).String()))
			})
		}},
		{Name: "Rock", Type: reflect.TypeFor[rock](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "weight", func(r rock) goja.Value { z.ran++; return num(c, r.Weight()) }, nil)
		}},
		{Name: "Moon", Parent: "Rock", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constructor(0, func(goja.FunctionCall) any { return z.moon })
		}},
		{Name: "Void", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constructor(0, func(call goja.FunctionCall) any {
				// A constructor has no this value.
				if !goja.IsUndefined(call.This) {
					return &stone{}
				}
				if call.Argument(0).ToBoolean() {
					return (*stone)(nil)
				}
				return nil
			})
		}},
		{Name: "Litter", Parent: "Pack", Indexed: true, Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
		{Name: "Pack", Indexed: true, Type: reflect.TypeFor[pack](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "length", func(p pack) goja.Value { return c.VM().ToValue(p.Length()) }, nil)
			jsbinding.Attribute(i, "volume",
				func(p pack) goja.Value { return num(c, p.Volume()) },
				func(p pack, v goja.Value) { p.SetVolume(int32(v.ToInteger())) })
			jsbinding.Operation(i, "howl", 0, func(p pack, call goja.FunctionCall) goja.Value { return str(c, p.Howl()) })
			jsbinding.Instances(i, func(p pack) goja.DynamicObject { return packIndices{c.VM(), p} })
		}},
	}
	return z
}

// The objects of a zoo's context, by the names a script has for them.
var (
	rexImpl   = &beast{iface: "Dog", name: "Rex", legs: 4, trick: "sit"}
	catImpl   = &beast{iface: "Animal", name: "Tom", legs: 4}
	puppyImpl = &beast{iface: "Puppy", name: "Pip", legs: 4}
	strayImpl = &beast{name: "Stray", legs: 3}
)

// protoCtx is a context told of a zoo, with rex (a Dog), cat (an Animal),
// puppy (a Puppy), stray (which says nothing, and is held as an Animal),
// pebble (a Rock) and wolves (a Pack) in its runtime, and flags(o, k), which
// describes a property.
func protoCtx(t testing.TB) (*jsbinding.Ctx, *zoo) {
	t.Helper()
	ctx, z := newCtx(), newZoo()
	ctx.Expose(z.list)
	vm := ctx.VM()
	set := func(name string, v goja.Value) {
		if err := vm.Set(name, v); err != nil {
			t.Fatal(err)
		}
	}
	// Each is a new object, so that one test's writes are not another's.
	rex, cat, puppy, stray := *rexImpl, *catImpl, *puppyImpl, *strayImpl
	set("rex", jsbinding.WrapAs[animal](ctx, &rex))
	set("cat", jsbinding.WrapAs[animal](ctx, &cat))
	set("puppy", jsbinding.WrapAs[animal](ctx, &puppy))
	set("stray", jsbinding.WrapAs[animal](ctx, &stray))
	set("pebble", jsbinding.WrapAs[rock](ctx, &stone{weight: 2}))
	set("wolves", jsbinding.WrapAs[pack](ctx, &wolves{names: []string{"a", "b"}}))
	set("litter", ctx.WrapAny(&cubs{wolves{names: []string{"p", "q", "r"}}}))
	set("wrapNoLitter", vm.ToValue(func() goja.Value { return ctx.WrapAny(&noLitter{}) }))
	if _, err := vm.RunString(`function flags(o, k) {
		var d = Object.getOwnPropertyDescriptor(o, k)
		if (!d) return "none"
		return ("value" in d ? "data" : "accessor") + (d.writable ? " writable" : "") +
			(d.enumerable ? " enumerable" : "") + (d.configurable ? " configurable" : "")
	}
	function desc(o, k) { return Object.getOwnPropertyDescriptor(o, k) }`); err != nil {
		t.Fatal(err)
	}
	return ctx, z
}

// js is a script and what its last statement gives, as a string: "TypeError"
// (or another error's name) where it throws. What it declares is the global's.
type js struct{ script, want string }

// checkJS fails t for each row that does not give what it wants.
func checkJS(t *testing.T, ctx *jsbinding.Ctx, rows ...js) {
	t.Helper()
	for _, row := range rows {
		got, err := ctx.VM().RunString(`(function () { try { return String((0, eval)(` + strconv.Quote(row.script) + `)) } catch (e) { return e instanceof Error ? e.name : "threw " + e } })()`)
		if err != nil {
			t.Errorf("%s: %v", row.script, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.script, got, row.want)
		}
	}
}

func TestInterface_ObjectAndPrototype(t *testing.T) {
	ctx, _ := protoCtx(t)
	checkJS(t, ctx,
		js{`typeof Animal`, "function"},
		js{`Animal.name`, "Animal"},
		js{`flags(Animal, "name")`, "data configurable"},
		js{`Animal.length`, "0"},
		js{`Dog.length`, "1"},
		js{`flags(Dog, "length")`, "data configurable"},
		js{`typeof Animal.prototype`, "object"},
		js{`flags(Animal, "prototype")`, "data"},
		js{`Animal.prototype.constructor === Animal`, "true"},
		js{`flags(Animal.prototype, "constructor")`, "data writable configurable"},
		js{`flags(globalThis, "Animal")`, "data writable configurable"},
		// The chains, of a child that the list has before its parent.
		js{`Object.getPrototypeOf(Dog.prototype) === Animal.prototype`, "true"},
		js{`Object.getPrototypeOf(Dog) === Animal`, "true"},
		js{`Object.getPrototypeOf(Animal.prototype) === Object.prototype`, "true"},
		js{`Object.getPrototypeOf(Animal) === Function.prototype`, "true"},
		js{`Dog.prototype === Animal.prototype`, "false"},
		// An interface with no constructor is not called, with new or without.
		js{`new Animal()`, "TypeError"},
		js{`Animal()`, "TypeError"},
		// One with no binding here has no interface object.
		js{`typeof Puppy`, "undefined"},
	)
}

func TestInterface_AttributesAndOperationsAreThePrototypes(t *testing.T) {
	ctx, _ := protoCtx(t)
	checkJS(t, ctx,
		js{`flags(Animal.prototype, "legs")`, "accessor enumerable configurable"},
		js{`typeof desc(Animal.prototype, "legs").get`, "function"},
		js{`desc(Animal.prototype, "legs").get.name`, "get legs"},
		js{`desc(Animal.prototype, "legs").get.length`, "0"},
		js{`desc(Animal.prototype, "legs").set.name`, "set legs"},
		js{`desc(Animal.prototype, "legs").set.length`, "1"},
		js{`flags(desc(Animal.prototype, "legs").get, "name")`, "data configurable"},
		js{`flags(desc(Animal.prototype, "legs").get, "length")`, "data configurable"},
		// A read only attribute has no setter.
		js{`flags(Animal.prototype, "name")`, "accessor enumerable configurable"},
		js{`desc(Animal.prototype, "name").set`, "undefined"},
		js{`rex.name = "x"; rex.name`, "Rex"},
		js{`(function () { "use strict"; rex.name = "x" })()`, "TypeError"},

		js{`flags(Animal.prototype, "speak")`, "data writable enumerable configurable"},
		js{`typeof Animal.prototype.speak`, "function"},
		js{`Animal.prototype.speak.name`, "speak"},
		js{`Animal.prototype.speak.length`, "1"},
		js{`Dog.prototype.fetch.length`, "0"},
		// One function object, the prototype's.
		js{`rex.speak === rex.speak`, "true"},
		js{`rex.speak === Animal.prototype.speak`, "true"},
		js{`rex.speak === cat.speak`, "true"},
		// A function, and no constructor.
		js{`new rex.speak("you")`, "TypeError"},
		js{`"prototype" in rex.speak`, "false"},
		js{`"prototype" in desc(Animal.prototype, "legs").get`, "false"},

		// What they do.
		js{`rex.legs`, "4"},
		js{`rex.legs = 3; rex.legs`, "3"},
		js{`rex.speak("you")`, "Rex to you"},
		js{`rex.trick`, "sit"},
		js{`rex.trick = "roll"; rex.trick`, "roll"},
		js{`rex.fetch()`, "Rex fetches"},
		js{`cat.fetch`, "undefined"},
		// A setter gives nothing, and takes undefined where it is given nothing.
		js{`desc(Animal.prototype, "legs").set.call(rex, 2)`, "undefined"},
		js{`desc(Animal.prototype, "legs").set.call(rex); rex.legs`, "0"},

		// The object has nothing of its own.
		js{`Object.keys(rex).length`, "0"},
		js{`Object.getOwnPropertyNames(rex).length`, "0"},
		js{`JSON.stringify(rex)`, "{}"},
		js{`rex.hasOwnProperty("legs")`, "false"},
		js{`"legs" in rex`, "true"},
		js{`var ks = []; for (var k in rex) ks.push(k); ks.join()`, "trick,fetch,name,legs,speak"},
		// And is a script's to add to.
		js{`rex.mine = 5; rex.mine + "," + Object.keys(rex)`, "5,mine"},
	)
}

func TestInterface_AMemberAsksWhatItsThisIs(t *testing.T) {
	ctx, z := protoCtx(t)
	checkJS(t, ctx,
		js{`Animal.prototype.legs`, "TypeError"},
		js{`Animal.prototype.speak("x")`, "TypeError"},
		js{`desc(Animal.prototype, "legs").get.call({})`, "TypeError"},
		js{`desc(Animal.prototype, "legs").set.call({}, 1)`, "TypeError"},
		js{`Animal.prototype.speak.call({}, "x")`, "TypeError"},
		js{`Animal.prototype.speak.call(null, "x")`, "TypeError"},
		js{`Animal.prototype.speak.call(undefined, "x")`, "TypeError"},
		js{`Animal.prototype.speak.call(5, "x")`, "TypeError"},
		js{`(0, rex.speak)("x")`, "TypeError"},
		// An object of another interface.
		js{`Animal.prototype.speak.call(pebble, "x")`, "TypeError"},
		js{`desc(Animal.prototype, "legs").get.call(pebble)`, "TypeError"},
		// One of the interface this one inherits from.
		js{`Dog.prototype.fetch.call(cat)`, "TypeError"},
		// And one that does not say what it is: it is the interface it was
		// wrapped as, an Animal, whatever its Go type can do.
		js{`Dog.prototype.fetch.call(stray)`, "TypeError"},
		js{`desc(Dog.prototype, "trick").get.call(stray)`, "TypeError"},
		js{`desc(Dog.prototype, "trick").set.call(stray, "x")`, "TypeError"},
		js{`desc(Dog.prototype, "trick").get.call(cat)`, "TypeError"},
		js{`desc(Dog.prototype, "trick").set.call(cat, "x")`, "TypeError"},
		// One that has the prototype and is no object of the engine's.
		js{`Object.create(Dog.prototype).fetch()`, "TypeError"},
		js{`Object.create(Dog.prototype).legs`, "TypeError"},
		js{`var o = {}; Object.setPrototypeOf(o, Animal.prototype); o.speak("x")`, "TypeError"},
		js{`new Proxy(rex, {}).legs`, "TypeError"},
	)
	if z.ran != 0 {
		t.Errorf("the code of a member ran %d times for a this that is no object of its interface", z.ran)
	}
	checkJS(t, ctx,
		// An object of an interface that inherits from the member's.
		js{`Animal.prototype.speak.call(rex, "x")`, "Rex to x"},
		js{`desc(Animal.prototype, "legs").get.call(rex)`, "4"},
		js{`Animal.prototype.speak.call(puppy, "x")`, "Pip to x"},
		// Whatever prototype a script has given it since.
		js{`Object.setPrototypeOf(cat, null); Animal.prototype.speak.call(cat, "x")`, "Tom to x"},
		js{`Object.setPrototypeOf(pebble, Animal.prototype); pebble.legs`, "TypeError"},
	)
}

func TestInterface_AnObjectIsWrappedAsItsInterface(t *testing.T) {
	ctx, _ := protoCtx(t)
	checkJS(t, ctx,
		js{`Object.getPrototypeOf(rex) === Dog.prototype`, "true"},
		js{`rex instanceof Dog`, "true"},
		js{`rex instanceof Animal`, "true"},
		js{`rex instanceof Rock`, "false"},
		js{`Object.getPrototypeOf(cat) === Animal.prototype`, "true"},
		js{`cat instanceof Dog`, "false"},
		// One that says nothing is the interface it is held as.
		js{`Object.getPrototypeOf(stray) === Animal.prototype`, "true"},
		js{`stray.legs`, "3"},
		// One of an interface with no binding here is the nearest that has one.
		js{`Object.getPrototypeOf(puppy) === Dog.prototype`, "true"},
		js{`puppy.fetch()`, "Pip fetches"},
		js{`typeof rex`, "object"},
		js{`Object.prototype.toString.call(rex) !== "[object Function]"`, "true"},
	)
	// The same engine object is the same wrapper, and a wrapper gives its
	// engine object back.
	impl := &beast{iface: "Dog", name: "Fido"}
	first, again := jsbinding.WrapAs[animal](ctx, impl), jsbinding.WrapAs[dog](ctx, impl)
	if !first.SameAs(again) {
		t.Error("one engine object has two wrappers")
	}
	if got := ctx.Unwrap(first); got != impl {
		t.Errorf("Unwrap of the wrapper gave %v, want the engine object", got)
	}
	if got := jsbinding.ToInterface[animal]("Animal")(ctx, first); got != animal(impl) {
		t.Errorf("ToInterface of the wrapper gave %v, want the engine object", got)
	}
	if !ctx.IsPlatformObject(first) {
		t.Error("the wrapper is no platform object")
	}
	// An object that says it is a Dog and is not one in Go is refused, as it
	// is by a binding.
	ctx.VM().Set("wrapLiar", func() goja.Value { return ctx.WrapAny(&saysDog{}) })
	checkJS(t, ctx, js{`wrapLiar()`, "TypeError"})
}

func TestInterface_Constructor(t *testing.T) {
	ctx, z := protoCtx(t)
	checkJS(t, ctx,
		js{`var d = new Dog("Rex2"); d instanceof Dog && d instanceof Animal`, "true"},
		js{`new Dog("Rex2").name`, "Rex2"},
		js{`new Dog("Rex2").fetch()`, "Rex2 fetches"},
		js{`Object.getPrototypeOf(new Dog("a")) === Dog.prototype`, "true"},
		js{`new Dog("a") === new Dog("a")`, "false"},
		js{`Object.keys(new Dog("a")).length`, "0"},
		// Without new it is not called.
		js{`Dog("a")`, "TypeError"},
		// A class of a script's that extends it makes objects of its own
		// prototype, which are objects of the interface.
		js{`class Sub extends Dog { extra() { return this.name + "!" } }; globalThis.Sub = Sub; var s = new Sub("S"); s instanceof Sub && s instanceof Dog`, "true"},
		js{`Object.getPrototypeOf(new Sub("S")) === Sub.prototype`, "true"},
		js{`new Sub("S").extra()`, "S!"},
		js{`new Sub("S").fetch()`, "S fetches"},
		// The prototype is new.target's, whatever that is.
		js{`var o = Reflect.construct(Dog, ["R"], Rock); (o instanceof Rock) + "," + (o instanceof Dog) + "," + Dog.prototype.fetch.call(o)`, "true,false,R fetches"},
		// And the interface's own where new.target has none that is an object.
		js{`function F() {}; F.prototype = 5; Object.getPrototypeOf(Reflect.construct(Dog, ["x"], F)) === Dog.prototype`, "true"},
		// An engine object the constructor gives a second time is the wrapper
		// it has.
		js{`new Moon() === new Moon()`, "true"},
		js{`new Moon().weight`, "7"},
		js{`new Moon() instanceof Rock`, "true"},
		js{`Object.getPrototypeOf(new Moon()) === Moon.prototype`, "true"},
		// A constructor that makes no object has made nothing.
		js{`new Void()`, "TypeError"},
		js{`new Void(true)`, "TypeError"},
		// It is called once for each new, with the arguments.
		js{`new Dog().name`, "undefined"},
		js{`new Dog("a", "b").name`, "a"},
		// new.target's prototype is read once, and not at all where there is
		// no constructor.
		js{`var reads = 0; function counting(of) { return new Proxy(of, { get: function (t, k, r) { if (k === "prototype") reads++; return Reflect.get(t, k, r) } }) }
			Reflect.construct(Dog, ["x"], counting(Dog)); reads`, "1"},
		js{`reads = 0; try { Reflect.construct(Animal, [], counting(Animal)) } catch (e) { reads + " " + e.name }`, "0 TypeError"},
		// What is thrown names nothing of the runtime's.
		js{`try { new Animal() } catch (e) { /jsbinding|called/.test(e.stack) }`, "false"},
		js{`try { new Void() } catch (e) { /jsbinding|called/.test(e.stack) }`, "false"},
	)
	made, err := ctx.VM().RunString(`new Dog("Made")`)
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := ctx.Unwrap(made).(*beast); !ok || b.name != "Made" {
		t.Errorf("Unwrap of a constructed object gave %v, want the engine object the constructor made", ctx.Unwrap(made))
	}
	if got := ctx.Unwrap(evalJS(t, ctx, `new Moon()`)); got != z.moon {
		t.Errorf("Unwrap of the moon gave %v", got)
	}
}

func TestInterface_InstancesWithAHandler(t *testing.T) {
	ctx, _ := protoCtx(t)
	checkJS(t, ctx,
		// What the handler answers is the object's own.
		js{`wolves[0] + wolves[1]`, "ab"},
		js{`wolves[2]`, "undefined"},
		js{`Object.keys(wolves).join()`, "0,1"},
		js{`wolves.hasOwnProperty(0)`, "true"},
		// Everything else is the prototype's, and takes the object as its this.
		js{`Object.getPrototypeOf(wolves) === Pack.prototype`, "true"},
		js{`wolves instanceof Pack`, "true"},
		js{`wolves.length`, "2"},
		js{`wolves.hasOwnProperty("length")`, "false"},
		js{`wolves.howl()`, "howl"},
		js{`wolves.howl === Pack.prototype.howl`, "true"},
		js{`wolves.volume = 3; wolves.volume`, "3"},
		js{`Pack.prototype.length`, "TypeError"},
		js{`Pack.prototype.howl.call(rex)`, "TypeError"},
		js{`Animal.prototype.speak.call(wolves, "x")`, "TypeError"},
		// An interface with an indexed getter is iterated as an Array is.
		js{`Pack.prototype[Symbol.iterator] === Array.prototype.values`, "true"},
		js{`flags(Pack.prototype, Symbol.iterator)`, "data writable configurable"},
		js{`[...wolves].join()`, "a,b"},
		js{`Animal.prototype[Symbol.iterator]`, "undefined"},
		// An interface that inherits from it has objects that answer the same
		// way, and the iterator from the one prototype that has it.
		js{`litter[0] + litter[1] + litter[2]`, "pqr"},
		js{`Object.getPrototypeOf(litter) === Litter.prototype`, "true"},
		js{`litter instanceof Pack`, "true"},
		js{`litter.length`, "3"},
		js{`Litter.prototype.hasOwnProperty(Symbol.iterator)`, "false"},
		js{`[...litter].join()`, "p,q,r"},
		// One whose engine object is no Pack in Go is refused.
		js{`wrapNoLitter()`, "TypeError"},
	)
	impl := &wolves{names: []string{"x"}}
	first, again := jsbinding.WrapAs[pack](ctx, impl), ctx.WrapAny(impl)
	if !first.SameAs(again) {
		t.Error("one engine object has two wrappers")
	}
	if got := ctx.Unwrap(first); got != impl {
		t.Errorf("Unwrap of the wrapper gave %v, want the engine object", got)
	}
}

// Each context has objects of its own for a list they share.
func TestInterface_EachContextHasItsOwn(t *testing.T) {
	z := newZoo()
	var protos [2]goja.Value
	for i := range protos {
		ctx := newCtx()
		ctx.Expose(z.list)
		ctx.VM().Set("rex", jsbinding.WrapAs[animal](ctx, rexImpl))
		checkJS(t, ctx, js{`rex instanceof Dog && rex.fetch()`, "Rex fetches"})
		protos[i] = evalJS(t, ctx, `Dog.prototype`)
	}
	if protos[0].SameAs(protos[1]) {
		t.Error("two contexts have one prototype object for Dog")
	}
}

// An entry with no Define is what it was: its wrapper is made by New, and the
// context makes nothing for it.
func TestInterface_AnEntryWithNoDefineIsAsItWas(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Old", Type: reflect.TypeFor[rock](), New: func(c *jsbinding.Ctx, impl any) goja.Value {
		return c.VM().NewDynamicObject(fakeDyn{})
	}}})
	ctx.VM().Set("old", jsbinding.WrapAs[rock](ctx, &pebbleOfNoName{}))
	checkJS(t, ctx,
		js{`typeof Old`, "undefined"},
		js{`Object.getPrototypeOf(old) === Object.prototype`, "true"},
	)
}

// A member's name is the property's whatever it is: one that is no Go
// identifier, and one an object has from Object.prototype.
func TestInterface_AMemberOfAnyName(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Odd", Type: reflect.TypeFor[rock](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		for n, name := range []string{"a-b", "toString", "__proto__", "0"} {
			jsbinding.Operation(i, name, n, func(r rock, call goja.FunctionCall) goja.Value { return c.VM().ToValue(name) })
		}
	}}})
	ctx.VM().Set("odd", jsbinding.WrapAs[rock](ctx, &pebbleOfNoName{}))
	for n, name := range []string{"a-b", "toString", "__proto__", "0"} {
		q := strconv.Quote(name)
		checkJS(t, ctx,
			js{`Object.getOwnPropertyDescriptor(Odd.prototype, ` + q + `).value.call(odd)`, name},
			js{`Object.getOwnPropertyDescriptor(Odd.prototype, ` + q + `).value.name`, name},
			js{`Object.getOwnPropertyDescriptor(Odd.prototype, ` + q + `).value.length`, strconv.Itoa(n)},
		)
	}
	checkJS(t, ctx, js{`Object.getPrototypeOf(Odd.prototype) === Object.prototype`, "true"})
}

// What a context makes of lists that are not as a generated one is: a second
// list, an interface that inherits from itself or round a circle, a parent
// that has a binding of the old kind, and a parent that comes too late.
func TestInterface_Lists(t *testing.T) {
	ctx := newCtx()
	defines := 0
	empty := func(*jsbinding.Ctx, *jsbinding.Interface) { defines++ }
	old := func(c *jsbinding.Ctx, impl any) goja.Value { return c.VM().NewDynamicObject(fakeDyn{}) }
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Self", Parent: "Self", Define: empty},
		{Name: "A", Parent: "C", Define: empty},
		{Name: "B", Parent: "A", Define: empty},
		{Name: "C", Parent: "B", Define: empty},
		{Name: "Top", Define: empty},
		{Name: "Old", Parent: "Top", New: old},
		{Name: "UnderOld", Parent: "Old", Define: empty},
		{Name: "Early", Parent: "Late", Define: empty},
	})
	first := evalJS(t, ctx, `Top`)
	if defines != 7 {
		t.Errorf("Define ran %d times for 7 interfaces", defines)
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Top", Define: empty},
		{Name: "Late", Define: empty},
		{Name: "UnderTop", Parent: "Top", Define: empty},
	})
	if defines != 9 {
		t.Errorf("Define ran %d times in all, want 9: Top was made already", defines)
	}
	if !first.SameAs(evalJS(t, ctx, `Top`)) {
		t.Error("an interface an earlier list had was made again")
	}
	checkJS(t, ctx,
		// One that inherits from itself inherits from nothing.
		js{`Object.getPrototypeOf(Self.prototype) === Object.prototype`, "true"},
		// A circle (A from C, C from B, B from A) is cut where it comes back
		// to the interface that was being made, the first of the list: the
		// one that would inherit from that one inherits from nothing.
		js{`[A, B, C].map(function (I) { return Object.getPrototypeOf(I.prototype) === Object.prototype }).join()`, "false,true,false"},
		js{`Object.getPrototypeOf(A.prototype) === C.prototype && Object.getPrototypeOf(C.prototype) === B.prototype`, "true"},
		// A parent with a binding of the old kind is passed over.
		js{`typeof Old`, "undefined"},
		js{`Object.getPrototypeOf(UnderOld.prototype) === Top.prototype`, "true"},
		// An interface of a later list inherits from one of an earlier, and
		// not the other way.
		js{`Object.getPrototypeOf(UnderTop.prototype) === Top.prototype`, "true"},
		js{`Object.getPrototypeOf(Early.prototype) === Object.prototype`, "true"},
	)
}

// A list is exposed before any script runs: a global a script declared is not
// defined again, and Expose panics.
func TestInterface_AGlobalAScriptDeclared(t *testing.T) {
	ctx := newCtx()
	evalJS(t, ctx, `var Taken = 1`)
	defer func() {
		if recover() == nil {
			t.Error("Expose made an interface whose name a script had declared, and did not panic")
		}
	}()
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Taken", Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}}})
}

// An interface knows the names of the members it was given and of those it
// inherits: what a dynamic object of it asks before it answers for a name of
// its own, which a member hides.
func TestInterface_HasMember(t *testing.T) {
	ctx := newCtx()
	made := map[string]*jsbinding.Interface{}
	get := func(any) goja.Value { return goja.Undefined() }
	call := func(any, goja.FunctionCall) goja.Value { return goja.Undefined() }
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Kid", Parent: "Base", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			made["Kid"] = i
			jsbinding.Attribute(i, "own", get, nil)
			jsbinding.Operation(i, "does", 0, call)
		}},
		{Name: "Base", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			made["Base"] = i
			jsbinding.Attribute(i, "inherited", get, func(any, goja.Value) {})
			jsbinding.Operation(i, "runs", 0, call)
		}},
		{Name: "Apart", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			made["Apart"] = i
			jsbinding.Attribute(i, "apart", get, nil)
		}},
	})
	for _, row := range []struct {
		of, name string
		want     bool
	}{
		{"Kid", "own", true}, {"Kid", "does", true}, {"Kid", "inherited", true}, {"Kid", "runs", true},
		{"Kid", "apart", false}, {"Kid", "", false}, {"Kid", "Own", false},
		// What every object has is no member of the interface.
		{"Kid", "constructor", false}, {"Kid", "toString", false},
		{"Base", "inherited", true}, {"Base", "runs", true}, {"Base", "own", false}, {"Base", "does", false},
		{"Apart", "apart", true}, {"Apart", "own", false},
	} {
		if got := made[row.of].HasMember(row.name); got != row.want {
			t.Errorf("%s has a member %q: %v, want %v", row.of, row.name, got, row.want)
		}
	}
}
