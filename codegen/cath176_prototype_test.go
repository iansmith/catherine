package codegen_test

import "testing"

// CATH-176: the generated bindings make Web IDL's objects. Each exposed
// interface has an interface object and a prototype object with its members
// (the runtime's Define, CATH-175), an object of it is an ordinary object with
// that prototype, and only an interface with indexed or named properties has a
// dynamic object, which answers for its indices and names and nothing else.

// The child is declared before its parent, as a list sorted by name has it.
const cath176IDL = `
[Exposed=Window] interface Element : Node {
  constructor(DOMString id);
  attribute DOMString id;
  DOMString? getAttribute(DOMString name);
};
[Exposed=Window] interface Node {
  readonly attribute DOMString nodeName;
  Node appendChild(Node child);
};
[Exposed=Window] interface Text : Node {
  attribute DOMString data;
};
[Exposed=Window] interface NodeList {
  getter Node? item(unsigned long index);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface LiveList : NodeList {
  attribute DOMString label;
};
[Exposed=Window] interface Store {
  getter DOMString? getItem(DOMString key);
  setter undefined setItem(DOMString key, DOMString value);
  deleter undefined removeItem(DOMString key);
  readonly attribute unsigned long length;
};
`

const cath176Runner = `package gen

import (
	"slices"
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeNode struct {
	name     string
	children []Node
}

func (n *fakeNode) NodeNameAttr() string        { return n.name }
func (n *fakeNode) AppendChild(child Node) Node { n.children = append(n.children, child); return child }

type fakeElement struct {
	fakeNode
	id string
}

func (*fakeElement) InterfaceName() string { return "Element" }
func (e *fakeElement) IdAttr() string     { return e.id }
func (e *fakeElement) SetIdAttr(v string) { e.id = v }
func (e *fakeElement) GetAttribute(name string) *string {
	if name == "id" {
		return &e.id
	}
	return nil
}

type fakeText struct {
	fakeNode
	data string
}

func (*fakeText) InterfaceName() string   { return "Text" }
func (x *fakeText) DataAttr() string     { return x.data }
func (x *fakeText) SetDataAttr(v string) { x.data = v }

type fakeList struct {
	is    string
	nodes []Node
	label string
}

func (l *fakeList) InterfaceName() string { return l.is }
func (l *fakeList) Index(i uint32) Node {
	if int(i) < len(l.nodes) {
		return l.nodes[i]
	}
	return nil
}
func (l *fakeList) LengthAttr() uint32    { return uint32(len(l.nodes)) }
func (l *fakeList) LabelAttr() string     { return l.label }
func (l *fakeList) SetLabelAttr(v string) { l.label = v }

type fakeStore struct {
	keys []string
	vals []string
}

func (s *fakeStore) Named(name string) *string {
	if i := slices.Index(s.keys, name); i >= 0 {
		return &s.vals[i]
	}
	return nil
}
func (s *fakeStore) SupportedNames() []string { return s.keys }
func (s *fakeStore) SetNamed(name, v string) {
	if i := slices.Index(s.keys, name); i >= 0 {
		s.vals[i] = v
		return
	}
	s.keys, s.vals = append(s.keys, name), append(s.vals, v)
}
func (s *fakeStore) DeleteNamed(name string) {
	if i := slices.Index(s.keys, name); i >= 0 {
		s.keys, s.vals = slices.Delete(s.keys, i, i+1), slices.Delete(s.vals, i, i+1)
	}
}
func (s *fakeStore) LengthAttr() uint32 { return uint32(len(s.keys)) }

// madeEnv is an engine whose constructor of Element makes one with the id it
// is given.
type madeEnv struct{ e2eEnv }

func (madeEnv) Construct(name string, args []any) any {
	return &fakeElement{fakeNode{name: "ELEMENT"}, args[0].(string)}
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, madeEnv{})
	el := &fakeElement{fakeNode{name: "ELEMENT"}, "first"}
	text := &fakeText{fakeNode{name: "#text"}, "words"}
	for name, v := range map[string]goja.Value{
		"el":    jsbinding.WrapAs[Node](ctx, el),
		"text":  jsbinding.WrapAs[Node](ctx, text),
		"list":  jsbinding.WrapAs[NodeList](ctx, &fakeList{is: "NodeList", nodes: []Node{el, text}}),
		"live":  jsbinding.WrapAs[NodeList](ctx, &fakeList{is: "LiveList", nodes: []Node{el}}),
		"store": jsbinding.WrapAs[Store](ctx, &fakeStore{keys: []string{"a", "getItem"}, vals: []string{"1", "hidden"}}),
	} {
		vm.Set(name, v)
	}
	for _, row := range []struct{ js, want string }{
		// The ticket's table.
		{"el instanceof Element", "true"},
		{"typeof Element.prototype.getAttribute", "function"},
		{"el.getAttribute === el.getAttribute", "true"},
		{"typeof Object.getOwnPropertyDescriptor(Element.prototype, 'id').get", "function"},

		// A parent before its children, whatever the order they are declared in.
		{"el instanceof Node", "true"},
		{"text instanceof Element", "false"},
		{"Object.getPrototypeOf(Element.prototype) === Node.prototype", "true"},
		{"Object.getPrototypeOf(Element) === Node", "true"},
		{"Object.getPrototypeOf(el) === Element.prototype", "true"},

		// The members do what they did.
		{"el.id", "first"},
		{"el.id = 'second'; el.id", "second"},
		{"el.getAttribute('id')", "second"},
		{"el.getAttribute('none')", "null"},
		{"el.getAttribute()", "TypeError"},
		{"el.nodeName", "ELEMENT"},
		{"el.appendChild(text) === text", "true"},
		{"text.data", "words"},
		// A read only attribute has no setter.
		{"typeof Object.getOwnPropertyDescriptor(Node.prototype, 'nodeName').set", "undefined"},
		{"typeof Object.getOwnPropertyDescriptor(Element.prototype, 'id').set", "function"},
		{"(function () { 'use strict'; el.nodeName = 'x' })()", "TypeError"},

		// An object has nothing of its own.
		{"Object.keys(el).length", "0"},
		{"Object.getOwnPropertyNames(el).length", "0"},
		{"JSON.stringify(el)", "{}"},
		{"el.hasOwnProperty('id')", "false"},
		{"'id' in el && 'nodeName' in el", "true"},

		// A member asks what its this value is.
		{"Element.prototype.id", "TypeError"},
		{"Object.getOwnPropertyDescriptor(Element.prototype, 'id').get.call(text)", "TypeError"},
		{"Element.prototype.getAttribute.call(text, 'id')", "TypeError"},
		{"Node.prototype.appendChild.call({}, el)", "TypeError"},
		{"Object.getOwnPropertyDescriptor(Node.prototype, 'nodeName').get.call(el)", "ELEMENT"},

		// The constructor, and a class of a script's that extends the interface.
		{"new Element('made').id", "made"},
		{"new Element('made') instanceof Element", "true"},
		{"new Element()", "TypeError"},
		{"Element('called')", "TypeError"},
		{"new Node()", "TypeError"},
		{"class Sub extends Element { shout() { return this.id + '!' } }; var sub = new Sub('sub'); [Object.getPrototypeOf(sub) === Sub.prototype, sub instanceof Element, sub.shout()].join()", "true,true,sub!"},

		// An interface with an indexed getter: the object answers for its
		// indices, and the prototype for the members.
		{"list instanceof NodeList", "true"},
		{"list[0] === el && list[1] === text", "true"},
		{"list[2]", "undefined"},
		{"list.length", "2"},
		{"list.item(1) === text", "true"},
		{"list.item === list.item", "true"},
		{"typeof Object.getOwnPropertyDescriptor(NodeList.prototype, 'length').get", "function"},
		{"Object.keys(list).join()", "0,1"},
		{"list.hasOwnProperty('0') && !list.hasOwnProperty('length') && !list.hasOwnProperty('item')", "true"},
		{"[...list].length", "2"},
		{"NodeList.prototype.item.call(el, 0)", "TypeError"},
		// And one that inherits the getter.
		{"live instanceof LiveList && live instanceof NodeList", "true"},
		{"live[0] === el", "true"},
		{"live.length", "1"},
		{"live.label = 'set'; live.label", "set"},
		{"Object.keys(live).join()", "0"},
		{"Object.getPrototypeOf(LiveList.prototype) === NodeList.prototype", "true"},

		// An interface with named properties: the object answers for the names
		// it has that no member hides.
		{"store instanceof Store", "true"},
		{"store.a", "1"},
		{"typeof store.getItem", "function"},
		{"store.getItem('getItem')", "hidden"},
		{"store.length", "2"},
		{"Object.keys(store).join()", "a"},
		{"store.b = '2'; store.getItem('b')", "2"},
		{"delete store.a; store.getItem('a')", "null"},
		{"store.hasOwnProperty('b') && !store.hasOwnProperty('length')", "true"},
	} {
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

func TestCATH176_GeneratedBindingsMakeWebIDLsObjects(t *testing.T) {
	runGeneratedJS(t, cath176IDL, cath176Runner)
}

// An interface with no indexed or named properties has no dynamic object, and
// nothing makes an object but the runtime.
func TestCATH176_NoBindingStructForAnOrdinaryInterface(t *testing.T) {
	src := bindingSource(t, cath176IDL)
	wantCounts(t, src, map[string]int{
		"ElementBinding":    0,
		"NodeBinding":       0,
		"TextBinding":       0,
		"NewDynamicObject(": 0,
		"ctx.Wrap(":         0,
		"vm.Set(":           0,
		// Each interface says how it is defined, in the list.
		"Define: ": 6,
		"New: ":    0,
	})
}

// What the README says is not yet as Web IDL has it, and what it says of a
// named setter, measured: each is another ticket's to change, and changes this
// with it.
const cath176InterimIDL = domExceptionIDL + `
[Exposed=Window] interface QuotaError : DOMException {
  readonly attribute double quota;
};
[Exposed=Window] interface Node {
  const unsigned short ELEMENT_NODE = 1;
  readonly attribute DOMString nodeName;
  static DOMString make();
};
[Exposed=Window] interface Base {
  readonly attribute DOMString tag;
  attribute DOMString label;
};
[Exposed=Window] interface Storage : Base {
  getter DOMString? getItem(DOMString key);
  setter undefined setItem(DOMString key, DOMString value);
  readonly attribute unsigned long length;
  const unsigned short KIND = 1;
};
`

const cath176InterimRunner = `package gen

import (
	"slices"
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)
` + fakeExceptionSrc + `
type fakeQuota struct{ fakeException }

func (*fakeQuota) InterfaceName() string { return "QuotaError" }
func (*fakeQuota) QuotaAttr() float64    { return 5 }

type fakeNode struct{}

func (*fakeNode) NodeNameAttr() string { return "N" }

type fakeStorage struct {
	keys, vals []string
	label      string
}

func (s *fakeStorage) TagAttr() string       { return "tag" }
func (s *fakeStorage) LabelAttr() string     { return s.label }
func (s *fakeStorage) SetLabelAttr(v string) { s.label = v }
func (s *fakeStorage) Named(name string) *string {
	if i := slices.Index(s.keys, name); i >= 0 {
		return &s.vals[i]
	}
	return nil
}
func (s *fakeStorage) SupportedNames() []string { return s.keys }
func (s *fakeStorage) SetNamed(name, v string) {
	if i := slices.Index(s.keys, name); i >= 0 {
		s.vals[i] = v
		return
	}
	s.keys, s.vals = append(s.keys, name), append(s.vals, v)
}
func (s *fakeStorage) LengthAttr() uint32 { return uint32(len(s.keys)) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("q", jsbinding.WrapAs[QuotaError](ctx, &fakeQuota{fakeException{"QuotaExceededError", "full"}}))
	vm.Set("n", jsbinding.WrapAs[Node](ctx, &fakeNode{}))
	vm.Set("s", jsbinding.WrapAs[Storage](ctx, &fakeStorage{}))
	for _, row := range []struct{ js, want string }{
		// An interface that inherits from DOMException inherits from the
		// runtime's, and has DOMException's members from there: as Web IDL
		// has it since CATH-180, which these rows waited for (it was an
		// interface of its own, with those members on its prototype again,
		// and the code the engine's object gave).
		{"q instanceof QuotaError", "true"},
		{"q instanceof DOMException", "true"},
		{"[q.name, q.message, q.code, q.quota].join()", "QuotaExceededError,full,22,5"},
		{"Object.getPrototypeOf(QuotaError.prototype) === DOMException.prototype", "true"},
		{"Object.getOwnPropertyNames(QuotaError.prototype).join()", "constructor,quota"},

		// An ordinary object takes a property a script gives it, and an
		// attribute with no setter takes nothing.
		{"n.mine = 1; Object.keys(n).join()", "mine"},
		{"n.nodeName = 'z'; n.nodeName", "N"},

		// A named setter is given every name, an attribute's among them: the
		// attribute is read as before, and the name it hides is not listed.
		{"s.length = 5; [s.length, s.getItem('length'), Object.keys(s).join()].join('|')", "1|5|"},
		{"s.getItem = 'g'; [typeof s.getItem, s.getItem('getItem'), Object.keys(s).join()].join('|')", "function|g|"},
		{"s.plain = 'p'; [s.plain, Object.keys(s).join()].join('|')", "p|plain"},
		// So a read only attribute has a setter there, which Web IDL has not
		// (CATH-193).
		{"typeof Object.getOwnPropertyDescriptor(Storage.prototype, 'length').set", "function"},
		// A read only attribute of an ancestor with no named setter has no
		// setter to give the name to the object's, and the named setter is
		// not given it. It was, before the members were the prototype's
		// (CATH-193).
		{"typeof Object.getOwnPropertyDescriptor(Base.prototype, 'tag').set", "undefined"},
		{"s.tag = 'x'; s.tag + '|' + s.getItem('tag')", "tag|null"},
		{"(function () { 'use strict'; s.tag = 'y' })()", "TypeError"},
		// One that is written gives its name to the named setter of the
		// object it is written on, as Web IDL has it ([[Set]], step 1.2):
		// the attribute is not set (CATH-178; it was, "L|null").
		{"s.label = 'L'; s.label + '|' + s.getItem('label')", "|L"},
		// Nor is a constant's name given to it: the prototype has a property
		// of the name that nothing writes, and the runtime asks no further.
		// While a constant was an accessor there, that gave the setter the
		// name (CATH-193).
		{"s.KIND = 'k'; s.KIND + '|' + s.getItem('KIND')", "1|null"},
		{"(function () { 'use strict'; s.KIND = 'k' })()", "TypeError"},
	} {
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

func TestCATH176_WhatIsNotYetAsWebIDLHasIt(t *testing.T) {
	runGeneratedJS(t, cath176InterimIDL, cath176InterimRunner)
}

// An interface between two that is not exposed to the global has no prototype
// here, and the one below it inherits from the nearest above that has: the
// runtime's rule (CATH-175). The binding it replaced stopped at the parent,
// and such an object had nothing of its grandparent's. Only IDL the spec has
// as invalid is so: an interface is to be exposed nowhere its parent is not.
const cath176PassedOverIDL = `
[Exposed=(Window,Worker)] interface Grand { readonly attribute DOMString g; };
[Exposed=Worker] interface Mid : Grand { readonly attribute DOMString m; };
[Exposed=Window] interface Leaf : Mid { readonly attribute DOMString l; };
`

const cath176PassedOverRunner = `package gen

import (
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeLeaf struct{ id int }

func (*fakeLeaf) GAttr() string { return "g" }
func (*fakeLeaf) MAttr() string { return "m" }
func (*fakeLeaf) LAttr() string { return "l" }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("leaf", jsbinding.WrapAs[Leaf](ctx, &fakeLeaf{1}))
	for _, row := range []struct{ js, want string }{
		{"leaf.l", "l"},
		{"leaf.g", "g"},
		{"leaf instanceof Grand", "true"},
		{"Object.getPrototypeOf(Leaf.prototype) === Grand.prototype", "true"},
		// Nothing of the one that is not exposed.
		{"leaf.m", "undefined"},
		{"typeof Mid", "undefined"},
		// The interface objects are globals as a built-in's is: not listed.
		{"Object.getOwnPropertyDescriptor(globalThis, 'Leaf').enumerable", "false"},
		// An object is an ordinary one, and is frozen as one is.
		{"Object.isFrozen(Object.freeze(leaf))", "true"},
	} {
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

func TestCATH176_AnInterfaceInheritsThroughOneThatIsNotExposed(t *testing.T) {
	src := bindingSource(t, cath176PassedOverIDL)
	wantSource(t, src,
		`{Name: "Leaf", Parent: "Mid", Globals: []string{"Window"}, Type: reflect.TypeFor[Leaf](), Define: leafInterface},`,
		`{Name: "Mid", Parent: "Grand", Globals: []string{"Worker"}},`,
	)
	runGeneratedJS(t, cath176PassedOverIDL, cath176PassedOverRunner)
}
