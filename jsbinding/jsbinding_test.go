package jsbinding_test

// CATH-66 Phase-0 red tests for the runtime shim. They stand up a real goja
// runtime and exercise the contract; they FAIL against the Phase-0 stubs and turn
// green as the shim is implemented.

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// --- fakes ------------------------------------------------------------------

type fakeEnv struct{ root any }

func (e fakeEnv) Root() any                   { return e.root }
func (e fakeEnv) Construct(string, []any) any { return nil }

type fakeNode struct {
	tag   string
	attrs map[string]string
}

func (n *fakeNode) GetAttribute(k string) (string, bool) { v, ok := n.attrs[k]; return v, ok }
func (n *fakeNode) SetAttribute(k, v string) {
	if n.attrs == nil {
		n.attrs = map[string]string{}
	}
	n.attrs[k] = v
}
func (n *fakeNode) RemoveAttribute(k string)   { delete(n.attrs, k) }
func (n *fakeNode) HasAttribute(k string) bool { _, ok := n.attrs[k]; return ok }

type fakeDyn struct{}

func (fakeDyn) Get(string) goja.Value       { return goja.Undefined() }
func (fakeDyn) Set(string, goja.Value) bool { return false }
func (fakeDyn) Has(string) bool             { return false }
func (fakeDyn) Delete(string) bool          { return false }
func (fakeDyn) Keys() []string              { return nil }

func newCtx() *jsbinding.Ctx { return jsbinding.NewCtx(goja.New(), fakeEnv{}) }

// --- identity cache: wrap / unwrap ------------------------------------------

func TestWrap_IdentityCached(t *testing.T) {
	ctx := newCtx()
	impl := &fakeNode{}
	v1 := wrapElement(ctx, impl)
	v2 := wrapElement(ctx, impl)
	if v1 == nil {
		t.Fatal("WrapAs returned nil")
	}
	if !v1.SameAs(v2) {
		t.Errorf("WrapAs must return the same goja value for the same impl (=== identity)")
	}
}

func TestUnwrap_RoundTrip(t *testing.T) {
	ctx := newCtx()
	impl := &fakeNode{}
	v := wrapElement(ctx, impl)
	if got := ctx.Unwrap(v); got != any(impl) {
		t.Errorf("Unwrap(WrapAs(impl)) = %v, want the original impl", got)
	}
}

func TestUnwrap_NullUndefined_Nil(t *testing.T) {
	ctx := newCtx()
	if ctx.Unwrap(goja.Null()) != nil || ctx.Unwrap(goja.Undefined()) != nil {
		t.Errorf("Unwrap(null/undefined) must be nil")
	}
}

// --- argument coercion ------------------------------------------------------

func TestCoerce_Primitives(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	if got := jsbinding.Coerce[string](ctx, vm.ToValue("hi")); got != "hi" {
		t.Errorf("Coerce[string] = %q, want hi", got)
	}
	if got := jsbinding.Coerce[int32](ctx, vm.ToValue(42)); got != 42 {
		t.Errorf("Coerce[int32] = %d, want 42", got)
	}
	if got := jsbinding.Coerce[float64](ctx, vm.ToValue(3.5)); got != 3.5 {
		t.Errorf("Coerce[float64] = %v, want 3.5", got)
	}
	if got := jsbinding.Coerce[bool](ctx, vm.ToValue(true)); got != true {
		t.Errorf("Coerce[bool] = %v, want true", got)
	}
}

// TestCoerceArgs spreads trailing call arguments into a typed slice, honoring
// the `from` offset and returning nil past the end.
func TestCoerceArgs(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	call := goja.FunctionCall{Arguments: []goja.Value{vm.ToValue("a"), vm.ToValue("b"), vm.ToValue("c")}}

	if got := jsbinding.CoerceArgs[string](ctx, call, 0); len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Errorf("CoerceArgs from 0 = %v, want [a b c]", got)
	}
	if got := jsbinding.CoerceArgs[string](ctx, call, 1); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Errorf("CoerceArgs from 1 = %v, want [b c]", got)
	}
	if got := jsbinding.CoerceArgs[string](ctx, call, 3); got != nil {
		t.Errorf("CoerceArgs past end = %v, want nil", got)
	}
	if got := jsbinding.CoerceArgs[string](ctx, goja.FunctionCall{}, 0); got != nil {
		t.Errorf("CoerceArgs on empty call = %v, want nil", got)
	}
}

// TestUnwrapArgs spreads trailing object args back to their impls.
func TestUnwrapArgs(t *testing.T) {
	ctx := newCtx()
	a, b := &fakeNode{tag: "a"}, &fakeNode{tag: "b"}
	va := wrapElement(ctx, a)
	vb := wrapElement(ctx, b)
	call := goja.FunctionCall{Arguments: []goja.Value{va, vb}}

	got := ctx.UnwrapArgs(call, 0)
	if len(got) != 2 || got[0] != any(a) || got[1] != any(b) {
		t.Errorf("UnwrapArgs = %v, want [a b] impls", got)
	}
	if got := ctx.UnwrapArgs(call, 2); got != nil {
		t.Errorf("UnwrapArgs past end = %v, want nil", got)
	}
}

// --- overload arg-kind classification ---------------------------------------

func TestArgKind(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	cases := []struct {
		val  goja.Value
		want jsbinding.Kind
	}{
		{vm.ToValue("x"), jsbinding.KindString},
		{vm.ToValue(1), jsbinding.KindNumber},
		{vm.ToValue(true), jsbinding.KindBoolean},
		{goja.Null(), jsbinding.KindNull},
		{goja.Undefined(), jsbinding.KindUndefined},
		{vm.NewObject(), jsbinding.KindObject},
	}
	for _, c := range cases {
		if got := ctx.ArgKind(c.val); got != c.want {
			t.Errorf("ArgKind(%v) = %d, want %d", c.val, got, c.want)
		}
	}
}

// --- [Reflect] attribute-store bridge ---------------------------------------

func TestReflect_StringRoundTrip(t *testing.T) {
	ctx := newCtx()
	n := &fakeNode{}
	ctx.ReflectSetString(n, "id", "hero")
	if got := ctx.ReflectGetString(n, "id"); got != "hero" {
		t.Errorf("ReflectGetString after set = %q, want hero", got)
	}
}

func TestReflect_BoolPresence(t *testing.T) {
	ctx := newCtx()
	n := &fakeNode{}
	ctx.ReflectSetBool(n, "hidden", true)
	if !ctx.ReflectGetBool(n, "hidden") {
		t.Errorf("ReflectGetBool after set true must be true (presence)")
	}
	ctx.ReflectSetBool(n, "hidden", false)
	if ctx.ReflectGetBool(n, "hidden") {
		t.Errorf("ReflectSetBool false must remove the attribute (presence)")
	}
}

func TestReflect_Uint32RoundTrip(t *testing.T) {
	ctx := newCtx()
	n := &fakeNode{}
	ctx.ReflectSetUint32(n, "width", 640)
	if got := ctx.ReflectGetUint32(n, "width"); got != 640 {
		t.Errorf("ReflectGetUint32 after set = %d, want 640", got)
	}
}

// --- error helper -----------------------------------------------------------

func TestThrowType_Panics(t *testing.T) {
	vm := goja.New()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("ThrowType must panic with a JS TypeError")
		}
		// Panicked from a direct Go call, the value is the goja TypeError object
		// (goja converts it to a catchable JS exception when it crosses a JS call).
		v, ok := r.(goja.Value)
		if !ok {
			t.Fatalf("panic value must be a goja value; got %T", r)
		}
		if s := v.String(); !strings.Contains(s, "TypeError") || !strings.Contains(s, "boom") {
			t.Errorf("ThrowType must throw a TypeError carrying the message; got %q", s)
		}
	}()
	jsbinding.ThrowType(vm, "boom")
}

// The message is the text given, not a format: a % in it is itself (CATH-130).
func TestThrowType_MessageIsNotAFormat(t *testing.T) {
	vm := goja.New()
	const msg = "100% wrong: %d %s %v %%"
	vm.Set("bad", func() { jsbinding.ThrowType(vm, msg) })
	got, err := vm.RunString(`(function () { try { bad() } catch (e) { return e instanceof TypeError ? e.message : "not a TypeError: " + e } return "nothing thrown" })()`)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != msg {
		t.Errorf("the TypeError's message is %q, want %q", got.String(), msg)
	}
}

// ===========================================================================
// CATH-66 adversary-gap tests (Step 0f)
// ===========================================================================

// fakeElement is the Go interface of these tests' Element, as a generated
// package declares one: what a *fakeNode is held as.
type fakeElement interface {
	jsbinding.AttrStore
	describe() string
}

func (n *fakeNode) describe() string { return "node:" + n.tag }

// exposeElement tells ctx of Element, written by hand in the shapes a
// generated package has (the real one is generated; this exercises the shim
// seam): id, an attribute that reflects a content attribute; describe, an
// operation; and a constructor, whose object the engine makes.
func exposeElement(ctx *jsbinding.Ctx) {
	ctx.Expose([]jsbinding.ExposedBinding{{
		Name: "Element", Type: reflect.TypeFor[fakeElement](),
		Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constructor(1, func(call goja.FunctionCall) any {
				return c.Environment().Construct("Element", []any{jsbinding.Coerce[string](c, call.Argument(0))})
			})
			jsbinding.Attribute(i, "id",
				func(impl fakeElement) goja.Value { return c.VM().ToValue(c.ReflectGetString(impl, "id")) },
				func(impl fakeElement, v goja.Value) { c.ReflectSetString(impl, "id", jsbinding.Coerce[string](c, v)) })
			jsbinding.Operation(i, "describe", 0, func(impl fakeElement, call goja.FunctionCall) goja.Value {
				return c.VM().ToValue(impl.describe())
			})
		},
	}})
}

// wrapElement is the wrapper of n as an Element of ctx, which is told of
// Element if it was not: the interface is made once in a context, however
// often the context is told of it.
func wrapElement(ctx *jsbinding.Ctx, n *fakeNode) goja.Value {
	exposeElement(ctx)
	return jsbinding.WrapAs[fakeElement](ctx, n)
}

// G1 — the AC #1 headline: stand up a goja runtime, install a wrapped impl, and
// drive attribute get/set + method dispatch from JS into the fake impl.
func TestEndToEnd_AttrAndMethod_HitsImpl(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	impl := &fakeNode{tag: "div"}
	obj := wrapElement(ctx, impl)
	if obj == nil {
		t.Fatal("WrapAs returned nil")
	}
	vm.Set("el", obj)

	res, err := vm.RunString(`el.id = "hero"; el.id`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if res.String() != "hero" {
		t.Errorf("el.id = %q, want hero", res.String())
	}
	if impl.attrs["id"] != "hero" {
		t.Errorf("set did not reach the impl: %v", impl.attrs)
	}
	d, err := vm.RunString(`el.describe()`)
	if err != nil {
		t.Fatalf("RunString(describe): %v", err)
	}
	if d.String() != "node:div" {
		t.Errorf("el.describe() = %q, want node:div", d.String())
	}
}

// askedEnv records what it was asked to construct.
type askedEnv struct {
	fakeEnv
	asks *[]string
}

func (e askedEnv) Construct(name string, args []any) any {
	*e.asks = append(*e.asks, fmt.Sprintf("%s%v", name, args))
	return name
}

// toldEnv is one that asks to be told which constructor was chosen.
type toldEnv struct{ askedEnv }

func (e toldEnv) ConstructOverload(name string, overload int, args []any) any {
	*e.asks = append(*e.asks, fmt.Sprintf("%s#%d%v", name, overload, args))
	return name
}

// Ctx.ConstructOverload is what Register calls for an interface with several
// constructors. An engine that asks is told the number of the one chosen;
// one that does not is asked as for an interface with one.
func TestCtx_ConstructOverload(t *testing.T) {
	var asks []string
	told := jsbinding.NewCtx(goja.New(), toldEnv{askedEnv{asks: &asks}})
	if got := told.ConstructOverload("Img", 1, []any{"a", 2}); got != "Img" {
		t.Errorf("Construct returned %v, want what the engine made", got)
	}
	plain := jsbinding.NewCtx(goja.New(), askedEnv{asks: &asks})
	if got := plain.ConstructOverload("Img", 1, []any{"a", 2}); got != "Img" {
		t.Errorf("Construct returned %v, want what the engine made", got)
	}
	if want := []string{"Img#1[a 2]", "Img[a 2]"}; !slices.Equal(asks, want) {
		t.Errorf("the engines were asked %v, want %v", asks, want)
	}
}

// ctorEnv is a fake Env whose Construct builds a *fakeNode (mirrors what louis14
// would do). registerElement mirrors the EXACT shapes the generated Register
// emits, so this test doubles as a compile check that those shapes type-check
// against the real jsbinding package.
type ctorEnv struct{}

func (ctorEnv) Root() any { return nil }
func (ctorEnv) Construct(name string, args []any) any {
	tag := ""
	if len(args) > 0 {
		tag, _ = args[0].(string)
	}
	return &fakeNode{tag: tag}
}

func registerElement(vm *goja.Runtime, env jsbinding.Env) *jsbinding.Ctx {
	ctx := jsbinding.NewCtx(vm, env)
	exposeElement(ctx)
	return ctx
}

// G1/AC#1 — the headline: a Register-style entrypoint + the shim lets JS construct
// an exposed interface via env, then read/write its attributes and call its
// methods, all reaching the fake impl.
func TestEndToEnd_Register_Constructor(t *testing.T) {
	vm := goja.New()
	registerElement(vm, ctorEnv{})
	res, err := vm.RunString(`var e = new Element("hero-div"); e.id = "x"; e.id + ":" + e.describe()`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if res.String() != "x:node:hero-div" {
		t.Errorf("end-to-end new Element + attr + method = %q, want x:node:hero-div", res.String())
	}
}

// G1 — JS-side === identity for the same impl.
func TestEndToEnd_Identity_TripleEquals(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	impl := &fakeNode{tag: "div"}
	vm.Set("a", wrapElement(ctx, impl))
	vm.Set("b", wrapElement(ctx, impl))
	res, err := vm.RunString(`a === b`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if !res.ToBoolean() {
		t.Errorf("same impl must wrap to === objects")
	}
}

// G3 — Unwrap of a never-wrapped object must be nil (no false match).
func TestUnwrap_NonCachedObject_Nil(t *testing.T) {
	ctx := newCtx()
	wrapElement(ctx, &fakeNode{}) // populate cache
	if got := ctx.Unwrap(ctx.VM().NewObject()); got != nil {
		t.Errorf("Unwrap of a never-wrapped object = %v, want nil", got)
	}
}

// G3/G7 — distinct impls wrap to distinct values and unwrap to themselves.
func TestWrapUnwrap_DistinctImpls(t *testing.T) {
	ctx := newCtx()
	a, b := &fakeNode{tag: "a"}, &fakeNode{tag: "b"}
	va := wrapElement(ctx, a)
	vb := wrapElement(ctx, b)
	if va == nil || vb == nil {
		t.Fatal("WrapAs returned nil")
	}
	if va.SameAs(vb) {
		t.Errorf("distinct impls must wrap to distinct values")
	}
	if ctx.Unwrap(va) != any(a) || ctx.Unwrap(vb) != any(b) {
		t.Errorf("Unwrap crossed the impls")
	}
}

// G4 — nullable coercion: null/undefined → nil pointer; a real value → non-nil.
func TestCoerce_Nullable(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	if p := jsbinding.Coerce[*string](ctx, goja.Null()); p != nil {
		t.Errorf("Coerce[*string](null) = %v, want nil", p)
	}
	if p := jsbinding.Coerce[*string](ctx, vm.ToValue("x")); p == nil || *p != "x" {
		t.Errorf("Coerce[*string](\"x\") must be a non-nil pointer to x")
	}
}

// G4 — sequence → slice.
func TestCoerce_Sequence(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	got := jsbinding.Coerce[[]string](ctx, vm.NewArray("a", "b"))
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("Coerce[[]string] = %v, want [a b]", got)
	}
}

// G4 — callback: the extracted Callable invokes the JS function.
func TestCallback_Invokes(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	fnVal, err := vm.RunString(`(function(x){ return x + 1; })`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	cb := ctx.Callback(fnVal)
	if cb == nil {
		t.Fatal("Callback returned nil")
	}
	res, err := cb(goja.Undefined(), vm.ToValue(41))
	if err != nil || res.ToInteger() != 42 {
		t.Errorf("Callback invoke = %v (err %v), want 42", res, err)
	}
}

// G8 — SameObject memoizes: same (owner,key) → === and compute runs once.
func TestSameObject_Memoizes(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	owner := &fakeNode{}
	n := 0
	compute := func() goja.Value { n++; return vm.NewObject() }
	a := ctx.SameObject(owner, "frames", compute)
	b := ctx.SameObject(owner, "frames", compute)
	if a == nil {
		t.Fatal("SameObject returned nil")
	}
	if !a.SameAs(b) {
		t.Errorf("SameObject must return the same object on repeated reads")
	}
	if n != 1 {
		t.Errorf("compute ran %d times, want 1 (memoized)", n)
	}
}

// G9 — AsArrayIndex canonical-index rules.
func TestAsArrayIndex_Canonical(t *testing.T) {
	cases := []struct {
		in  string
		idx uint32
		ok  bool
	}{
		{"0", 0, true}, {"42", 42, true},
		{"x", 0, false}, {"01", 0, false}, {"-1", 0, false}, {"", 0, false},
		// The largest array index is 2^32 - 2 (CATH-131): 2^32 - 1 is the
		// length of the longest array, and a name.
		{"4294967294", 4294967294, true}, {"4294967295", 0, false}, {"4294967296", 0, false},
	}
	for _, c := range cases {
		idx, ok := jsbinding.AsArrayIndex(c.in)
		if ok != c.ok || (ok && idx != c.idx) {
			t.Errorf("AsArrayIndex(%q) = (%d,%v), want (%d,%v)", c.in, idx, ok, c.idx, c.ok)
		}
	}
}

// G12 — signed long reflect round-trip + get-on-absent default 0.
func TestReflect_Int32RoundTripAndDefault(t *testing.T) {
	ctx := newCtx()
	n := &fakeNode{}
	if got := ctx.ReflectGetInt32(n, "tabindex"); got != 0 {
		t.Errorf("ReflectGetInt32 on absent attr = %d, want 0 (default)", got)
	}
	ctx.ReflectSetInt32(n, "tabindex", -3)
	if got := ctx.ReflectGetInt32(n, "tabindex"); got != -3 {
		t.Errorf("ReflectGetInt32 after set = %d, want -3", got)
	}
}

// --- CATH-86: nullable primitives and sequences ------------------------------

// wrapNode makes a node and wraps it, as the identity cache would hold it.
func wrapNode(ctx *jsbinding.Ctx, tag string) (*fakeNode, goja.Value) {
	n := &fakeNode{tag: tag}
	return n, wrapElement(ctx, n)
}

// evalWith binds x in the global object and evaluates js against it.
func evalWith(t *testing.T, ctx *jsbinding.Ctx, x goja.Value, js string) goja.Value {
	t.Helper()
	vm := ctx.VM()
	if err := vm.Set("x", x); err != nil {
		t.Fatal(err)
	}
	v, err := vm.RunString(js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return v
}

// A nullable primitive result is the primitive itself, or null: not an object
// standing for the Go pointer.
func TestWrapAny_NullablePrimitive(t *testing.T) {
	ctx := newCtx()
	s, n := "hi", int32(7)
	var noString *string
	for name, tc := range map[string]struct {
		in any
		js string
	}{
		"string":     {&s, `x === "hi"`},
		"number":     {&n, `x === 7`},
		"nil":        {noString, `x === null`},
		"nil number": {(*int32)(nil), `x === null`},
	} {
		if got := evalWith(t, ctx, ctx.WrapAny(tc.in), tc.js); got.Export() != true {
			t.Errorf("%s: %s is false", name, tc.js)
		}
	}
}

// A sequence result is a JavaScript array of its elements.
func TestWrapAny_SequenceOfPrimitives(t *testing.T) {
	ctx := newCtx()
	got := evalWith(t, ctx, ctx.WrapAny([]string{"a", "b"}), `Array.isArray(x) && x.length === 2 && x[0] === "a" && x[1] === "b"`)
	if got.Export() != true {
		t.Errorf("WrapAny([]string{a b}) is not the array [a, b]")
	}
	if got := evalWith(t, ctx, ctx.WrapAny([][]float64{{1, 2}, {3}}), `JSON.stringify(x)`); got.String() != "[[1,2],[3]]" {
		t.Errorf("WrapAny of a nested sequence = %s, want [[1,2],[3]]", got)
	}
	if got := evalWith(t, ctx, ctx.WrapAny([]string(nil)), `Array.isArray(x) && x.length === 0`); got.Export() != true {
		t.Errorf("WrapAny of a nil slice is not an empty array")
	}
}

// The array is the caller's own: changing it does not reach into the Go slice.
func TestWrapAny_SequenceIsACopy(t *testing.T) {
	ctx := newCtx()
	src := []string{"a", "b"}
	evalWith(t, ctx, ctx.WrapAny(src), `x[0] = "changed"; x.push("c")`)
	if len(src) != 2 || src[0] != "a" {
		t.Errorf("the Go slice changed: %v", src)
	}
}

// A sequence of objects is an array of the same wrappers used everywhere else.
func TestWrapAny_SequenceOfWrapped(t *testing.T) {
	ctx := newCtx()
	a, va := wrapNode(ctx, "a")
	b, vb := wrapNode(ctx, "b")
	arr := ctx.WrapAny([]any{b, a, nil}).ToObject(ctx.VM())
	if n := arr.Get("length").ToInteger(); n != 3 {
		t.Fatalf("length = %d, want 3", n)
	}
	if !arr.Get("0").SameAs(vb) || !arr.Get("1").SameAs(va) {
		t.Errorf("elements are not the cached wrappers, in order")
	}
	if !goja.IsNull(arr.Get("2")) {
		t.Errorf("a nil element = %v, want null", arr.Get("2"))
	}
}

// A sequence of objects coming in is the objects behind the wrappers, in order.
func TestCoerce_SequenceOfWrapped(t *testing.T) {
	ctx := newCtx()
	a, va := wrapNode(ctx, "a")
	b, vb := wrapNode(ctx, "b")
	got := jsbinding.Coerce[[]any](ctx, ctx.VM().NewArray(vb, va))
	if len(got) != 2 || got[0] != any(b) || got[1] != any(a) {
		t.Errorf("Coerce[[]any] = %v, want the two impls, b then a", got)
	}
}

// Nullable numbers and nested sequences convert as their parts do.
func TestCoerce_NullableAndNested(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	if p := jsbinding.Coerce[*int32](ctx, vm.ToValue(7)); p == nil || *p != 7 {
		t.Errorf("Coerce[*int32](7) must be a pointer to 7, got %v", p)
	}
	if p := jsbinding.Coerce[*int32](ctx, goja.Undefined()); p != nil {
		t.Errorf("Coerce[*int32](undefined) = %v, want nil", *p)
	}
	nested, err := vm.RunString(`[[1, 2], [3]]`)
	if err != nil {
		t.Fatal(err)
	}
	got := jsbinding.Coerce[[][]float64](ctx, nested)
	if len(got) != 2 || len(got[0]) != 2 || got[0][1] != 2 || len(got[1]) != 1 || got[1][0] != 3 {
		t.Errorf("Coerce[[][]float64] = %v, want [[1 2] [3]]", got)
	}
	withNull, err := vm.RunString(`["a", null]`)
	if err != nil {
		t.Fatal(err)
	}
	ptrs := jsbinding.Coerce[[]*string](ctx, withNull)
	if len(ptrs) != 2 || ptrs[0] == nil || *ptrs[0] != "a" || ptrs[1] != nil {
		t.Errorf("Coerce[[]*string] = %v, want a pointer to a, then nil", ptrs)
	}
}

// What an iterator yields converts like any other result: a nullable primitive
// is the primitive or null, and an object is its cached wrapper.
func TestWrapSeq_ElementsConvertLikeResults(t *testing.T) {
	ctx := newCtx()
	s := "hi"
	node, wrapped := wrapNode(ctx, "n")

	strs := func(yield func(*string) bool) {
		_ = yield(&s) && yield(nil)
	}
	if got := evalWith(t, ctx, ctx.WrapSeq(iter.Seq[*string](strs)), `x.length === 2 && x[0] === "hi" && x[1] === null`); got.Export() != true {
		t.Errorf("WrapSeq over nullable strings is not [\"hi\", null]")
	}

	objs := func(yield func(any) bool) { yield(node) }
	arr := ctx.WrapSeq(iter.Seq[any](objs)).ToObject(ctx.VM())
	if !arr.Get("0").SameAs(wrapped) {
		t.Errorf("WrapSeq over objects does not yield the cached wrapper")
	}
}

// A sequence of two values at a time (iter.Seq2), which is what entries() is,
// gives each two as an array of its own, converted as any other result.
func TestWrapSeq_TwoValuesAreAPair(t *testing.T) {
	ctx := newCtx()
	node, wrapped := wrapNode(ctx, "n")

	scores := func(yield func(string, int32) bool) {
		_ = yield("a", 1) && yield("b", 2)
	}
	if got := evalWith(t, ctx, ctx.WrapSeq(iter.Seq2[string, int32](scores)), `JSON.stringify(x) === '[["a",1],["b",2]]'`); got.Export() != true {
		t.Errorf("WrapSeq over pairs is not [[\"a\", 1], [\"b\", 2]]")
	}

	objs := func(yield func(string, any) bool) { yield("n", node) }
	first := ctx.WrapSeq(iter.Seq2[string, any](objs)).ToObject(ctx.VM()).Get("0")
	if pair, ok := first.(*goja.Object); !ok || !pair.Get("1").SameAs(wrapped) {
		t.Errorf("WrapSeq over pairs does not yield the cached wrapper: the first element is %v", first)
	}
}

// What is no sequence is undefined, and nothing is called: not a func, a func
// that takes no func, or one whose func does not say whether to go on, with a
// bool and not a type of its own that is declared from one.
func TestWrapSeq_WhatIsNoSequenceIsUndefined(t *testing.T) {
	ctx := newCtx()
	type ownBool bool
	for name, seq := range map[string]any{
		"a string":                               "abc",
		"a func of a number":                     func(int) { t.Error("called") },
		"a func of nothing":                      func() { t.Error("called") },
		"a func of two":                          func(func(string) bool, int) { t.Error("called") },
		"a yield that returns no bool":           func(func(string) int) { t.Error("called") },
		"a yield that returns nothing":           func(func(string)) { t.Error("called") },
		"a yield of three":                       func(func(a, b, c string) bool) { t.Error("called") },
		"a yield of nothing":                     func(func() bool) { t.Error("called") },
		"a nil func of a number":                 (func(int))(nil),
		"nothing":                                nil,
		"a func that returns":                    func(func(string) bool) int { t.Error("called"); return 0 },
		"a yield that returns two":               func(func(string) (bool, int)) { t.Error("called") },
		"a yield that returns a bool of its own": func(func(string) ownBool) { t.Error("called") },
	} {
		if v := ctx.WrapSeq(seq); v != goja.Undefined() {
			t.Errorf("WrapSeq of %s is %v, want undefined", name, v)
		}
	}
}

// An engine method that has no sequence to give returns a nil one: that is an
// empty array, of values or of pairs, and not a panic (CATH-130).
func TestWrapSeq_NilSequenceIsEmpty(t *testing.T) {
	ctx := newCtx()
	for name, seq := range map[string]any{
		"iter.Seq":  iter.Seq[string](nil),
		"iter.Seq2": iter.Seq2[string, int32](nil),
	} {
		if got := evalWith(t, ctx, ctx.WrapSeq(seq), `Array.isArray(x) && x.length === 0`); got.Export() != true {
			t.Errorf("WrapSeq of a nil %s is not an empty array", name)
		}
	}
	// A nil func that is no sequence is not taken for an empty one: what
	// WrapSeq does with it is what it does with one that is not nil.
	func() {
		defer func() { _ = recover() }()
		if v := ctx.WrapSeq((func(int))(nil)); v != goja.Undefined() {
			t.Errorf("WrapSeq of a nil func(int) is %v, want it refused as one that is not nil is", v)
		}
	}()
}

// A value that is already a JS value passes through untouched.
func TestWrapAny_JSValuePassesThrough(t *testing.T) {
	ctx := newCtx()
	// A string JavaScript built from non-ASCII text is held as a slice of code
	// units, which must not be taken for a sequence.
	built, err := ctx.VM().RunString(`"h\u00e9llo " + "\u4e16\u754c"`)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []goja.Value{built, ctx.VM().ToValue(3), ctx.VM().NewObject()} {
		got := ctx.WrapAny(v)
		if !got.SameAs(v) {
			t.Errorf("WrapAny(%v) = %v, want the same value", v, got)
		}
	}
}

// An object that does not satisfy the interface asked for is left out, not
// forced in.
func TestCoerce_NamedInterface(t *testing.T) {
	ctx := newCtx()
	node, wrapped := wrapNode(ctx, "n")
	// A generated interface with no methods is satisfied by every Go value.
	// Only the impl behind a wrapper is one; nothing else is exported into it.
	type marker interface{}
	for _, js := range []string{`42`, `'s'`, `({x: 1})`, `(function () {})`, `true`} {
		if got := coerceJS[marker](t, ctx, js); got != nil {
			t.Errorf("Coerce[marker](%s) = %#v, want nil", js, got)
		}
	}
	if got := jsbinding.Coerce[[]marker](ctx, ctx.VM().NewArray(wrapped, 1, "s")); len(got) != 3 || got[0] != marker(node) || got[1] != nil || got[2] != nil {
		t.Errorf("Coerce[[]marker] = %#v, want the node, nil, nil", got)
	}
	if got := coerceJS[any](t, ctx, `42`); got != int64(42) {
		t.Errorf("Coerce[any](42) = %#v, want 42: any takes whatever is passed", got)
	}
	if got := jsbinding.Coerce[[]fmt.Stringer](ctx, ctx.VM().NewArray(wrapped)); len(got) != 1 || got[0] != nil {
		t.Errorf("Coerce[[]fmt.Stringer] of an object that is not a Stringer = %v, want one nil element", got)
	}
	if got := jsbinding.Coerce[[]jsbinding.AttrStore](ctx, ctx.VM().NewArray(wrapped)); len(got) != 1 || got[0] != jsbinding.AttrStore(node) {
		t.Errorf("Coerce[[]AttrStore] = %v, want the node", got)
	}
}

// evalJS is what js evaluates to in ctx's runtime. A script that throws ends
// the test.
func evalJS(t *testing.T, ctx *jsbinding.Ctx, js string) goja.Value {
	t.Helper()
	v, err := ctx.VM().RunString(js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return v
}

// coerceJS evaluates js and coerces the result to T.
func coerceJS[T any](t *testing.T, ctx *jsbinding.Ctx, js string) T {
	t.Helper()
	return jsbinding.Coerce[T](ctx, evalJS(t, ctx, js))
}

// An array with a hole in it reads as if the hole held undefined, at any depth.
func TestCoerce_ArrayWithHoles(t *testing.T) {
	ctx := newCtx()
	for _, js := range []string{
		`['a', , 'c']`,
		`(function () { var q = ['a', 'b', 'c']; delete q[1]; return q })()`,
		`(function () { var s = ['a']; s[2] = 'c'; return s })()`,
	} {
		if got, want := coerceJS[[]any](t, ctx, js), []any{"a", nil, "c"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s as []any: got %#v, want %#v", js, got, want)
		}
		if got, want := coerceJS[[]string](t, ctx, js), []string{"a", "", "c"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s as []string: got %#v, want %#v", js, got, want)
		}
		got := coerceJS[[]*string](t, ctx, js)
		if len(got) != 3 || got[0] == nil || *got[0] != "a" || got[1] != nil || got[2] == nil || *got[2] != "c" {
			t.Errorf("%s as []*string: got %v, want a, nil, c", js, got)
		}
	}
	if got, want := coerceJS[[]float64](t, ctx, `[1, , 3]`), []float64{1, 0, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("[1, , 3] as []float64: got %#v, want %#v", got, want)
	}
	if got, want := coerceJS[[][]any](t, ctx, `[['a', , 'c'], , []]`), [][]any{{"a", nil, "c"}, nil, {}}; !reflect.DeepEqual(got, want) {
		t.Errorf("nested as [][]any: got %#v, want %#v", got, want)
	}
	if got, want := coerceJS[map[string][]string](t, ctx, `({k: ['a', , 'c']})`), map[string][]string{"k": {"a", "", "c"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("record of sequences: got %#v, want %#v", got, want)
	}
}

// What is not an array still converts as it did: an iterable by iterating it,
// an array-like by its length, and anything else to nil.
func TestCoerce_SequenceFromOtherValues(t *testing.T) {
	ctx := newCtx()
	for js, want := range map[string][]string{
		`new Set(['a', 'b'])`:                       {"a", "b"},
		`(function* () { yield 'a'; yield 'b' })()`: {"a", "b"},
		`({length: 3, 0: 'a', 2: 'c'})`:             {"a", "", "c"},
		`[undefined, null, 'x']`:                    {"", "", "x"},
		`[]`:                                        {},
		`'abc'`:                                     nil,
		`({})`:                                      nil,
		`(function (a, b) {})`:                      nil,
		`7`:                                         nil,
	} {
		if got := coerceJS[[]string](t, ctx, js); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, want %#v", js, got, want)
		}
	}
	if got, want := coerceJS[map[string]string](t, ctx, `({k: 'v'})`), map[string]string{"k": "v"}; !reflect.DeepEqual(got, want) {
		t.Errorf("record: got %#v, want %#v", got, want)
	}
}

// A value of a comparable type can still hold something that cannot be a map
// key; looking it up in the identity cache must not panic.
func TestWrapAny_ComparableTypeHoldingUnhashable(t *testing.T) {
	ctx := newCtx()
	type holder struct{ X any }
	if v := ctx.WrapAny(holder{X: []int{1}}); v == nil {
		t.Error("WrapAny(struct holding a slice) returned nil")
	}
	if v := ctx.WrapAny([1]any{[]int{1}}); v == nil {
		t.Error("WrapAny(array holding a slice) returned nil")
	}
}

// takeInto binds a JS function `take` that coerces its argument to T, and
// returns where the last result lands.
func takeInto[T any](t *testing.T, ctx *jsbinding.Ctx) *T {
	t.Helper()
	got := new(T)
	err := ctx.VM().Set("take", func(call goja.FunctionCall) goja.Value {
		*got = jsbinding.Coerce[T](ctx, call.Argument(0))
		return goja.Undefined()
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A hole reads exactly as an explicit undefined does, whatever the element type.
func TestCoerce_HoleIsUndefined(t *testing.T) {
	ctx := newCtx()
	same := func(what string, holey, dense any) {
		t.Helper()
		if fmt.Sprintf("%#v", holey) != fmt.Sprintf("%#v", dense) {
			t.Errorf("%s: with a hole %#v, with undefined %#v", what, holey, dense)
		}
	}
	same("[]float64", coerceJS[[]float64](t, ctx, `[1, , 3]`), coerceJS[[]float64](t, ctx, `[1, undefined, 3]`))
	same("[]string", coerceJS[[]string](t, ctx, `['a', , 'c']`), coerceJS[[]string](t, ctx, `['a', undefined, 'c']`))
	same("[]bool", coerceJS[[]bool](t, ctx, `[true, , true]`), coerceJS[[]bool](t, ctx, `[true, undefined, true]`))
	same("[]any", coerceJS[[]any](t, ctx, `['a', , 'c']`), coerceJS[[]any](t, ctx, `['a', undefined, 'c']`))
	same("record", coerceJS[[]map[string]any](t, ctx, `[{k: 1}, , {j: 2}]`), coerceJS[[]map[string]any](t, ctx, `[{k: 1}, undefined, {j: 2}]`))
}

// What a record holds does not depend on whether a hole sits next to it: a
// wrapped object arrives as its impl either way.
func TestCoerce_RecordValuesDoNotDependOnAHole(t *testing.T) {
	ctx := newCtx()
	n, vn := wrapNode(ctx, "n")
	if err := ctx.VM().Set("n", vn); err != nil {
		t.Fatal(err)
	}
	for _, js := range []string{`[{k: n}]`, `[{k: n}, , {k: n}]`} {
		got := coerceJS[[]map[string]any](t, ctx, js)
		if len(got) == 0 || got[0]["k"] != any(n) {
			t.Errorf("%s: record value is %#v, want the impl", js, got)
		}
	}
}

// An exception thrown while a value is converted reaches JavaScript as the
// error that was thrown, hole or no hole, and each element is converted once.
func TestCoerce_ExceptionDuringConversionPropagates(t *testing.T) {
	for _, arg := range []string{
		`[{toString() { throw new RangeError('boom') }}, 'c']`,
		`[{toString() { throw new RangeError('boom') }}, , 'c']`,
		`[, {toString() { throw new RangeError('boom') }}]`,
		`(function () { var a = ['x', , 'z']; Object.defineProperty(a, 1, {get() { throw new RangeError('boom') }}); return a })()`,
	} {
		ctx := newCtx()
		takeInto[[]string](t, ctx)
		v, err := ctx.VM().RunString(`(function () { try { take(` + arg + `); return 'no error' } catch (e) { return (e instanceof RangeError) + ' ' + e.message } })()`)
		if err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		if got := v.String(); got != "true boom" {
			t.Errorf("%s: got %q, want the RangeError that was thrown", arg, got)
		}
	}
}

func TestCoerce_EachElementConvertedOnce(t *testing.T) {
	for _, arg := range []string{
		`[{toString() { n++; return 'x' }}, 'c']`,
		`[{toString() { n++; return 'x' }}, , 'c']`,
	} {
		ctx := newCtx()
		got := takeInto[[]string](t, ctx)
		v, err := ctx.VM().RunString(`var n = 0; take(` + arg + `); n`)
		if err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		if v.ToInteger() != 1 || len(*got) == 0 || (*got)[0] != "x" {
			t.Errorf("%s: toString ran %d times and gave %q, want once and x first", arg, v.ToInteger(), *got)
		}
	}
}

// A panic in host code reached through a conversion is a bug in the host. It
// must not be mistaken for a hole and turned into a zero value.
func TestCoerce_HostPanicIsNotSwallowed(t *testing.T) {
	for _, js := range []string{
		`({toString() { return bug() }})`,
		`[{toString() { return bug() }}]`,
		`[{toString() { return bug() }}, , 'c']`,
	} {
		ctx := newCtx()
		calls := 0
		err := ctx.VM().Set("bug", func(goja.FunctionCall) goja.Value {
			calls++
			var p *int
			return ctx.VM().ToValue(*p)
		})
		if err != nil {
			t.Fatal(err)
		}
		v, err := ctx.VM().RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		panicked := func() (p bool) {
			defer func() { p = recover() != nil }()
			if _, isList := v.Export().([]any); isList {
				jsbinding.Coerce[[]string](ctx, v)
			} else {
				jsbinding.Coerce[string](ctx, v)
			}
			return false
		}()
		if !panicked || calls != 1 {
			t.Errorf("%s: panicked=%v after %d call(s) of the host function, want a panic after 1", js, panicked, calls)
		}
	}
}

// An array whose iterator is the built-in one, or has been removed, is read
// from its elements without iterating. A hole must not change that, whatever a
// page has done to the iterator's own machinery.
func TestCoerce_HoleDoesNotChangeHowAnArrayIsRead(t *testing.T) {
	for _, tamper := range []string{
		`delete Array.prototype[Symbol.iterator]`,
		`Object.getPrototypeOf([][Symbol.iterator]()).next = function () { return {done: true} }`,
	} {
		ctx := newCtx()
		if _, err := ctx.VM().RunString(tamper); err != nil {
			t.Fatal(err)
		}
		if got, want := coerceJS[[]string](t, ctx, `['a', 'b', 'c']`), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
			t.Errorf("after %s, dense: got %#v, want %#v", tamper, got, want)
		}
		if got := coerceJS[[]any](t, ctx, `['a', , 'c']`); len(got) != 3 || got[0] != "a" || got[1] != nil || got[2] != "c" {
			t.Errorf("after %s, with a hole: got %#v, want a, nil, c", tamper, got)
		}
	}
}

// An array that carries its own iterator is a sequence of what that iterator
// yields, with a hole or without: as an own property, from a subclass, or put
// on Array.prototype by the page.
func TestCoerce_ArrayWithItsOwnIterator(t *testing.T) {
	for _, js := range []string{
		`(function () { var a = ['a', 'b']; a[Symbol.iterator] = function* () { yield 'z' }; return a })()`,
		`(function () { var a = ['a', , 'b']; a[Symbol.iterator] = function* () { yield 'z' }; return a })()`,
		`(function () { class A extends Array { *[Symbol.iterator]() { yield 'z' } }; return A.of('a', 'b') })()`,
		`(function () { class A extends Array { *[Symbol.iterator]() { yield 'z' } }; var a = A.of('a', 'b', 'c'); delete a[1]; return a })()`,
		`(function () { Array.prototype[Symbol.iterator] = function* () { yield 'z' }; return ['a', 'b'] })()`,
		`(function () { Array.prototype[Symbol.iterator] = function* () { yield 'z' }; return ['a', , 'b'] })()`,
	} {
		ctx := newCtx()
		if got, want := coerceJS[[]string](t, ctx, js), []string{"z"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s as []string: got %#v, want %#v", js, got, want)
		}
		ctx = newCtx()
		if got, want := coerceJS[[]any](t, ctx, js), []any{"z"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s as []any: got %#v, want %#v", js, got, want)
		}
	}
}

// A hole inside a nullable sequence, which is a pointer to a slice.
func TestCoerce_HoleBehindAPointer(t *testing.T) {
	ctx := newCtx()
	got := coerceJS[*[]string](t, ctx, `['a', , 'c']`)
	if want := []string{"a", "", "c"}; got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("got %v, want a pointer to %#v", got, want)
	}
}

// What is not a list is looked at once, whatever sequence type was wanted.
func TestCoerce_NotAListIsReadOnce(t *testing.T) {
	ctx := newCtx()
	got := takeInto[[][]string](t, ctx)
	v, err := ctx.VM().RunString(`var n = 0; take({toString() { n++; return 'x' }}); n`)
	if err != nil {
		t.Fatal(err)
	}
	if v.ToInteger() != 1 || *got != nil {
		t.Errorf("toString ran %d times and the result is %#v, want once and nil", v.ToInteger(), *got)
	}
}

// noGoPanic runs f and reports a Go panic as a test failure, so that one case
// which crashes does not hide the cases after it.
func noGoPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: Go panic: %v", what, r)
		}
	}()
	f()
}

// An array's iterator is asked for once, and that answer decides how the array
// is read. A getter that answers differently the second time must not get an
// array with a hole in it read the way goja reads one that has the built-in
// iterator.
func TestCoerce_ArrayIteratorIsReadOnce(t *testing.T) {
	const custom = `function* () { yield 'z' }`
	for name, tc := range map[string]struct {
		js   string
		want []string
	}{
		"own getter, custom then built-in": {
			`var a = ['a', , 'b']; Object.defineProperty(a, Symbol.iterator, {get() { return ++n == 1 ? ` + custom + ` : values }}); a`,
			[]string{"z"},
		},
		"own getter, undefined then built-in": {
			`var a = ['a', , 'b']; Object.defineProperty(a, Symbol.iterator, {get() { return ++n == 1 ? undefined : values }}); a`,
			[]string{"a", "", "b"},
		},
		"getter on Array.prototype, custom then built-in": {
			`Object.defineProperty(Array.prototype, Symbol.iterator, {get() { return ++n == 1 ? ` + custom + ` : values }}); ['a', , 'b']`,
			[]string{"z"},
		},
	} {
		setup := `var n = 0, values = Array.prototype.values; ` + tc.js
		check := func(what string, got []string, ctx *jsbinding.Ctx) {
			t.Helper()
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s as %s: got %#v, want %#v", name, what, got, tc.want)
			}
			if n := ctx.VM().Get("n").ToInteger(); n != 1 {
				t.Errorf("%s as %s: the iterator was asked for %d times, want once", name, what, n)
			}
		}
		noGoPanic(t, name+" as []string", func() {
			ctx := newCtx()
			check("[]string", coerceJS[[]string](t, ctx, setup), ctx)
		})
		noGoPanic(t, name+" as *[]string", func() {
			ctx := newCtx()
			got := coerceJS[*[]string](t, ctx, setup)
			if got == nil {
				t.Errorf("%s as *[]string: got nil", name)
				return
			}
			check("*[]string", *got, ctx)
		})
		noGoPanic(t, name+" as []any", func() {
			ctx := newCtx()
			var got []string
			for _, item := range coerceJS[[]any](t, ctx, setup) {
				s, _ := item.(string)
				got = append(got, s)
			}
			check("[]any", got, ctx)
		})
		noGoPanic(t, name+" as [][]string", func() {
			ctx := newCtx()
			if got := coerceJS[[][]string](t, ctx, setup); len(got) != len(tc.want) {
				t.Errorf("%s as [][]string: got %d elements, want %d", name, len(got), len(tc.want))
			}
		})
	}
}

// What an iterator throws reaches the script as the exception it is: from the
// call that makes the iterator and from a step of it, for an array that carries
// its own iterator and for any other iterable.
func TestCoerce_IteratorThrows(t *testing.T) {
	for _, arg := range []string{
		`(function () { var a = ['a', , 'b']; a[Symbol.iterator] = function () { throw new RangeError('boom') }; return a })()`,
		`(function () { var a = ['a', , 'b']; a[Symbol.iterator] = function* () { yield 'a'; throw new RangeError('boom') }; return a })()`,
		`({[Symbol.iterator]() { throw new RangeError('boom') }})`,
		`(function* () { yield 'a'; throw new RangeError('boom') })()`,
	} {
		for name, take := range map[string]func(*jsbinding.Ctx){
			"[]string": func(ctx *jsbinding.Ctx) { takeInto[[]string](t, ctx) },
			"[]any":    func(ctx *jsbinding.Ctx) { takeInto[[]any](t, ctx) },
		} {
			ctx := newCtx()
			take(ctx)
			v, err := ctx.VM().RunString(`(function () { try { take(` + arg + `); return 'no error' } catch (e) { return (e instanceof RangeError) + ' ' + e.message } })()`)
			if err != nil {
				t.Fatalf("%s as %s: %v", arg, name, err)
			}
			if got := v.String(); got != "true boom" {
				t.Errorf("%s as %s: got %q, want the RangeError that was thrown", arg, name, got)
			}
		}
	}
}

// An array's own iterator is called on the array.
func TestCoerce_ArrayIteratorSeesTheArray(t *testing.T) {
	ctx := newCtx()
	got := coerceJS[[]string](t, ctx, `var a = ['a', , 'b']; a[Symbol.iterator] = function* () { yield String(this === a) }; a`)
	if want := []string{"true"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// A Ctx should be made before any script runs. One made after a script
// replaced the array iterator still must not crash the host, and reads an
// array the same way whatever element type is wanted.
func TestCoerce_CtxMadeAfterTheIteratorWasReplaced(t *testing.T) {
	for _, before := range []string{
		`var values = Array.prototype.values; Array.prototype[Symbol.iterator] = function* () { yield 'z' }`,
		`var values = Array.prototype.values; delete Array.prototype[Symbol.iterator]`,
	} {
		for _, js := range []string{
			`var a = ['a', , 'b']; a[Symbol.iterator] = values; a`,
			`Array.prototype[Symbol.iterator] = values; ['a', , 'b']`,
		} {
			noGoPanic(t, before+"; "+js, func() {
				vm := goja.New()
				if _, err := vm.RunString(before); err != nil {
					t.Fatal(err)
				}
				ctx := jsbinding.NewCtx(vm, fakeEnv{})
				if got, want := coerceJS[[]string](t, ctx, js), []string{"a", "", "b"}; !reflect.DeepEqual(got, want) {
					t.Errorf("%s; %s: got %#v, want %#v", before, js, got, want)
				}
			})
		}
	}
	vm := goja.New()
	if _, err := vm.RunString(`Array.prototype[Symbol.iterator] = function* () { yield 'z' }`); err != nil {
		t.Fatal(err)
	}
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	asStrings := coerceJS[[]string](t, ctx, `['a', 'b']`)
	asAny := coerceJS[[]any](t, ctx, `['a', 'b']`)
	if len(asStrings) != len(asAny) {
		t.Errorf("the same array is %#v as []string and %#v as []any", asStrings, asAny)
	}
}

// An array whose iterator is something that cannot be called is refused with
// a TypeError the script can catch.
func TestCoerce_ArrayIteratorNotCallable(t *testing.T) {
	for _, iter := range []string{`42`, `{}`} {
		ctx := newCtx()
		takeInto[[]string](t, ctx)
		v, err := ctx.VM().RunString(`(function () {
			var a = ['a', , 'b']; a[Symbol.iterator] = ` + iter + `
			try { take(a); return 'no error' } catch (e) { return String(e instanceof TypeError) }
		})()`)
		if err != nil {
			t.Fatalf("%s: %v", iter, err)
		}
		if got := v.String(); got != "true" {
			t.Errorf("iterator %s: got %q, want a TypeError", iter, got)
		}
	}
}

// What is not an Array still goes to goja whole when its elements are plain
// values, so the conversions only goja knows keep working: the bytes of a
// buffer, and of a typed array.
func TestCoerce_BytesOfABuffer(t *testing.T) {
	ctx := newCtx()
	for _, js := range []string{`new Uint8Array([1, 2, 3]).buffer`, `new Uint8Array([1, 2, 3])`} {
		if got, want := coerceJS[[]byte](t, ctx, js), []byte{1, 2, 3}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, want %#v", js, got, want)
		}
	}
}

// A Go type declared from a primitive (a generated enum is a string type)
// crosses as that primitive, not as an object standing for the Go value.
func TestWrapAny_NamedPrimitive(t *testing.T) {
	type mode string
	type count uint32
	type level int32
	type ratio float64
	type flag bool
	ctx := newCtx()
	m := mode("open")
	for name, tc := range map[string]struct {
		in any
		js string
	}{
		"string":           {mode("open"), `x === 'open'`},
		"unsigned":         {count(7), `x === 7`},
		"signed":           {level(-7), `x === -7`},
		"float":            {ratio(1.5), `x === 1.5`},
		"bool":             {flag(true), `x === true`},
		"pointer to one":   {&m, `x === 'open'`},
		"sequence of them": {[]mode{"open", "closed"}, `x.length === 2 && x[0] === 'open' && x[1] === 'closed'`},
	} {
		if got := evalWith(t, ctx, ctx.WrapAny(tc.in), tc.js); got.Export() != true {
			t.Errorf("%s: %s is false", name, tc.js)
		}
	}
}

// A named string type converts from a JS string like the string it is.
func TestCoerce_NamedPrimitive(t *testing.T) {
	type mode string
	ctx := newCtx()
	if got := coerceJS[mode](t, ctx, `'closed'`); got != "closed" {
		t.Errorf("Coerce[mode] = %q, want closed", got)
	}
	if got := coerceJS[[]mode](t, ctx, `['open', 'closed']`); len(got) != 2 || got[1] != "closed" {
		t.Errorf("Coerce[[]mode] = %q, want open, closed", got)
	}
	if got := coerceJS[*mode](t, ctx, `'open'`); got == nil || *got != "open" {
		t.Errorf("Coerce[*mode] = %v, want a pointer to open", got)
	}
}

// An impl that has been wrapped comes back as its wrapper whatever its Go type
// is: the cache is asked before the kind of the value is.
func TestWrapAny_WrappedImplOfPrimitiveKind(t *testing.T) {
	type handle string
	// held is what a handle is held as: the list's entry is for that type.
	type held interface{}
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{entry("Handle", "", reflect.TypeFor[held]())})
	impl := handle("h")
	wrapped := jsbinding.WrapAs[held](ctx, impl)
	if got := ctx.WrapAny(impl); !got.SameAs(wrapped) {
		t.Errorf("WrapAny of a wrapped impl = %v, want its wrapper", got)
	}
}

// The keys of indexed properties are the canonical indices below the count.
func TestIndexKeys(t *testing.T) {
	if got := jsbinding.IndexKeys(0); len(got) != 0 {
		t.Errorf("IndexKeys(0) = %v, want none", got)
	}
	got := jsbinding.IndexKeys(11)
	if want := []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}; !slices.Equal(got, want) {
		t.Errorf("IndexKeys(11) = %v, want %v", got, want)
	}
	for _, k := range got {
		if !jsbinding.IsArrayIndex(k) {
			t.Errorf("IndexKeys gave %q, which is not an array index", k)
		}
	}
}

func TestIsArrayIndex(t *testing.T) {
	for key, want := range map[string]bool{
		"0": true, "7": true, "4294967294": true,
		"": false, "01": false, "-1": false, "1.0": false, "x": false, "4294967295": false, "4294967296": false,
	} {
		if got := jsbinding.IsArrayIndex(key); got != want {
			t.Errorf("IsArrayIndex(%q) = %v, want %v", key, got, want)
		}
	}
}

// A name is one the object has only when it is exactly one of them.
func TestHasName(t *testing.T) {
	names := []string{"first", "", "Second"}
	for name, want := range map[string]bool{"first": true, "": true, "Second": true, "second": false, "fir": false} {
		if got := jsbinding.HasName(names, name); got != want {
			t.Errorf("HasName(%q) = %v, want %v", name, got, want)
		}
	}
	if jsbinding.HasName(nil, "first") {
		t.Errorf("an object with no names has one")
	}
}

// Keys an object has listed are not listed again from its ancestors, and the
// rest keep their order.
func TestMergeKeys(t *testing.T) {
	got := jsbinding.MergeKeys([]string{"0", "a"}, []string{"b", "a", "0", "length", "b"})
	if want := []string{"0", "a", "b", "length"}; !slices.Equal(got, want) {
		t.Errorf("MergeKeys = %v, want %v", got, want)
	}
	if got := jsbinding.MergeKeys(nil, []string{"a", "a"}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("MergeKeys(nil, [a a]) = %v, want [a]", got)
	}
	if got := jsbinding.MergeKeys([]string{"a", "a"}, nil); !slices.Equal(got, []string{"a", "a"}) {
		t.Errorf("with nothing to add, MergeKeys = %v, want the keys as they were", got)
	}
}
