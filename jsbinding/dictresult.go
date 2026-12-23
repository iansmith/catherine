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
// dictionary when every field of it is one of those: one with a field that has
// no member's name, or that cannot be read, is not, and stays what goja makes
// of it. A struct with no field is a dictionary with no members.

// dictShape is how the struct of a dictionary is read.
type dictShape struct {
	inherited []int        // the fields that are the dictionary inherited from, embedded
	members   []dictMember // in the order of their names
}

// dictMember is a member of a dictionary's own.
type dictMember struct {
	name     string // as IDL names it
	field    int
	optional bool // the field is a pointer, nil where the member is not set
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
	shape := &dictShape{}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			return nil
		}
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous {
			if tagged || f.Type.Kind() != reflect.Struct || dictShapeOf(f.Type) == nil {
				return nil
			}
			shape.inherited = append(shape.inherited, i)
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			return nil
		}
		shape.members = append(shape.members, dictMember{
			name: name, field: i,
			optional: options == "omitempty" && f.Type.Kind() == reflect.Pointer,
		})
	}
	slices.SortFunc(shape.members, func(a, b dictMember) int { return strings.Compare(a.name, b.name) })
	return shape
}

// wrapDictionary is the plain object for the dictionary rv, a struct of the
// shape given: a new one each time, which is the script's to change.
func (c *Ctx) wrapDictionary(rv reflect.Value, shape *dictShape) goja.Value {
	obj := c.vm.NewObject()
	c.defineMembers(obj, rv, shape)
	return obj
}

// defineMembers gives obj a property for each member of the dictionary rv
// that is set, its value converted as a result of the member's type is.
func (c *Ctx) defineMembers(obj *goja.Object, rv reflect.Value, shape *dictShape) {
	for _, i := range shape.inherited {
		parent := rv.Field(i)
		c.defineMembers(obj, parent, dictShapeOf(parent.Type()))
	}
	for _, m := range shape.members {
		v := rv.Field(m.field)
		if m.optional {
			if v.IsNil() {
				continue
			}
			// A member that is a dictionary stays behind its pointer, which
			// is what says it has been reached again from inside itself.
			if v.Type().Elem().Kind() != reflect.Struct {
				v = v.Elem()
			}
		}
		// Defined, not set, as a record's are: the property is the object's
		// own whatever its name.
		must(obj.DefineDataProperty(m.name, c.wrap(v.Type(), v.Interface()), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_TRUE))
	}
}
