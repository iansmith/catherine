package jsbinding

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/dop251/goja"
)

// The iteration of an interface that declares iterable, maplike or setlike
// (Web IDL's iterable, maplike and setlike declarations): what entries, keys
// and values return, and what makes an object of the interface iterable.

// iteration is the built-ins iterators are made with, as they were when the
// Ctx was made. One that was not there then is not here, and what needs it
// throws a TypeError.
type iteration struct {
	// entries, keys and forEach are Array.prototype's, which a value
	// iterable's prototype has as its own (ArrayIteration); values is the
	// Ctx's arrayIter.
	entries, keys, forEach goja.Value
	// A Map iterator is that of a Map made here, and a Set iterator that of
	// a Set (builtinIterator).
	newMap, mapSet, mapValues goja.Value
	newSet, setAdd, setValues goja.Value
	// states has the pairIteration of each default iterator object, and the
	// platform of each platform object (remember), which have no property of
	// their own to keep it in: a WeakMap, so that one a script has let go of
	// is no longer kept. stateOf and haveState are WeakMap.prototype's get
	// and set.
	states             *goja.Object
	stateOf, haveState func(goja.FunctionCall) goja.Value
	// prototype is %Iterator.prototype%, which an iterator prototype object
	// inherits from.
	prototype *goja.Object
}

// The built-ins of iteration, by the number iterationProgram knows each by.
const (
	arrayEntries = iota
	arrayKeys
	arrayForEach
	mapConstructor
	mapSet
	mapValues
	setConstructor
	setAdd
	setValues
	newWeakMap
	weakMapGet
	weakMapSet
	generator
)

// builtinsOfIteration is the JavaScript that gives each built-in of
// iteration, by its number.
var builtinsOfIteration = [...]string{
	arrayEntries:   "Array.prototype.entries",
	arrayKeys:      "Array.prototype.keys",
	arrayForEach:   "Array.prototype.forEach",
	mapConstructor: "Map",
	mapSet:         "Map.prototype.set",
	mapValues:      "Map.prototype.values",
	setConstructor: "Set",
	setAdd:         "Set.prototype.add",
	setValues:      "Set.prototype.values",
	newWeakMap:     "new WeakMap()",
	weakMapGet:     "WeakMap.prototype.get",
	weakMapSet:     "WeakMap.prototype.set",
	generator:      "function* () {}",
}

// iterationProgram gives the built-in of iteration that has the number it is
// asked for: undefined for one a script has taken away, or that throws when
// it is read or made. It reads each where it is, and calls nothing a script
// can have replaced to do so.
var iterationProgram = goja.MustCompile("iteration.js", func() string {
	var cases strings.Builder
	for which, js := range builtinsOfIteration {
		fmt.Fprintf(&cases, "\t\tcase %d: return %s;\n", which, js)
	}
	return "(function (which) {\n\ttry {\n\t\tswitch (which) {\n" + cases.String() +
		"\t\t}\n\t} catch (e) {}\n\treturn undefined;\n})"
}(), true)

func newIteration(vm *goja.Runtime, builtin goja.Callable) iteration {
	at := func(which int) goja.Value {
		v, err := builtin(goja.Undefined(), vm.ToValue(which))
		must(err)
		return v
	}
	it := iteration{
		entries: at(arrayEntries), keys: at(arrayKeys), forEach: at(arrayForEach),
		newMap: at(mapConstructor), mapSet: at(mapSet), mapValues: at(mapValues),
		newSet: at(setConstructor), setAdd: at(setAdd), setValues: at(setValues),
	}
	it.states, _ = at(newWeakMap).(*goja.Object)
	it.stateOf, _ = at(weakMapGet).Export().(func(goja.FunctionCall) goja.Value)
	it.haveState, _ = at(weakMapSet).Export().(func(goja.FunctionCall) goja.Value)
	// %Iterator.prototype% is what the prototype of a generator's objects
	// inherits from, and a new generator function has that prototype as a
	// property of its own, so no name a script can have given to something
	// else is asked for. What the prototype inherits from is asked, and that
	// a script can have changed (Object.setPrototypeOf), as it can that of
	// every other way there: the iterators then inherit from what it chose,
	// and are iterable themselves only if that is.
	if made, ok := at(generator).(*goja.Object); ok {
		if objects, ok := made.Get("prototype").(*goja.Object); ok && objects.Prototype() != nil {
			it.prototype = objects.Prototype().Prototype()
		}
	}
	return it
}

// gone throws the TypeError of a built-in of iteration, name, that a script
// had taken away before the Ctx was made.
func (c *Ctx) gone(name string) {
	ThrowType(c.vm, name+" was not a function when the bindings were made")
}

// builtin is fn, one of the built-ins of iteration, as a function: a
// TypeError where a script had taken it away before the Ctx was made.
func (c *Ctx) builtin(fn goja.Value, name string) goja.Callable {
	call, ok := goja.AssertFunction(fn)
	if !ok {
		c.gone(name)
	}
	return call
}

// isSequence reports whether t is the type of an iter.Seq[T] or an
// iter.Seq2[K, V]: a func of a func that takes one value or two and says
// whether to go on, with a bool (reflect makes the func that is told, and
// cannot give it a type of the caller's that is declared from bool).
func isSequence(t reflect.Type) bool {
	if t.Kind() != reflect.Func || t.NumIn() != 1 || t.NumOut() != 0 {
		return false
	}
	yield := t.In(0)
	return yield.Kind() == reflect.Func && (yield.NumIn() == 1 || yield.NumIn() == 2) &&
		yield.NumOut() == 1 && yield.Out(0) == reflect.TypeFor[bool]()
}

// eachOf calls item for each of what seq yields, an iter.Seq[T] or an
// iter.Seq2[K, V] passed as any: with the JavaScript value of it, which is a
// [key, value] array of a pair, each converted as a result of the type the
// sequence declares is. A nil sequence yields nothing. It reports false, and
// calls nothing, where seq is not a sequence (isSequence).
func (c *Ctx) eachOf(seq any, item func(value goja.Value)) bool {
	rv := reflect.ValueOf(seq)
	if !rv.IsValid() || !isSequence(rv.Type()) {
		return false
	}
	if rv.IsNil() {
		return true
	}
	one := func(v reflect.Value) goja.Value { return c.wrap(v.Type(), v.Interface()) }
	rv.Call([]reflect.Value{reflect.MakeFunc(rv.Type().In(0), func(args []reflect.Value) []reflect.Value {
		if len(args) == 2 {
			item(c.vm.NewArray(one(args[0]), one(args[1])))
		} else {
			item(one(args[0]))
		}
		return []reflect.Value{reflect.ValueOf(true)}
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
	c.eachOf(seq, func(value goja.Value) {
		keep(kept, at, value)
		at++
	})
	iterator, err := iterate(kept)
	must(err)
	return iterator
}

// pairIteration is what a default iterator object has: the interface it is
// an iterator of, the index of what it gives next, and what reads the value
// there and moves the index on: nil, and the index stays, where the engine has
// no pair.
type pairIteration struct {
	of    *Interface
	index int
	next  func() goja.Value
}

// keepsStates reports whether all of what the states of default iterator
// objects are kept with was there when the Ctx was made.
func (it *iteration) keepsStates() bool {
	return it.states != nil && it.stateOf != nil && it.haveState != nil
}

// keep has states keep state for the object v, and state is what it keeps.
// The two methods are called as the Go functions they are, which takes less
// time than through the runtime: each use of a platform object is a call of
// state.
func (it *iteration) keep(v, state goja.Value) {
	it.haveState(goja.FunctionCall{This: it.states, Arguments: []goja.Value{v, state}})
}

func (it *iteration) state(v goja.Value) goja.Value {
	return it.stateOf(goja.FunctionCall{This: it.states, Arguments: []goja.Value{v}})
}

// iterates makes iterator a default iterator object, which has state: a
// TypeError where a script had taken away, before the Ctx was made, what the
// states are kept with.
func (c *Ctx) iterates(iterator *goja.Object, state *pairIteration) {
	it := &c.iteration
	if !it.keepsStates() {
		ThrowType(c.vm, "a WeakMap could not be made, or had no get or set of its own kind, when the bindings were made")
	}
	it.keep(iterator, c.vm.ToValue(state))
}

// iterationOf is the state of the default iterator object v: nil for
// anything else.
func (c *Ctx) iterationOf(v goja.Value) *pairIteration {
	it := &c.iteration
	if _, isObject := v.(*goja.Object); !isObject || !it.keepsStates() {
		return nil
	}
	state, _ := it.state(v).Export().(*pairIteration)
	return state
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
// none. Being done is not for good: the engine may have more later.
func (i *Interface) next(call goja.FunctionCall) goja.Value {
	c := i.c
	state := c.iterationOf(call.This)
	if state == nil || state.of != i {
		ThrowType(c.vm, fmt.Sprintf("next called on an object that is not a %s Iterator", i.b.Name))
	}
	value := state.next()
	result := c.vm.NewObject()
	if value == nil {
		must(result.Set("value", goja.Undefined()))
		must(result.Set("done", true))
		return result
	}
	must(result.Set("value", value))
	must(result.Set("done", false))
	return result
}

// PairIteration gives the interface, which declares a pair iterable, those of
// entries, keys and values that are named: operations that return a default
// iterator object over the pairs of the engine object, as [key, value]
// arrays, or over their keys or their values. entryAt is the pair at an
// index, from 0, in the order they are iterated in, and whether there is one.
// It is asked once for each next, with the iterator's own index, of what the
// engine has then: so an iterator follows the engine object as it changes. As
// Web IDL has it, a pair is skipped where one before the index is taken away,
// and comes up again where one is put in before it.
func PairIteration[T, K, V any](i *Interface, entryAt func(impl T, index int) (K, V, bool), names ...string) {
	c, proto := i.c, i.iteratorPrototype()
	of := map[string]func(k K, v V) goja.Value{
		"entries": func(k K, v V) goja.Value { return c.vm.NewArray(WrapAs(c, k), WrapAs(c, v)) },
		"keys":    func(k K, _ V) goja.Value { return WrapAs(c, k) },
		"values":  func(_ K, v V) goja.Value { return WrapAs(c, v) },
	}
	for _, name := range names {
		value, ok := of[name]
		if !ok {
			panic(fmt.Sprintf("jsbinding: interface %q: %q is no iterator of a pair iterable's", i.b.Name, name))
		}
		Operation(i, name, 0, func(impl T, _ goja.FunctionCall) goja.Value {
			state := &pairIteration{of: i}
			state.next = func() goja.Value {
				k, v, ok := entryAt(impl, state.index)
				if !ok {
					return nil
				}
				// First, so that a pair that cannot be given to the script is
				// an error once, and not at each next.
				state.index++
				return value(k, v)
			}
			iterator := c.vm.CreateObject(proto)
			c.iterates(iterator, state)
			return iterator
		})
	}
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

// SetIterator gives the interface, which declares a setlike, one of entries
// and values, or keys where its values is not the setlike's to be the same
// function as (SameAs): an operation that returns a Set iterator, as Set's
// own are, over what seq gives of the engine object when it is called. The
// iterator does not follow the engine object after.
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
// it as its own: Expose panics where it does not, whatever the prototype
// inherits under the name.
func (i *Interface) has(name string) goja.Value {
	if !slices.Contains(i.prototype.GetOwnPropertyNames(), name) {
		panic(fmt.Sprintf("jsbinding: interface %q has no %q to give another name to", i.b.Name, name))
	}
	return i.prototype.Get(name)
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
	}
}
