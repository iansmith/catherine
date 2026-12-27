package jsbinding

import "github.com/dop251/goja"

// CallbacksRemembered is how many callbacks the context has a note of, the
// collected ones it has not yet swept among them.
func (c *Ctx) CallbacksRemembered() int { return len(c.callbacks) }

// Yielded is an array of what MapIterator and SetIterator take from seq
// (eachOf), or undefined where it is no sequence.
func (c *Ctx) Yielded(seq any) goja.Value {
	var items []any
	if !c.eachOf(seq, func(value goja.Value) { items = append(items, value) }) {
		return goja.Undefined()
	}
	return c.vm.NewArray(items...)
}

// WrappersRemembered is how many wrappers the context itself keeps.
func (c *Ctx) WrappersRemembered() int { return len(c.kept) }
