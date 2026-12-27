package codegen_test

import "testing"

// CATH-169: a script that re-enters a generated binding without end is
// stopped by the limit Register sets, not by the program running out of stack.

const cath169IDL = `
dictionary Opts { DOMString not; };

[Exposed=Window]
interface Doc {
  undefined take(optional Opts o = {});
};
`

const cath169Runner = `package gen

import (
	"errors"
	"runtime/debug"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeDoc struct{ taken int }

func (d *fakeDoc) Take(o Opts) { d.taken++ }

func TestE2E(t *testing.T) {
	// An eighth of the stack a 64-bit program can use: the limit is met long
	// before the stack is.
	debug.SetMaxStack(64 << 20)
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{}
	vm.Set("doc", jsbinding.WrapAs[Doc](ctx, doc))

	// The runtime's own tests have the other ways in: this one is through a
	// converter the generator wrote.
	const js = "var o = { get not() { return doc.take(o) } }; doc.take(o)"
	_, err := vm.RunString(js)
	var thrown *goja.Exception
	if !errors.As(err, &thrown) || thrown.Value().String() != "RangeError: Maximum call stack size exceeded" {
		t.Errorf("%s: ended with %v, want a stack overflow error", js, err)
	}
	// The script can catch it (CATH-231).
	got, err := vm.RunString("try { " + js + "; 'ended' } catch (e) { String(e instanceof RangeError) }")
	if err != nil || got.String() != "true" {
		t.Errorf("%s: a script that catches it gave %v, %v, want a RangeError caught", js, got, err)
	}
	// No conversion is left half done: the same binding converts again.
	if _, err := vm.RunString("doc.take({ not: 'a' })"); err != nil || doc.taken != 1 {
		t.Errorf("after %s: the engine was called %d times, %v", js, doc.taken, err)
	}
}
`

func TestCATH169_AScriptThatReentersABindingWithoutEndIsStopped(t *testing.T) {
	runGeneratedJS(t, cath169IDL, cath169Runner)
}
