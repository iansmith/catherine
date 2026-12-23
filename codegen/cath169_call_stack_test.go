package codegen_test

import "testing"

// CATH-169: a script that re-enters a generated binding without end is
// stopped by the limit Register sets, not by the program running out of stack.

const cath169IDL = `
dictionary Opts { DOMString not; };

[Exposed=Window]
interface Doc {
  undefined take(optional Opts o = {});
  DOMString name(DOMString s);
};
`

const cath169Runner = `package gen

import (
	"errors"
	"runtime/debug"
	"testing"

	"github.com/dop251/goja"
)

type fakeDoc struct{}

func (d *fakeDoc) Take(o Opts)          {}
func (d *fakeDoc) Name(s string) string { return s }

func TestE2E(t *testing.T) {
	// A sixteenth of the stack Go gives a 64-bit program: the limit is met
	// long before the stack is.
	debug.SetMaxStack(64 << 20)
	for _, js := range []string{
		"var o = { get not() { return doc.take(o) } }; doc.take(o)",
		"var o = { toString: function () { return doc.name(o) } }; doc.name(o)",
	} {
		vm := goja.New()
		ctx := Register(vm, e2eEnv{})
		doc := &fakeDoc{}
		vm.Set("doc", ctx.Wrap(doc, func() goja.DynamicObject { return newDocBinding(ctx, doc) }))

		_, err := vm.RunString(js)
		var stopped *goja.StackOverflowError
		if !errors.As(err, &stopped) {
			t.Errorf("%s: ended with %v, want a stack overflow error", js, err)
		}
		// Nothing is left half done: the same bindings convert again.
		if v, err := vm.RunString("doc.take({ not: 'a' }); doc.name('b')"); err != nil || v.String() != "b" {
			t.Errorf("after %s: %v, %v", js, v, err)
		}
	}
}
`

func TestCATH169_AScriptThatReentersABindingWithoutEndIsStopped(t *testing.T) {
	runGeneratedJS(t, cath169IDL, cath169Runner)
}
