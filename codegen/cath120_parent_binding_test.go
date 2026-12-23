package codegen_test

import "testing"

// CATH-120: the binding of an interface that inherits sends what it does not
// know to its parent's binding. Whatever the generated package makes such a
// binding with has to make the parent's too, to any depth: Register (new from
// JavaScript) and the New of an ExposedBindings entry.

const cath120IDL = `
[Exposed=Window] interface Base { attribute long size; };
[Exposed=Window] interface Mid : Base { attribute DOMString label; };
[Exposed=Window] interface Leaf : Mid { constructor(); attribute long own; };
`

func TestCATH120_OneFunctionMakesABindingWithItsParents(t *testing.T) {
	src := bindingSource(t, cath120IDL)
	wantSource(t, src,
		"func newBaseBinding(ctx *rt.Ctx, impl Base) *BaseBinding { return &BaseBinding{ctx: ctx, impl: impl} }",
		"func newMidBinding(ctx *rt.Ctx, impl Mid) *MidBinding { return &MidBinding{ctx: ctx, impl: impl, parent: newBaseBinding(ctx, impl)} }",
		"func newLeafBinding(ctx *rt.Ctx, impl Leaf) *LeafBinding { return &LeafBinding{ctx: ctx, impl: impl, parent: newMidBinding(ctx, impl)} }",
		// Register and the list of exposed bindings both make it that way.
		"return ctx.Wrap(impl, func() goja.DynamicObject { return newLeafBinding(ctx, impl.(Leaf)) }).ToObject(vm)",
		"New: func(ctx *rt.Ctx, impl any) goja.Value { return ctx.VM().NewDynamicObject(newLeafBinding(ctx, impl.(Leaf))) }",
	)
	// Nothing makes a binding any other way.
	wantCounts(t, src, map[string]int{"&LeafBinding{": 1, "&MidBinding{": 1, "&BaseBinding{": 1})
}

// A parent whose binding is not generated is not made: the interface is made
// without one, as its struct has no field for it.
func TestCATH120_ParentThatIsNotExposed(t *testing.T) {
	const idl = `
[Exposed=Worker] interface Hidden { attribute long size; };
[Exposed=Window] interface Seen : Hidden { constructor(); attribute long own; };
`
	src := bindingSource(t, idl)
	wantSource(t, src, "func newSeenBinding(ctx *rt.Ctx, impl Seen) *SeenBinding { return &SeenBinding{ctx: ctx, impl: impl} }")
	wantCounts(t, src, map[string]int{"HiddenBinding": 0})
	generateAndBuild(t, mustIR(t, idl))
}

const cath120Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

type fakeLeaf struct {
	size, own int32
	label     string
}

func (f *fakeLeaf) SizeAttr() int32        { return f.size }
func (f *fakeLeaf) SetSizeAttr(v int32)    { f.size = v }
func (f *fakeLeaf) LabelAttr() string      { return f.label }
func (f *fakeLeaf) SetLabelAttr(v string)  { f.label = v }
func (f *fakeLeaf) OwnAttr() int32         { return f.own }
func (f *fakeLeaf) SetOwnAttr(v int32)     { f.own = v }

func newLeaf() *fakeLeaf { return &fakeLeaf{size: 1, label: "l", own: 2} }

// leafEnv is an engine whose every constructor makes a leaf.
type leafEnv struct{}

func (leafEnv) Root() any                   { return nil }
func (leafEnv) Construct(string, []any) any { return newLeaf() }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, leafEnv{})
	for _, e := range ExposedBindings {
		if e.Name == "Leaf" {
			vm.Set("listed", e.New(ctx, newLeaf()))
		}
	}
	// One made by its constructor, one by the list of exposed bindings.
	for _, made := range []string{"new Leaf()", "listed"} {
		for _, js := range []string{
			// Its own attribute, its parent's and its grandparent's.
			"o.own === 2 && o.label === 'l' && o.size === 1",
			"(o.own = 3, o.label = 'm', o.size = 5, o.own === 3 && o.label === 'm' && o.size === 5)",
			"'own' in o && 'label' in o && 'size' in o && !('other' in o)",
			"Object.keys(o).join() === 'own,label,size'",
			"(delete o.size, 'size' in o)",
			"o.other === undefined",
		} {
			holds(t, vm, "(function (o) { return "+js+" })("+made+")")
		}
	}
}
` + "\n"

func TestCATH120_InheritedMembersEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath120IDL, cath120Runner)
}
