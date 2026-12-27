package jsbinding

import "github.com/dop251/goja"

// states has what the bindings know of an object and a script is not to see:
// the platform of each platform object, and the pairIteration of each default
// iterator object. It is a WeakMap: what it has for an object lives as long
// as the object does, and keeps nothing alive after.
//
// The WeakMap is of a runtime made for it, where no script runs. So nothing a
// script does to its own runtime's WeakMap, before the Ctx was made or after,
// changes it, and no script is ever given what it has.
type states struct {
	weakMap goja.Value
	// get and set are the WeakMap's own methods, called as the Go functions
	// they are: each use of a platform object is a call of get.
	get, set func(goja.FunctionCall) goja.Value
	// asked is the argument of a call of get, here so that none is made for
	// each.
	asked [1]goja.Value
}

func newStates() states {
	vm := goja.New()
	weakMap, err := vm.New(vm.Get("WeakMap"))
	must(err)
	method := func(name string) func(goja.FunctionCall) goja.Value {
		return weakMap.Get(name).Export().(func(goja.FunctionCall) goja.Value)
	}
	return states{weakMap: weakMap, get: method("get"), set: method("set")}
}

// keep makes state what there is for obj. A state is a goja.Value, by the one
// it embeds, only for the WeakMap to take it as it is.
func (s *states) keep(obj *goja.Object, state goja.Value) {
	s.set(goja.FunctionCall{This: s.weakMap, Arguments: []goja.Value{obj, state}})
}

// of is what there is for obj: undefined where there is nothing.
func (s *states) of(obj *goja.Object) goja.Value {
	s.asked[0] = obj
	state := s.get(goja.FunctionCall{This: s.weakMap, Arguments: s.asked[:]})
	s.asked[0] = nil
	return state
}
