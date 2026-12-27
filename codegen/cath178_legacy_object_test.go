package codegen_test

import (
	"strings"
	"testing"
)

// CATH-178: an object with indexed or named properties answers as one legacy
// platform object. Web IDL has one answer for the whole object to what its
// own properties are, what an assignment does and what a delete does (the
// internal methods of a legacy platform object): which getter, setter and
// deleter apply is decided over the interface's inheritance, wherever each is
// declared, and no ancestor is asked.
//
// The interfaces are the shapes the ticket names: one with its own getters
// (Own), a child that inherits both (Kid), a child with its own indexed
// getter over a parent's named operations (C over P), a child with its own
// named deleter over a parent's named getter (D over G), and the shape of
// HTMLFormControlsCollection, a child that declares the named getter and
// inherits the indexed one (FormColl over Coll). OverKid inherits being
// [LegacyOverrideBuiltIns], and Leaf a setter and a deleter whose methods Mid
// had to name for itself, Top having operations under the usual names.
const cath178IDL = `
[Exposed=Window] interface Own {
  getter DOMString? item(unsigned long index);
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
  deleter undefined (DOMString name);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface Kid : Own {
  attribute DOMString extra;
  const unsigned short KIND = 7;
  static undefined made();
};
[Exposed=Window] interface P {
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface C : P {
  getter DOMString? (unsigned long index);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface Sack : P {
  undefined setNamed(long a);
  attribute DOMString mine;
};
[Exposed=Window] interface G {
  getter DOMString? (DOMString name);
};
[Exposed=Window] interface D : G {
  deleter undefined (DOMString name);
};
[Exposed=Window] interface Coll {
  getter DOMString? item(unsigned long index);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface FormColl : Coll {
  getter DOMString? namedItem(DOMString name);
};
[Exposed=Window, LegacyOverrideBuiltIns] interface Over {
  getter DOMString? (DOMString name);
  readonly attribute DOMString tag;
};
[Exposed=Window] interface OverKid : Over {};
[Exposed=Window, LegacyOverrideBuiltIns] interface Form {
  getter DOMString? (DOMString name);
  attribute DOMString action;
  undefined submit();
};
[Exposed=Window, LegacyOverrideBuiltIns] interface Filled {
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
  attribute DOMString action;
};
[Exposed=Window] interface Above { attribute DOMString label; };
[Exposed=Window] interface Setting : Above {
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface SettingKid : Setting {};
[Exposed=Window] interface Holder { [PutForwards=label] readonly attribute Above thing; };
[Exposed=Window] interface Slots {
  getter DOMString? (unsigned long index);
  setter undefined (unsigned long index, DOMString value);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface IndexDeleted {
  getter DOMString? (DOMString name);
  deleter undefined (unsigned long index);
};
[Exposed=Window] interface Top {
  undefined setNamed(long a);
  undefined deleteNamed(long a);
};
[Exposed=Window] interface Mid : Top {
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
  deleter undefined (DOMString name);
};
[Exposed=Window] interface Leaf : Mid {};
[Exposed=Window, LegacyUnenumerableNamedProperties] interface Quiet {
  getter DOMString? (DOMString name);
};
`

// cath178Fakes is the engine every runner below has. make(kind, name...) is a
// new object of the interface kind: its indices are 0 and 1 (i0, i1), and its
// names are 0, 7, x, length and item, then the ones given; the value of a
// name is n and the name. said() is the setters and deleters the engine was
// called with since the row began. name(o, n) has the engine behind o support
// the name n from then on. d(o, key) is the value of o's own property key, or
// none.
const cath178Fakes = `package gen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

var heard []string

type fakeKeyed struct {
	is    string
	idx   []string
	names []string
	vals  []string
	thing *fakeKeyed
}

func (k *fakeKeyed) InterfaceName() string { return k.is }
func (k *fakeKeyed) Index(i uint32) *string {
	if int(i) < len(k.idx) {
		return &k.idx[i]
	}
	return nil
}
func (k *fakeKeyed) LengthAttr() uint32 { return uint32(len(k.idx)) }
func (k *fakeKeyed) Named(name string) *string {
	if i := slices.Index(k.names, name); i >= 0 {
		return &k.vals[i]
	}
	return nil
}
func (k *fakeKeyed) SupportedNames() []string { return k.names }
func (k *fakeKeyed) SetNamed(name, v string) {
	heard = append(heard, fmt.Sprintf("SetNamed(%s,%s)", name, v))
	if i := slices.Index(k.names, name); i >= 0 {
		k.vals[i] = v
		return
	}
	k.names, k.vals = append(k.names, name), append(k.vals, v)
}
func (k *fakeKeyed) DeleteNamed(name string) {
	heard = append(heard, fmt.Sprintf("DeleteNamed(%s)", name))
	if i := slices.Index(k.names, name); i >= 0 {
		k.names, k.vals = slices.Delete(k.names, i, i+1), slices.Delete(k.vals, i, i+1)
	}
}
func (k *fakeKeyed) ExtraAttr() string   { return "the attribute" }
func (k *fakeKeyed) SetExtraAttr(string) { heard = append(heard, "SetExtraAttr") }
func (k *fakeKeyed) TagAttr() string     { return "the attribute" }
func (k *fakeKeyed) SackSetNamed(int32)  { heard = append(heard, "SackSetNamed") }
func (k *fakeKeyed) MineAttr() string    { return "the attribute" }
func (k *fakeKeyed) ActionAttr() string  { return "the attribute" }
func (k *fakeKeyed) SetActionAttr(v string) {
	heard = append(heard, fmt.Sprintf("SetActionAttr(%s)", v))
}
func (k *fakeKeyed) LabelAttr() string { return "the attribute" }

// ThingAttr is the Setting a Holder has, each time the same one.
func (k *fakeKeyed) ThingAttr() Above {
	if k.thing == nil {
		k.thing = &fakeKeyed{is: "Setting"}
	}
	return k.thing
}
func (k *fakeKeyed) SetLabelAttr(v string) {
	heard = append(heard, fmt.Sprintf("SetLabelAttr(%s)", v))
}
func (k *fakeKeyed) SetIndex(i uint32, v string) {
	heard = append(heard, fmt.Sprintf("SetIndex(%d,%s)", i, v))
}
func (k *fakeKeyed) Submit()         {}
func (k *fakeKeyed) Delete(i uint32) { heard = append(heard, fmt.Sprintf("Delete(%d)", i)) }
func (k *fakeKeyed) SetMineAttr(string)  { heard = append(heard, "SetMineAttr") }

// fakeLeaf is a Leaf: Top's operations have the usual names of a named
// setter's and deleter's methods, and Mid's setter and deleter their own.
type fakeLeaf struct{ names []string }

func (l *fakeLeaf) InterfaceName() string     { return "Leaf" }
func (l *fakeLeaf) SetNamed(a int32)          { heard = append(heard, fmt.Sprintf("SetNamed(%d)", a)) }
func (l *fakeLeaf) DeleteNamed(a int32)       { heard = append(heard, fmt.Sprintf("DeleteNamed(%d)", a)) }
func (l *fakeLeaf) SupportedNames() []string  { return l.names }
func (l *fakeLeaf) Named(name string) *string { return &name }
func (l *fakeLeaf) MidSetNamed(name, v string) {
	heard = append(heard, fmt.Sprintf("MidSetNamed(%s,%s)", name, v))
}
func (l *fakeLeaf) MidDeleteNamed(name string) {
	heard = append(heard, fmt.Sprintf("MidDeleteNamed(%s)", name))
}

func (k *fakeKeyed) support(name string) {
	k.names, k.vals = append(k.names, name), append(k.vals, "n"+name)
}

func wrapKeyed(ctx *jsbinding.Ctx, k *fakeKeyed) goja.Value {
	switch k.is {
	case "Own", "Kid":
		return jsbinding.WrapAs[Own](ctx, k)
	case "P", "C", "Sack":
		return jsbinding.WrapAs[P](ctx, k)
	case "G", "D":
		return jsbinding.WrapAs[G](ctx, k)
	case "Coll", "FormColl":
		return jsbinding.WrapAs[Coll](ctx, k)
	case "Over", "OverKid":
		return jsbinding.WrapAs[Over](ctx, k)
	case "Form":
		return jsbinding.WrapAs[Form](ctx, k)
	case "Filled":
		return jsbinding.WrapAs[Filled](ctx, k)
	case "Above", "Setting", "SettingKid":
		return jsbinding.WrapAs[Above](ctx, k)
	case "Holder":
		return jsbinding.WrapAs[Holder](ctx, k)
	case "Slots":
		return jsbinding.WrapAs[Slots](ctx, k)
	case "IndexDeleted":
		return jsbinding.WrapAs[IndexDeleted](ctx, k)
	case "Quiet":
		return jsbinding.WrapAs[Quiet](ctx, k)
	}
	panic("no interface " + k.is)
}

// runRows runs each row in a new engine state of said, and compares what it
// gives, or the name of the error it throws, with want.
func runRows(t *testing.T, rows []struct{ js, want string }) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("make", func(call goja.FunctionCall) goja.Value {
		k := &fakeKeyed{is: call.Argument(0).String(), idx: []string{"i0", "i1"}}
		for _, name := range []string{"0", "7", "x", "length", "item"} {
			k.support(name)
		}
		for _, name := range call.Arguments[1:] {
			k.support(name.String())
		}
		return wrapKeyed(ctx, k)
	})
	vm.Set("makeLeaf", func(names ...string) goja.Value { return jsbinding.WrapAs[Top](ctx, &fakeLeaf{names}) })
	vm.Set("name", func(o goja.Value, name string) { ctx.Unwrap(o).(*fakeKeyed).support(name) })
	vm.Set("said", func() string { return strings.Join(heard, " ") })
	if _, err := vm.RunString("function d(o, key) { var p = Object.getOwnPropertyDescriptor(o, key); return p === undefined ? 'none' : 'value' in p ? String(p.value) : 'accessor' }"); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		heard = nil
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(row.js) + ")) } catch (e) { return e instanceof Error ? e.name : 'threw ' + e } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if got.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, got, row.want)
		}
	}
}
`

const cath178Runner = cath178Fakes + `
func TestE2E(t *testing.T) {
	runRows(t, []struct{ js, want string }{
		// An interface with its own getters. The own properties are the
		// indices the object has, then the names nothing hides: 0 and 7 are
		// indices here and never names, and length and item are the
		// prototype's.
		{"var o = make('Own'); Object.keys(o).join()", "0,1,x"},
		{"Reflect.ownKeys(make('Own')).join()", "0,1,x"},
		{"var o = make('Own'); [o[0], o[1], o[5], o[7], o.x, o.length, typeof o.item].join()", "i0,i1,,,nx,2,function"},
		// An index the object does not have is no property of it.
		{"var o = make('Own'); [d(o, 0), d(o, 5), d(o, 7), d(o, 'x'), d(o, 'length'), d(o, 'absent')].join()", "i0,none,none,nx,none,none"},
		{"var o = make('Own'); [0 in o, 5 in o, 7 in o, 'x' in o, 'length' in o].join()", "true,false,false,true,true"},
		{"var o = make('Own'); [o.hasOwnProperty(1), o.hasOwnProperty(5), o.hasOwnProperty('x'), o.hasOwnProperty('length'), o.hasOwnProperty('item')].join()", "true,false,true,false,false"},
		{"var o = make('Own'); [o.propertyIsEnumerable(0), o.propertyIsEnumerable(5), o.propertyIsEnumerable('x'), o.propertyIsEnumerable('absent')].join()", "true,false,true,false"},
		// [[Delete]]: of an index the object has is refused and of one it has
		// not is done, and the named deleter is asked of neither; of a name
		// that is hidden, or that the object has not, is an ordinary delete.
		{"var o = make('Own'); [delete o[0], delete o[5], delete o[7], delete o.absent, delete o.length, o.length, said()].join()", "false,true,true,true,true,2,"},
		{"(function () { 'use strict'; delete make('Own')[0] })()", "TypeError"},
		{"var o = make('Own'); [delete o.x, 'x' in o, said()].join()", "true,false,DeleteNamed(x)"},
		// [[Set]]: the named setter is given every name, an index too where
		// there is no indexed setter (step 1.2), and a name the prototype has.
		{"var o = make('Own'); o.y = 'wy'; [o.y, said()].join()", "wy,SetNamed(y,wy)"},
		{"var o = make('Own'); o[0] = 'w0'; [o[0], said()].join()", "i0,SetNamed(0,w0)"},
		{"var o = make('Own'); o.item = 'w'; [typeof o.item, said()].join()", "function,SetNamed(item,w)"},
		{"var o = make('Own'); o.length = 9; [o.length, said()].join()", "2,SetNamed(length,9)"},
		{"var o = make('Own'); Object.defineProperty(o, 'q', {value: 'dq'}); [o.q, said()].join()", "dq,SetNamed(q,dq)"},
		{"Object.prototype.toString.call(make('Own'))", "[object Own]"},
		// [[PreventExtensions]] is refused.
		{"Object.preventExtensions(make('Own'))", "TypeError"},

		// A child that inherits both answers the same, and what hides a name
		// is what the prototypes of the object itself have: extra is the
		// child's attribute, and a name of the parent's objects.
		{"var o = make('Kid', 'extra'); [Object.keys(o).join(), o.extra, d(o, 'extra'), o[1], o.x].join('|')", "0,1,x|the attribute|none|i1|nx"},
		{"var o = make('Own', 'extra'); [Object.keys(o).join(), o.extra].join('|')", "0,1,x,extra|nextra"},
		// A constant is the prototype's too, and hides a name; a static
		// member is the interface object's, and hides none.
		{"var o = make('Kid', 'KIND', 'made'); [o.KIND, o.made, Object.keys(o).join()].join('|')", "7|nmade|0,1,x,made"},
		{"var o = make('Kid'); [delete o.x, 'x' in o, delete o[0], delete o[5], said()].join()", "true,false,false,true,DeleteNamed(x)"},
		{"var o = make('Kid'); o.y = 'wy'; [o.y, d(o, 5), said()].join()", "wy,none,SetNamed(y,wy)"},

		// Named properties alone: an index is a name like any other.
		{"var o = make('P'); Object.keys(o).join()", "0,7,x,length,item"},
		{"var o = make('P'); [o[0], o[7], o.length, o.item].join()", "n0,n7,nlength,nitem"},
		{"var o = make('P'); [delete o[0], 0 in o, said()].join()", "true,false,DeleteNamed(0)"},
		{"var o = make('P'); o[3] = 'w3'; [o[3], said()].join()", "w3,SetNamed(3,w3)"},
		// The named property visibility algorithm goes by what the object's
		// prototypes have: the prototype's constructor and what
		// Object.prototype has hide a name, as a member does.
		{"var o = make('P', 'constructor', 'toString'); [o.constructor === P, typeof o.toString, Object.keys(o).join()].join('|')", "true|function|0,7,x,length,item"},
		{"var o = make('P', 'constructor'); [delete o.constructor, o.constructor === P, said()].join()", "true,true,"},
		// What a script gives a prototype hides a name while it is there.
		{"var o = make('P'); P.prototype.x = 'proto'; var got = [o.x, Object.keys(o).join()].join('|'); delete P.prototype.x; got + '|' + o.x", "proto|0,7,length,item|nx"},
		// And the prototypes are the ones the object has now.
		{"var o = make('P', 'constructor'); Object.setPrototypeOf(o, null); [o.constructor, Object.keys(o).join()].join('|')", "nconstructor|0,7,x,length,item,constructor"},

		// A child with its own indexed getter over a parent's named
		// operations. 7 is an index and so no name, though the object has no
		// such index; item is no member here, and so a name.
		{"var o = make('C'); Object.keys(o).join()", "0,1,x,item"},
		{"var o = make('C'); [o[0], o[1], o[7], o.x, o.length, o.item].join()", "i0,i1,,nx,2,nitem"},
		{"var o = make('C'); [7 in o, d(o, 7), d(o, 0), d(o, 5)].join()", "false,none,i0,none"},
		// The named deleter is not asked about an array index.
		{"var o = make('C'); [delete o[0], delete o[7], said()].join()", "false,true,"},
		{"var o = make('C'); [delete o.x, 'x' in o, said()].join()", "true,false,DeleteNamed(x)"},
		{"var o = make('C'); o[1] = 'w1'; o.y = 'wy'; [o[1], o.y, said()].join()", "i1,wy,SetNamed(1,w1) SetNamed(y,wy)"},

		// An inherited operation is the ancestor's, whatever the child has
		// under the name of its method: a child's operation setNamed is not
		// the named setter, which is given the child's attribute too.
		{"var o = make('Sack'); o.mine = 'm'; o.y = 'wy'; o.setNamed(1); [o.y, said()].join()", "wy,SetNamed(mine,m) SetNamed(y,wy) SackSetNamed"},

		// A child with its own named deleter over a parent's named getter:
		// the deleter is called for a name the object has.
		{"var o = make('D'); Object.keys(o).join()", "0,7,x,length,item"},
		{"var o = make('D'); [delete o.x, 'x' in o, said()].join()", "true,false,DeleteNamed(x)"},
		{"var o = make('D'); [delete o.absent, said()].join()", "true,"},
		// Its parent has no deleter: a name the object has cannot be deleted.
		{"var o = make('G'); [delete o.x, 'x' in o, said()].join()", "false,true,"},
		{"(function () { 'use strict'; delete make('G').x })()", "TypeError"},
		// With no named setter an assignment is an ordinary one: a name the
		// object has not is made a property of the object's own, listed after
		// its names, and one it has is refused.
		{"var o = make('D'); o.y = 'own'; [o.y, o.hasOwnProperty('y'), d(o, 'y'), Object.keys(o).join()].join('|')", "own|true|own|0,7,x,length,item,y"},
		{"var o = make('D'); o.x = 'w'; o.x", "nx"},
		{"(function () { 'use strict'; make('D').x = 'w' })()", "TypeError"},
		{"var o = make('D'); o.y = 'own'; [delete o.y, 'y' in o, said()].join()", "true,false,"},
		// A property of the object's own hides a name the object comes to
		// have, and is not the named deleter's.
		{"var o = make('D'); o.late = 'own'; name(o, 'late'); [o.late, Object.keys(o).join(), delete o.late, o.late, said()].join('|')", "own|0,7,x,length,item,late|true|nlate|"},
		// It is an ordinary property still, and written as one
		// ([[DefineOwnProperty]], step 2: the object has an own property of
		// the name).
		{"var o = make('D'); o.late = 'own'; name(o, 'late'); o.late = 'again'; o.late", "again"},
		// [[DefineOwnProperty]] of a name: an ordinary one where the object
		// has not the name, and refused where it has and there is no setter.
		{"var o = make('G'); Object.defineProperty(o, 'q', {value: 'dq'}); [o.q, o.hasOwnProperty('q'), said()].join('|')", "dq|true|"},
		{"Object.defineProperty(make('G'), 'x', {value: 1})", "TypeError"},

		// The shape of HTMLFormControlsCollection: the indices come first,
		// though it is the child that has the names.
		{"var o = make('FormColl'); Object.keys(o).join()", "0,1,x"},
		{"var o = make('FormColl'); [o[0], o.x, typeof o.item, typeof o.namedItem, o.length].join()", "i0,nx,function,function,2"},
		// With no indexed setter an assignment to an index is refused,
		// whether the object has the index or not.
		{"var o = make('FormColl'); o[0] = 'w'; o[5] = 'w'; [o[0], o[5], 5 in o].join()", "i0,,false"},
		{"(function () { 'use strict'; make('FormColl')[0] = 'w' })()", "TypeError"},
		{"(function () { 'use strict'; make('FormColl')[5] = 'w' })()", "TypeError"},
		{"var o = make('FormColl'); o.q = 'own'; [o.q, Object.keys(o).join()].join('|')", "own|0,1,x,q"},
		// Indexed properties alone: any other key is an ordinary property.
		{"var o = make('Coll'); [Object.keys(o).join(), String(o.x), d(o, 5)].join('|')", "0,1|undefined|none"},
		{"var o = make('Coll'); o.q = 'own'; [o.q, Object.keys(o).join(), delete o.q, 'q' in o].join('|')", "own|0,1,q|true|false"},
		{"(function () { 'use strict'; make('Coll')[5] = 'w' })()", "TypeError"},

		// [LegacyOverrideBuiltIns]: a name comes before what the prototypes
		// have.
		{"var o = make('Over', 'tag', 'toString'); [o.tag, o.toString, o.hasOwnProperty('tag'), Object.keys(o).join()].join('|')", "ntag|ntoString|true|0,7,x,length,item,tag,toString"},
		{"make('Over').tag", "the attribute"},
		// And a name the object has cannot be written, though the object has
		// a property of its own under it ([[DefineOwnProperty]], step 2).
		{"var o = make('Over'); o.late = 'own'; name(o, 'late'); o.late = 'again'; o.late", "own"},
		{"(function () { 'use strict'; var o = make('Over'); o.late = 'own'; name(o, 'late'); o.late = 'again' })()", "TypeError"},
		// An interface that inherits from one that is, is: its objects
		// implement that interface (the visibility algorithm, step 3).
		{"var o = make('OverKid', 'tag', 'toString'); [o.tag, o.toString, o.hasOwnProperty('tag'), Object.keys(o).join()].join('|')", "ntag|ntoString|true|0,7,x,length,item,tag,toString"},
		{"make('OverKid').tag", "the attribute"},
		{"var o = make('OverKid'); o.late = 'own'; name(o, 'late'); o.late = 'again'; o.late", "own"},

		// With no named setter an assignment to a name the object has is an
		// ordinary one that finds no property on the object ([[Set]], steps 2
		// and 3: the names are not looked at), whatever is read under the
		// name: a setter the prototypes have is called, and nothing else can
		// be written ([[DefineOwnProperty]], step 2.2.1).
		{"var o = make('Form', 'action'); o.action = 'url'; [o.action, said()].join('|')", "naction|SetActionAttr(url)"},
		{"(function () { 'use strict'; var o = make('Form', 'action'); o.action = 'url'; return said() })()", "SetActionAttr(url)"},
		{"var o = make('Form'); o.action = 'url'; [o.action, said(), o.hasOwnProperty('action')].join('|')", "the attribute|SetActionAttr(url)|false"},
		{"var o = make('Form', 'submit'); o.submit = 1; [o.submit, typeof Form.prototype.submit, said()].join('|')", "nsubmit|function|"},
		{"(function () { 'use strict'; make('Form', 'submit').submit = 1 })()", "TypeError"},
		{"var o = make('Over', 'tag'); o.tag = 'v'; [o.tag, said()].join('|')", "ntag|"},
		{"(function () { 'use strict'; make('Over', 'tag').tag = 'v' })()", "TypeError"},
		{"(function () { 'use strict'; make('Form').x = 'v' })()", "TypeError"},
		// A property of the object's own under the name is found before the
		// prototypes ([[Set]], step 2), and is not written, the name being
		// one the object has.
		{"var o = make('Form'); Object.defineProperty(o, 'action', {value: 'own'}); name(o, 'action'); o.action = 'again'; [o.action, said()].join('|')", "own|"},
		// A setter a script gives a prototype is one the prototypes have.
		{"var given = 'nothing'; Object.defineProperty(Form.prototype, 'late', {set: function (v) { given = [this instanceof Form, v].join() }, configurable: true}); var o = make('Form', 'late'); o.late = 'L'; delete Form.prototype.late; [o.late, given].join('|')", "nlate|true,L"},

		// A named setter is given the name of an attribute an ancestor
		// declares, as it is given any name ([[Set]], step 1.2), wherever on
		// the inheritance the setter is: the attribute's accessor asks the
		// object it is called on. An object of the ancestor's has no named
		// setter, and its attribute is set.
		{"var o = make('Setting'); o.label = 'L'; [o.label, said()].join('|')", "the attribute|SetNamed(label,L)"},
		{"var o = make('SettingKid'); o.label = 'L'; [o.label, o.hasOwnProperty('label'), said()].join('|')", "the attribute|false|SetNamed(label,L)"},
		{"var o = make('Above'); o.label = 'L'; said()", "SetLabelAttr(L)"},
		{"Object.getOwnPropertyDescriptor(Above.prototype, 'label').set.call(make('Above'), 'w'); said()", "SetLabelAttr(w)"},
		{"Object.getOwnPropertyDescriptor(Above.prototype, 'label').set.call({}, 'v')", "TypeError"},
		{"Object.getOwnPropertyDescriptor(Above.prototype, 'label').set.call(make('G'), 'v')", "TypeError"},
		// An object of another interface is none of the attribute's, whatever
		// setter of its own it has, and that setter is not called.
		{"var t = 'no throw'; try { Object.getOwnPropertyDescriptor(Above.prototype, 'label').set.call(make('Own'), 'v') } catch (e) { t = e instanceof TypeError }; [t, said()].join('|')", "true|"},

		// Object.defineProperty with no value is no assignment, and a setter
		// is not called for it ([[DefineOwnProperty]], steps 1.1 and
		// 2.2.2.1: the descriptor is not a data descriptor); of a property a
		// script gave the object it changes nothing, and of none it makes
		// one that is undefined.
		{"var o = make('Own'); [Reflect.defineProperty(o, 'q', {}), Reflect.defineProperty(o, 'x', {enumerable: true}), said()].join('|')", "false|false|"},
		{"Object.defineProperty(make('Own'), 'q', {})", "TypeError"},
		{"var o = make('Slots'); [Reflect.defineProperty(o, 0, {}), Reflect.defineProperty(o, 0, {value: 'v'}), said()].join('|')", "false|true|SetIndex(0,v)"},
		{"var o = make('G'); o.q = 'v'; [Reflect.defineProperty(o, 'q', {}), o.q].join('|')", "true|v"},
		{"var o = make('G'); [Reflect.defineProperty(o, 'fresh', {}), String(o.fresh), 'fresh' in o].join('|')", "true|undefined|true"},
		{"var o = make('Form', 'action'); [Reflect.defineProperty(o, 'action', {}), said()].join('|')", "false|"},

		// An indexed deleter, which Web IDL has none of, is not given what a
		// script made a property of the object under: that is deleted as any
		// property of the object's own is ([[Delete]], steps 3 and 4).
		{"var o = make('IndexDeleted'); o[5] = 'own'; [delete o[5], 5 in o, o[5], said()].join('|')", "true|false||"},
		{"var o = make('IndexDeleted'); [delete o[5], said()].join('|')", "true|Delete(5)"},
		{"var o = make('IndexDeleted'); [delete o[7], delete o.x, 7 in o, said()].join('|')", "false|false|true|"},

		// An inherited setter and deleter are called under the names the
		// ancestor that declares them has for their methods, which are not
		// the usual ones where an interface above it has those.
		{"var o = makeLeaf('k'); o.k = 'v'; o.fresh = 'w'; [delete o.k, delete o.fresh, said()].join('|')", "true|true|MidSetNamed(k,v) MidSetNamed(fresh,w) MidDeleteNamed(k)"},
		{"var o = makeLeaf('k'); o.setNamed(3); o.deleteNamed(4); [o.k, said()].join('|')", "k|SetNamed(3) DeleteNamed(4)"},
	})
}
`

func TestCATH178_AnObjectAnswersAsOneLegacyPlatformObject(t *testing.T) {
	runGeneratedJS(t, cath178IDL, cath178Runner)
}

// What goja's dynamic object cannot say, measured (CATH-193): each row is a
// fault against Web IDL that stays one while an object with indexed or named
// properties is a dynamic object. It reports every property as a data
// property a script can write, list and define again, has no property under a
// symbol, and is asked the same of Object.defineProperty as of an assignment.
const cath178LimitsRunner = cath178Fakes + `
func TestE2E(t *testing.T) {
	runRows(t, []struct{ js, want string }{
		// Web IDL: writable only where there is a setter of the kind.
		{"var p = Object.getOwnPropertyDescriptor(make('Coll'), 0); [p.writable, p.enumerable, p.configurable].join()", "true,true,true"},
		{"var p = Object.getOwnPropertyDescriptor(make('G'), 'x'); [p.writable, p.enumerable, p.configurable].join()", "true,true,true"},
		// Web IDL: with [LegacyUnenumerableNamedProperties] a name is not
		// enumerable, and Object.keys lists none.
		{"var o = make('Quiet'); [Object.keys(o).join(), o.propertyIsEnumerable('x')].join('|')", "0,7,x,length,item|true"},
		// Web IDL: an ordinary property, under a symbol as under a string,
		// and with a getter as with a value.
		{"(function () { 'use strict'; make('G')[Symbol.iterator] = 1 })()", "TypeError"},
		{"Object.defineProperty(make('G'), 'q', {get: function () { return 1 }})", "TypeError"},
		{"Object.defineProperty(make('G'), 'q', {value: 1, enumerable: false})", "TypeError"},
		// Web IDL: a flag the descriptor does not have is false of a new
		// property ([[DefineOwnProperty]], step 3, the ordinary definition),
		// so one defined with a value alone is not written, listed or
		// defined again. Here each is true, as of every property.
		{"var o = make('G'); Object.defineProperty(o, 'q', {value: 'dq'}); var p = Object.getOwnPropertyDescriptor(o, 'q'); [p.writable, p.enumerable, p.configurable, Object.keys(o).join()].join('|')", "true|true|true|0,7,x,length,item,q"},
		// Web IDL: [[DefineOwnProperty]] of an index is refused where there
		// is no indexed setter, and the named setter is not asked.
		{"var o = make('Own'); Object.defineProperty(o, 0, {value: 'w'}); said()", "SetNamed(0,w)"},
		// Web IDL: [[DefineOwnProperty]] of a name the object has is refused
		// where there is no named setter, and no setter of a prototype's is
		// called: that is an assignment's to call, on an interface that is
		// [LegacyOverrideBuiltIns].
		{"var o = make('Form', 'action'); Object.defineProperty(o, 'action', {value: 'v'}); said()", "SetActionAttr(v)"},
		// Web IDL: an assignment to an object that inherits from one with
		// indices finds the index, which nothing writes, and is refused. The
		// index is reported as written, so the object is given the property.
		{"var c = Object.create(make('Coll')); c[0] = 'w'; [c.hasOwnProperty(0), c[0]].join()", "true,w"},
		// Web IDL: it is an assignment to the object that gives its named
		// setter the name ([[Set]], step 1.2). The setter function of an
		// attribute sets the attribute of the object it is called on, and
		// so does an assignment to another object that the object is only
		// the receiver of. Here the accessor is what an assignment to the
		// object reaches, and it cannot tell what called it: it gives the
		// name to the named setter every time.
		{"Object.getOwnPropertyDescriptor(Above.prototype, 'label').set.call(make('Setting'), 'v'); said()", "SetNamed(label,v)"},
		{"Reflect.set(make('Above'), 'label', 'x', make('Setting')); said()", "SetNamed(label,x)"},
		// Web IDL: a named setter is given every name ([[Set]], step 1.2),
		// whatever a prototype has under it. The object is asked only after
		// its prototypes, and an accessor or a property that is not writable
		// there is the whole answer: one the bindings did not make as one
		// they did.
		{"var o = make('P'); o.__proto__ = null; [Object.getPrototypeOf(o) === null, said()].join('|')", "true|"},
		{"var took = 'nothing'; Object.defineProperty(P.prototype, 'late', {set: function (v) { took = v }, configurable: true}); var o = make('P'); o.late = 'L'; delete P.prototype.late; [took, said()].join('|')", "L|"},
		{"Object.defineProperty(Object.prototype, 'frozen', {value: 1, configurable: true}); var o = make('P'); o.frozen = 2; delete Object.prototype.frozen; said()", ""},
		// Web IDL: an assignment to an object that inherits from one which
		// has the name goes on to the prototypes of that one, where the
		// attribute's setter refuses the object. The name is reported as
		// written, as an index is, and the object is given the property.
		{"var c = Object.create(make('Form', 'action')); c.action = 'k'; [c.hasOwnProperty('action'), said()].join('|')", "true|"},
		{"var c = Object.create(make('Filled', 'action')); c.action = 'k'; [c.hasOwnProperty('action'), said()].join('|')", "true|"},
		// Web IDL: a Proxy around such an object hands the assignment on with
		// itself as the receiver, which is no assignment to the object: the
		// attribute's setter refuses the Proxy. goja makes it a definition on
		// the object, which is the row of Object.defineProperty above.
		{"var p = new Proxy(make('Form', 'action'), {}); p.action = 'u'; said()", "SetActionAttr(u)"},
		{"var p = new Proxy(make('Filled', 'action'), {}); p.action = 'u'; said()", "SetNamed(action,u)"},
		// Web IDL: a descriptor with writable is a data descriptor, value or
		// no value, and the setter is called with undefined
		// ([[DefineOwnProperty]], steps 1.3 and 2.2.2.2). The object is told
		// of no value, and refuses.
		{"[Reflect.defineProperty(make('Own'), 'q', {writable: true}), Reflect.defineProperty(make('Slots'), 0, {writable: true}), said()].join('|')", "false|false|"},
		// Web IDL: two keys that differ are two keys. The object is asked
		// with a Go string, in which an unpaired surrogate is U+FFFD.
		{"var o = make('G'); o['\\ud800'] = 1; ['\\ufffd' in o, o['\\ud801']].join()", "true,1"},
	})
}
`

func TestCATH178_WhatADynamicObjectCannotSay(t *testing.T) {
	runGeneratedJS(t, cath178IDL, cath178LimitsRunner)
}

// What [PutForwards] does not reach (CATH-199), which is no limit of a dynamic
// object's: Web IDL has the assignment assign to the object the attribute
// returns (Set(Q, forwardId, V)), which gives the name to a named setter that
// object has. The generator writes the assignment from the type the
// attribute is declared with, and an object of an interface under that type
// which has a named setter has its attribute set instead. Assigned to
// directly, the same object's named setter is given the name.
const cath178ForwardedRunner = cath178Fakes + `
func TestE2E(t *testing.T) {
	runRows(t, []struct{ js, want string }{
		{"var h = make('Holder'); h.thing = 'f'; h.thing.label = 'd'; [h.thing instanceof Setting, said()].join('|')", "true|SetLabelAttr(f) SetNamed(label,d)"},
	})
}
`

func TestCATH178_WhatPutForwardsDoesNotReach(t *testing.T) {
	runGeneratedJS(t, cath178IDL, cath178ForwardedRunner)
	// With the attribute declared as the interface that has the setter, the
	// forwarded assignment is the setter's.
	src, _ := bindingsOf(t, strings.Replace(cath178IDL, "readonly attribute Above thing", "readonly attribute Setting thing", 1))
	if set, _ := attrSetter(t, src, "Holder", "thing"); !strings.Contains(set, `.SetNamed("label", `) {
		t.Errorf("forwarded to an attribute of an interface with a named setter, the assignment does:\n%s", set)
	}
}

// One type answers for an object, and asks no other: nothing of an ancestor's
// type is in it, and the runtime's helpers for joining one type's answer to
// another's are gone.
func TestCATH178_GeneratedText(t *testing.T) {
	src := bindingSource(t, cath178IDL)
	wantCounts(t, src, map[string]int{
		"b.parent":       0,
		"parent *":       0,
		"rt.MergeKeys(":  0,
		".HasMember(":    0,
		"rt.Instances(i": 20,
		// The deleter a child declares over its parent's getter is called, and
		// one a child inherits is called as its ancestor's.
		"impl.DeleteNamed(key)":      3,
		"Own(impl).DeleteNamed(key)": 1,
		"P(impl).DeleteNamed(key)":   2,
		"impl.MidDeleteNamed(key)":   1,
		"Mid(impl).MidDeleteNamed(":  1,
		// So is the setter it inherits, by what answers for the object and
		// by what the accessors of its attributes ask (rt.NamedSetter).
		"Mid(impl).MidSetNamed(key,": 2,
		"rt.NamedSetter(i, func(impl Leaf, key string, val goja.Value) {\n\t\tMid(impl).MidSetNamed(key,": 1,
	})
}

// What an interface takes of an ancestor it takes of that one: the count of
// the indices is said by the length of the interface that declares the
// indexed getter, whatever the child has under the name, and nothing is taken
// of an ancestor that is not exposed, or of what is above it. A length with
// no indexed getter, the interface's own or an ancestor's, counts nothing:
// the object has no indices to list.
func TestCATH178_WhatAnAncestorGives(t *testing.T) {
	src := bindingSource(t, `
[Exposed=Window] interface Counted {
  getter long (unsigned long i);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface Recounted : Counted { [Reflect] attribute unsigned long length; };
[Exposed=Window] interface Far { deleter undefined (DOMString k); };
[Exposed=Worker] interface Hidden : Far {
  getter DOMString? (DOMString k);
  setter undefined (DOMString k, DOMString v);
};
[Exposed=Window] interface Shown : Hidden { getter DOMString? (unsigned long i); };
[Exposed=Window] interface Lengthy { readonly attribute unsigned long length; };
[Exposed=Window] interface Named : Lengthy { getter DOMString? (DOMString name); };
[Exposed=Window] interface Solo {
  readonly attribute unsigned long length;
  getter DOMString? (DOMString name);
};
`)
	for _, name := range []string{"Named", "Solo"} {
		keys := sliceBetween(src, "func (b *"+name+"Binding) Keys() []string {", "\n}\n")
		if strings.Contains(keys, "rt.IndexKeys") || !strings.Contains(keys, "SupportedNames()") {
			t.Errorf("%s has a length and no indexed getter, and its keys are its names alone:\n%s", name, keys)
		}
	}
	recounted := sliceBetween(src, "func (b *RecountedBinding) Keys() []string {", "\n}\n")
	if want := "keys = append(keys, rt.IndexKeys(uint32(Counted(impl).LengthAttr()))...)"; !strings.Contains(recounted, want) {
		t.Errorf("Recounted's indices are counted by Counted's length: want %s\n---\n%s", want, recounted)
	}
	shown := sliceBetween(src, "type ShownBinding struct {", "func (b *ShownBinding) Keys() []string {")
	wantCounts(t, shown, map[string]int{
		"Hidden(impl).":    0,
		"Far(impl).":       0,
		"SupportedNames()": 0,
		// Its own indexed getter, and with no setter an index is refused.
		"impl.Index(i)":        1,
		"rt.IsArrayIndex(key)": 3,
	})
}
