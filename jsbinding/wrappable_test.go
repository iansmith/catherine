package jsbinding_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-98: an engine object is wrapped as the interface it says it is, as the
// nearest ancestor of that which has a binding, or as the type it is held as.

// madeBy is a binding that says which entry of the list made it.
type madeBy struct {
	fakeDyn
	vm    *goja.Runtime
	entry string
}

func (b madeBy) Get(key string) goja.Value {
	if key == "madeBy" {
		return b.vm.ToValue(b.entry)
	}
	return goja.Undefined()
}

// The engine's types, as layer 1 would declare them.
type (
	node    interface{ NodeOnly() }
	element interface {
		node
		ElementOnly()
	}
	plain interface{ PlainOnly() }
)

// named is an engine object that says which interface it is.
type named struct{ iface string }

func (*named) NodeOnly()               {}
func (*named) ElementOnly()            {}
func (n *named) InterfaceName() string { return n.iface }

// mute is one that does not.
type mute struct{ id int }

func (*mute) NodeOnly()    {}
func (*mute) ElementOnly() {}
func (*mute) PlainOnly()   {}

func entry(name, parent string, typ reflect.Type) jsbinding.ExposedBinding {
	return jsbinding.ExposedBinding{
		Name: name, Parent: parent, Type: typ,
		New: func(c *jsbinding.Ctx, impl any) goja.Value {
			return c.VM().NewDynamicObject(madeBy{vm: c.VM(), entry: name})
		},
	}
}

// unbound is an interface the list knows and has no binding for.
func unbound(name, parent string) jsbinding.ExposedBinding {
	return jsbinding.ExposedBinding{Name: name, Parent: parent}
}

// domCtx is a context that knows Node, Element : Node and Plain, and three
// interfaces with no binding: Special : Hidden : Element, and Orphan.
func domCtx() *jsbinding.Ctx {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		entry("Node", "", reflect.TypeFor[node]()),
		entry("Element", "Node", reflect.TypeFor[element]()),
		entry("Plain", "", reflect.TypeFor[plain]()),
		unbound("Special", "Hidden"),
		unbound("Hidden", "Element"),
		unbound("Orphan", ""),
		unbound("Loop", "Pool"),
		unbound("Pool", "Loop"),
	})
	return ctx
}

func madeByOf(t *testing.T, ctx *jsbinding.Ctx, v goja.Value) string {
	t.Helper()
	return evalWith(t, ctx, v, "String(x.madeBy)").String()
}

func TestWrap_ObjectThatNamesItsInterface(t *testing.T) {
	ctx := domCtx()
	img := &named{iface: "Element"}

	// Held as a Node, as an Element, or as nothing in particular: each first
	// sees an object of its own, so that none is answered from the cache.
	for how, wrap := range map[string]func(*named) goja.Value{
		"WrapAny":         func(n *named) goja.Value { return ctx.WrapAny(n) },
		"WrapAs[node]":    func(n *named) goja.Value { return jsbinding.WrapAs[node](ctx, n) },
		"WrapAs[element]": func(n *named) goja.Value { return jsbinding.WrapAs[element](ctx, n) },
		"WrapAs[any]":     func(n *named) goja.Value { return jsbinding.WrapAs[any](ctx, n) },
	} {
		fresh := &named{iface: "Element"}
		v := wrap(fresh)
		if got := madeByOf(t, ctx, v); got != "Element" {
			t.Errorf("%s: wrapped by %q, want the Element binding", how, got)
		}
		// The same wrapper each time, however it is held.
		if v != wrap(fresh) || v != ctx.WrapAny(fresh) || v != jsbinding.WrapAs[node](ctx, fresh) {
			t.Errorf("%s: a second wrapper was made for the same object", how)
		}
	}
	if ctx.Unwrap(ctx.WrapAny(img)) != any(img) {
		t.Error("Unwrap of the wrapper is not the object")
	}
	// Another object gets its own.
	if ctx.WrapAny(&named{iface: "Element"}) == ctx.WrapAny(img) {
		t.Error("two objects share a wrapper")
	}
}

func TestWrap_NearestAncestorWithABinding(t *testing.T) {
	for name, want := range map[string]string{
		"Element": "Element",
		// No binding of its own, nor has its parent: its grandparent's.
		"Special": "Element",
		"Hidden":  "Element",
	} {
		ctx := domCtx()
		if got := madeByOf(t, ctx, ctx.WrapAny(&named{iface: name})); got != want {
			t.Errorf("an object that is a %s is wrapped by %q, want %q", name, got, want)
		}
	}
}

// The ancestors are followed as far as the list is long: a chain of every
// interface in it ends at the last.
func TestWrap_AChainAsLongAsTheList(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		unbound("Leaf", "Mid"),
		unbound("Mid", "Top"),
		entry("Top", "", reflect.TypeFor[node]()),
	})
	if got := madeByOf(t, ctx, ctx.WrapAny(&named{iface: "Leaf"})); got != "Top" {
		t.Errorf("an object that is a Leaf is wrapped by %q, want the Top binding", got)
	}
}

// list is an engine object that cannot be the key of a map: a slice.
type list []int

func (list) NodeOnly() {}

// An object the cache cannot hold is wrapped each time it is seen, and each
// wrapper still unwraps to it: it comes back from JavaScript as the object.
func TestWrap_ObjectThatIsNoMapKey(t *testing.T) {
	ctx := domCtx()
	w := jsbinding.WrapAs[node](ctx, list{1, 2})
	if got := madeByOf(t, ctx, w); got != "Node" {
		t.Fatalf("wrapped by %q, want the Node binding", got)
	}
	if got, ok := ctx.Unwrap(w).(list); !ok || len(got) != 2 {
		t.Errorf("Unwrap of the wrapper is %#v, want the list", ctx.Unwrap(w))
	}
	if got, ok := jsbinding.Coerce[node](ctx, w).(list); !ok || len(got) != 2 {
		t.Errorf("the wrapper is coerced to %#v, want the list", jsbinding.Coerce[node](ctx, w))
	}
}

// An object that says it is an interface whose Go interface it does not
// implement is a TypeError that says so, not a Go panic no script can catch.
func TestWrap_ObjectThatIsNotWhatItSays(t *testing.T) {
	ctx := domCtx()
	vm := ctx.VM()
	// A named is a node and an element. It is no plain.
	vm.Set("wrap", func() goja.Value { return ctx.WrapAny(&named{iface: "Plain"}) })
	isTrue(t, vm, caught("wrap()", `return e instanceof TypeError && /"Plain"/.test(e.message)`))
}

func TestWrap_NoBindingAtAll(t *testing.T) {
	for _, name := range []string{
		"Orphan",  // listed, with no binding and no parent
		"Unheard", // not listed
		"Loop",    // listed, and inherits from itself
	} {
		ctx := domCtx()
		ctx.VM().Set("wrap", func() goja.Value { return jsbinding.WrapAs[node](ctx, &named{iface: name}) })
		v, err := ctx.VM().RunString(caught("wrap()", "return e instanceof TypeError && String(e.message)"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The type it is held as is not used in its place: the object said what
		// it is.
		if msg := v.String(); !strings.Contains(msg, `"`+name+`"`) {
			t.Errorf("an object that is a %s: got %q, want a TypeError that names it", name, msg)
		}
	}
}

func TestWrap_ObjectThatNamesNothing(t *testing.T) {
	ctx := domCtx()
	for how, tc := range map[string]struct {
		wrap func(impl *mute) goja.Value
		want string
	}{
		"held as a Node":     {func(m *mute) goja.Value { return jsbinding.WrapAs[node](ctx, m) }, "Node"},
		"held as an Element": {func(m *mute) goja.Value { return jsbinding.WrapAs[element](ctx, m) }, "Element"},
		"held as a Plain":    {func(m *mute) goja.Value { return jsbinding.WrapAs[plain](ctx, m) }, "Plain"},
		"in a sequence": {func(m *mute) goja.Value {
			return evalWith(t, ctx, jsbinding.WrapAs(ctx, []element{m}), "x[0]")
		}, "Element"},
		"in a sequence of sequences": {func(m *mute) goja.Value {
			return evalWith(t, ctx, jsbinding.WrapAs(ctx, [][]plain{{m}}), "x[0][0]")
		}, "Plain"},
	} {
		m := &mute{}
		v := tc.wrap(m)
		if got := madeByOf(t, ctx, v); got != tc.want {
			t.Errorf("%s: wrapped by %q, want %q", how, got, tc.want)
		}
		if tc.wrap(m) != v {
			t.Errorf("%s: a second wrapper was made for the same object", how)
		}
		if ctx.Unwrap(v) != any(m) {
			t.Errorf("%s: Unwrap of the wrapper is not the object", how)
		}
	}

	// An empty name is no name.
	if got := madeByOf(t, ctx, jsbinding.WrapAs[node](ctx, &named{})); got != "Node" {
		t.Errorf("an object whose InterfaceName is empty is wrapped by %q, want the type it is held as", got)
	}
}

// Held as nothing the list knows, an object that names nothing is the Go value
// it always was.
func TestWrap_NothingToGoOn(t *testing.T) {
	ctx := domCtx()
	m := &mute{id: 7}
	for how, v := range map[string]goja.Value{
		"WrapAny":     ctx.WrapAny(m),
		"WrapAs[any]": jsbinding.WrapAs[any](ctx, m),
	} {
		if got := v.Export(); got != any(m) {
			t.Errorf("%s: got %v, want the object itself", how, got)
		}
	}
}

func TestWrap_NoObject(t *testing.T) {
	ctx := domCtx()
	var none node
	var nilPtr *named
	for how, v := range map[string]goja.Value{
		"a nil interface":             jsbinding.WrapAs(ctx, none),
		"a nil pointer in one":        jsbinding.WrapAs[node](ctx, nilPtr),
		"a nil pointer held as any":   ctx.WrapAny(nilPtr),
		"a nil pointer in a sequence": evalWith(t, ctx, jsbinding.WrapAs(ctx, []node{nilPtr}), "x[0]"),
	} {
		if !goja.IsNull(v) {
			t.Errorf("%s: got %v, want null", how, v)
		}
	}
}

// The values an iterator is made of are of the types the sequence declares.
func TestEachOf_ElementsAreOfTheDeclaredType(t *testing.T) {
	ctx := domCtx()
	a, b := &mute{id: 1}, &mute{id: 2}
	one := func(yield func(element) bool) { yield(a) }
	two := func(yield func(plain, node) bool) { yield(a, b) }

	if got := madeByOf(t, ctx, evalWith(t, ctx, ctx.Yielded(one), "x[0]")); got != "Element" {
		t.Errorf("a value of a sequence of Element is wrapped by %q", got)
	}
	pair := ctx.Yielded(two)
	// a is already an Element to JavaScript: it is the same object here.
	if got := madeByOf(t, ctx, evalWith(t, ctx, pair, "x[0][0]")); got != "Element" {
		t.Errorf("an object wrapped already is wrapped again, by %q", got)
	}
	if got := madeByOf(t, ctx, evalWith(t, ctx, pair, "x[0][1]")); got != "Node" {
		t.Errorf("the second of a pair declared as a Node is wrapped by %q", got)
	}
}
