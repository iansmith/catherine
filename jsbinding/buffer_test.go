package jsbinding_test

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-157: a buffer source (an ArrayBuffer, a DataView, a typed array) is
// one Go struct, the bytes it stands for and which of them it is. The bytes
// are the script's memory.

// buf is the struct as the generator declares it.
type (
	bufKind string
	buf     struct {
		Bytes []byte
		Kind  bufKind
	}
)

// whichBuf is the conversion by convert, as the kind and the bytes.
func whichBuf(convert func(*jsbinding.Ctx, goja.Value) buf) func(*jsbinding.Ctx, goja.Value) string {
	return func(c *jsbinding.Ctx, v goja.Value) string {
		b := convert(c, v)
		return fmt.Sprintf("%s%v", b.Kind, b.Bytes)
	}
}

func TestToBuffer(t *testing.T) {
	// With no type named, any buffer source: each is the kind it is, and the
	// bytes are those of the part of the buffer a view is over.
	checkConversion(t, "any buffer source", whichBuf(jsbinding.ToBuffer[buf]()),
		row{"new ArrayBuffer(2)", `"ArrayBuffer[0 0]"`},
		row{"new Uint8Array([1, 2])", `"Uint8Array[1 2]"`},
		row{"new Uint8ClampedArray([300])", `"Uint8ClampedArray[255]"`},
		row{"new Int8Array([-1])", `"Int8Array[255]"`},
		row{"new Float32Array(1)", `"Float32Array[0 0 0 0]"`},
		row{"new Uint16Array(2)", `"Uint16Array[0 0 0 0]"`},
		row{"new Uint8Array(0)", `"Uint8Array[]"`},
		row{"new Uint8Array([1, 2, 3, 4]).subarray(1, 3)", `"Uint8Array[2 3]"`},
		row{"new Uint8Array(new Uint8Array([1, 2, 3, 4]).buffer, 2)", `"Uint8Array[3 4]"`},
		row{"new DataView(new Uint8Array([1, 2, 3, 4]).buffer, 1, 2)", `"DataView[2 3]"`},
		row{"new DataView(new ArrayBuffer(1))", `"DataView[0]"`},
		// Nothing else is one, whatever it looks like.
		row{"({})", "TypeError"},
		row{"5", "TypeError"},
		row{"'x'", "TypeError"},
		row{"[1, 2]", "TypeError"},
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
		row{"({buffer: new ArrayBuffer(1), byteOffset: 0, byteLength: 1})", "TypeError"},
		row{"Object.create(Uint8Array.prototype)", "TypeError"},
		row{"Object.create(DataView.prototype)", "TypeError"},
		row{"Uint8Array", "TypeError"},
	)
	// With types named, only an object of one of them.
	checkConversion(t, "an ArrayBuffer", whichBuf(jsbinding.ToBuffer[buf]("ArrayBuffer")),
		row{"new ArrayBuffer(1)", `"ArrayBuffer[0]"`},
		row{"new Uint8Array(1)", "TypeError"},
		row{"new DataView(new ArrayBuffer(1))", "TypeError"},
		row{"new Uint8Array(1).buffer", `"ArrayBuffer[0]"`},
	)
	checkConversion(t, "a Uint8Array", whichBuf(jsbinding.ToBuffer[buf]("Uint8Array")),
		row{"new Uint8Array([7])", `"Uint8Array[7]"`},
		row{"new Uint8ClampedArray(1)", "TypeError"},
		row{"new Uint16Array(1)", "TypeError"},
		row{"new Int8Array(1)", "TypeError"},
		row{"new ArrayBuffer(1)", "TypeError"},
		row{"new DataView(new ArrayBuffer(1))", "TypeError"},
		row{"[7]", "TypeError"},
	)
	checkConversion(t, "a DataView or an Int16Array", whichBuf(jsbinding.ToBuffer[buf]("DataView", "Int16Array")),
		row{"new DataView(new ArrayBuffer(1))", `"DataView[0]"`},
		row{"new Int16Array(1)", `"Int16Array[0 0]"`},
		row{"new Uint16Array(1)", "TypeError"},
		row{"new ArrayBuffer(1)", "TypeError"},
	)
	// goja has no shared buffer: nothing is a SharedArrayBuffer.
	checkConversion(t, "a SharedArrayBuffer", whichBuf(jsbinding.ToBuffer[buf]("SharedArrayBuffer")),
		row{"new ArrayBuffer(1)", "TypeError"},
	)
	// A nullable one is a pointer, as any value type's is.
	checkConversion(t, "a nullable ArrayBuffer",
		func(c *jsbinding.Ctx, v goja.Value) string {
			b := jsbinding.Nullable(jsbinding.ToBuffer[buf]("ArrayBuffer"))(c, v)
			if b == nil {
				return "nil"
			}
			return whichBuf(func(*jsbinding.Ctx, goja.Value) buf { return *b })(c, v)
		},
		row{"null", `"nil"`},
		row{"undefined", `"nil"`},
		row{"new ArrayBuffer(1)", `"ArrayBuffer[0]"`},
		row{"5", "TypeError"},
	)
}

// The bytes are the script's memory: what the engine writes there the script
// reads, and the engine has no more of the buffer than the view is over.
func TestToBuffer_TheBytesAreTheScripts(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.Set("fill", func(call goja.FunctionCall) goja.Value {
		b := jsbinding.ToBuffer[buf]()(ctx, call.Argument(0))
		for i := range b.Bytes {
			b.Bytes[i] = byte(i + 7)
		}
		// What is appended is the engine's own: the slice ends where the view
		// does.
		_ = append(b.Bytes, 99)
		return vm.ToValue(len(b.Bytes))
	})
	for _, js := range []string{
		`var a = new Uint8Array(4); fill(a.subarray(1, 3)) === 2 && a.join() === "0,7,8,0"`,
		`var ab = new ArrayBuffer(2); fill(ab) === 2 && new Uint8Array(ab).join() === "7,8"`,
		`var whole = new Uint8Array(4), d = new DataView(whole.buffer, 2, 1); fill(d) === 1 && whole.join() === "0,0,7,0"`,
		`var w = new Uint16Array(2); fill(new Uint16Array(w.buffer, 2)) === 2 && w[0] === 0 && w[1] === 7 + 8 * 256`,
	} {
		isTrue(t, vm, js)
	}
}

// What a buffer source is, and where its bytes are, is asked of the object
// itself: nothing a script has put on it, on its prototype or in the globals
// is read.
func TestToBuffer_WhatAScriptHasPutInTheWay(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	vm.Set("which", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(whichBuf(jsbinding.ToBuffer[buf]())(ctx, call.Argument(0)))
	})
	for _, js := range []string{
		`var v = new Uint8Array([1, 2, 3]).subarray(1);
		 Object.defineProperty(v, "buffer", {value: new ArrayBuffer(8)});
		 Object.defineProperty(v, "byteOffset", {value: 0});
		 Object.defineProperty(v, "byteLength", {value: 8});
		 Object.defineProperty(v, "length", {value: 8});
		 which(v) === "Uint8Array[2 3]"`,
		`var proto = Object.getPrototypeOf(Uint8Array.prototype);
		 ["buffer", "byteOffset", "byteLength"].forEach(function (k) {
			Object.defineProperty(proto, k, {get: function () { throw new Error("read " + k) }});
			Object.defineProperty(DataView.prototype, k, {get: function () { throw new Error("read " + k) }});
		 });
		 which(new Uint8Array([4, 5])) === "Uint8Array[4 5]" && which(new DataView(new ArrayBuffer(1))) === "DataView[0]"`,
		`var u = new Uint8Array([6]); Uint8Array = null; ArrayBuffer = null; DataView = null; which(u) === "Uint8Array[6]"`,
	} {
		isTrue(t, vm, js)
	}
}

// A result is made the type the operation declares, from the bytes the engine
// returns: or, where the declared type is more than one (BufferSource), the
// kind the value says, an ArrayBuffer where it says none.
func TestWrapBufferAs(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	bytes := []byte{1, 2, 3, 4}
	for _, r := range []struct {
		made goja.Value
		js   string
	}{
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, "Uint8Array"), `x instanceof Uint8Array && x.join() === "1,2,3,4"`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, "ArrayBuffer"), `x instanceof ArrayBuffer && x.byteLength === 4`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, "Uint16Array"), `x instanceof Uint16Array && x.length === 2 && x[0] === 1 + 2 * 256`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, "Float32Array"), `x instanceof Float32Array && x.length === 1`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, "DataView"), `x instanceof DataView && x.byteLength === 4 && x.getUint8(3) === 4`},
		// The declared type, whatever the value says it is.
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes, Kind: "Uint16Array"}, "Uint8Array"), `x instanceof Uint8Array && x.length === 4`},
		// No declared type: what the value says.
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes, Kind: "Uint16Array"}, ""), `x instanceof Uint16Array && x.length === 2`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes, Kind: "DataView"}, ""), `x instanceof DataView`},
		{jsbinding.WrapBufferAs(ctx, buf{Bytes: bytes}, ""), `x instanceof ArrayBuffer && x.byteLength === 4`},
		// None at all is an empty one, and a nil pointer is null.
		{jsbinding.WrapBufferAs(ctx, buf{}, "Uint8Array"), `x instanceof Uint8Array && x.length === 0`},
		{jsbinding.WrapBufferAs(ctx, buf{}, "ArrayBuffer"), `x instanceof ArrayBuffer && x.byteLength === 0`},
		{jsbinding.WrapBufferAs(ctx, (*buf)(nil), "Uint8Array"), `x === null`},
		{jsbinding.WrapBufferAs(ctx, &buf{Bytes: bytes}, "Uint8Array"), `x instanceof Uint8Array && x.length === 4`},
	} {
		if got := evalWith(t, ctx, r.made, r.js); got.Export() != true {
			t.Errorf("%s is %v, want true", r.js, got)
		}
	}

	// Every type of view the runtime has can be made.
	for _, name := range []string{"Int8Array", "Int16Array", "Int32Array", "Uint8Array", "Uint16Array", "Uint32Array",
		"Uint8ClampedArray", "BigInt64Array", "BigUint64Array", "Float32Array", "Float64Array", "DataView"} {
		made := jsbinding.WrapBufferAs(ctx, buf{Bytes: make([]byte, 8)}, name)
		if got := evalWith(t, ctx, made, `x instanceof `+name+` && x.byteLength === 8`); got.Export() != true {
			t.Errorf("8 bytes declared %s are not one", name)
		}
	}

	// The bytes are the engine's memory, not a copy.
	mine := []byte{1, 2}
	vm.Set("x", jsbinding.WrapBufferAs(ctx, buf{Bytes: mine}, "Uint8Array"))
	mine[0] = 9
	isTrue(t, vm, `x[0] === 9 && (x[1] = 5, true)`)
	if mine[1] != 5 {
		t.Errorf("the script wrote 5, the engine reads %d", mine[1])
	}

	// What cannot be made is thrown: bytes that are not a whole number of
	// elements, and a type there are no objects of.
	vm.Set("make", func(call goja.FunctionCall) goja.Value {
		return jsbinding.WrapBufferAs(ctx, buf{Bytes: []byte{1, 2, 3}}, call.Argument(0).String())
	})
	for _, js := range []string{
		`(function () { try { make("Uint16Array") } catch (e) { return e instanceof RangeError } return false })()`,
		`(function () { try { make("SharedArrayBuffer") } catch (e) { return e instanceof TypeError } return false })()`,
		`(function () { try { make("NoSuchArray") } catch (e) { return e instanceof TypeError } return false })()`,
		`make("Uint8Array").length === 3`,
	} {
		isTrue(t, vm, js)
	}

	// The types are those the context was made with, whatever a script has
	// done to the globals since.
	isTrue(t, vm, `var U8 = Uint8Array, AB = ArrayBuffer; Uint8Array = function () { throw new Error("called") }; ArrayBuffer = null;
		make("Uint8Array") instanceof U8 && make("ArrayBuffer") instanceof AB`)
}

// Where nothing declares the type (an element of a sequence, a member of a
// dictionary or of a union, an `any`), a buffer is what its kind says.
func TestWrap_ABufferIsWhatItsKindSays(t *testing.T) {
	type holder struct {
		Data *buf  `json:"data,omitempty"`
		N    int32 `json:"n"`
	}
	ctx := newCtx()
	one := buf{Bytes: []byte{1, 2}, Kind: "Uint8Array"}
	for _, r := range []struct {
		made goja.Value
		js   string
	}{
		{jsbinding.WrapAs(ctx, one), `x instanceof Uint8Array && x.join() === "1,2"`},
		{jsbinding.WrapAs(ctx, buf{Bytes: []byte{1}}), `x instanceof ArrayBuffer && x.byteLength === 1`},
		{jsbinding.WrapAs(ctx, &one), `x instanceof Uint8Array`},
		{jsbinding.WrapAs(ctx, (*buf)(nil)), `x === null`},
		{ctx.WrapAny(one), `x instanceof Uint8Array`},
		{jsbinding.WrapAs(ctx, []buf{one, {Bytes: []byte{3}, Kind: "DataView"}}),
			`Array.isArray(x) && x.length === 2 && x[0] instanceof Uint8Array && x[1] instanceof DataView`},
		{jsbinding.WrapAs(ctx, map[string]buf{"k": one}), `x.k instanceof Uint8Array`},
		{jsbinding.WrapAs(ctx, holder{Data: &one, N: 3}), `x.data instanceof Uint8Array && x.n === 3 && Object.keys(x).join() === "data,n"`},
		{jsbinding.WrapAs(ctx, holder{N: 3}), `!("data" in x)`},
	} {
		if got := evalWith(t, ctx, r.made, r.js); got.Export() != true {
			t.Errorf("%s is %v, want true", r.js, got)
		}
	}
}

// methodical has the fields of the struct of a buffer, and a method.
type methodical struct {
	Bytes []byte
	Kind  bufKind
}

func (methodical) Len() int { return 0 }

// A struct that only looks like one is not: the fields are these two, of
// these types and with no tag, as a dictionary's have, and it has no method.
func TestWrap_WhatIsNoBuffer(t *testing.T) {
	type (
		more struct {
			Bytes []byte
			Kind  bufKind
			Also  int
		}
		words struct {
			Bytes []string
			Kind  bufKind
		}
		number struct {
			Bytes []byte
			Kind  int
		}
		// What the generator declares for
		// dictionary Piece { sequence<octet> bytes; DOMString kind; }.
		dictionary struct {
			Bytes []uint8 `json:"bytes"`
			Kind  string  `json:"kind"`
		}
	)
	ctx := newCtx()
	for what, made := range map[string]goja.Value{
		"a third field":     jsbinding.WrapAs(ctx, more{Bytes: []byte{1}}),
		"Bytes of strings":  jsbinding.WrapAs(ctx, words{}),
		"Kind of a number":  jsbinding.WrapAs(ctx, number{Bytes: []byte{1}}),
		"a method":          jsbinding.WrapAs(ctx, methodical{Bytes: []byte{1}}),
		"a dictionary":      jsbinding.WrapAs(ctx, dictionary{Bytes: []byte{1}, Kind: "Uint8Array"}),
		"a dictionary's":    jsbinding.WrapAs(ctx, &dictionary{Bytes: []byte{1}, Kind: "Uint8Array"}),
		"dictionaries":      jsbinding.WrapAs(ctx, []dictionary{{Bytes: []byte{1}, Kind: "Uint8Array"}}),
		"a declared result": jsbinding.WrapBufferAs(ctx, dictionary{Bytes: []byte{1}, Kind: "k"}, "Uint8Array"),
	} {
		if got := evalWith(t, ctx, made, `[].concat(x).every(function (x) { return !(x instanceof ArrayBuffer) && !ArrayBuffer.isView(x) })`); got.Export() != true {
			t.Errorf("a struct with %s was made a buffer", what)
		}
	}
	// The dictionary is the object of its members.
	made := jsbinding.WrapAs(ctx, dictionary{Bytes: []byte{1, 2}, Kind: "k"})
	if got := evalWith(t, ctx, made, `JSON.stringify(x)`).String(); got != `{"bytes":[1,2],"kind":"k"}` {
		t.Errorf("a dictionary with the fields of a buffer is %s", got)
	}
}

// No value at all is null, as a nil pointer is.
func TestWrapBufferAs_NoValueIsNull(t *testing.T) {
	ctx := newCtx()
	if got := jsbinding.WrapBufferAs[any](ctx, nil, "Uint8Array"); !goja.IsNull(got) {
		t.Errorf("WrapBufferAs of nil is %v, want null", got)
	}
}

// A buffer the engine has detached has no bytes, and neither has a view of
// it: a DataView too, which throws at being asked where its bytes are.
func TestToBuffer_ADetachedBufferHasNoBytes(t *testing.T) {
	for _, js := range []string{`new ArrayBuffer(4)`, `new Uint8Array(4)`, `new Uint16Array(new ArrayBuffer(8), 2, 2)`, `new DataView(new ArrayBuffer(4), 1, 2)`} {
		ctx := newCtx()
		v := evalJS(t, ctx, js)
		whole := evalWith(t, ctx, v, `x instanceof ArrayBuffer ? x : x.buffer`).Export().(goja.ArrayBuffer)
		if !whole.Detach() {
			t.Fatalf("%s: the buffer was not detached", js)
		}
		err := ctx.VM().Try(func() {
			if b := jsbinding.ToBuffer[buf]()(ctx, v); len(b.Bytes) != 0 || b.Kind == "" {
				t.Errorf("%s, detached: got %d bytes of kind %q, want none and its kind", js, len(b.Bytes), b.Kind)
			}
		})
		if err != nil {
			t.Errorf("%s, detached: threw %v, want no bytes", js, err)
		}
	}
}

// A context made after a script has run makes every type of view all the
// same, and asks nothing of the global but the built-ins by their own names:
// not what the script or the host put there under another.
func TestWrapBufferAs_AContextMadeAfterAScript(t *testing.T) {
	vm := goja.New()
	if _, err := vm.RunString(`var q = 1; function f() {}
		globalThis.Alias = Uint8Array;
		Object.defineProperty(globalThis, "trap", { get: function () { throw new Error("read") }, configurable: true });`); err != nil {
		t.Fatal(err)
	}
	ctx := jsbinding.NewCtx(vm, fakeEnv{})
	for _, name := range []string{"Uint8Array", "Float64Array", "DataView"} {
		made := jsbinding.WrapBufferAs(ctx, buf{Bytes: make([]byte, 8)}, name)
		if got := evalWith(t, ctx, made, `x instanceof `+name); got.Export() != true {
			t.Errorf("8 bytes declared %s are not one", name)
		}
	}
	// A global that is a typed array's constructor by another name is no type.
	vm.Set("make", func(goja.FunctionCall) goja.Value {
		return jsbinding.WrapBufferAs(ctx, buf{Bytes: []byte{1}}, "Alias")
	})
	isTrue(t, vm, `(function () { try { make() } catch (e) { return e instanceof TypeError } return false })()`)
}
