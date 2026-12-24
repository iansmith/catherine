package codegen_test

// CATH-71 Phase 0: red tests — iterCallBody must emit a typed adapter closure
// for renderForEach, not pass a raw goja.Callable to ForEach.
//
// These tests describe the expected post-fix behavior. They fail on the current
// (broken) output because iterCallBody line 532 emits:
//
//	impl.ForEach(ctx.Callback(call.Argument(0)))
//
// which passes goja.Callable where ForEach expects func(V, uint32).

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// TestCATH71_ForEach_ValueOnly_NoRawCallable asserted that a value-only
// iterable<V> generates a typed adapter closure for forEach, not a bare
// goja.Callable argument. Since CATH-179 a value iterable's forEach is
// Array.prototype.forEach, as Web IDL has it ("define the iteration
// methods", step 1.2), so the layer-1 ForEach is not called at all: what is
// left of the contract is that no raw callable is handed to it. The typed
// adapter is asserted where forEach is still the engine's, below and in
// cath73 and cath74.
func TestCATH71_ForEach_ValueOnly_NoRawCallable(t *testing.T) {
	t.Parallel()
	def := keyedNodeList(iterable("any"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if strings.Contains(src, "ForEach(") || strings.Contains(src, "ctx.Callback(") {
		t.Errorf("a value iterable's forEach is Array.prototype's: the engine's ForEach is not called\n%s", src)
	}
	if !strings.Contains(src, `i.ArrayIteration("values", "keys", "entries", "forEach")`) {
		t.Errorf("a value iterable has Array.prototype's iteration methods\n%s", src)
	}
}

// TestCATH71_ForEach_PairIterator_NoRawCallable asserts that a pair-iterable
// iterable<K, V> also generates a typed adapter closure for forEach.
func TestCATH71_ForEach_PairIterator_NoRawCallable(t *testing.T) {
	t.Parallel()
	// DOMString→string (primitive), Node→any (unknown interface type).
	def := regularMergedDef("Map", "", pairIterable("DOMString", "Node"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if strings.Contains(src, "ForEach(ctx.Callback(") {
		t.Errorf("pair-iterable ForEach must not receive a raw goja.Callable\n%s", src)
	}
	if !strings.Contains(src, "impl.ForEach(func(") {
		t.Errorf("pair-iterable ForEach must receive a typed adapter closure\n%s", src)
	}
	// The adapter wraps each argument for JS as a result of its type is: the
	// value (an interface the fixture does not know, so any) and the key.
	// (Asserted of the value-only iterable before CATH-179, whose forEach is
	// no longer the engine's.)
	if !strings.Contains(src, "ctx.WrapAny(_v)") || !strings.Contains(src, "ctx.VM().ToValue(_k)") {
		t.Errorf("adapter closure must wrap the value and the key for JS\n%s", src)
	}
}
