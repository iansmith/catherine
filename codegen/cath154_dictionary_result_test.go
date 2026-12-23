package codegen_test

import "testing"

// CATH-154: a dictionary the engine returns is a new plain object with one
// property for each member that is set, named as IDL names the member. It was
// the Go struct as goja shows one: properties named as the Go fields are
// (`Name`), one for every field whether set or not, on an object that stands
// for the struct.

const cath154IDL = `
enum Mode { "open", "closed" };
[Exposed=Window] interface Node {};

dictionary Inner { long depth; };
dictionary Base {
  DOMString tag;
  required boolean on;
};
dictionary Derived : Base {
  long extra;
  DOMString alpha;
};
dictionary Opts {
  required DOMString name;
  octet level;
  Mode mode;
  Node? node;
  sequence<double> nums;
  Inner inner;
  DOMString? label;
  sequence<Inner> inners;
  record<DOMString, Inner> byName;
  any data;
};

[Exposed=Window] interface Doc {
  Opts result();
  Opts bare();
  Opts? some();
  Opts? none();
  Derived derived();
  sequence<Inner> list();
  record<DOMString, Inner> rec();
  (Inner or DOMString) either();
  any anything();
};
`

const cath154Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{}

type fakeDoc struct{ node Node }

func depth(d int32) Inner { return Inner{Depth: &d} }

func (d *fakeDoc) Result() Opts {
	return Opts{
		Name:   "n",
		Level:  new(uint8(7)),
		Mode:   new(Mode("closed")),
		Node:   &d.node,
		Nums:   &[]float64{1, 2.5},
		Inner:  new(depth(1)),
		Label:  new((*string)(nil)),
		Inners: &[]Inner{depth(2), {}},
		ByName: &map[string]Inner{"a": depth(3)},
		Data:   new(any("d")),
	}
}
func (d *fakeDoc) Bare() Opts  { return Opts{Name: "b"} }
func (d *fakeDoc) Some() *Opts { return &Opts{Name: "s"} }
func (d *fakeDoc) None() *Opts { return nil }
func (d *fakeDoc) Derived() Derived {
	return Derived{Base: Base{Tag: new("t"), On: true}, Extra: new(int32(2)), Alpha: new("a")}
}
func (d *fakeDoc) List() []Inner          { return []Inner{depth(1), {}} }
func (d *fakeDoc) Rec() map[string]Inner { return map[string]Inner{"a": depth(3)} }
func (d *fakeDoc) Either() any           { return depth(4) }
func (d *fakeDoc) Anything() any         { return depth(5) }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	n := &fakeNode{}
	doc := &fakeDoc{node: n}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	vm.Set("node", ctx.Wrap(n, func() goja.DynamicObject { return newNodeBinding(ctx, n) }))
	vm.RunString("function plain(o) { return o !== null && typeof o === 'object' && Object.getPrototypeOf(o) === Object.prototype }")

	for _, js := range []string{
		// A plain object, with a property for each member that is set, by the
		// name IDL gives it and in the order of the names.
		"plain(doc.result())",
		"Object.keys(doc.result()).join() === 'byName,data,inner,inners,label,level,mode,name,node,nums'",
		"doc.result().Name === undefined",
		"JSON.stringify(doc.bare()) === '{\"name\":\"b\"}'",
		"!('level' in doc.bare()) && doc.bare().node === undefined",
		// Each property is an own data property a script can write, list and
		// remove, and each call makes a new object.
		"(function () { var d = Object.getOwnPropertyDescriptor(doc.result(), 'name'); return d.value === 'n' && d.writable && d.enumerable && d.configurable })()",
		"doc.result() !== doc.result()",
		"(function () { var r = doc.result(); r.name = 'z'; r.more = 1; return r.name === 'z' && delete r.level && !('level' in r) && doc.result().name === 'n' && doc.result().level === 7 })()",
		// Each value is converted as a result of the member's type is.
		"(function () { var r = doc.result(); return r.name === 'n' && r.level === 7 && r.mode === 'closed' && r.data === 'd' })()",
		"doc.result().node === node && doc.result().node === doc.result().node",
		"Array.isArray(doc.result().nums) && doc.result().nums.join() === '1,2.5'",
		"plain(doc.result().inner) && doc.result().inner.depth === 1",
		"doc.result().label === null && 'label' in doc.result()",
		"(function () { var l = doc.result().inners; return l.length === 2 && plain(l[0]) && l[0].depth === 2 && plain(l[1]) && Object.keys(l[1]).length === 0 })()",
		"plain(doc.result().byName.a) && doc.result().byName.a.depth === 3",
		// A nullable dictionary.
		"plain(doc.some()) && doc.some().name === 's'",
		"doc.none() === null",
		// The members of an inherited dictionary come first.
		"Object.keys(doc.derived()).join() === 'on,tag,alpha,extra'",
		"(function () { var d = doc.derived(); return plain(d) && d.on === true && d.tag === 't' && d.alpha === 'a' && d.extra === 2 })()",
		// In a sequence, in a record, as a union's member and as any.
		"doc.list().map(function (i) { return plain(i) + ':' + Object.keys(i).join() + ':' + i.depth }).join('|') === 'true:depth:1|true::undefined'",
		"plain(doc.rec().a) && doc.rec().a.depth === 3",
		"plain(doc.either()) && doc.either().depth === 4",
		"plain(doc.anything()) && doc.anything().depth === 5",
	} {
		holds(t, vm, js)
	}
}
` + "\n"

func TestCATH154_DictionaryResultsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath154IDL, cath154Runner)
}
