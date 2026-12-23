package jsbinding

import (
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// A dictionary the engine returns is a Go struct, and is made a plain
// JavaScript object as Web IDL converts a dictionary to one: a property for
// each member that is set, named as IDL names the member, the members of the
// dictionary it inherits from first and each dictionary's own in the order of
// their names.
//
// The struct says all of that itself. The generator gives each member a field
// tagged with the member's name (`json:"name"`), a pointer where the member is
// optional (`json:"name,omitempty"`), nil where it is not set; and it embeds
// the struct of the dictionary inherited from. A struct is taken for a
// dictionary when every field of it is one of those and it has no exported
// methods, which a generated dictionary has none of: one with a field that has
// no member's name, or that cannot be read, is not, and neither is one with
// such a method, which is an engine's own object (a generated dictionary an
// engine gives a method to is one too). Each stays what goja makes of it. A
// struct with no field and no method is a dictionary with no members.

// dictShape is how the struct of a dictionary is read: its members in the
// order their properties are made in, those of the dictionary it inherits
// from first.
type dictShape struct {
	members []dictMember
}

// dictMember is a member of a dictionary.
type dictMember struct {
	name     string // as IDL names it
	index    []int  // the field, through the embedded structs it is inherited by
	optional bool   // the field is a pointer, nil where the member is not set
}

// dictShapes is the shape of each struct type seen, by its reflect.Type: nil
// (a *dictShape) for one that is no dictionary. A type's shape does not
// change, and every context reads the same one.
var dictShapes sync.Map

// dictShapeOf is the shape of the struct type t as a dictionary: nil where it
// is not one.
func dictShapeOf(t reflect.Type) *dictShape {
	if shape, ok := dictShapes.Load(t); ok {
		return shape.(*dictShape)
	}
	shape := newDictShape(t)
	dictShapes.Store(t, shape)
	return shape
}

func newDictShape(t reflect.Type) *dictShape {
	// The methods of the pointer are those of the struct and more.
	if reflect.PointerTo(t).NumMethod() != 0 {
		return nil
	}
	var inherited, own []dictMember
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			return nil
		}
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous {
			if tagged || f.Type.Kind() != reflect.Struct {
				return nil
			}
			parent := dictShapeOf(f.Type)
			if parent == nil {
				return nil
			}
			for _, m := range parent.members {
				m.index = append([]int{i}, m.index...)
				inherited = append(inherited, m)
			}
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			return nil
		}
		own = append(own, dictMember{
			name: name, index: []int{i},
			optional: options == "omitempty" && f.Type.Kind() == reflect.Pointer,
		})
	}
	slices.SortFunc(own, func(a, b dictMember) int { return strings.Compare(a.name, b.name) })
	return &dictShape{members: append(inherited, own...)}
}

// wrapDictionary is the plain object for the dictionary rv, a struct of the
// shape given, with a property for each member that is set, its value
// converted as a result of the member's type is: a new object each time,
// which is the script's to change.
func (c *Ctx) wrapDictionary(rv reflect.Value, shape *dictShape) goja.Value {
	obj := c.vm.NewObject()
	for _, m := range shape.members {
		v := rv.FieldByIndex(m.index)
		if m.optional && v.IsNil() {
			continue
		}
		// An optional member stays behind its pointer: what it points at is
		// its value (wrap), and a dictionary's pointer is what says it has
		// been reached again from inside itself.
		defineOwn(obj, m.name, c.wrap(v.Type(), v.Interface()))
	}
	return obj
}
