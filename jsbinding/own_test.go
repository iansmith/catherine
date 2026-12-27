package jsbinding_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-178: an object with indexed or named properties is a dynamic object,
// which has nowhere of its own to keep a property a script gives it. What it
// answers for itself is given an OwnProperties, which keeps them, and says
// what the object's prototypes have: Web IDL's named property visibility
// algorithm asks both.

// shelf is an engine object with named properties, and shelfNames what a
// wrapper of it answers for itself: a name the engine has that nothing hides,
// then what a script gave the object.
type shelf struct{ names []string }

type shelved interface{ Names() []string }

func (s *shelf) Names() []string { return s.names }

type shelfNames struct {
	vm   *goja.Runtime
	impl shelved
	own  *jsbinding.OwnProperties
}

func (b shelfNames) visible(key string) bool {
	return slices.Contains(b.impl.Names(), key) && !b.own.Has(key) && !b.own.Inherited(key)
}
func (b shelfNames) Get(key string) goja.Value {
	if b.visible(key) {
		return b.vm.ToValue("named " + key)
	}
	return b.own.Get(key)
}
func (b shelfNames) Set(key string, val goja.Value) bool { return b.own.Set(key, val) }
func (b shelfNames) Has(key string) bool                 { return b.visible(key) || b.own.Has(key) }
func (b shelfNames) Delete(key string) bool              { return b.own.Delete(key) }
func (b shelfNames) Keys() []string {
	var keys []string
	for _, name := range b.impl.Names() {
		if b.visible(name) {
			keys = append(keys, name)
		}
	}
	return append(keys, b.own.Keys()...)
}

// shelfCtx is a context that knows Shelf, whose objects have named
// properties, and its prototype has the attribute label, whose getter says
// when it is called.
func shelfCtx(t *testing.T, labelRead *int) *jsbinding.Ctx {
	t.Helper()
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{{
		Name: "Shelf", Type: reflect.TypeFor[shelved](),
		Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "label", func(shelved) goja.Value {
				*labelRead++
				return c.VM().ToValue("the attribute")
			}, nil)
			jsbinding.Instances(i, func(impl shelved, own *jsbinding.OwnProperties) goja.DynamicObject {
				return shelfNames{c.VM(), impl, own}
			})
		},
	}})
	return ctx
}

func TestOwnProperties_KeepsWhatAScriptGivesTheObject(t *testing.T) {
	var read int
	ctx := shelfCtx(t, &read)
	x := jsbinding.WrapAs[shelved](ctx, &shelf{names: []string{"a", "b"}})
	for _, js := range []string{
		`x.a === "named a" && Object.keys(x).join() === "a,b"`,
		// A property the object is given is its own, after its names, in the
		// order they were made.
		`(x.second = 2, x.first = 1, Object.keys(x).join()) === "a,b,second,first"`,
		`x.second === 2 && x.hasOwnProperty("second") && "second" in x`,
		`Object.getOwnPropertyDescriptor(x, "first").value === 1`,
		// Assigned again, it keeps its place.
		`(x.second = "again", Object.keys(x).join()) === "a,b,second,first"`,
		`x.second === "again"`,
		// Deleted, it is gone; and deleting what is not there is no refusal.
		`delete x.second && !("second" in x) && Object.keys(x).join() === "a,b,first"`,
		`delete x.second && delete x.never`,
		// Made again, it is the newest.
		`(x.second = 3, Object.keys(x).join()) === "a,b,first,second"`,
		`x.never === undefined && !x.hasOwnProperty("never")`,
		// Defined again with no value, it keeps the one it has; and one
		// that is made with none is undefined.
		`(Object.defineProperty(x, "first", {}), x.first) === 1 && Object.keys(x).join() === "a,b,first,second"`,
		`(Object.defineProperty(x, "bare", {}), x.bare) === undefined && x.hasOwnProperty("bare")`,
	} {
		isTrueOf(t, ctx, x, js)
	}
}

// While what answers for an object is being made there is no object yet, and
// it inherits nothing.
func TestOwnProperties_BeforeTheObjectIsMade(t *testing.T) {
	asked := false
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{{
		Name: "Shelf", Type: reflect.TypeFor[shelved](),
		Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Instances(i, func(impl shelved, o *jsbinding.OwnProperties) goja.DynamicObject {
				asked = true
				if o.Inherited("toString") {
					t.Error("Inherited: there is a toString before there is an object")
				}
				if o.SetInherited("__proto__", c.VM().NewObject()) {
					t.Error("SetInherited: a setter was called before there is an object")
				}
				return shelfNames{c.VM(), impl, o}
			})
		},
	}})
	jsbinding.WrapAs[shelved](ctx, &shelf{})
	if !asked {
		t.Error("nothing was asked")
	}
}

// An assignment the object leaves to its prototypes calls the setter they
// have under the key, for the object; and is refused where they have none.
func TestOwnProperties_SetInherited(t *testing.T) {
	var read int
	var own *jsbinding.OwnProperties
	ctx := newCtx()
	ctx.Expose([]jsbinding.ExposedBinding{{
		Name: "Shelf", Type: reflect.TypeFor[shelved](),
		Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "label", func(shelved) goja.Value {
				read++
				return c.VM().ToValue("the attribute")
			}, nil)
			jsbinding.Instances(i, func(impl shelved, o *jsbinding.OwnProperties) goja.DynamicObject {
				own = o
				return shelfNames{c.VM(), impl, o}
			})
		},
	}})
	vm := ctx.VM()
	vm.Set("x", jsbinding.WrapAs[shelved](ctx, &shelf{}))
	vm.Set("setInherited", func(key string, val goja.Value) bool { return own.SetInherited(key, val) })
	for _, js := range []string{
		// The setter of an accessor, on any object the object inherits from,
		// with the object as this and the value as it was given.
		`var got = []; Object.defineProperty(Shelf.prototype, "near", {set: function (v) { got.push([this === x, v]) }, configurable: true}); true`,
		`Object.defineProperty(Object.prototype, "far", {set: function (v) { got.push([this === x, v]) }, configurable: true}); true`,
		`var v = {}; setInherited("near", v) === true && got.length === 1 && got[0][0] === true && got[0][1] === v`,
		`setInherited("far", 7) === true && got.length === 2 && got[1][0] === true && got[1][1] === 7`,
		// The nearest property under the key is the whole answer.
		`Object.defineProperty(Shelf.prototype, "far", {get: function () { return 1 }, configurable: true}); setInherited("far", 8) === false && got.length === 2`,
		`delete Shelf.prototype.far && setInherited("far", 9) === true && got[2][1] === 9`,
		// An accessor with no setter, a property with a value, and nothing.
		`setInherited("label", "l") === false`,
		`Shelf.prototype.plain = 1; setInherited("plain", 2) === false && Shelf.prototype.plain === 1`,
		`setInherited("toString", 2) === false && setInherited("never", 2) === false && !("never" in x)`,
		// A property with a value has no setter, whatever a script has had
		// every object inherit under the name set.
		`Object.defineProperty(Object.prototype, "set", {value: function () { got.push("fooled") }, configurable: true}); var n = got.length; setInherited("plain", 3) === false && got.length === n && delete Object.prototype.set`,
		// What the setter throws is thrown.
		`Object.defineProperty(Shelf.prototype, "bad", {set: function () { throw new RangeError("no") }}); var threw; try { setInherited("bad", 1) } catch (e) { threw = e } threw instanceof RangeError`,
		// A script that replaced what an object is asked with changes none of it.
		`Object.getPrototypeOf = Object.getOwnPropertyDescriptor = Reflect.apply = Reflect.getPrototypeOf = Reflect.getOwnPropertyDescriptor = Function.prototype.call = Function.prototype.apply = function () { throw new Error("replaced") }; true`,
		`setInherited("near", "again") === true && got.length === 4 && got[3][1] === "again" && setInherited("label", 1) === false`,
		// With no prototype there is none.
		`Object.setPrototypeOf(x, null); setInherited("near", 1) === false`,
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Errorf("%s: %v", js, err)
		} else if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}
	if read != 0 {
		t.Errorf("a getter was called %d times: none is to be", read)
	}
}

// A list of keys that was given out is what the object had then: a script
// that deletes what it is listing (for-in) is still shown the rest.
func TestOwnProperties_KeysGivenOutAreNotChanged(t *testing.T) {
	var own jsbinding.OwnProperties
	for _, key := range []string{"a", "b", "c"} {
		own.Set(key, nil)
	}
	before := own.Keys()
	own.Delete("a")
	own.Set("d", nil)
	if got := strings.Join(before, ","); got != "a,b,c" {
		t.Errorf("the keys given out before the delete = %q, want a,b,c", got)
	}
	if got := strings.Join(own.Keys(), ","); got != "b,c,d" {
		t.Errorf("the keys after = %q, want b,c,d", got)
	}
}

// Each object has its own.
func TestOwnProperties_AreOneObjects(t *testing.T) {
	var read int
	ctx := shelfCtx(t, &read)
	ctx.VM().Set("y", jsbinding.WrapAs[shelved](ctx, &shelf{}))
	x := jsbinding.WrapAs[shelved](ctx, &shelf{})
	isTrueOf(t, ctx, x, `(x.mine = 1, y.mine) === undefined && Object.keys(y).length === 0`)
}

// What the object's prototypes have is asked of the prototypes it has now,
// and no getter is called to find out.
func TestOwnProperties_Inherited(t *testing.T) {
	var read int
	ctx := shelfCtx(t, &read)
	x := jsbinding.WrapAs[shelved](ctx, &shelf{names: []string{"label", "toString", "constructor", "free", "late"}})
	for _, js := range []string{
		// A member of the interface, what Object.prototype has, and the
		// prototype's constructor each hide the name.
		`Object.keys(x).join() === "free,late"`,
		`typeof x.toString === "function" && x.constructor === Shelf && x.free === "named free"`,
		`!x.hasOwnProperty("label") && !x.hasOwnProperty("constructor")`,
		// So does what a script gives a prototype, while it is there.
		`(Shelf.prototype.late = "proto", x.late) === "proto" && Object.keys(x).join() === "free"`,
		`delete Shelf.prototype.late && x.late === "named late"`,
		// And the prototypes are the ones the object has now.
		`(Object.setPrototypeOf(x, {free: "other"}), x.free) === "other" && x.label === "named label"`,
		`(Object.setPrototypeOf(x, null), Object.keys(x).join()) === "label,toString,constructor,free,late"`,
	} {
		isTrueOf(t, ctx, x, js)
	}
	if read != 0 {
		t.Errorf("the getter of label was called %d times to find out whether a prototype has it", read)
	}
}

// What hides a name of an object is what the interface it is of was given,
// and what the interfaces above that one were: an attribute or an operation,
// its own or inherited. A member of another interface hides nothing. So do
// the prototype's constructor and what Object.prototype has: Web IDL's named
// property visibility algorithm asks every prototype (step 5), where the
// runtime once asked only for the members.
func TestOwnProperties_WhatAnInterfacesMembersHide(t *testing.T) {
	ctx := newCtx()
	get := func(shelved) goja.Value { return goja.Undefined() }
	call := func(shelved, goja.FunctionCall) goja.Value { return goja.Undefined() }
	names := func(c *jsbinding.Ctx, i *jsbinding.Interface) {
		jsbinding.Instances(i, func(impl shelved, own *jsbinding.OwnProperties) goja.DynamicObject {
			return shelfNames{c.VM(), impl, own}
		})
	}
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Kid", Parent: "Base", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "own", get, nil)
			jsbinding.Operation(i, "does", 0, call)
		}},
		{Name: "Base", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "inherited", get, func(shelved, goja.Value) {})
			jsbinding.Operation(i, "runs", 0, call)
			names(c, i)
		}},
		{Name: "Apart", Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "apart", get, nil)
			names(c, i)
		}},
	})
	all := []string{"own", "does", "inherited", "runs", "apart", "", "Own", "constructor", "toString"}
	for iface, shown := range map[string]string{
		"Kid":   "apart,,Own",
		"Base":  "own,does,apart,,Own",
		"Apart": "own,does,inherited,runs,,Own",
	} {
		x := jsbinding.WrapAs[shelved](ctx, &shelfOf{shelf{names: all}, iface})
		isTrueOf(t, ctx, x, fmt.Sprintf("Object.keys(x).join() === %q", shown))
	}
}

// shelfOf is a shelf that says which interface it is.
type shelfOf struct {
	shelf
	iface string
}

func (n *shelfOf) InterfaceName() string { return n.iface }

// CATH-178: an interface with a named property setter is given it
// (NamedSetter), and an assignment to an attribute's name on an object of the
// interface, or of one that inherits from it, is the setter's: of an
// attribute the interface has, or of one an ancestor without the setter has.
// A read only attribute of an interface that has the setter has a setter
// function for it; an ancestor's does not.
func TestNamedSetter_IsGivenTheNamesOfAttributes(t *testing.T) {
	type (
		plain interface{ Plain() }
		other interface{ Other() }
		store interface {
			plain
			Store()
		}
	)
	var heard []string
	said := func(what string) func(any, goja.Value) {
		return func(_ any, v goja.Value) { heard = append(heard, what+"="+v.String()) }
	}
	ctx := newCtx()
	vm := ctx.VM()
	value := func(any) goja.Value { return vm.ToValue("the attribute") }
	ctx.Expose([]jsbinding.ExposedBinding{
		{Name: "Plain", Type: reflect.TypeFor[plain](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "label", func(p plain) goja.Value { return value(p) }, func(p plain, v goja.Value) { said("label")(p, v) })
			jsbinding.Attribute(i, "tag", func(p plain) goja.Value { return value(p) }, nil)
		}},
		{Name: "Store", Parent: "Plain", Type: reflect.TypeFor[store](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.NamedSetter(i, func(s store, name string, v goja.Value) { heard = append(heard, "named "+name+"="+v.String()) })
			jsbinding.Attribute(i, "size", func(s store) goja.Value { return value(s) }, nil)
		}},
		{Name: "Crate", Parent: "Store", Type: reflect.TypeFor[store](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.Attribute(i, "lid", func(s store) goja.Value { return value(s) }, nil)
		}},
		// Another interface with a named setter, and nothing of Plain's.
		{Name: "Other", Type: reflect.TypeFor[other](), Define: func(c *jsbinding.Ctx, i *jsbinding.Interface) {
			jsbinding.NamedSetter(i, func(o other, name string, v goja.Value) { heard = append(heard, "other "+name+"="+v.String()) })
		}},
	})
	vm.Set("o", jsbinding.WrapAs[other](ctx, kept{"Other"}))
	vm.Set("p", jsbinding.WrapAs[plain](ctx, kept{"Plain"}))
	vm.Set("s", jsbinding.WrapAs[plain](ctx, kept{"Store"}))
	vm.Set("c", jsbinding.WrapAs[plain](ctx, kept{"Crate"}))
	vm.Set("said", func() string {
		was := strings.Join(heard, " ")
		heard = nil
		return was
	})
	for _, js := range []string{
		`var set = function (I, k) { return Object.getOwnPropertyDescriptor(I.prototype, k).set }; true`,
		`(p.label = 1, said()) === "label=1"`,
		`(s.label = 2, said()) === "named label=2" && (c.label = 3, said()) === "named label=3"`,
		`(s.size = 4, c.size = 5, c.lid = 6, said()) === "named size=4 named size=5 named lid=6"`,
		`s.label === "the attribute" && s.size === "the attribute"`,
		// A read only attribute has a setter where the interface has the
		// named one, and not above it.
		`typeof set(Store, "size") === "function" && typeof set(Crate, "lid") === "function" && set(Plain, "tag") === undefined`,
		`(function () { "use strict"; try { s.tag = 7 } catch (e) { return e instanceof TypeError && said() === "" } })()`,
		// The accessor goes by the object it is called on, and is for an
		// object of its interface. (Called so, Web IDL has it set the
		// attribute of c too: it cannot tell the call from an assignment,
		// which is the named setter's. CATH-193.)
		`(set(Plain, "label").call(c, 8), set(Plain, "label").call(p, 9), said()) === "named label=8 label=9"`,
		// An object of another interface is none of its, whatever named
		// setter that object has, and that setter is not called.
		`(function () { try { set(Plain, "label").call(o, 1) } catch (e) { return e instanceof TypeError && said() === "" } })()`,
		`[{}, undefined, 1].every(function (v) { try { set(Plain, "label").call(v, 1) } catch (e) { return e instanceof TypeError } })`,
		`(function () { try { set(Store, "size").call(p, 1) } catch (e) { return e instanceof TypeError && said() === "" } })()`,
		`set(Store, "size").name === "set size" && set(Store, "size").length === 1`,
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Errorf("%s: %v", js, err)
		} else if v.Export() != true {
			t.Errorf("%s: got %v, want true", js, v)
		}
	}
}

// kept is an engine object that says which interface it is of, and is every
// one of the test's.
type kept struct{ is string }

func (k kept) InterfaceName() string { return k.is }
func (kept) Plain()                  {}
func (kept) Store()                  {}
func (kept) Other()                  {}
