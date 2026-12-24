package codegen_test

// CATH-139: deleting a property an object does not have answers true. Web
// IDL's [[Delete]] for a legacy platform object refuses only a property the
// object has and that cannot be deleted, and an ordinary object's does the
// same. The generated Delete ended in `return false`, so `delete o.nope` was
// false, and threw in strict mode.

import "testing"

// cath139IDL has an interface with no special operations, one whose indices
// are counted, one with names and no deleter, one with names and a deleter,
// and a child of each. OwnNames has names of its own under a parent with
// none, and DeletableKid names of its own under a parent whose indexed
// deleter it inherits: what a child answers for itself is not the parent's to
// say is absent. Both and BagList have indices beside a named deleter, their
// own and an inherited one: an index is not a name for the deleter to take,
// though the object has a name that reads as one.
const cath139IDL = `
[Exposed=Window] interface Plain {
  const unsigned short K = 1;
  attribute DOMString own;
  undefined op();
};
[Exposed=Window] interface PlainKid : Plain { attribute DOMString more; };
[Exposed=Window] interface List {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface ListKid : List { attribute DOMString more; };
[Exposed=Window] interface Names {
  attribute DOMString own;
  getter DOMString (DOMString name);
};
[Exposed=Window] interface NamesKid : Names { attribute DOMString more; };
[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface BagKid : Bag { attribute DOMString more; };
[Exposed=Window] interface OwnNames : Plain {
  getter DOMString (DOMString name);
};
[Exposed=Window] interface Deletable {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  deleter undefined (unsigned long index);
};
[Exposed=Window] interface DeletableKid : Deletable {
  attribute DOMString more;
  getter DOMString (DOMString name);
};
[Exposed=Window] interface Both {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  getter DOMString (DOMString name);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface BagList : Bag {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
};
[Exposed=Window] interface IndexDeleter {
  deleter undefined (unsigned long index);
};
[Exposed=Window] interface IndexDeleterKid : IndexDeleter {
  getter DOMString (DOMString name);
  deleter undefined (DOMString name);
};
`

const cath139Runner = `package gen

import (
	"fmt"
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// thing is every interface of the test at once: a list of two, with the
// names "x" and "7". It writes down what it is told to delete.
type thing struct{ deleted *[]string }

func (thing) OwnAttr() string            { return "" }
func (thing) SetOwnAttr(string)          {}
func (thing) MoreAttr() string           { return "" }
func (thing) SetMoreAttr(string)         {}
func (thing) Op()                        {}
func (thing) LengthAttr() uint32         { return 2 }
func (thing) Index(i uint32) string      { return fmt.Sprint("i", i) }
func (thing) SupportedNames() []string   { return []string{"x", "7"} }
func (thing) Named(name string) string   { return "n:" + name }
func (t thing) DeleteNamed(name string)  { *t.deleted = append(*t.deleted, name) }
func (t thing) Delete(i uint32)          { *t.deleted = append(*t.deleted, fmt.Sprint("#", i)) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	var deleted []string
	for name, binding := range map[string]func(*thing) goja.Value{
		"plain":        func(o *thing) goja.Value { return jsbinding.WrapAs[Plain](ctx, o) },
		"plainKid":     func(o *thing) goja.Value { return jsbinding.WrapAs[PlainKid](ctx, o) },
		"list":         func(o *thing) goja.Value { return jsbinding.WrapAs[List](ctx, o) },
		"listKid":      func(o *thing) goja.Value { return jsbinding.WrapAs[ListKid](ctx, o) },
		"names":        func(o *thing) goja.Value { return jsbinding.WrapAs[Names](ctx, o) },
		"namesKid":     func(o *thing) goja.Value { return jsbinding.WrapAs[NamesKid](ctx, o) },
		"bag":          func(o *thing) goja.Value { return jsbinding.WrapAs[Bag](ctx, o) },
		"bagKid":       func(o *thing) goja.Value { return jsbinding.WrapAs[BagKid](ctx, o) },
		"ownNames":     func(o *thing) goja.Value { return jsbinding.WrapAs[OwnNames](ctx, o) },
		"deletable":    func(o *thing) goja.Value { return jsbinding.WrapAs[Deletable](ctx, o) },
		"deletableKid": func(o *thing) goja.Value { return jsbinding.WrapAs[DeletableKid](ctx, o) },
		"both":         func(o *thing) goja.Value { return jsbinding.WrapAs[Both](ctx, o) },
		"bagList":      func(o *thing) goja.Value { return jsbinding.WrapAs[BagList](ctx, o) },
		"indexKid":     func(o *thing) goja.Value { return jsbinding.WrapAs[IndexDeleterKid](ctx, o) },
	} {
		// Each object is its own impl, so each has its own wrapper.
		o := &thing{deleted: &deleted}
		vm.Set(name, binding(o))

		// A property the object does not have is deleted already: true, and
		// in strict mode nothing is thrown. No deleter is asked.
		holds(t, vm, "delete "+name+".nope === true")
		holds(t, vm, "(function () { 'use strict'; try { return delete "+name+".nope } catch (e) { return 'threw ' + e } })() === true")
	}
	// 4294967295 is not an array index (CATH-131): on a list it is a name the
	// object does not have.
	holds(t, vm, "delete list['4294967295'] === true && delete listKid['4294967295'] === true")
	// An index where nothing is indexed is such a name too.
	holds(t, vm, "delete plain[0] === true && delete plainKid[7] === true")
	// An index past the count is not there, and is not the name "7" for a
	// named deleter to be asked about, the interface's own or its parent's.
	holds(t, vm, "delete both[7] === true && delete bagList[7] === true")
	if len(deleted) != 0 {
		t.Errorf("deleting what is not there asked a deleter: %v", deleted)
	}

	// A member is not deleted, its own or one it inherits. It is the
	// prototype's and no property of the object (CATH-176), so deleting it
	// from the object is deleting what is not there: true, and the member is
	// where it was. When every member was the object's own, each of these
	// was false. No deleter is asked about a member's name (below).
	holds(t, vm, "delete plain.own === true && delete plain.op === true && delete plain.K === true")
	holds(t, vm, "'own' in plain && typeof plain.op === 'function' && plain.K === 1")
	holds(t, vm, "delete plainKid.own === true && delete plainKid.more === true && delete plainKid.op === true")
	holds(t, vm, "'own' in plainKid && 'more' in plainKid && typeof plainKid.op === 'function'")
	holds(t, vm, "delete list.length === true && delete listKid.length === true && delete listKid.more === true")
	holds(t, vm, "list.length === 2 && 'length' in listKid && 'more' in listKid")
	holds(t, vm, "delete ownNames.own === true && delete bagKid.more === true && delete deletableKid.more === true")
	holds(t, vm, "'own' in ownNames && 'more' in bagKid && 'more' in deletableKid")
	// An index the object has is not deleted, and one past its count is not
	// there.
	holds(t, vm, "delete list[0] === false && delete list[1] === false && delete list[2] === true")
	holds(t, vm, "delete listKid[0] === false && delete listKid[2] === true")
	holds(t, vm, "delete both[0] === false && delete bagList[1] === false")
	// A name the object has is not deleted where there is no deleter.
	// A member the object's names are beside is the prototype's, as above.
	holds(t, vm, "delete names.x === false && delete namesKid.x === false && delete names.own === true && 'own' in names")
	holds(t, vm, "delete ownNames.x === false && delete deletableKid.x === false")
	if len(deleted) != 0 {
		t.Errorf("a deleter was asked where there is none to ask: %v", deleted)
	}
	// Where there is one, it is asked: for a name, and for an index, by the
	// interface that declares it and by one that inherits it.
	holds(t, vm, "delete bag.x === true && delete bagKid.x === true")
	holds(t, vm, "delete deletable[0] === true && delete deletableKid[1] === true")
	holds(t, vm, "delete both.x === true && delete bagList.x === true")
	// Where nothing is read by index, a name that reads as one is a name: the
	// deleter of names takes it, and the inherited one of indices what is
	// left.
	holds(t, vm, "delete indexKid[7] === true && delete indexKid[3] === true")
	if want := []string{"x", "x", "#0", "#1", "x", "x", "7", "#3"}; !slices.Equal(deleted, want) {
		t.Errorf("deleters were asked for %v, want %v", deleted, want)
	}
}
`

func TestCATH139_DeletingWhatIsNotThere(t *testing.T) {
	runGeneratedJS(t, cath139IDL, cath139Runner)
}
