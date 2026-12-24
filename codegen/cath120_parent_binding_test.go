package codegen_test

import "testing"

// CATH-120: the binding of an interface that inherits sent what it did not
// know to its parent's binding, so whatever the generated package made such a
// binding with had to make the parent's too, to any depth.
//
// Since CATH-176 only an interface whose objects have indexed or named
// properties has such a binding, and one function of the runtime's makes every
// object (rt.Instances): cath120KeyedIDL is three of those. Since CATH-178 a
// binding answers for what its interface inherits itself and has no parent's
// to make: what is left of CATH-120 is that one function makes each. The members of an
// interface are its prototype's, and what it inherits its prototype's
// prototype's, which the list of bindings says: cath120IDL is three ordinary
// interfaces, which have nothing to make.

const cath120IDL = `
[Exposed=Window] interface Base { attribute long size; };
[Exposed=Window] interface Mid : Base { attribute DOMString label; };
[Exposed=Window] interface Leaf : Mid { constructor(); attribute long own; };
`

const cath120KeyedIDL = `
[Exposed=Window] interface Base { attribute long size; getter DOMString (unsigned long index); };
[Exposed=Window] interface Mid : Base { attribute DOMString label; };
[Exposed=Window] interface Leaf : Mid { constructor(); attribute long own; };
`

// A binding had its parents' made with it, by the child's maker, and asked
// them what it did not know. One type answers for an object now (CATH-178),
// and no maker calls another.
func TestCATH120_OneFunctionMakesABinding(t *testing.T) {
	src := bindingSource(t, cath120KeyedIDL)
	wantSource(t, src,
		"func newBaseBinding(ctx *rt.Ctx, impl Base, own *rt.OwnProperties) *BaseBinding {\n\treturn &BaseBinding{ctx: ctx, impl: impl, own: own}\n}",
		"func newMidBinding(ctx *rt.Ctx, impl Mid, own *rt.OwnProperties) *MidBinding {\n\treturn &MidBinding{ctx: ctx, impl: impl, own: own}\n}",
		"func newLeafBinding(ctx *rt.Ctx, impl Leaf, own *rt.OwnProperties) *LeafBinding {\n\treturn &LeafBinding{ctx: ctx, impl: impl, own: own}\n}",
		// An object of the interface is made that way, whether a constructor
		// called from JavaScript or the engine asked for it: the runtime has
		// the one function for both.
		"rt.Instances(i, func(impl Leaf, own *rt.OwnProperties) goja.DynamicObject { return newLeafBinding(ctx, impl, own) })",
		"rt.Instances(i, func(impl Mid, own *rt.OwnProperties) goja.DynamicObject { return newMidBinding(ctx, impl, own) })",
		"rt.Instances(i, func(impl Base, own *rt.OwnProperties) goja.DynamicObject { return newBaseBinding(ctx, impl, own) })",
	)
	// Nothing makes a binding any other way: each maker is declared, and
	// called by the function given to the runtime and by nothing else.
	wantCounts(t, src, map[string]int{
		"&LeafBinding{": 1, "&MidBinding{": 1, "&BaseBinding{": 1,
		"newLeafBinding(": 2, "newMidBinding(": 2, "newBaseBinding(": 2,
		"NewDynamicObject(": 0, "rt.Instances(": 3,
	})

	// Ordinary interfaces have no binding to make. What each inherits is in
	// the list, for the runtime to make the prototypes from.
	src = bindingSource(t, cath120IDL)
	wantSource(t, src,
		`{Name: "Base", Globals: []string{"Window"}, Type: reflect.TypeFor[Base](), Define: baseInterface},`,
		`{Name: "Mid", Parent: "Base", Globals: []string{"Window"}, Type: reflect.TypeFor[Mid](), Define: midInterface},`,
		`{Name: "Leaf", Parent: "Mid", Globals: []string{"Window"}, Type: reflect.TypeFor[Leaf](), Define: leafInterface},`,
	)
	wantCounts(t, src, map[string]int{"Binding struct": 0, "Binding(": 0, "rt.Instances(": 0, "NewDynamicObject(": 0})
	// And none defines a member again that it inherits.
	wantCounts(t, definition(t, src, "Leaf"), map[string]int{`"own"`: 1, `"label"`: 0, `"size"`: 0})
	wantCounts(t, definition(t, src, "Mid"), map[string]int{`"label"`: 1, `"size"`: 0})
}

// A parent whose binding is not generated is not made: the interface is made
// without one, as its struct has no field for it. The list says what the
// interface inherits from as the IDL does, and has no entry of that name: the
// runtime finds no interface there for it to inherit from.
func TestCATH120_ParentThatIsNotExposed(t *testing.T) {
	const idl = `
[Exposed=Worker] interface Hidden { attribute long size; getter DOMString (DOMString name); };
[Exposed=Window] interface Seen : Hidden { constructor(); attribute long own; getter DOMString (unsigned long index); };
`
	src := bindingSource(t, idl)
	wantSource(t, src,
		"func newSeenBinding(ctx *rt.Ctx, impl Seen, own *rt.OwnProperties) *SeenBinding {\n\treturn &SeenBinding{ctx: ctx, impl: impl, own: own}\n}",
		`{Name: "Seen", Parent: "Hidden", Indexed: true, Globals: []string{"Window"}, Type: reflect.TypeFor[Seen](), Define: seenInterface},`,
	)
	wantCounts(t, src, map[string]int{"HiddenBinding": 0, "hiddenInterface": 0, `{Name: "Hidden"`: 0})
	generateAndBuild(t, mustIR(t, idl))

	// The same of an interface with no indexed or named properties of its
	// own: the parent's are not its, and it has no binding at all.
	const plain = `
[Exposed=Worker] interface Hidden { attribute long size; getter DOMString (DOMString name); };
[Exposed=Window] interface Seen : Hidden { constructor(); attribute long own; };
`
	src = bindingSource(t, plain)
	wantSource(t, src, `{Name: "Seen", Parent: "Hidden", Globals: []string{"Window"}, Type: reflect.TypeFor[Seen](), Define: seenInterface},`)
	wantCounts(t, src, map[string]int{"Binding struct": 0, "Binding(": 0, "hiddenInterface": 0, `{Name: "Hidden"`: 0})
	generateAndBuild(t, mustIR(t, plain))
}

const cath120Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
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
type leafEnv struct{ e2eEnv }

func (leafEnv) Construct(string, []any) any { return newLeaf() }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, leafEnv{})
	vm.Set("wrapped", jsbinding.WrapAs[Leaf](ctx, newLeaf()))
	// One made by its constructor, one the engine had wrapped.
	for _, made := range []string{"new Leaf()", "wrapped"} {
		for _, js := range []string{
			// Its own attribute, its parent's and its grandparent's.
			"o.own === 2 && o.label === 'l' && o.size === 1",
			"(o.own = 3, o.label = 'm', o.size = 5, o.own === 3 && o.label === 'm' && o.size === 5)",
			"'own' in o && 'label' in o && 'size' in o && !('other' in o)",
			// Each is the member of the prototype of the interface that
			// declares it, and the object has no key of its own (CATH-176:
			// its keys were 'own,label,size').
			"Object.keys(o).length === 0 && Object.getPrototypeOf(o) === Leaf.prototype",
			"Object.keys(Leaf.prototype).join() === 'own' && Object.keys(Mid.prototype).join() === 'label' && Object.keys(Base.prototype).join() === 'size'",
			"Object.getPrototypeOf(Leaf.prototype) === Mid.prototype && Object.getPrototypeOf(Mid.prototype) === Base.prototype",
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
