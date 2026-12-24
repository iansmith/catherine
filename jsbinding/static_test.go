package jsbinding_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-177: what an interface has besides its regular members. A constant is
// a property of the interface object and of the prototype; a static member is
// the interface object's, and does not look at its this value; the prototype
// says what the interface is called (Symbol.toStringTag); and a callback
// interface that declares constants has an object that holds them.

// The engine's side: a Shape, and a Circle, which is one.
type (
	shape  interface{ Sides() int32 }
	circle interface {
		shape
		Radius() int32
	}
	// rows is a Table, whose objects have indexed properties.
	rows interface {
		Length() uint32
		At(uint32) string
	}
)

type round struct{ radius int32 }

func (*round) InterfaceName() string { return "Circle" }
func (*round) Sides() int32          { return 0 }
func (r *round) Radius() int32       { return r.radius }

type grid struct{ cells []string }

func (g *grid) Length() uint32     { return uint32(len(g.cells)) }
func (g *grid) At(i uint32) string { return g.cells[i] }

type gridIndices struct {
	vm *goja.Runtime
	g  rows
}

func (d gridIndices) Get(key string) goja.Value {
	if i, ok := jsbinding.AsArrayIndex(key); ok && i < d.g.Length() {
		return d.vm.ToValue(d.g.At(i))
	}
	return nil
}
func (d gridIndices) Set(string, goja.Value) bool { return false }
func (d gridIndices) Has(key string) bool         { return d.Get(key) != nil }
func (d gridIndices) Delete(key string) bool      { return !d.Has(key) }
func (d gridIndices) Keys() []string              { return jsbinding.IndexKeys(d.g.Length()) }

// studio is an engine that has the static members of Shape: an operation
// that says what it was called with, and an attribute.
type studio struct {
	fakeEnv
	unit  string
	calls []string
}

func (s *studio) CallStatic(iface, name string, overload int, args []any) any {
	s.calls = append(s.calls, fmt.Sprintf("%s.%s#%d%v", iface, name, overload, args))
	if name == "nothing" {
		return nil
	}
	return fmt.Sprintf("%s of %v", name, args)
}

func (s *studio) GetStatic(iface, name string) any { return s.unit }

func (s *studio) SetStatic(iface, name string, value any) {
	s.calls = append(s.calls, fmt.Sprintf("%s.%s=%v", iface, name, value))
	s.unit = value.(string)
}

// shapes is the list a generated package would have: Circle before the Shape
// it inherits from; Table, with indexed properties; and Filter, a callback
// interface that declares constants.
func shapes() []jsbinding.ExposedBinding {
	return []jsbinding.ExposedBinding{
		{Name: "Circle", Parent: "Shape", Type: reflect.TypeFor[circle](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constant("ROUND", c.VM().ToValue(true))
			jsbinding.Attribute(i, "radius", func(o circle) goja.Value { return c.VM().ToValue(o.Radius()) }, nil)
		}},
		{Name: "Shape", Type: reflect.TypeFor[shape](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constant("FLAT", c.VM().ToValue(uint16(2)))
			i.Constant("SOLID", c.VM().ToValue(uint16(3)))
			jsbinding.Attribute(i, "sides", func(o shape) goja.Value { return c.VM().ToValue(o.Sides()) }, nil)
			i.StaticOperation("named", 1, func(call goja.FunctionCall) goja.Value {
				return c.VM().ToValue(jsbinding.StaticResult[string](c, c.CallStatic("Shape", "named", 0, []any{call.Argument(0).String()}), "Shape.named"))
			})
			i.StaticAttribute("unit",
				func() goja.Value {
					return c.VM().ToValue(jsbinding.StaticResult[string](c, c.GetStatic("Shape", "unit"), "Shape.unit"))
				},
				func(v goja.Value) { c.SetStatic("Shape", "unit", v.String()) })
			i.StaticAttribute("count", func() goja.Value { return c.VM().ToValue(7) }, nil)
		}},
		{Name: "Table", Indexed: true, Type: reflect.TypeFor[rows](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Instances(i, func(g rows, _ *jsbinding.OwnProperties) goja.DynamicObject { return gridIndices{c.VM(), g} })
		}},
		{Name: "Filter", Callback: true, Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constant("ACCEPT", c.VM().ToValue(uint16(1)))
			i.Constant("SHOW_ALL", c.VM().ToValue(uint32(0xFFFFFFFF)))
		}},
	}
}

// shapeCtx is a context told of shapes, whose engine is env, with ring (a
// Circle) and table (a Table) in its runtime, and flags(o, k), which
// describes a property.
func shapeCtx(t testing.TB, env jsbinding.Env) *jsbinding.Ctx {
	t.Helper()
	ctx := jsbinding.NewCtx(goja.New(), env)
	ctx.Expose(shapes())
	vm := ctx.VM()
	for name, v := range map[string]goja.Value{
		"ring":  jsbinding.WrapAs[shape](ctx, &round{radius: 3}),
		"table": jsbinding.WrapAs[rows](ctx, &grid{cells: []string{"a", "b"}}),
	} {
		if err := vm.Set(name, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := vm.RunString(`function flags(o, k) {
		var d = Object.getOwnPropertyDescriptor(o, k)
		if (!d) return "none"
		return ("value" in d ? "data" : "accessor") + (d.writable ? " writable" : "") +
			(d.enumerable ? " enumerable" : "") + (d.configurable ? " configurable" : "")
	}
	function desc(o, k) { return Object.getOwnPropertyDescriptor(o, k) }`); err != nil {
		t.Fatal(err)
	}
	return ctx
}

// A constant is a property of the interface object and of the prototype,
// which a script can list and can neither write nor define again.
func TestInterface_Constant(t *testing.T) {
	ctx := shapeCtx(t, fakeEnv{})
	checkJS(t, ctx,
		js{`Shape.FLAT`, "2"},
		js{`Shape.prototype.FLAT`, "2"},
		js{`ring.FLAT`, "2"},
		js{`typeof Shape.FLAT`, "number"},
		js{`flags(Shape, "FLAT")`, "data enumerable"},
		js{`flags(Shape.prototype, "FLAT")`, "data enumerable"},
		// One the interface inherits is its parent's objects'.
		js{`Circle.FLAT`, "2"},
		js{`Circle.prototype.SOLID`, "3"},
		js{`flags(Circle, "FLAT")`, "none"},
		js{`flags(Circle.prototype, "FLAT")`, "none"},
		js{`Circle.ROUND`, "true"},
		js{`ring.ROUND`, "true"},
		js{`flags(Circle.prototype, "ROUND")`, "data enumerable"},
		js{`Shape.ROUND`, "undefined"},
		// It is not written, nor deleted.
		js{`Shape.FLAT = 9; Shape.FLAT`, "2"},
		js{`(function () { "use strict"; Shape.FLAT = 9 })()`, "TypeError"},
		js{`ring.FLAT = 9; ring.FLAT`, "2"},
		js{`delete Shape.FLAT`, "false"},
		js{`delete Shape.prototype.FLAT`, "false"},
		js{`Object.defineProperty(Shape, "FLAT", {value: 9})`, "TypeError"},
		// It is listed, in the order the interface has them, and is no
		// property of an object of the interface.
		js{`Object.keys(Shape).join()`, "FLAT,SOLID,named,unit,count"},
		js{`Object.keys(Shape.prototype).join()`, "FLAT,SOLID,sides"},
		js{`Object.keys(ring).length`, "0"},
	)
}

// A constant is a property of the prototype, as an attribute is, which is
// what hides a named property of an object that inherits from it
// (OwnProperties.Inherited; the hiding is asserted end to end, by codegen's
// CATH-178 test). A static member is the interface object's.
func TestInterface_AConstantIsThePrototypes(t *testing.T) {
	ctx := newCtx()
	ctx.Expose(shapes())
	for name, want := range map[string]bool{"FLAT": true, "ROUND": true, "sides": true, "named": false, "unit": false, "ABSENT": false} {
		if got := evalJS(t, ctx, fmt.Sprintf("%q in Circle.prototype", name)).ToBoolean(); got != want {
			t.Errorf("a prototype of a Circle has %s = %v, want %v", name, got, want)
		}
	}
	if evalJS(t, ctx, `"ROUND" in Shape.prototype`).ToBoolean() {
		t.Error("no prototype of a Shape has ROUND: it is Circle's")
	}
}

// A constant hides an attribute of its name that the interface inherits: an
// assignment finds the constant first, which nothing writes, and the parent's
// setter is not called (CATH-92).
func TestInterface_AConstantStopsAnAssignment(t *testing.T) {
	set := 0
	ctx := jsbinding.NewCtx(goja.New(), fakeEnv{})
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Circle", Parent: "Shape", Type: reflect.TypeFor[circle](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constant("sides", c.VM().ToValue(9))
		}},
		{Name: "Shape", Type: reflect.TypeFor[shape](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "sides",
				func(o shape) goja.Value { return c.VM().ToValue(o.Sides()) },
				func(shape, goja.Value) { set++ })
		}},
	})
	if err := ctx.VM().Set("ring", jsbinding.WrapAs[shape](ctx, &round{})); err != nil {
		t.Fatal(err)
	}
	checkJS(t, ctx,
		js{`ring.sides = 4; ring.sides`, "9"},
		js{`(function () { "use strict"; ring.sides = 4 })()`, "TypeError"},
		js{`Object.keys(ring).join()`, ""},
		// The attribute is still the parent's, for an object that is no Circle.
		js{`typeof Object.getOwnPropertyDescriptor(Shape.prototype, "sides").set`, "function"},
	)
	if set != 0 {
		t.Errorf("the parent's setter was called %d times, want 0", set)
	}
}

// The prototype says what the interface is called, and so does each object
// of the interface, one with indexed properties included.
func TestInterface_ToStringTag(t *testing.T) {
	ctx := shapeCtx(t, fakeEnv{})
	checkJS(t, ctx,
		js{`Object.prototype.toString.call(ring)`, "[object Circle]"},
		js{`Object.prototype.toString.call(Circle.prototype)`, "[object Circle]"},
		js{`Object.prototype.toString.call(Shape.prototype)`, "[object Shape]"},
		js{`Shape.prototype[Symbol.toStringTag]`, "Shape"},
		js{`flags(Shape.prototype, Symbol.toStringTag)`, "data configurable"},
		js{`flags(Circle.prototype, Symbol.toStringTag)`, "data configurable"},
		js{`String(ring)`, "[object Circle]"},
		js{`ring.hasOwnProperty(Symbol.toStringTag)`, "false"},
		// An object that answers for its indices.
		js{`Object.prototype.toString.call(table)`, "[object Table]"},
		js{`table[1]`, "b"},
		// The interface object is a function, as it was.
		js{`Object.prototype.toString.call(Shape)`, "[object Function]"},
		// A callback interface has no prototype to say it.
		js{`Object.prototype.toString.call(Filter)`, "[object Function]"},
	)
}

// A static member is the interface object's: an operation is a function and
// an attribute an accessor, neither looks at its this value, and neither is
// the prototype's.
func TestInterface_StaticMembers(t *testing.T) {
	env := &studio{unit: "px"}
	ctx := shapeCtx(t, env)
	checkJS(t, ctx,
		js{`Shape.named("box")`, "named of [box]"},
		js{`typeof Shape.named`, "function"},
		js{`Shape.named.name`, "named"},
		js{`Shape.named.length`, "1"},
		js{`flags(Shape, "named")`, "data writable enumerable configurable"},
		// Whatever its this value is.
		js{`Shape.named.call(null, "a")`, "named of [a]"},
		js{`var named = Shape.named; named("b")`, "named of [b]"},
		js{`Shape.named.call(ring, "c")`, "named of [c]"},
		js{`new Shape.named("d")`, "TypeError"},

		js{`Shape.unit`, "px"},
		js{`flags(Shape, "unit")`, "accessor enumerable configurable"},
		js{`desc(Shape, "unit").get.name`, "get unit"},
		js{`desc(Shape, "unit").get.length`, "0"},
		js{`desc(Shape, "unit").set.name`, "set unit"},
		js{`desc(Shape, "unit").set.length`, "1"},
		js{`Shape.unit = "em"; Shape.unit`, "em"},
		js{`desc(Shape, "unit").get.call(undefined)`, "em"},
		js{`desc(Shape, "unit").set.call({}, "pt"); Shape.unit`, "pt"},
		// A read only one has no setter.
		js{`Shape.count`, "7"},
		js{`typeof desc(Shape, "count").set`, "undefined"},
		js{`Shape.count = 1; Shape.count`, "7"},
		js{`(function () { "use strict"; Shape.count = 1 })()`, "TypeError"},

		// Not the prototype's, and so not an object's.
		js{`flags(Shape.prototype, "named")`, "none"},
		js{`typeof ring.named`, "undefined"},
		js{`typeof ring.unit`, "undefined"},
		// The interface object of one that inherits has them by its own
		// prototype, which is the interface object it inherits from.
		js{`Circle.named("e")`, "named of [e]"},
		js{`flags(Circle, "named")`, "none"},
		js{`Circle.unit`, "pt"},
	)
	want := []string{
		"Shape.named#0[box]", "Shape.named#0[a]", "Shape.named#0[b]", "Shape.named#0[c]",
		"Shape.unit=em", "Shape.unit=pt", "Shape.named#0[e]",
	}
	if !reflect.DeepEqual(env.calls, want) {
		t.Errorf("the engine was asked\n\t%v\nwant\n\t%v", env.calls, want)
	}
}

// The engine has the static members where it is a StaticEnv. Where it is
// not, a static member is a TypeError that names it.
func TestStaticEnv(t *testing.T) {
	env := &studio{unit: "px"}
	ctx := jsbinding.NewCtx(goja.New(), env)
	if got := ctx.CallStatic("Shape", "named", 2, []any{"x", int32(1)}); got != "named of [x 1]" {
		t.Errorf("CallStatic = %v, want what the engine returned", got)
	}
	if got := ctx.GetStatic("Shape", "unit"); got != "px" {
		t.Errorf("GetStatic = %v, want px", got)
	}
	ctx.SetStatic("Shape", "unit", "em")
	if want := []string{"Shape.named#2[x 1]", "Shape.unit=em"}; !reflect.DeepEqual(env.calls, want) {
		t.Errorf("the engine was asked %v, want %v", env.calls, want)
	}

	none := newCtx()
	for what, use := range map[string]func(){
		"Shape.named": func() { none.CallStatic("Shape", "named", 0, nil) },
		"Shape.unit":  func() { none.GetStatic("Shape", "unit") },
		"Shape.size":  func() { none.SetStatic("Shape", "size", 1) },
	} {
		if refused := refusal(use); !strings.Contains(refused, "TypeError") || !strings.Contains(refused, what) {
			t.Errorf("%s, of an engine with no static members: %q, want a TypeError that names it", what, refused)
		}
	}
	// From a script it is an exception.
	plain := shapeCtx(t, fakeEnv{})
	checkJS(t, plain,
		js{`Shape.named("a")`, "TypeError"},
		js{`Shape.unit`, "TypeError"},
		js{`Shape.unit = "x"`, "TypeError"},
		// One that asks nothing of the engine is as it was.
		js{`Shape.count`, "7"},
	)
}

// What the engine returns for a static member is a value of the Go type the
// member has: nil is that type's zero value, and anything else is a TypeError
// that names the member.
func TestStaticResult(t *testing.T) {
	ctx := newCtx()
	if got := jsbinding.StaticResult[string](ctx, "s", "A.b"); got != "s" {
		t.Errorf("a string = %q", got)
	}
	if got := jsbinding.StaticResult[int32](ctx, int32(4), "A.b"); got != 4 {
		t.Errorf("an int32 = %d", got)
	}
	if got := jsbinding.StaticResult[string](ctx, nil, "A.b"); got != "" {
		t.Errorf("nil as a string = %q, want the zero value", got)
	}
	if got := jsbinding.StaticResult[shape](ctx, nil, "A.b"); got != nil {
		t.Errorf("nil as an interface = %v, want nil", got)
	}
	r := &round{}
	if got := jsbinding.StaticResult[shape](ctx, r, "A.b"); got != shape(r) {
		t.Errorf("an object of the interface = %v", got)
	}
	if got := jsbinding.StaticResult[any](ctx, 5, "A.b"); got != 5 {
		t.Errorf("anything, held as any = %v", got)
	}
	if got := jsbinding.StaticResult[*string](ctx, nil, "A.b"); got != nil {
		t.Errorf("nil as a pointer = %v, want nil", got)
	}
	refused := refusal(func() { jsbinding.StaticResult[string](ctx, 5, "Shape.named") })
	for _, want := range []string{"TypeError", "Shape.named", "int", "string"} {
		if !strings.Contains(refused, want) {
			t.Errorf("a value of another type: %q, want a TypeError with %q", refused, want)
		}
	}
	if refused := refusal(func() { jsbinding.StaticResult[shape](ctx, "no shape", "Shape.make") }); !strings.Contains(refused, "TypeError") {
		t.Errorf("a value that is not of the interface: %q, want a TypeError", refused)
	}
}

// A callback interface that declares constants has an interface object that
// holds them: a function that is not called, with no prototype. Nothing is an
// object of it.
func TestInterface_CallbackInterfaceObject(t *testing.T) {
	ctx := shapeCtx(t, fakeEnv{})
	checkJS(t, ctx,
		js{`typeof Filter`, "function"},
		js{`Filter.ACCEPT`, "1"},
		js{`Filter.SHOW_ALL`, "4294967295"},
		js{`flags(Filter, "ACCEPT")`, "data enumerable"},
		js{`Object.keys(Filter).join()`, "ACCEPT,SHOW_ALL"},
		js{`Filter.name`, "Filter"},
		js{`Filter.length`, "0"},
		js{`flags(Filter, "name")`, "data configurable"},
		js{`flags(Filter, "length")`, "data configurable"},
		js{`flags(globalThis, "Filter")`, "data writable configurable"},
		js{`Filter()`, "TypeError"},
		js{`new Filter()`, "TypeError"},
		js{`"prototype" in Filter`, "false"},
		js{`Object.getPrototypeOf(Filter) === Function.prototype`, "true"},
		js{`Filter.ACCEPT = 5; Filter.ACCEPT`, "1"},
		// A script's object is one by having the operation, not by this.
		js{`({}) instanceof Filter`, "TypeError"},
	)
	// An engine object that says it is one is not wrapped as one.
	refused := refusal(func() { ctx.WrapAny(&saysFilter{}) })
	if !strings.Contains(refused, `no binding for interface "Filter"`) {
		t.Errorf("an object that says it is of a callback interface: %q, want it refused by name", refused)
	}
	// And nothing inherits from one.
	late := jsbinding.NewCtx(goja.New(), fakeEnv{})
	late.Expose(append(shapes(), jsbinding.ExposedBinding{Name: "Sieve", Parent: "Filter", Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}}))
	checkJS(t, late,
		js{`Object.getPrototypeOf(Sieve) === Function.prototype`, "true"},
		js{`Object.getPrototypeOf(Sieve.prototype) === Object.prototype`, "true"},
	)
}

type saysFilter struct{ n int }

func (*saysFilter) InterfaceName() string { return "Filter" }

// A static member may be called name or length. It is then the interface
// object's property of that name, as Web IDL has the static members defined
// after the object's own name and length, whether the interface is given its
// constructor before the member or after.
func TestInterface_AStaticMemberNamedNameOrLength(t *testing.T) {
	for _, order := range []string{"the constructor last", "the constructor first"} {
		ctx := jsbinding.NewCtx(goja.New(), fakeEnv{})
		ctx.Expose([]jsbinding.ExposedBinding{{Name: "Shape", Type: reflect.TypeFor[shape](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			construct := func() { i.Constructor(2, func(goja.FunctionCall) any { return &round{} }) }
			if order == "the constructor first" {
				construct()
			}
			i.StaticAttribute("name", func() goja.Value { return c.VM().ToValue("a static name") }, nil)
			i.StaticOperation("length", 0, func(goja.FunctionCall) goja.Value { return c.VM().ToValue("a static length") })
			if order == "the constructor last" {
				construct()
			}
		}}})
		t.Log(order)
		checkJS(t, ctx,
			js{`Shape.name`, "a static name"},
			js{`typeof Object.getOwnPropertyDescriptor(Shape, "name").get`, "function"},
			js{`Shape.length()`, "a static length"},
			js{`new Shape(1, 2) instanceof Shape`, "true"},
		)
	}
	// And the other way about: an attribute called length, an operation called
	// name.
	ctx := jsbinding.NewCtx(goja.New(), fakeEnv{})
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Shape", Type: reflect.TypeFor[shape](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		i.StaticAttribute("length", func() goja.Value { return c.VM().ToValue("a static length") }, nil)
		i.StaticOperation("name", 0, func(goja.FunctionCall) goja.Value { return c.VM().ToValue("a static name") })
		i.Constructor(2, func(goja.FunctionCall) any { return &round{} })
	}}})
	checkJS(t, ctx,
		js{`Shape.length`, "a static length"},
		js{`typeof Object.getOwnPropertyDescriptor(Shape, "length").get`, "function"},
		js{`Shape.name()`, "a static name"},
	)
	// An interface with neither says its own name, and what its constructor
	// takes.
	ctx = jsbinding.NewCtx(goja.New(), fakeEnv{})
	ctx.Expose([]jsbinding.ExposedBinding{{Name: "Shape", Type: reflect.TypeFor[shape](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		i.StaticOperation("other", 0, func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		i.Constructor(2, func(goja.FunctionCall) any { return &round{} })
	}}})
	checkJS(t, ctx, js{`[Shape.name, Shape.length].join()`, "Shape,2"})
}
