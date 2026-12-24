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
	} {
		isTrueOf(t, ctx, x, js)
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
