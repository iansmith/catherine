package jsbinding_test

import (
	"reflect"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-180: an interface a list says inherits from DOMException inherits
// from the runtime's: its prototype from DOMException.prototype, its
// interface object from DOMException, and an object of it is an exception the
// runtime makes. Such an interface had no parent, DOMException's entry having
// no Define, and its objects were ordinary objects.

// failure is the engine's Go interface for an interface under DOMException,
// and engineFailure an object of one, which says which.
type failure interface {
	exception
	Detail() string
}

type engineFailure struct {
	engineException
	iface, detail string
}

func (f *engineFailure) InterfaceName() string { return f.iface }
func (f *engineFailure) Detail() string        { return f.detail }

// failureCtx is a context told of DOMException (entry), Failure under it,
// and Leaf under Middle, which has no binding, under DOMException. The list
// has an interface before what it inherits from.
func failureCtx(entry jsbinding.ExposedBinding) *jsbinding.Ctx {
	ctx := newCtx()
	define := func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		jsbinding.Attribute(i, "detail", func(f failure) goja.Value { return c.VM().ToValue(f.Detail()) }, nil)
		i.Constructor(0, func(goja.FunctionCall) any {
			return &engineFailure{engineException{"AbortError"}, "", "constructed"}
		})
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Leaf", Parent: "Middle", Type: reflect.TypeFor[failure](), Define: define},
		{Name: "Middle", Parent: jsbinding.DOMExceptionName},
		{Name: "Failure", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: define},
		entry,
	})
	vm := ctx.VM()
	vm.Set("failure", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"NotFoundError"}, "Failure", "lost"}))
	vm.Set("leaf", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"TimeoutError"}, "Leaf", "late"}))
	return ctx
}

// exceptionEntry is the entry of DOMException as a generated list has it.
func exceptionEntry() jsbinding.ExposedBinding {
	return jsbinding.ExposedBinding{
		Name: jsbinding.DOMExceptionName,
		Type: reflect.TypeFor[exception](),
		New: func(c *jsbinding.Ctx, impl any) goja.Value {
			return jsbinding.NewDOMException(c.VM(), impl.(exception).Name(), "said")
		},
	}
}

func TestExpose_AnInterfaceUnderDOMException(t *testing.T) {
	vm := failureCtx(exceptionEntry()).VM()
	for _, js := range []string{
		// The interface inherits from the runtime's, which is the global
		// still.
		`Object.getPrototypeOf(Failure.prototype) === DOMException.prototype && Object.getPrototypeOf(Failure) === DOMException`,
		`new DOMException("m", "AbortError").code === 20 && DOMException.prototype.constructor === DOMException`,
		// Through an interface that has no binding here.
		`Object.getPrototypeOf(Leaf.prototype) === DOMException.prototype && Object.getPrototypeOf(Leaf) === DOMException`,
		// An object of it is the runtime's exception, made by what the
		// entry of DOMException makes of the engine's object.
		`failure instanceof Failure && failure instanceof DOMException && failure instanceof Error`,
		`failure.name === "NotFoundError" && failure.message === "said" && failure.code === 8 && failure.detail === "lost"`,
		// It has nothing of its own but what an Error of the engine's has
		// (its stack).
		`Object.getPrototypeOf(failure) === Failure.prototype && Object.getOwnPropertyNames(failure).join() === Object.getOwnPropertyNames(new Error()).join()`,
		`Object.prototype.toString.call(failure) === "[object Failure]" && String(failure) === "NotFoundError: said"`,
		`leaf instanceof Leaf && leaf instanceof DOMException && !(leaf instanceof Failure) && leaf.code === 23 && leaf.detail === "late"`,
		// The members of the interface know its objects and no others.
		caught(`Object.getOwnPropertyDescriptor(Failure.prototype, "detail").get.call(new DOMException())`, `return e instanceof TypeError`),
		caught(`Object.getOwnPropertyDescriptor(Failure.prototype, "detail").get.call(leaf)`, `return e instanceof TypeError`),
		// One a script constructs, and one of a class that extends it.
		`(function () { var f = new Failure(); return f instanceof Failure && f instanceof DOMException && f.name === "AbortError" && f.code === 20 && f.detail === "constructed" && Object.getPrototypeOf(f) === Failure.prototype })()`,
		`(function () { class Mine extends Failure {}; var f = new Mine(); return f instanceof Mine && f instanceof Failure && f instanceof Error && f.name === "AbortError" && Object.getPrototypeOf(f) === Mine.prototype })()`,
	} {
		isTrue(t, vm, js)
	}
}

// The wrapper is the engine object's, both ways, as any wrapper is.
func TestExpose_AnExceptionOfAnInterfaceIsItsEngineObjects(t *testing.T) {
	ctx := failureCtx(exceptionEntry())
	vm := ctx.VM()
	impl := &engineFailure{engineException{"AbortError"}, "Failure", "mine"}
	first := jsbinding.WrapAs[failure](ctx, impl)
	if again := jsbinding.WrapAs[failure](ctx, impl); again != first {
		t.Errorf("the same engine object was wrapped twice")
	}
	if got := ctx.Unwrap(first); got != any(impl) {
		t.Errorf("unwrapped to %v, want the engine's object", got)
	}
	// As the interface it inherits from, it is the same object: not one
	// adopted for an exception no engine object was made into.
	if got := jsbinding.ToInterface[exception](jsbinding.DOMExceptionName)(ctx, first); got != exception(impl) {
		t.Errorf("as a DOMException it is %v, want the engine's object", got)
	}
	// What only has the prototype, or was made by DOMException for the
	// interface's constructor, is no object of the interface: it unwraps to
	// nothing of the engine's, and the interface's members refuse it.
	for _, js := range []string{
		`Object.create(Failure.prototype)`,
		`Reflect.construct(DOMException, ["m"], Failure)`,
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		if got := ctx.Unwrap(v); got != nil {
			t.Errorf("%s is the engine's %v", js, got)
		}
		isTrue(t, vm, caught(`Object.getOwnPropertyDescriptor(Failure.prototype, "detail").get.call(`+js+`)`, `return e instanceof TypeError`))
	}
}

// An object of an interface under DOMException is to be of the Go type the
// entry of DOMException has, which is asked to make the exception of it: one
// that is not is refused with a TypeError, as an object that is not of its
// own entry's type is, and is no Go panic. (A generated list cannot have
// one: the Go interface of such an interface has DOMException's methods.)
func TestExpose_AnObjectUnderDOMExceptionThatIsNotOfItsGoType(t *testing.T) {
	type detailed interface{ Detail() string }
	type loose struct{ detailed }
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		exceptionEntry(),
		{Name: "Loose", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[detailed](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			i.Constructor(0, func(goja.FunctionCall) any { return loose{} })
		}},
	})
	vm := ctx.VM()
	if err := vm.Set("wrap", func() goja.Value { return jsbinding.WrapAs[detailed](ctx, loose{}) }); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{`new Loose()`, `wrap()`} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%s: a Go panic, %v", call, p)
				}
			}()
			isTrue(t, vm, caught(call, `return e instanceof TypeError && /says it is interface "Loose" is not one: .* does not implement .*exception$/.test(e.message)`))
		}()
	}
}

// A later list that defines DOMException itself (Define) defines it, whether
// or not an earlier list had an interface inherit from the runtime's: that
// one keeps what it inherits from.
func TestExpose_ALaterListDefinesDOMException(t *testing.T) {
	for name, under := range map[string][]jsbinding.ExposedBinding{
		"nothing under the runtime's":      nil,
		"an interface under the runtime's": {{Name: "Failure", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}}},
	} {
		vm := goja.New()
		ctx := jsbinding.NewCtx(vm, fakeEnv{})
		if _, err := vm.RunString(`var runtimes = DOMException`); err != nil {
			t.Fatal(err)
		}
		ctx.Expose(append([]jsbinding.ExposedBinding{exceptionEntry()}, under...))
		defined := false
		ctx.Expose([]jsbinding.ExposedBinding{{Name: jsbinding.DOMExceptionName, Type: reflect.TypeFor[exception](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) { defined = true }}})
		if !defined {
			t.Errorf("%s: the later list's DOMException was not defined", name)
		}
		isTrue(t, vm, `DOMException !== runtimes`)
		if under != nil {
			isTrue(t, vm, `Object.getPrototypeOf(Failure.prototype) === runtimes.prototype && Object.getPrototypeOf(Failure) === runtimes`)
		}
	}
}

// An entry of DOMException that makes nothing of an engine object (a list
// written by hand) still has interfaces inherit from the runtime's, and an
// object of one is an exception that was told no name and no message.
func TestExpose_UnderADOMExceptionEntryWithoutNew(t *testing.T) {
	vm := failureCtx(jsbinding.ExposedBinding{Name: jsbinding.DOMExceptionName}).VM()
	for _, js := range []string{
		`Object.getPrototypeOf(Failure.prototype) === DOMException.prototype`,
		`failure instanceof Failure && failure instanceof DOMException && failure instanceof Error`,
		`failure.name === "Error" && failure.message === "" && failure.code === 0 && failure.detail === "lost"`,
	} {
		isTrue(t, vm, js)
	}
}

// What makes the exceptions is the first entry of DOMException the context
// was asked for, for an interface of a later list too, whose own entry makes
// others.
func TestExpose_TheFirstDOMExceptionEntryMakesTheExceptions(t *testing.T) {
	ctx := failureCtx(exceptionEntry())
	later := exceptionEntry()
	later.New = func(c *jsbinding.Ctx, _ any) goja.Value {
		return jsbinding.NewDOMException(c.VM(), "SyntaxError", "the later entry's")
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		later,
		{Name: "Late", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
	})
	vm := ctx.VM()
	vm.Set("late", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"NotFoundError"}, "Late", ""}))
	isTrue(t, vm, `late instanceof Late && late.name === "NotFoundError" && late.message === "said"`)
}

// The interface inherits from the DOMException the runtime made, whatever a
// script has made the global since.
func TestExpose_UnderDOMExceptionAfterAScriptReplacedTheGlobal(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	if _, err := vm.RunString(`var runtimes = DOMException; DOMException = function () {}`); err != nil {
		t.Fatal(err)
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		exceptionEntry(),
		{Name: "Failure", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
	})
	vm.Set("failure", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"NotFoundError"}, "Failure", "lost"}))
	for _, js := range []string{
		`Object.getPrototypeOf(Failure.prototype) === runtimes.prototype && Object.getPrototypeOf(Failure) === runtimes`,
		`failure instanceof runtimes && failure.code === 8`,
	} {
		isTrue(t, vm, js)
	}
}

// detailsOf answers for an object with named properties: its detail, under
// the name "said", and nothing else.
type detailsOf struct {
	vm *goja.Runtime
	of failure
}

func (d detailsOf) Get(key string) goja.Value {
	if key == "said" {
		return d.vm.ToValue(d.of.Detail())
	}
	return nil
}
func (d detailsOf) Set(string, goja.Value) bool { return false }
func (d detailsOf) Has(key string) bool         { return key == "said" }
func (d detailsOf) Delete(string) bool          { return false }
func (d detailsOf) Keys() []string              { return []string{"said"} }

// An interface under DOMException whose objects have indexed or named
// properties has them answer for those: such an object is a dynamic object,
// and no exception the runtime made, whatever its prototype inherits from.
func TestExpose_AnInterfaceUnderDOMExceptionWithNamedProperties(t *testing.T) {
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{
		exceptionEntry(),
		{Name: "Bag", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Instances(i, func(f failure, _ *jsbinding.OwnProperties) goja.DynamicObject { return detailsOf{c.VM(), f} })
		}},
	})
	vm := ctx.VM()
	vm.Set("bag", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"NotFoundError"}, "Bag", "kept"}))
	for _, js := range []string{
		`bag.said === "kept" && Object.keys(bag).join() === "said"`,
		`Object.getPrototypeOf(Bag.prototype) === DOMException.prototype && bag instanceof Bag`,
		caught(`bag.name`, `return e instanceof TypeError`),
	} {
		isTrue(t, vm, js)
	}
}

// A list that defines DOMException itself (Define) has made it an interface
// as any other, and one under it inherits from that: the runtime's is then
// not the global, and not what is inherited from.
func TestExpose_UnderADOMExceptionTheListDefines(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	if _, err := vm.RunString(`var runtimes = DOMException`); err != nil {
		t.Fatal(err)
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Failure", Parent: jsbinding.DOMExceptionName, Type: reflect.TypeFor[failure](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
		{Name: jsbinding.DOMExceptionName, Type: reflect.TypeFor[exception](), Define: func(*jsbinding.Ctx, *jsbinding.Interface) {}},
	})
	vm.Set("failure", jsbinding.WrapAs[failure](ctx, &engineFailure{engineException{"NotFoundError"}, "Failure", "lost"}))
	for _, js := range []string{
		`DOMException !== runtimes && Object.getPrototypeOf(Failure.prototype) === DOMException.prototype && Object.getPrototypeOf(Failure) === DOMException`,
		`failure instanceof DOMException && !(failure instanceof runtimes) && !(failure instanceof Error)`,
	} {
		isTrue(t, vm, js)
	}
}
