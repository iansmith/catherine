package jsbinding_test

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-147: a sequence and a record have nil for null in Go whether or not
// the IDL type is nullable, so the Go type cannot say what a nil one is. The
// generated call says: WrapNullable for a result whose type is nullable,
// where nil is null, and WrapAs for one whose type is not, where nil is the
// sequence or the record with nothing in it. The runtime guessed: an array
// for every nil slice, and null for every nil map.

// longs is a sequence type with a name, as layer 1 declares a typedef's.
type longs = []int32

func TestWrapNullable_ANilSequenceOrRecordIsNull(t *testing.T) {
	ctx := newCtx()
	for what, got := range map[string]goja.Value{
		"a nil sequence":                 jsbinding.WrapNullable[[]int32](ctx, nil),
		"a nil sequence of a named type": jsbinding.WrapNullable[longs](ctx, nil),
		"a nil sequence of objects":      jsbinding.WrapNullable[[]element](ctx, nil),
		"a nil record":                   jsbinding.WrapNullable[map[string]int32](ctx, nil),
	} {
		if !goja.IsNull(got) {
			t.Errorf("%s of a nullable type is %v, want null", what, got)
		}
	}
}

// One that is not nil is what it is as a result of the type that is not
// nullable, an empty one included.
func TestWrapNullable_WhatIsNotNilIsItself(t *testing.T) {
	ctx := domCtx()
	a := &mute{id: 1}
	for js, got := range map[string]goja.Value{
		`Array.isArray(x) && x.length === 0`:                         jsbinding.WrapNullable[[]int32](ctx, []int32{}),
		`Array.isArray(x) && x.join() === '1,2'`:                     jsbinding.WrapNullable[[]int32](ctx, []int32{1, 2}),
		`x.length === 1 && x[0].madeBy === 'Element'`:                jsbinding.WrapNullable[[]element](ctx, []element{a}),
		`x !== null && Object.keys(x).length === 0`:                  jsbinding.WrapNullable[map[string]int32](ctx, map[string]int32{}),
		`Object.getPrototypeOf(x) === Object.prototype && x.a === 1`: jsbinding.WrapNullable[map[string]int32](ctx, map[string]int32{"a": 1}),
		`x === null`:             jsbinding.WrapNullable[*int32](ctx, nil),
		`x === 7`:                jsbinding.WrapNullable[*int32](ctx, new(int32(7))),
		`x.madeBy === 'Element'`: jsbinding.WrapNullable[element](ctx, a),
		// What is inside it has no type to say it either, and is not null.
		`x.length === 2 && Array.isArray(x[0]) && x[0].length === 0`:        jsbinding.WrapNullable[[][]int32](ctx, [][]int32{nil, {}}),
		`x[0] !== null && Object.keys(x[0]).length === 0 && x.length === 1`: jsbinding.WrapNullable[[]map[string]int32](ctx, []map[string]int32{nil}),
	} {
		isTrueOf(t, ctx, got, js)
	}
	if got := jsbinding.WrapNullable[element](ctx, nil); !goja.IsNull(got) {
		t.Errorf("a nil object of a nullable type is %v, want null", got)
	}
}

// A nil sequence or record of a type that is not nullable is the one with
// nothing in it: the type has no null.
func TestWrapAs_ANilSequenceOrRecordIsEmpty(t *testing.T) {
	ctx := newCtx()
	const (
		noElements = `Array.isArray(x) && x.length === 0`
		noEntries  = `x !== null && Object.getPrototypeOf(x) === Object.prototype && Object.keys(x).length === 0`
	)
	for _, c := range []struct {
		js  string
		got goja.Value
	}{
		{noElements, jsbinding.WrapAs[[]int32](ctx, nil)},
		{noEntries, jsbinding.WrapAs[map[string]int32](ctx, nil)},
		// Held as nothing in particular, too: a union's sequence or record.
		{noElements, ctx.WrapAny([]any(nil))},
		{noEntries, ctx.WrapAny(map[string]any(nil))},
		// And inside another value.
		{`Array.isArray(x.a) && x.a.length === 0`, jsbinding.WrapAs[map[string][]int32](ctx, map[string][]int32{"a": nil})},
		{`x.a !== null && Object.keys(x.a).length === 0`, jsbinding.WrapAs[map[string]map[string]int32](ctx, map[string]map[string]int32{"a": nil})},
		{`x[0] !== null && Object.keys(x[0]).length === 0`, jsbinding.WrapAs[[]map[string]int32](ctx, []map[string]int32{nil})},
	} {
		isTrueOf(t, ctx, c.got, c.js)
	}
}

// Each nil record is an object of its own, the script's to change.
func TestWrapAs_ANilRecordIsANewObjectEachTime(t *testing.T) {
	ctx := newCtx()
	first := jsbinding.WrapAs[map[string]int32](ctx, nil)
	second := jsbinding.WrapAs[map[string]int32](ctx, nil)
	if goja.IsNull(first) || goja.IsNull(second) {
		t.Fatalf("a nil record is %v and %v, want two objects", first, second)
	}
	if first.SameAs(second) {
		t.Error("two nil records are one object")
	}
}
