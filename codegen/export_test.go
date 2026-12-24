package codegen

import (
	"maps"
	"slices"
)

// Test-only access to the generators' internals, for tests in package
// codegen_test.

// BuildGenerated and BuildBindings build a generator's file and diagnostics
// without the refusal to continue that Generate and GenerateBindings apply when
// the diagnostics hold an error.
var (
	BuildGenerated = buildGenerated
	BuildBindings  = buildBindings
)

// Entries returns every diagnostic recorded, warnings included, in insertion
// order.
func (d *Diagnostics) Entries() []Diagnostic {
	return d.entries
}

// RuntimeDOMException is the interface the generator leaves to the runtime.
const RuntimeDOMException = runtimeDOMException

// RuntimeDOMExceptionMembers is the members the generator takes the runtime's
// DOMException to have.
var RuntimeDOMExceptionMembers = runtimeDOMExceptionMembers

// RuntimeDOMExceptionAttributes is how many of those, the first, are
// attributes.
const RuntimeDOMExceptionAttributes = runtimeDOMExceptionAttributes

// CallbackTypeNames is the names the generator takes the bindings' type for a
// callback to have from rt.Callback, sorted.
func CallbackTypeNames() []string {
	return slices.Sorted(maps.Keys(callbackTypeNames))
}

// NumberLit is the Go expression for a number an IDL default is written as.
var NumberLit = numberLit
