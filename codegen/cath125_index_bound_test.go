package codegen_test

// CATH-125: the indices an object has are 0 to length-1. An index outside them
// is not a property, and the engine's indexed getter is not asked for it.

import "testing"

// cath125IDL has a list, a list that also has names, one that inherits its
// indexed getter, one that inherits it and adds names of its own, one that can
// be assigned to by index, and one with nothing that counts its indices: by
// itself, under a parent whose indices are counted, and under one that has a
// named deleter. The last three are a list whose indices can be deleted, and
// two that inherit its deleter beside an indexed getter of their own.
const cath125IDL = `
[Exposed=Window] interface List {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface Kid : List {
  attribute DOMString own;
};
[Exposed=Window] interface Named {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  getter DOMString (DOMString name);
};
[Exposed=Window] interface NamedKid : List {
  getter DOMString (DOMString name);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface Writable {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  setter undefined (unsigned long index, DOMString value);
};
[Exposed=Window] interface Unbounded {
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface UnboundedKid : List {
  readonly attribute DOMString length;
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface Names {
  getter DOMString (DOMString name);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface UnboundedNames : Names {
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface Deletable {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  deleter undefined (unsigned long index);
};
[Exposed=Window] interface DeletableKid : Deletable {
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface DeletableUnbounded : Deletable {
  readonly attribute DOMString length;
  getter DOMString (unsigned long index);
};
`

// noLengthWarning is what the binding generator reports for an interface with
// an indexed getter whose indices nothing counts.
func noLengthWarning(iface string) string {
	return `warning: interface "` + iface + `": no "length" attribute counts its indexed properties — the getter is asked for every index`
}

// Only the interfaces nothing counts the indices of are reported.
func TestCATH125_NoLengthIsReported(t *testing.T) {
	_, diag := bindingsOf(t, cath125IDL)
	wantMessages(t, "bindings", diag,
		noLengthWarning("DeletableUnbounded"), noLengthWarning("Unbounded"), noLengthWarning("UnboundedKid"), noLengthWarning("UnboundedNames"))
}

// cath125Runner drives the generated bindings from JavaScript. Each fake
// records the indices its getter was asked for.
const cath125Runner = `package gen

import (
	"slices"
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeList struct {
	items []string
	asked []uint32
	own   string
}

func (l *fakeList) LengthAttr() uint32 { return uint32(len(l.items)) }
func (l *fakeList) Index(i uint32) string {
	l.asked = append(l.asked, i)
	if int(i) < len(l.items) {
		return l.items[i]
	}
	return "beyond"
}
func (l *fakeList) OwnAttr() string     { return l.own }
func (l *fakeList) SetOwnAttr(v string) { l.own = v }

// fakeNamed also has names, one of which reads as an index.
type fakeNamed struct{ *fakeList }

func (fakeNamed) SupportedNames() []string  { return []string{"5", "x"} }
func (fakeNamed) Named(name string) string { return "n:" + name }

// fakeNamedKid has the names, and records which of them it was told to delete.
type fakeNamedKid struct {
	fakeNamed
	deleted *[]string
}

func (k fakeNamedKid) DeleteNamed(name string) { *k.deleted = append(*k.deleted, name) }

type fakeWritable struct {
	*fakeList
	sets *[]string
}

func (w fakeWritable) SetIndex(i uint32, v string) {
	*w.sets = append(*w.sets, strconv.Itoa(int(i))+"="+v)
}

type fakeUnbounded struct{}

func (fakeUnbounded) Index(i uint32) string { return "i" + strconv.Itoa(int(i)) }

// fakeUnboundedKid is a list of two whose own length is not a number, so
// nothing counts its indices.
type fakeUnboundedKid struct{ fakeUnbounded }

func (fakeUnboundedKid) LengthAttr() uint32             { return 2 }
func (fakeUnboundedKid) UnboundedKidLengthAttr() string { return "two" }

// fakeUnboundedNames has every index, and names it is told to delete.
type fakeUnboundedNames struct {
	fakeUnbounded
	deleted *[]string
}

func (fakeUnboundedNames) SupportedNames() []string   { return []string{"1", "x"} }
func (fakeUnboundedNames) Named(name string) string  { return "n:" + name }
func (n fakeUnboundedNames) DeleteNamed(name string) { *n.deleted = append(*n.deleted, name) }

// fakeDeletable is a list of two that records the indices it is told to
// delete. Its own length is not a number for the interface that says so.
type fakeDeletable struct {
	*fakeList
	deleted *[]uint32
}

func (d fakeDeletable) Delete(i uint32)                   { *d.deleted = append(*d.deleted, i) }
func (fakeDeletable) DeletableUnboundedLengthAttr() string { return "two" }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	list := &fakeList{items: []string{"a", "b"}}
	vm.Set("list", ctx.Wrap(list, func() goja.DynamicObject { return newListBinding(ctx, list) }))
	kid := &fakeList{items: []string{"a", "b"}}
	vm.Set("kid", ctx.Wrap(kid, func() goja.DynamicObject { return newKidBinding(ctx, kid) }))
	named := fakeNamed{&fakeList{items: []string{"a", "b"}}}
	vm.Set("named", ctx.Wrap(named, func() goja.DynamicObject { return newNamedBinding(ctx, named) }))
	var deleted []string
	namedKid := fakeNamedKid{fakeNamed{&fakeList{items: []string{"a", "b"}}}, &deleted}
	vm.Set("nk", ctx.Wrap(namedKid, func() goja.DynamicObject { return newNamedKidBinding(ctx, namedKid) }))
	var sets []string
	writable := fakeWritable{&fakeList{items: []string{"a", "b"}}, &sets}
	vm.Set("w", ctx.Wrap(writable, func() goja.DynamicObject { return newWritableBinding(ctx, writable) }))
	vm.Set("u", ctx.Wrap(fakeUnbounded{}, func() goja.DynamicObject { return newUnboundedBinding(ctx, fakeUnbounded{}) }))
	vm.Set("uk", ctx.Wrap(fakeUnboundedKid{}, func() goja.DynamicObject { return newUnboundedKidBinding(ctx, fakeUnboundedKid{}) }))
	var unDeleted []string
	unNames := fakeUnboundedNames{deleted: &unDeleted}
	vm.Set("un", ctx.Wrap(unNames, func() goja.DynamicObject { return newUnboundedNamesBinding(ctx, unNames) }))

	var indicesDeleted []uint32
	for _, name := range []string{"d", "dk", "du"} {
		deletable := fakeDeletable{&fakeList{items: []string{"a", "b"}}, &indicesDeleted}
		mk := map[string]func() goja.DynamicObject{
			"d":  func() goja.DynamicObject { return newDeletableBinding(ctx, deletable) },
			"dk": func() goja.DynamicObject { return newDeletableKidBinding(ctx, deletable) },
			"du": func() goja.DynamicObject { return newDeletableUnboundedBinding(ctx, deletable) },
		}[name]
		vm.Set(name, ctx.Wrap(deletable, mk))
	}

	check := func(js string) {
		t.Helper()
		holds(t, vm, js)
	}
	// neverAsked fails if a getter was asked, since the last time, for an
	// index the object does not have.
	neverAsked := func(who string, l *fakeList) {
		t.Helper()
		if i := slices.IndexFunc(l.asked, func(i uint32) bool { return int(i) >= len(l.items) }); i >= 0 {
			t.Errorf("%s: the getter was asked for index %d of %d", who, l.asked[i], len(l.items))
		}
		l.asked = nil
	}

	// An index the list has is read as before.
	check("list[0] === 'a' && list[1] === 'b' && 1 in list")
	// One at or beyond its length is not a property.
	check("list[2] === undefined && list[4294967294] === undefined")
	check("!(2 in list) && !(4294967294 in list)")
	check("!Object.prototype.hasOwnProperty.call(list, 2)")
	// The keys are what they were.
	check("Object.keys(list).join() === '0,1,length'")
	// What is not a property is deleted by doing nothing; an index the list
	// has cannot be deleted.
	check("delete list[2] === true && delete list[0] === false && list[0] === 'a'")
	neverAsked("list", list)

	// The bound is the length now, not the length when the object was made.
	list.items = append(list.items, "c")
	check("list[2] === 'c' && 2 in list && list[3] === undefined")
	neverAsked("list, grown", list)
	list.items = list.items[:1]
	check("list[1] === undefined && !(1 in list)")
	neverAsked("list, shrunk", list)

	// The same through an indexed getter that is inherited.
	check("kid[1] === 'b' && kid[2] === undefined && !(2 in kid)")
	check("(kid.own = 'o', kid.own) === 'o'")
	neverAsked("kid", kid)

	// An index is never a name: one the object does not have is not looked up
	// among its names either.
	check("named[0] === 'a' && named.x === 'n:x'")
	check("named[5] === undefined && !(5 in named)")
	check("Object.keys(named).join() === '0,1,x,length'")
	neverAsked("named", named.fakeList)

	// Nor where the indexed getter is the parent's and the names are the
	// interface's own: the name "5" is not read, listed or deleted.
	check("nk[0] === 'a' && nk.x === 'n:x' && 'x' in nk")
	check("nk[5] === undefined && !(5 in nk) && !Object.keys(nk).includes('5')")
	check("delete nk[5] === true && delete nk[0] === false && delete nk.x === true")
	if !slices.Equal(deleted, []string{"x"}) {
		t.Errorf("the named deleter received %v, want [x]", deleted)
	}
	neverAsked("named kid", namedKid.fakeList)

	// Assigning to an index reaches the setter whatever the index is: that is
	// how an object is given an index it does not have.
	check("(w[7] = 'z', w[1] = 'y', w[7]) === undefined")
	if !slices.Equal(sets, []string{"7=z", "1=y"}) {
		t.Errorf("the indexed setter received %v, want [7=z 1=y]", sets)
	}
	neverAsked("writable", writable.fakeList)

	// With nothing that counts the indices, the getter is asked for each.
	check("u[9] === 'i9' && 9 in u")
	// Every index is one the object has, so none can be deleted. The parent
	// is not asked: one that counts its own indices would say an index past
	// its length is not there (uk), and one that deletes names would delete
	// the index as a name (un).
	check("delete u[9] === false")
	check("uk[2] === 'i2' && 2 in uk && delete uk[2] === false && delete uk[0] === false")
	check("un[1] === 'i1' && 1 in un && delete un[1] === false && delete un.x === true")
	if !slices.Equal(unDeleted, []string{"x"}) {
		t.Errorf("the named deleter under an uncounted list received %v, want [x]", unDeleted)
	}

	// An indexed deleter is told to delete an index, whether the interface
	// declares it or inherits it beside an indexed getter of its own, counted
	// or not, and whatever the index: one past the count of a counted
	// interface too.
	check("delete d[0] === true && delete dk[1] === true && delete dk[5] === true && delete du[0] === true && delete du[7] === true")
	if want := []uint32{0, 1, 5, 0, 7}; !slices.Equal(indicesDeleted, want) {
		t.Errorf("the indexed deleter received %v, want %v", indicesDeleted, want)
	}
}
`

func TestCATH125_IndexBoundEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath125IDL, cath125Runner)
}
