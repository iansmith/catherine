package jsbinding

import (
	"fmt"
	"reflect"

	"github.com/dop251/goja"
)

// The iteration of an interface that declares iterable, maplike or setlike
// (Web IDL's iterable, maplike and setlike declarations): what entries, keys
// and values return, and what makes an object of the interface iterable.

// iteration is the built-ins iterators are made with, as they were when the
// Ctx was made. One that was not a function then is not one here, and what
// needs it throws a TypeError.
type iteration struct {
	// entries, keys and forEach are Array.prototype's, which a value
	// iterable's prototype has as its own (ArrayIteration); values is the
	// Ctx's arrayIter.
	entries, keys, forEach goja.Value
	// A Map iterator is that of a Map made here, and a Set iterator that of
	// a Set (builtinIterator).
	newMap, mapSet, mapValues goja.Value
	newSet, setAdd, setValues goja.Value
	// states has the pairIteration of each default iterator object, which
	// has no property of its own to keep it in: a WeakMap, so that an
	// iterator a script has let go of is no longer kept.
	states             *goja.Object
	stateOf, haveState goja.Callable
	// prototype is %Iterator.prototype%, which an iterator prototype object
	// inherits from: nil where Arrays had no iterator.
	prototype *goja.Object
}

// iterationProgram gives the built-ins of iteration, in the order
// newIteration reads them: undefined for one a script has taken away.
var iterationProgram = goja.MustCompile("iteration.js", `(function () {
	return [
		function () { return Array.prototype.entries }, function () { return Array.prototype.keys },
		function () { return Array.prototype.forEach },
		function () { return Map }, function () { return Map.prototype.set }, function () { return Map.prototype.values },
		function () { return Set }, function () { return Set.prototype.add }, function () { return Set.prototype.values },
		function () { return new WeakMap() }, function () { return WeakMap.prototype.get }, function () { return WeakMap.prototype.set },
	].map(function (get) { try { return get() } catch (e) { return undefined } })
})`, true)

func newIteration(vm *goja.Runtime, builtins goja.Callable, arrayIterProto *goja.Object) iteration {
	made, err := builtins(goja.Undefined())
	must(err)
	at := func(i int) goja.Value { return made.(*goja.Object).Get(fmt.Sprint(i)) }
	it := iteration{
		entries: at(0), keys: at(1), forEach: at(2),
		newMap: at(3), mapSet: at(4), mapValues: at(5),
		newSet: at(6), setAdd: at(7), setValues: at(8),
	}
	it.states, _ = at(9).(*goja.Object)
	it.stateOf, _ = goja.AssertFunction(at(10))
	it.haveState, _ = goja.AssertFunction(at(11))
	if arrayIterProto != nil {
		it.prototype = arrayIterProto.Prototype()
	}
	return it
}

// builtin is fn, one of the built-ins of iteration, as a function: a
// TypeError where a script had taken it away before the Ctx was made.
func (c *Ctx) builtin(fn goja.Value, name string) goja.Callable {
	call, ok := goja.AssertFunction(fn)
	if !ok {
		ThrowType(c.vm, name+" was not a function when the bindings were made")
	}
	return call
}

// eachOf calls item for each of what seq yields, an iter.Seq[T] or an
// iter.Seq2[K, V] passed as any, until item says to stop: with what makes the
// JavaScript value of it, which is a [key, value] array of a pair, and
// converts each as a result of the type the sequence declares is. A nil
// sequence yields nothing. It reports false, and calls nothing, where seq is
// not a sequence.
func (c *Ctx) eachOf(seq any, item func(value func() goja.Value) bool) bool {
	rv := reflect.ValueOf(seq)
	if rv.Kind() != reflect.Func || rv.Type().NumIn() != 1 {
		return false
	}
	yields := rv.Type().In(0)
	if rv.IsNil() {
		return yields.Kind() == reflect.Func
	}
	one := func(v reflect.Value) goja.Value { return c.wrap(v.Type(), v.Interface()) }
	rv.Call([]reflect.Value{reflect.MakeFunc(yields, func(args []reflect.Value) []reflect.Value {
		more := item(func() goja.Value {
			if len(args) == 2 {
				return c.vm.NewArray(one(args[0]), one(args[1]))
			}
			return one(args[0])
		})
		return []reflect.Value{reflect.ValueOf(more)}
	})})
	return true
}

// builtinIterator is a Map iterator or a Set iterator (kind) over what seq
// yields now: the values iterator of a new Map or Set (construct), which
// keep puts each in, with its place, in order. It does not follow the
// sequence after.
func (c *Ctx) builtinIterator(seq any, kind string, construct, values goja.Value, keep func(kept goja.Value, at int, v goja.Value)) goja.Value {
	c.builtin(construct, kind)
	iterate := c.builtin(values, kind+".prototype.values")
	kept, err := c.vm.New(construct)
	must(err)
	at := 0
	c.eachOf(seq, func(value func() goja.Value) bool {
		keep(kept, at, value())
		at++
		return true
	})
	iterator, err := iterate(kept)
	must(err)
	return iterator
}

// pairIteration is what a default iterator object has: the interface it is
// an iterator of, the sequence it reads, asked for again at each step, and
// the index of what it gives next.
type pairIteration struct {
	of    *Interface
	seq   func() any
	index int
}

// iteratorPrototype is the interface's iterator prototype object, which its
// default iterator objects have as their prototype: it inherits from
// %Iterator.prototype%, has next, and says it is the interface's Iterator.
func (i *Interface) iteratorPrototype() *goja.Object {
	if i.iterators == nil {
		i.iterators = i.c.vm.NewObject()
		if proto := i.c.iteration.prototype; proto != nil {
			must(i.iterators.SetPrototype(proto))
		}
		must(i.iterators.DefineDataProperty("next", i.c.function("next", 0, i.next), yes, yes, yes))
		must(i.iterators.DefineDataPropertySymbol(goja.SymToStringTag, i.c.vm.ToValue(i.b.Name+" Iterator"), no, yes, no))
	}
	return i.iterators
}

// next is the next of the interface's iterator prototype object: the value
// at the iterator's index of what the engine has now, and whether there was
// none. Being done is not for good: the sequence may yield more later.
func (i *Interface) next(call goja.FunctionCall) goja.Value {
	c := i.c
	var state *pairIteration
	if _, isObject := call.This.(*goja.Object); isObject && c.iteration.stateOf != nil {
		kept, err := c.iteration.stateOf(c.iteration.states, call.This)
		must(err)
		state, _ = kept.Export().(*pairIteration)
	}
	if state == nil || state.of != i {
		ThrowType(c.vm, fmt.Sprintf("next called on an object that is not a %s Iterator", i.b.Name))
	}
	var value goja.Value
	at := 0
	c.eachOf(state.seq(), func(made func() goja.Value) bool {
		if at == state.index {
			value = made()
			return false
		}
		at++
		return true
	})
	result := c.vm.NewObject()
	if value == nil {
		must(result.Set("value", goja.Undefined()))
		must(result.Set("done", true))
		return result
	}
	state.index++
	must(result.Set("value", value))
	must(result.Set("done", false))
	return result
}

// PairIterator gives the interface, which declares a pair iterable, one of
// entries, keys and values: an operation that returns a default iterator
// object over what seq gives of the engine object, an iter.Seq[T] or, for
// entries, an iter.Seq2[K, V], whose pairs are [key, value] arrays. The
// iterator asks seq again at each next, and gives what is at its own index
// then.
func PairIterator[T any](i *Interface, name string, seq func(impl T) any) {
	proto := i.iteratorPrototype()
	Operation(i, name, 0, func(impl T, _ goja.FunctionCall) goja.Value {
		c := i.c
		if c.iteration.haveState == nil {
			ThrowType(c.vm, "WeakMap was not a function when the bindings were made")
		}
		iterator := c.vm.NewObject()
		must(iterator.SetPrototype(proto))
		_, err := c.iteration.haveState(c.iteration.states, iterator, c.vm.ToValue(&pairIteration{of: i, seq: func() any { return seq(impl) }}))
		must(err)
		return iterator
	})
}

// MapIterator gives the interface, which declares a maplike, one of entries,
// keys and values: an operation that returns a Map iterator, as Map's own
// are, over what seq gives of the engine object when it is called. The
// iterator does not follow the engine object after.
func MapIterator[T any](i *Interface, name string, seq func(impl T) any) {
	Operation(i, name, 0, func(impl T, _ goja.FunctionCall) goja.Value {
		c := i.c
		set := c.builtin(c.iteration.mapSet, "Map.prototype.set")
		// Each under its place, so that two that are equal are two.
		return c.builtinIterator(seq(impl), "Map", c.iteration.newMap, c.iteration.mapValues, func(kept goja.Value, at int, v goja.Value) {
			_, err := set(kept, c.vm.ToValue(at), v)
			must(err)
		})
	})
}

// SetIterator gives the interface, which declares a setlike, entries or
// values: an operation that returns a Set iterator, as Set's own are, over
// what seq gives of the engine object when it is called. The iterator does
// not follow the engine object after.
func SetIterator[T any](i *Interface, name string, seq func(impl T) any) {
	Operation(i, name, 0, func(impl T, _ goja.FunctionCall) goja.Value {
		c := i.c
		add := c.builtin(c.iteration.setAdd, "Set.prototype.add")
		return c.builtinIterator(seq(impl), "Set", c.iteration.newSet, c.iteration.setValues, func(kept goja.Value, _ int, v goja.Value) {
			_, err := add(kept, v)
			must(err)
		})
	})
}

// has is the property name of the interface's prototype, which is to have
// it: Expose panics where it does not.
func (i *Interface) has(name string) goja.Value {
	v := i.prototype.Get(name)
	if v == nil {
		panic(fmt.Sprintf("jsbinding: interface %q has no %q to give another name to", i.b.Name, name))
	}
	return v
}

// IteratedBy makes an object of the interface iterable by the operation
// name, which the interface has: Symbol.iterator of the prototype is that
// function, written and defined again, and not listed.
func (i *Interface) IteratedBy(name string) {
	must(i.prototype.DefineDataPropertySymbol(goja.SymIterator, i.has(name), yes, yes, no))
}

// SameAs gives the interface the operation name, which is the function the
// operation of is: keys of a setlike is its values.
func (i *Interface) SameAs(name, of string) {
	must(i.prototype.DefineDataProperty(name, i.has(of), yes, yes, yes))
	i.member(name)
}

// ArrayIteration gives the interface, which declares a value iterable, those
// of entries, keys, values and forEach that are named: Array.prototype's own,
// which read the object by its length and its indices. (Symbol.iterator it
// has already, of its indexed property getter: ExposedBinding.Indexed.)
func (i *Interface) ArrayIteration(names ...string) {
	own := map[string]goja.Value{
		"entries": i.c.iteration.entries, "keys": i.c.iteration.keys,
		"values": i.c.arrayIter, "forEach": i.c.iteration.forEach,
	}
	for _, name := range names {
		fn, ok := own[name]
		if !ok {
			panic(fmt.Sprintf("jsbinding: interface %q: %q is no iteration method of an Array's", i.b.Name, name))
		}
		if fn == nil {
			fn = goja.Undefined()
		}
		must(i.prototype.DefineDataProperty(name, fn, yes, yes, yes))
		i.member(name)
	}
}
