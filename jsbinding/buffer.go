package jsbinding

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/dop251/goja"
)

// A buffer source (an ArrayBuffer, a DataView, a typed array) is to the engine
// one struct, which the generated package declares: the bytes the value
// stands for, and which of the types it is.
//
//	type Buffer struct {
//		Bytes []byte
//		Kind  BufferKind // a string type: "ArrayBuffer", "Uint8Array", ...
//	}
//
// The bytes are the script's memory and no copy, so what the engine writes
// there the script reads; and they are the part of its buffer that a view is
// over, no more. The runtime knows the struct by its shape (isBuffer), having
// no name for a type of the generated package.

// ToBuffer is the conversion to T, the struct of a buffer source, of an object
// of one of the types named: "ArrayBuffer", "DataView", a typed array's name.
// With none named it is of an object of any of them. Anything else is a
// TypeError. Nothing is of the type "SharedArrayBuffer", goja having no
// shared buffer.
func ToBuffer[T ~struct {
	Bytes []byte
	Kind  K
}, K ~string](types ...string) func(*Ctx, goja.Value) T {
	return func(c *Ctx, v goja.Value) T {
		kind := c.bufferSourceOf(v, types)
		if kind == "" {
			of := "a buffer source"
			if len(types) > 0 {
				of = "of the type " + strings.Join(types, " or ")
			}
			ThrowType(c.vm, "the value is not "+of)
		}
		return T(struct {
			Bytes []byte
			Kind  K
		}{c.bufferBytes(v.(*goja.Object), kind), K(kind)})
	}
}

// bufferBytes is the bytes obj stands for, obj being a buffer source of the
// type kind (bufferSource): all of an ArrayBuffer, and of a view the part of
// its buffer it is over. The slice ends where they do, so that what the
// engine appends to it is written somewhere else.
func (c *Ctx) bufferBytes(obj *goja.Object, kind string) []byte {
	if kind == "ArrayBuffer" {
		whole := arrayBufferBytes(obj)
		return whole[:len(whole):len(whole)]
	}
	// Asked of the object by the getters the context was made with, not by
	// its properties, which a script can give it.
	part := c.views.arrayPart
	if kind == "DataView" {
		part = c.views.dataPart
	}
	get := func(i int) goja.Value {
		v, err := part[i](obj)
		must(err)
		return v
	}
	buffer, _ := get(0).Export().(goja.ArrayBuffer)
	if buffer.Detached() {
		// A buffer that has been detached has no bytes, and a DataView of
		// one throws at being asked where its bytes are.
		return nil
	}
	whole := buffer.Bytes()
	from, n := int(get(1).ToInteger()), int(get(2).ToInteger())
	if from+n > len(whole) {
		return nil
	}
	return whole[from : from+n : from+n]
}

// arrayBufferBytes is the bytes of v, an ArrayBuffer: the memory itself, and
// none of one that has been detached.
func arrayBufferBytes(v goja.Value) []byte {
	ab, _ := v.Export().(goja.ArrayBuffer)
	return ab.Bytes()
}

var bytesType = reflect.TypeFor[[]byte]()

// isBuffer reports whether t is the struct of a buffer source: Bytes, a
// []byte, and Kind, a string type, and nothing else, with no exported method.
// Neither field has a tag: a dictionary's fields each have one (dictShapeOf),
// so a dictionary with the members bytes and kind is no buffer.
func isBuffer(t reflect.Type) bool {
	if t.Kind() != reflect.Struct || t.NumField() != 2 {
		return false
	}
	bytes, kind := t.Field(0), t.Field(1)
	return bytes.Name == "Bytes" && bytes.Type == bytesType && bytes.Tag == "" &&
		kind.Name == "Kind" && kind.Type.Kind() == reflect.String && kind.Tag == "" &&
		reflect.PointerTo(t).NumMethod() == 0
}

// WrapBufferAs is the JavaScript value of v, the struct of a buffer source or
// a pointer to one, for a result whose IDL type is the buffer source type as:
// an object of that type, whatever kind v says it is, over v's bytes, which
// are the engine's memory and no copy. Where as is "" (the declared type is
// more than one type, as BufferSource is) the type is the kind v says, and an
// ArrayBuffer where it says none. A nil pointer is null, and so is no value
// at all.
//
// It throws a RangeError where the bytes are not a whole number of the
// type's elements, and a TypeError for a type the runtime has no objects of.
func WrapBufferAs[T any](c *Ctx, v T, as string) goja.Value {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return goja.Null()
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return goja.Null()
		}
		rv = rv.Elem()
	}
	if !isBuffer(rv.Type()) {
		return WrapAs(c, v)
	}
	return c.wrapBuffer(rv, as)
}

// wrapBuffer is WrapBufferAs of rv, the struct of a buffer source.
func (c *Ctx) wrapBuffer(rv reflect.Value, as string) goja.Value {
	if as == "" {
		as = rv.Field(1).String()
	}
	bytes := rv.Field(0).Bytes()
	if bytes == nil {
		bytes = []byte{}
	}
	buffer := c.vm.ToValue(c.vm.NewArrayBuffer(bytes))
	if as == "" || as == "ArrayBuffer" {
		return buffer
	}
	maker := c.views.makers[as]
	if maker == nil {
		ThrowType(c.vm, fmt.Sprintf("there is no %s to make of a buffer", as))
	}
	view, err := c.vm.New(maker, buffer)
	must(err)
	return view
}
