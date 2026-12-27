package jsbinding

import (
	"fmt"

	"github.com/dop251/goja"
)

// A context is made before any script runs (NewCtx). What is here says so,
// and what a script took away, where one ran first and NewCtx cannot do
// without it.

// builtinsToSetUp is the JavaScript that gives each built-in the programs
// NewCtx runs cannot do without, the ones they call or make something of
// there and then. One that is only taken for later is not among them. What
// has another as its property comes after it.
var builtinsToSetUp = []string{
	"Object",
	"Object.getPrototypeOf",
	"Object.getOwnPropertyDescriptor",
	"Object.defineProperty",
	"Object.keys",
	"Reflect",
	"Symbol",
	"Error",
	"TypeError",
	"WeakMap",
	"Array.prototype.forEach",
	"ArrayBuffer",
	"Int8Array",
	"DataView",
}

var setUpProgram = readerProgram("setup.js", builtinsToSetUp)

// lateContext, deferred by NewCtx, makes of a script's error that NewCtx
// panicked with an error that says what is wrong: that a script ran before the
// context was made, and which built-in it took away, where one is gone. Any
// other panic goes on as it is.
func lateContext(vm *goja.Runtime) {
	switch thrown := recover().(type) {
	case nil:
	case *goja.Exception:
		what := ""
		if name := takenAway(vm); name != "" {
			what = ", and one took " + name + " away"
		}
		panic(fmt.Errorf("jsbinding: a context is made before any script runs%s: %w", what, thrown))
	default:
		panic(thrown)
	}
}

// takenAway is the first of builtinsToSetUp that is not there: not an object,
// as every one of them is, or one that throws when it is read. "" where each
// is.
func takenAway(vm *goja.Runtime) string {
	made, err := vm.RunProgram(setUpProgram)
	must(err)
	builtin, _ := goja.AssertFunction(made)
	for which, name := range builtinsToSetUp {
		v, err := builtin(goja.Undefined(), vm.ToValue(which))
		must(err)
		if _, there := v.(*goja.Object); !there {
			return name
		}
	}
	return ""
}
