package codegen_test

import "testing"

// CATH-98: an engine object reaches JavaScript as the interface it says it is.
// What a member is declared to return is the interface of an object that says
// nothing.

const cath98IDL = `
[Exposed=Window] interface Node {
  readonly attribute Node? firstChild;
  sequence<Node> children();
  readonly attribute Plain? plain;
  Node? pick(Node? n);
  any whatever();
};
[Exposed=Window] interface Element : Node { readonly attribute DOMString tagName; };
[Exposed=Worker] interface Hidden : Element { };
[Exposed=Worker] interface Special : Hidden { };
[Exposed=Worker] interface Lost { };
[Exposed=Window] interface Plain { readonly attribute long x; };
[Exposed=Window] interface Reg { readonly maplike<DOMString, Plain>; };
`

func TestCATH98_TheListOfBindingsSaysWhatInheritsFromWhat(t *testing.T) {
	src := bindingSource(t, cath98IDL)
	wantSource(t, src,
		`{Name: "Element", Parent: "Node", Globals: []string{"Window"}, Type: reflect.TypeFor[Element](), New: func(`,
		`{Name: "Node", Globals: []string{"Window"}, Type: reflect.TypeFor[Node](), New: func(`,
		// No binding here, and an ancestor that has one: an object that is one
		// of these is wrapped as that ancestor.
		`{Name: "Hidden", Parent: "Element", Globals: []string{"Worker"}},`,
		`{Name: "Special", Parent: "Hidden", Globals: []string{"Worker"}},`,
		// The context is told of the list.
		"ctx := rt.NewCtx(vm, env)\n\tctx.Expose(ExposedBindings)\n",
	)
	// One with no such ancestor could never be wrapped: it is not listed.
	wantCounts(t, src, map[string]int{`Name: "Lost"`: 0, "LostBinding": 0, "HiddenBinding": 0})
}

func TestCATH98_AResultIsWrappedAsTheTypeItIsDeclared(t *testing.T) {
	src := bindingSource(t, cath98IDL)
	wantSource(t, src,
		"return rt.WrapAs[Node](b.ctx, b.impl.FirstChildAttr())",
		"return rt.WrapAs[[]Node](b.ctx, b.impl.Children())",
		"return rt.WrapAs[Plain](b.ctx, b.impl.PlainAttr())",
		"return rt.WrapAs[Node](b.ctx, b.impl.Pick(rt.Coerce[Node](b.ctx, call.Argument(0))))",
		// What a maplike hands its callback, and what it gets.
		"rt.WrapAs[Plain](b.ctx, _v), b.ctx.VM().ToValue(_k), call.This",
		"return rt.WrapAs[Plain](b.ctx, b.impl.Get(rt.Coerce[string](b.ctx, call.Argument(0))))",
		// Declared as nothing in particular, there is no type to wrap it as.
		"return b.ctx.WrapAny(b.impl.Whatever())",
	)
}

// The list goes by the name it has, which is not always ExposedBindings.
func TestCATH98_TheListByAnotherName(t *testing.T) {
	const idl = `
[Exposed=Window] interface Node { readonly attribute Node? firstChild; };
dictionary ExposedBindings { long x; };
`
	src := bindingSource(t, idl)
	wantSource(t, src, "ctx := rt.NewCtx(vm, env)\n\tctx.Expose(ExposedBindings_)\n")
	generateAndBuild(t, mustIR(t, idl))
}

const cath98Runner = `package gen

import (
	"iter"
	"testing"

	"github.com/dop251/goja"
	rt "github.com/iansmith/catherine/jsbinding"
)

// node is the engine's one type for every node. Each says which interface it is.
type node struct {
	iface, tag string
	kids       []*node
	plain      *plain
}

func (n *node) InterfaceName() string { return n.iface }
func (n *node) TagNameAttr() string   { return n.tag }
func (n *node) PlainAttr() Plain      { return n.plain }
func (n *node) Pick(N Node) Node      { return N }
func (n *node) Whatever() any         { return n.plain }

func (n *node) FirstChildAttr() Node {
	if len(n.kids) == 0 {
		return nil
	}
	return n.kids[0]
}

func (n *node) Children() []Node {
	out := make([]Node, len(n.kids))
	for i, k := range n.kids {
		out[i] = k
	}
	return out
}

// plain says nothing about itself.
type plain struct{ x int32 }

func (p *plain) XAttr() int32 { return p.x }

// reg is a map of them, in order.
type reg struct{ keys []string; of map[string]*plain }

func (r *reg) Get(K string) Plain { return r.of[K] }
func (r *reg) Has(K string) bool  { return r.of[K] != nil }
func (r *reg) Size() int          { return len(r.keys) }

func (r *reg) Entries() iter.Seq2[string, Plain] {
	return func(yield func(string, Plain) bool) {
		for _, k := range r.keys {
			if !yield(k, r.of[k]) {
				return
			}
		}
	}
}

func (r *reg) Keys() iter.Seq[string] {
	return func(yield func(string) bool) { r.Entries()(func(k string, _ Plain) bool { return yield(k) }) }
}

func (r *reg) Values() iter.Seq[Plain] {
	return func(yield func(Plain) bool) { r.Entries()(func(_ string, v Plain) bool { return yield(v) }) }
}

func (r *reg) ForEach(Fn func(Plain, string)) {
	for k, v := range r.Entries() {
		Fn(v, k)
	}
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})

	img := &node{iface: "Element", tag: "img"}
	text := &node{iface: "Node"}
	special := &node{iface: "Special", tag: "special"}
	root := &node{iface: "Element", tag: "div", kids: []*node{img, text, special}, plain: &plain{x: 7}}
	// Nothing in this global has a binding for a Lost, nor for a parent of one.
	lostAndFound := &node{iface: "Node", kids: []*node{{iface: "Lost"}}}
	a, b := &plain{x: 1}, &plain{x: 2}

	vm.Set("root", ctx.WrapAny(root))
	vm.Set("lostAndFound", ctx.WrapAny(lostAndFound))
	vm.Set("reg", rt.WrapAs[Reg](ctx, &reg{keys: []string{"a", "b"}, of: map[string]*plain{"a": a, "b": b}}))

	for _, js := range []string{
		// The engine's own object, wrapped as what it says it is.
		"root.tagName === 'div'",
		// Declared a Node, and an Element: it has what an Element has.
		"root.firstChild.tagName === 'img'",
		// The same object each time it is read.
		"root.firstChild === root.firstChild",
		"root.firstChild.firstChild === null",
		// A sequence of them.
		"root.children().length === 3 && root.children()[0] === root.firstChild",
		// One that is a Node and no more has no more.
		"!('tagName' in root.children()[1]) && 'firstChild' in root.children()[1]",
		// One whose interface has no binding here is its nearest ancestor that has.
		"root.children()[2].tagName === 'special' && root.children()[2] === root.children()[2]",
		// An object handed back is the object.
		"root.pick(root.firstChild) === root.firstChild && root.pick(null) === null",
		// One that says nothing is the interface it is declared as.
		"root.plain.x === 7 && root.plain === root.plain",
		"root.firstChild.plain === null",
		// Wrapped already, it is that wrapper whatever it is returned as.
		"root.plain === root.whatever()",
		// The values of a maplike, to its get, its values, its entries and its callback.
		"reg.get('a').x === 1 && reg.get('a') === reg.get('a') && reg.get('b').x === 2",
		"reg.values()[1] === reg.get('b') && reg.entries()[0][1] === reg.get('a')",
		"(function () { var seen = []; reg.forEach(function (v) { seen.push(v) }); return seen.length === 2 && seen[0] === reg.get('a') && seen[1].x === 2 })()",
		// Nothing to wrap it as.
		"(function () { try { lostAndFound.firstChild } catch (e) { return e instanceof TypeError && /\"Lost\"/.test(e.message) } return false })()",
	} {
		holds(t, vm, js)
	}
}
` + "\n"

func TestCATH98_MostDerivedEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath98IDL, cath98Runner)
}
