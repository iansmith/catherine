package jsbinding_test

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-152: an argument whose type is an interface takes a platform object
// that implements the interface, and nothing else. It was whatever goja made
// of the value for the Go interface: nil for anything that did not satisfy it,
// and an object of any interface whose Go type did.

// zooCtx is a context that knows Animal, Dog : Animal and Rock, with these in
// its runtime: animal, dog and rock, each an object that says which it is and
// can do what any of them does; liar, which says it is a Dog and has no legs;
// and stray, which has legs, says nothing and is held as nothing: no entry of
// the list wraps it, and it is goja's object of the Go value.
func zooCtx() *jsbinding.Ctx {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{entry("Animal", "", nil), {Name: "Dog", Parent: "Animal"}, entry("Rock", "", nil)})
	for name, impl := range map[string]any{
		"animal": &both{iface: "Animal"},
		"dog":    &both{iface: "Dog"},
		"rock":   &both{iface: "Rock"},
		"liar":   &saysDog{},
		"stray":  &legged{},
	} {
		ctx.VM().Set(name, ctx.WrapAny(impl))
	}
	return ctx
}

// saysDog says it is a Dog and is not one in Go.
type saysDog struct{ heavy }

func (*saysDog) InterfaceName() string { return "Dog" }

// whichAnimal is what convert makes of a value, as the interface the object
// says it is, "stray" for one that says nothing, or "nil".
func whichAnimal(convert func(*jsbinding.Ctx, goja.Value) hasLegs) func(*jsbinding.Ctx, goja.Value) string {
	return func(c *jsbinding.Ctx, v goja.Value) string {
		switch a := convert(c, v).(type) {
		case nil:
			return "nil"
		case *both:
			return a.iface
		case *legged:
			return "stray"
		default:
			return fmt.Sprintf("%T", a)
		}
	}
}

func TestToInterface(t *testing.T) {
	checkConversionIn(t, zooCtx(), "an Animal", whichAnimal(jsbinding.ToInterface[hasLegs]("Animal")),
		row{"animal", `"Animal"`},
		// An object of an interface that inherits from it is one.
		row{"dog", `"Dog"`},
		// An object of another interface is not, whatever its Go type can do.
		row{"rock", "TypeError"},
		row{"({})", "TypeError"},
		row{"[]", "TypeError"},
		row{"(function () {})", "TypeError"},
		row{"5", "TypeError"},
		row{"'animal'", "TypeError"},
		row{"true", "TypeError"},
		row{"Symbol()", "TypeError"},
		// The type is not nullable.
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
		// An object that says it is one and is not, in Go, is refused too.
		row{"liar", "TypeError"},
		// One that no entry of the list wrapped is no platform object,
		// whatever its Go type does.
		row{"stray", "TypeError"},
	)
	checkConversionIn(t, zooCtx(), "a Dog", whichAnimal(jsbinding.ToInterface[hasLegs]("Dog")),
		row{"dog", `"Dog"`},
		// An object of the interface it inherits from is not one.
		row{"animal", "TypeError"},
	)
}

func TestToInterface_Nullable(t *testing.T) {
	checkConversionIn(t, zooCtx(), "an Animal or null", whichAnimal(jsbinding.Nilable(jsbinding.ToInterface[hasLegs]("Animal"))),
		row{"null", `"nil"`},
		row{"undefined", `"nil"`},
		row{"dog", `"Dog"`},
		row{"rock", "TypeError"},
		row{"({})", "TypeError"},
		row{"0", "TypeError"},
	)
}

func TestToInterface_InASequenceAndARecord(t *testing.T) {
	animals := jsbinding.ToInterface[hasLegs]("Animal")
	said := func(a hasLegs) string { return a.(*both).iface }
	checkConversionIn(t, zooCtx(), "sequence<Animal>", func(c *jsbinding.Ctx, v goja.Value) []string {
		var each []string
		for _, a := range jsbinding.Sequence(animals)(c, v) {
			each = append(each, said(a))
		}
		return each
	},
		row{"[dog, animal]", "[Dog Animal]"},
		row{"[dog, rock]", "TypeError"},
		row{"[dog, null]", "TypeError"},
	)
	checkConversionIn(t, zooCtx(), "record<DOMString, Animal>", func(c *jsbinding.Ctx, v goja.Value) string {
		return said(jsbinding.Record(jsbinding.ToDOMString[string], animals)(c, v)["a"])
	},
		row{"({ a: dog })", `"Dog"`},
		row{"({ a: rock })", "TypeError"},
	)
}
