package codegen_test

import "testing"

// CATH-157: Web IDL's buffer source types (ArrayBuffer, DataView, the typed
// arrays, and the unions of them, ArrayBufferView and BufferSource) are one Go
// struct in layer 1: the bytes the value stands for, which are the script's
// memory, and which of the types it is. Each had no Go type: an argument of
// one reached the engine as nil, or as a copy, and a result was an Array.

const cath157IDL = `
typedef (Int8Array or Int16Array or Int32Array or
         Uint8Array or Uint16Array or Uint32Array or Uint8ClampedArray or
         BigInt64Array or BigUint64Array or
         Float16Array or Float32Array or Float64Array or DataView) ArrayBufferView;
typedef (ArrayBufferView or ArrayBuffer) BufferSource;
typedef (ArrayBuffer or SharedArrayBuffer or [AllowShared] ArrayBufferView) AllowSharedBufferSource;

[Exposed=Window] interface Blob {};

dictionary Init { BufferSource data; Uint8Array bytes; long n = 1; };

// A dictionary whose Go struct has the fields the struct of a buffer has.
dictionary Piece { required sequence<octet> bytes; required DOMString kind; };

callback Sink = undefined (Uint8Array chunk);
callback Pull = ArrayBuffer ();

[Exposed=Window] interface Doc {
  DOMString buf(ArrayBuffer a);
  DOMString view(Uint8Array a);
  DOMString data(DataView a);
  DOMString anyView(ArrayBufferView a);
  DOMString either(BufferSource a);
  DOMString shared(AllowSharedBufferSource a);
  DOMString sharedOnly(SharedArrayBuffer a);
  DOMString maybe(ArrayBuffer? a);
  DOMString opt(optional Uint8Array a);
  DOMString each(sequence<BufferSource> parts);
  DOMString part((BufferSource or USVString or Blob) p);
  DOMString init(optional Init i = {});
  DOMString over(ArrayBuffer a);
  DOMString over(DOMString s);
  undefined fill(ArrayBufferView a);
  undefined feed(Sink s);
  DOMString pull(Pull p);

  ArrayBufferView same(ArrayBufferView a);
  ArrayBuffer make();
  Uint8Array bytes();
  Uint16Array words();
  DataView dataView();
  ArrayBuffer? none();
  BufferSource source();
  sequence<Uint8Array> chunks();
  Init given();
  (BufferSource or DOMString) mixed();
  attribute Uint8Array? held;

  Piece piece();
  sequence<Piece> pieces();
};
`

// Layer 1 declares the struct once, with the kinds a value can say it is, and
// every buffer source type is it.
func TestCATH157_ABufferSourceIsOneStruct(t *testing.T) {
	out, diags := both(t, cath157IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, out,
		normalizeSpaces("type Buffer struct {\n\tBytes []byte\n\tKind BufferKind\n}\n"),
		"type BufferKind string\n",
		normalizeSpaces(`BufferKindArrayBuffer BufferKind = "ArrayBuffer"`),
		normalizeSpaces(`BufferKindDataView BufferKind = "DataView"`),
		normalizeSpaces(`BufferKindUint8Array BufferKind = "Uint8Array"`),
		normalizeSpaces(`BufferKindUint8ClampedArray BufferKind = "Uint8ClampedArray"`),
		normalizeSpaces(`BufferKindFloat64Array BufferKind = "Float64Array"`),
		"type ArrayBufferView = Buffer\n",
		"type BufferSource = Buffer\n",
		"type AllowSharedBufferSource = Buffer\n",
		"Buf(A Buffer) string\n",
		"View(A Buffer) string\n",
		// A typedef is its alias, as anywhere, and the alias is the struct.
		"AnyView(A ArrayBufferView) string\n",
		"Either(A BufferSource) string\n",
		// A nullable one is a pointer, as a dictionary's is.
		"Maybe(A *Buffer) string\n",
		"Each(Parts []BufferSource) string\n",
		// A union that has other types too is held as any other union is.
		"Part(P any) string\n",
		"Over1ArrayBuffer(A Buffer) string\n",
		"Same(A ArrayBufferView) ArrayBufferView\n",
		"Make() Buffer\n",
		"None() *Buffer\n",
		"Chunks() []Buffer\n",
		"Mixed() any\n",
		"HeldAttr() *Buffer\n",
		"SetHeldAttr(V *Buffer)\n",
		normalizeSpaces("Data *BufferSource `json:\"data,omitempty\"`"),
	)
	wantCounts(t, out, map[string]int{"type Buffer struct": 1, "type BufferKind string": 1, "goja": 0})
}

// Nothing is declared for an IDL that names no buffer source type.
func TestCATH157_NoStructWhereNoBufferIsNamed(t *testing.T) {
	out, diags := both(t, `[Exposed=Window] interface Doc { undefined f(long a); attribute DOMString buffer; };`)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantCounts(t, out, map[string]int{"type Buffer": 0, "BufferKind": 0})
}

// The conversion names the types the argument takes, and none where it takes
// every one. A result is made the type the operation declares.
func TestCATH157_ABufferSourceHasAConversion(t *testing.T) {
	src, diag := bindingsOf(t, cath157IDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, normalizeSpaces(src),
		`b.impl.Buf(rt.ToBuffer[Buffer]("ArrayBuffer")(b.ctx, call.Argument(0)))`,
		`b.impl.View(rt.ToBuffer[Buffer]("Uint8Array")(b.ctx, call.Argument(0)))`,
		`b.impl.Data(rt.ToBuffer[Buffer]("DataView")(b.ctx, call.Argument(0)))`,
		`b.impl.AnyView(rt.ToBuffer[Buffer]("Int8Array", "Int16Array", "Int32Array", "Uint8Array", "Uint16Array", "Uint32Array", "Uint8ClampedArray", "BigInt64Array", "BigUint64Array", "Float16Array", "Float32Array", "Float64Array", "DataView")(b.ctx, call.Argument(0)))`,
		`b.impl.Either(rt.ToBuffer[Buffer]()(b.ctx, call.Argument(0)))`,
		`b.impl.Shared(rt.ToBuffer[Buffer]()(b.ctx, call.Argument(0)))`,
		`b.impl.SharedOnly(rt.ToBuffer[Buffer]("SharedArrayBuffer")(b.ctx, call.Argument(0)))`,
		`b.impl.Maybe(rt.Nullable(rt.ToBuffer[Buffer]("ArrayBuffer"))(b.ctx, call.Argument(0)))`,
		`b.impl.Each(rt.Sequence(rt.ToBuffer[Buffer]())(b.ctx, call.Argument(0)))`,
		`d.Data = rt.Member(c, obj, "data", rt.ToBuffer[Buffer]())`,
		`d.Bytes = rt.Member(c, obj, "bytes", rt.ToBuffer[Buffer]("Uint8Array"))`,
		`b.impl.SetHeldAttr(rt.Nullable(rt.ToBuffer[Buffer]("Uint8Array"))(b.ctx, val))`,
		// Results: the declared type where it is one type, and what the value
		// says where it is more.
		`rt.WrapBufferAs(b.ctx, b.impl.Make(), "ArrayBuffer")`,
		`rt.WrapBufferAs(b.ctx, b.impl.Bytes(), "Uint8Array")`,
		`rt.WrapBufferAs(b.ctx, b.impl.Words(), "Uint16Array")`,
		`rt.WrapBufferAs(b.ctx, b.impl.DataView(), "DataView")`,
		`rt.WrapBufferAs(b.ctx, b.impl.None(), "ArrayBuffer")`,
		`rt.WrapBufferAs(b.ctx, b.impl.HeldAttr(), "Uint8Array")`,
		`rt.WrapAs[BufferSource](b.ctx, b.impl.Source())`,
		`rt.WrapAs[ArrayBufferView](b.ctx, b.impl.Same(`,
		`rt.WrapAs[[]Buffer](b.ctx, b.impl.Chunks())`,
	)
	wantCounts(t, src, map[string]int{"rt.Coerce[Buffer]": 0, "rt.Coerce[*Buffer]": 0, "rt.Coerce[any]": 0})
}

const cath157Runner = `package gen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

type fakeBlob struct{}

type fakeDoc struct {
	calls int
	held  *Buffer
}

// show is a buffer as the engine has it: its kind and its bytes.
func show(b Buffer) string {
	each := make([]string, len(b.Bytes))
	for i, x := range b.Bytes {
		each[i] = fmt.Sprint(x)
	}
	return string(b.Kind) + ":" + strings.Join(each, ",")
}

func (d *fakeDoc) taken(b Buffer) string { d.calls++; return show(b) }

func (d *fakeDoc) Buf(a Buffer) string        { return d.taken(a) }
func (d *fakeDoc) View(a Buffer) string       { return d.taken(a) }
func (d *fakeDoc) Data(a Buffer) string       { return d.taken(a) }
func (d *fakeDoc) AnyView(a Buffer) string    { return d.taken(a) }
func (d *fakeDoc) Either(a Buffer) string     { return d.taken(a) }
func (d *fakeDoc) Shared(a Buffer) string     { return d.taken(a) }
func (d *fakeDoc) SharedOnly(a Buffer) string { return d.taken(a) }
func (d *fakeDoc) Maybe(a *Buffer) string {
	d.calls++
	if a == nil {
		return "nil"
	}
	return show(*a)
}
func (d *fakeDoc) Opt(a Buffer) string {
	d.calls++
	if a.Kind == "" && a.Bytes == nil {
		return "none"
	}
	return show(a)
}
func (d *fakeDoc) Each(parts []Buffer) string {
	d.calls++
	each := make([]string, len(parts))
	for i, p := range parts {
		each[i] = show(p)
	}
	return strings.Join(each, "|")
}
func (d *fakeDoc) Part(p any) string {
	d.calls++
	switch p := p.(type) {
	case Buffer:
		return "Buffer " + show(p)
	case string:
		return "string " + p
	case *fakeBlob:
		return "blob"
	}
	return fmt.Sprintf("%T", p)
}
func (d *fakeDoc) Init(i Init) string {
	d.calls++
	shown := func(b *Buffer) string {
		if b == nil {
			return "unset"
		}
		return show(*b)
	}
	return shown(i.Data) + " " + shown(i.Bytes) + " " + fmt.Sprint(*i.N)
}
func (d *fakeDoc) Over1ArrayBuffer(a Buffer) string { return "buffer " + show(a) }
func (d *fakeDoc) Over1String(s string) string      { return "string " + s }

// Fill writes to the script's memory.
func (d *fakeDoc) Fill(a Buffer) {
	if a.Kind == BufferKindFloat32Array || a.Kind == BufferKindFloat64Array {
		panic("no float array is filled")
	}
	for i := range a.Bytes {
		a.Bytes[i] = 7
	}
}

// Feed gives a callback a buffer that says nothing of its kind, and Pull is
// what one returns.
func (d *fakeDoc) Feed(s Sink)        { s.Call(Buffer{Bytes: []byte{4, 5}}) }
func (d *fakeDoc) Pull(p Pull) string { return d.taken(p.Call()) }

func (d *fakeDoc) Same(a Buffer) Buffer { return a }
func (d *fakeDoc) Make() Buffer         { return Buffer{Bytes: []byte{1, 2}} }
func (d *fakeDoc) Bytes() Buffer        { return Buffer{Bytes: []byte{1, 2}} }
func (d *fakeDoc) Words() Buffer        { return Buffer{Bytes: []byte{1, 2}, Kind: BufferKindUint16Array} }
func (d *fakeDoc) DataView() Buffer     { return Buffer{Bytes: []byte{1, 2, 3}} }
func (d *fakeDoc) None() *Buffer        { return nil }
func (d *fakeDoc) Source() Buffer       { return Buffer{Bytes: []byte{255}, Kind: BufferKindInt8Array} }
func (d *fakeDoc) Chunks() []Buffer {
	return []Buffer{{Bytes: []byte{1}, Kind: BufferKindUint8Array}, {Bytes: []byte{2, 3}, Kind: BufferKindUint8Array}}
}
func (d *fakeDoc) Given() Init {
	n := int32(4)
	return Init{Data: &Buffer{Bytes: []byte{9}}, Bytes: &Buffer{Bytes: []byte{8}, Kind: BufferKindUint8Array}, N: &n}
}
func (d *fakeDoc) Mixed() any            { return Buffer{Bytes: []byte{5}, Kind: BufferKindDataView} }
func (d *fakeDoc) Piece() Piece          { return Piece{Bytes: []uint8{1, 2}, Kind: "Uint16Array"} }
func (d *fakeDoc) Pieces() []Piece       { return []Piece{d.Piece()} }
func (d *fakeDoc) HeldAttr() *Buffer     { return d.held }
func (d *fakeDoc) SetHeldAttr(v *Buffer) { d.held = v }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc, blob := &fakeDoc{}, &fakeBlob{}
	vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))
	vm.Set("blob", ctx.Wrap(blob, func() goja.DynamicObject { return newBlobBinding(ctx, blob) }))

	for _, js := range []string{
		// 1. Each type takes an object of that type, and the engine is given
		// which it is.
		"doc.buf(new ArrayBuffer(2)) === 'ArrayBuffer:0,0'",
		"doc.view(new Uint8Array([1, 2])) === 'Uint8Array:1,2'",
		"doc.data(new DataView(new ArrayBuffer(2))) === 'DataView:0,0'",
		"doc.anyView(new Int8Array([-1])) === 'Int8Array:255'",
		"doc.anyView(new DataView(new ArrayBuffer(1))) === 'DataView:0'",
		"doc.either(new Float32Array(1)) === 'Float32Array:0,0,0,0'",
		"doc.either(new ArrayBuffer(1)) === 'ArrayBuffer:0'",
		"doc.shared(new Uint8Array([3])) === 'Uint8Array:3'",
		// 3. A view over part of a buffer is that part.
		"doc.view(new Uint8Array([1, 2, 3, 4]).subarray(1, 3)) === 'Uint8Array:2,3'",
		"doc.data(new DataView(new Uint8Array([1, 2, 3, 4]).buffer, 3)) === 'DataView:4'",
		// 2. The bytes are the script's memory.
		"(function () { var a = new Uint8Array(4); doc.fill(a.subarray(1, 3)); return a.join() === '0,7,7,0' })()",
		"(function () { var a = new Uint16Array(2); doc.fill(new DataView(a.buffer, 2)); return a[0] === 0 && a[1] === 7 + 7 * 256 })()",
		// 4. Null and undefined are nil where the type is nullable, and an
		// optional argument that is not given is the buffer that is none.
		"doc.maybe(null) === 'nil'",
		"doc.maybe(undefined) === 'nil'",
		"doc.maybe(new ArrayBuffer(1)) === 'ArrayBuffer:0'",
		"doc.opt() === 'none'",
		"doc.opt(undefined) === 'none'",
		"doc.opt(new Uint8Array(0)) === 'Uint8Array:'",
		// 6. In a sequence, a union and a dictionary.
		"doc.each([new ArrayBuffer(1), new Uint8Array([5])]) === 'ArrayBuffer:0|Uint8Array:5'",
		"doc.each([]) === ''",
		"doc.part(new Uint8Array([1])) === 'Buffer Uint8Array:1'",
		"doc.part(new ArrayBuffer(1)) === 'Buffer ArrayBuffer:0'",
		"doc.part('s') === 'string s'",
		"doc.part(5) === 'string 5'",
		"doc.part(blob) === 'blob'",
		"doc.init() === 'unset unset 1'",
		"doc.init({data: new DataView(new ArrayBuffer(1)), bytes: new Uint8Array([2]), n: 3}) === 'DataView:0 Uint8Array:2 3'",
		// Overloads are told apart as before, and the one chosen is converted.
		"doc.over(new ArrayBuffer(1)) === 'buffer ArrayBuffer:0'",
		"doc.over('x') === 'string x'",
		// 5. A result is the type the operation declares.
		"(function () { var x = doc.make(); return x instanceof ArrayBuffer && x.byteLength === 2 })()",
		"(function () { var x = doc.bytes(); return x instanceof Uint8Array && x.join() === '1,2' })()",
		"(function () { var x = doc.words(); return x instanceof Uint16Array && x.length === 1 && x[0] === 1 + 2 * 256 })()",
		"(function () { var x = doc.dataView(); return x instanceof DataView && x.byteLength === 3 && x.getUint8(2) === 3 })()",
		"doc.none() === null",
		// Where the declared type is more than one, what the value says.
		"(function () { var x = doc.source(); return x instanceof Int8Array && x[0] === -1 })()",
		"(function () { var x = doc.chunks(); return Array.isArray(x) && x.length === 2 && x[1] instanceof Uint8Array && x[1].join() === '2,3' })()",
		"(function () { var x = doc.given(); return x.data instanceof ArrayBuffer && x.bytes instanceof Uint8Array && x.bytes[0] === 8 && x.n === 4 })()",
		"doc.mixed() instanceof DataView",
		// A view given back is a view of the same kind over the same memory.
		"(function () { var a = new Uint16Array(2), r = doc.same(a); r[1] = 9; return r instanceof Uint16Array && r.length === 2 && a[1] === 9 })()",
		"(function () { var a = new Uint8Array(4), r = doc.same(a.subarray(1, 3)); r[0] = 6; return r.length === 2 && a.join() === '0,6,0,0' })()",
		// A callback's argument is the type the callback declares, and what
		// it returns is converted as an argument of that type is.
		"(function () { var got; doc.feed(function (c) { got = c }); return got instanceof Uint8Array && got.join() === '4,5' })()",
		"doc.pull(function () { return new Uint8Array([8, 9]).buffer }) === 'ArrayBuffer:8,9'",
		// A dictionary is a dictionary, whatever its members are named.
		"JSON.stringify(doc.piece()) === '{\"bytes\":[1,2],\"kind\":\"Uint16Array\"}'",
		"Object.prototype.toString.call(doc.pieces()[0]) === '[object Object]' && doc.pieces()[0].kind === 'Uint16Array'",
		// An attribute.
		"doc.held === null",
		"(function () { doc.held = new Uint8Array([3]); var x = doc.held; return x instanceof Uint8Array && x.join() === '3' })()",
		"(function () { doc.held = null; return doc.held === null })()",
	} {
		holds(t, vm, js)
	}

	// 1. Anything else is refused, and the engine is not called.
	doc.calls = 0
	for _, js := range []string{
		"doc.buf({})", "doc.buf(5)", "doc.buf(new Uint8Array(2))", "doc.buf(null)", "doc.buf(undefined)", "doc.buf()",
		"doc.view(new Uint16Array(2))", "doc.view([1, 2])", "doc.view(new Uint8ClampedArray(1))", "doc.view(new ArrayBuffer(1))",
		"doc.data(new Uint8Array(1))", "doc.data(new ArrayBuffer(1))",
		"doc.anyView(new ArrayBuffer(1))", "doc.anyView({})",
		"doc.either('x')", "doc.either([1])", "doc.either({byteLength: 1})",
		"doc.shared('x')",
		// goja has no shared buffer: nothing is one.
		"doc.sharedOnly(new ArrayBuffer(1))",
		"doc.maybe(5)", "doc.maybe(new Uint8Array(1))",
		"doc.opt(null)", "doc.opt(new ArrayBuffer(1))",
		"doc.each([5])", "doc.each([new ArrayBuffer(1), null])",
		"doc.init({bytes: new ArrayBuffer(1)})", "doc.init({data: 5})",
		"doc.held = new ArrayBuffer(1)", "doc.held = 5",
		"doc.pull(function () { return new Uint8Array(1) })", "doc.pull(function () {})",
	} {
		throwsTypeError(t, vm, js)
	}
	if doc.calls != 0 {
		t.Errorf("the engine was called %d times for values that were refused", doc.calls)
	}
}
` + "\n"

func TestCATH157_BufferSourcesEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath157IDL, cath157Runner)
}

// A buffer source compiles wherever a type can be written, and where the IDL
// has a Buffer of its own the struct gives way to it.
func TestCATH157_EverywhereATypeIsWritten(t *testing.T) {
	const idl = `
typedef (ArrayBufferView or ArrayBuffer) BufferSource;
typedef (Uint8Array or DataView) ArrayBufferView;
typedef ArrayBuffer? MaybeBuffer;
callback Sink = undefined (Uint8Array chunk, optional ArrayBuffer? whole);
callback Source = BufferSource ();
[RaisesException] callback Reader = Uint8Array? (ArrayBuffer into);
dictionary Opts { ArrayBuffer? key = null; sequence<Uint8Array> parts = []; record<DOMString, DataView> named; };
[Exposed=Window] interface Buffer {};
[Exposed=Window] namespace Bytes { ArrayBuffer make(Uint8Array from); };
[Exposed=Window] interface Doc {
  constructor(BufferSource init, optional Uint8Array more);
  static ArrayBuffer of(DataView... views);
  [SameObject] readonly attribute Uint8Array same;
  readonly attribute FrozenArray<ArrayBuffer> frozen;
  attribute MaybeBuffer maybe;
  attribute BufferSource? source;
  record<DOMString, ArrayBuffer> named(record<DOMString, BufferSource> r);
  Promise<ArrayBuffer> later();
  undefined sink(Sink s, Source from, Reader r);
  undefined opts(optional Opts o = {});
  Opts given();
  undefined rest(Uint8Array... chunks);
  undefined nested(sequence<sequence<BufferSource>> rows, (sequence<Uint8Array> or DOMString) either);
  maplike<DOMString, Uint8Array>;
  Buffer buffer();
};`
	out, diags := both(t, idl)
	// The interface keeps its name, and the struct has an underscore.
	wantSource(t, out, "type Buffer interface {", "type Buffer_ struct {", "type BufferSource = Buffer_\n", "Buffer() Buffer\n")
	wantMessages(t, "layer 1", diags["layer 1"], `warning: the type of a buffer source is named "Buffer_" in Go — "Buffer" is interface "Buffer"`)
	generateAndBuild(t, mustIR(t, idl))
}
