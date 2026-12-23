package codegen_test

import "testing"

// CATH-147: a sequence and a record are nil for null in Go whether the IDL
// type is nullable or not, so only the generator knows what a nil one is. It
// says so in the call it writes: rt.WrapNullable where the result's type is a
// nullable sequence or record, and nil is null; rt.WrapAs where it is not,
// and nil is the empty one. Every nil slice was an array and every nil map
// null, whatever the type.

const cath147IDL = `
typedef sequence<long> Longs;
typedef sequence<long>? MaybeLongs;
[Exposed=Window]
interface Node {
  readonly attribute DOMString tag;
};
[Exposed=Window]
interface Doc {
  readonly attribute FrozenArray<Node>? maybe;
  readonly attribute FrozenArray<Node> always;
  sequence<Node>? maybeList();
  sequence<Node> list();
  record<DOMString, long>? maybeRecord();
  record<DOMString, long> entries();
  Longs? viaTypedef();
  MaybeLongs nullableTypedef();
  Longs plainTypedef();
  sequence<long>? over();
  sequence<long> over(long n);
  (sequence<long> or DOMString)? either();
  Node? node();
};
[Exposed=Window]
interface Rows {
  readonly attribute unsigned long length;
  getter sequence<long>? row(unsigned long index);
};
[Exposed=Window]
interface Plain {
  readonly attribute unsigned long length;
  getter sequence<long> (unsigned long index);
};
[Exposed=Window]
interface Table {
  readonly maplike<DOMString, sequence<long>?>;
};
`

func TestCATH147_TheCallSaysWhetherNilIsNull(t *testing.T) {
	_, diags := both(t, cath147IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, bindingSource(t, cath147IDL),
		// An attribute and an operation, a sequence and a record.
		"rt.WrapNullable[[]Node](b.ctx, b.impl.MaybeAttr())",
		"rt.WrapAs[[]Node](b.ctx, b.impl.AlwaysAttr())",
		"rt.WrapNullable[[]Node](b.ctx, b.impl.MaybeList())",
		"rt.WrapAs[[]Node](b.ctx, b.impl.List())",
		"rt.WrapNullable[map[string]int32](b.ctx, b.impl.MaybeRecord())",
		"rt.WrapAs[map[string]int32](b.ctx, b.impl.Entries())",
		// A typedef that is used as a nullable type, and one that is nullable.
		"rt.WrapNullable[Longs](b.ctx, b.impl.ViaTypedef())",
		"rt.WrapNullable[MaybeLongs](b.ctx, b.impl.NullableTypedef())",
		"rt.WrapAs[Longs](b.ctx, b.impl.PlainTypedef())",
		// Each overload by its own result.
		"rt.WrapNullable[[]int32](b.ctx, b.impl.Over0())",
		"rt.WrapAs[[]int32](b.ctx, b.impl.Over1(",
		// What has a nil of its own in Go is as it was.
		"b.ctx.WrapAny(b.impl.Either())",
		"rt.WrapAs[Node](b.ctx, b.impl.Node())",
		// A getter, by index and by its name.
		"rt.WrapNullable[[]int32](b.ctx, b.impl.Index(",
		// What a maplike holds is inside it, as an element is inside a
		// sequence: nothing says a nil one is null, here or in values().
		"rt.WrapAs[[]int32](b.ctx, b.impl.Get(",
	)
	// The getter of Plain, whose result is not nullable, is not one of them.
	plain := sliceBetween(bindingSource(t, cath147IDL), "type PlainBinding struct", "type RowsBinding struct")
	wantSource(t, plain, "rt.WrapAs[[]int32](b.ctx, b.impl.Index(")
}

const cath147Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{ tag string }

func (n *fakeNode) TagAttr() string { return n.tag }

// fakeDoc returns nil where it has nothing, or with empty set the sequence or
// the record that has nothing in it.
type fakeDoc struct{ empty bool }

func seq[T any](empty bool) []T {
	if empty {
		return []T{}
	}
	return nil
}

func (d *fakeDoc) MaybeAttr() []Node      { return seq[Node](d.empty) }
func (d *fakeDoc) AlwaysAttr() []Node     { return seq[Node](d.empty) }
func (d *fakeDoc) MaybeList() []Node      { return seq[Node](d.empty) }
func (d *fakeDoc) List() []Node           { return seq[Node](d.empty) }
func (d *fakeDoc) ViaTypedef() Longs      { return seq[int32](d.empty) }
func (d *fakeDoc) NullableTypedef() MaybeLongs { return seq[int32](d.empty) }
func (d *fakeDoc) PlainTypedef() Longs    { return seq[int32](d.empty) }
func (d *fakeDoc) Over0() []int32         { return seq[int32](d.empty) }
func (d *fakeDoc) Over1(int32) []int32    { return seq[int32](d.empty) }
func (d *fakeDoc) Node() Node             { return nil }
func (d *fakeDoc) MaybeRecord() map[string]int32 {
	if d.empty {
		return map[string]int32{}
	}
	return nil
}
func (d *fakeDoc) Entries() map[string]int32 { return d.MaybeRecord() }
func (d *fakeDoc) Either() any {
	if d.empty {
		return []int32(nil)
	}
	return nil
}

// fakeRows has a nil row, an empty one, and one with something in it. (It has
// a field so that two of them are two objects: pointers to a type of no size
// can be equal, and the second would be the first one's wrapper.)
type fakeRows struct{ id int }

func (fakeRows) LengthAttr() uint32 { return 3 }
func (fakeRows) Index(i uint32) []int32 {
	return [][]int32{nil, {}, {7}}[i]
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	d := &fakeDoc{}
	vm.Set("doc", ctx.Wrap(d, func() goja.DynamicObject { return newDocBinding(ctx, d) }))
	rows, plain := &fakeRows{1}, &fakeRows{2}
	vm.Set("rows", ctx.Wrap(rows, func() goja.DynamicObject { return newRowsBinding(ctx, rows) }))
	vm.Set("plain", ctx.Wrap(plain, func() goja.DynamicObject { return newPlainBinding(ctx, plain) }))
	table := &pairs[string, []int32]{[]string{"none", "empty", "some"}, [][]int32{nil, {}, {7}}}
	vm.Set("table", ctx.Wrap(table, func() goja.DynamicObject { return newTableBinding(ctx, table) }))
	vm.RunString("var noElements = function (x) { return Array.isArray(x) && x.length === 0 }, " +
		"noEntries = function (x) { return x !== null && Object.getPrototypeOf(x) === Object.prototype && Object.keys(x).length === 0 }")

	// Nil: null where the type is nullable, and empty where it is not.
	for _, js := range []string{
		"doc.maybe === null",
		"noElements(doc.always)",
		"doc.maybeList() === null",
		"noElements(doc.list())",
		"doc.maybeRecord() === null",
		"noEntries(doc.entries())",
		"doc.viaTypedef() === null",
		"doc.nullableTypedef() === null",
		"noElements(doc.plainTypedef())",
		"doc.over() === null",
		"noElements(doc.over(1))",
		"doc.either() === null",
		"doc.node() === null",
	} {
		holds(t, vm, js)
	}

	// Empty and not nil: empty, whatever the type.
	d.empty = true
	for _, js := range []string{
		"noElements(doc.maybe)",
		"noElements(doc.always)",
		"noElements(doc.maybeList())",
		"noElements(doc.list())",
		"noEntries(doc.maybeRecord())",
		"noEntries(doc.entries())",
		"noElements(doc.viaTypedef())",
		"noElements(doc.nullableTypedef())",
		"noElements(doc.plainTypedef())",
		"noElements(doc.over())",
		"noElements(doc.over(1))",
		// A nil sequence held as nothing in particular is one with no
		// elements: the union's sequence, not its null.
		"noElements(doc.either())",
	} {
		holds(t, vm, js)
	}

	// A getter's result, by index and by the operation's name. What a
	// maplike holds is empty for nil however it is asked for.
	for _, js := range []string{
		"rows[0] === null && noElements(rows[1]) && rows[2][0] === 7",
		"rows.row(0) === null && noElements(rows.row(1)) && rows.row(2)[0] === 7",
		"noElements(plain[0]) && noElements(plain[1]) && plain[2][0] === 7",
		"noElements(table.get('none')) && noElements(table.get('empty')) && table.get('some')[0] === 7",
		"(function () { var seen = []; table.forEach(function (v, k) { seen.push(k + ':' + (v === null ? 'null' : v.length)) }); return seen.join() === 'none:0,empty:0,some:1' })()",
		"noElements(table.values()[0]) && noElements(table.entries()[0][1])",
	} {
		holds(t, vm, js)
	}
}
`

func TestCATH147_NilIsNullWhereTheTypeIsNullable(t *testing.T) {
	runGeneratedJS(t, cath147IDL, cath147Runner)
}
