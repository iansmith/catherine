package jsbinding_test

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-151: an enum is converted as a string and then has to be one of the
// enumeration's values. It was converted as a string and nothing more.

// mode is an enum type as layer 1 generates one: a string type that says
// whether it is one of its values.
type mode string

func (m mode) Valid() bool { return m == "open" || m == "closed" || m == "" || m == "5" }

func TestToEnum(t *testing.T) {
	checkConversion(t, "an enum", jsbinding.ToEnum[mode],
		row{`"open"`, "open"},
		row{`"closed"`, "closed"},
		// The empty string is a value where the enumeration has it.
		row{`""`, ""},
		// What is not a string is ToString of it, and then one of the values or not.
		row{`5`, "5"},
		row{`({ toString() { return "open" } })`, "open"},
		row{`"bogus"`, "TypeError"},
		// The values are matched as they are written.
		row{`"Open"`, "TypeError"},
		row{`" open"`, "TypeError"},
		row{`null`, "TypeError"},
		row{`undefined`, "TypeError"},
		row{`({})`, "TypeError"},
		row{`Symbol()`, "TypeError"},
		row{`({ toString() { throw new RangeError("no") } })`, "threw RangeError: no"},
	)
}

func TestToEnum_Nullable(t *testing.T) {
	checkConversion(t, "a nullable enum", jsbinding.Nullable(jsbinding.ToEnum[mode]),
		row{`null`, "nil"},
		row{`undefined`, "nil"},
		row{`"open"`, `&"open"`},
		row{`"bogus"`, "TypeError"},
	)
}

func TestToEnum_InASequenceAndARecord(t *testing.T) {
	checkConversion(t, "sequence<enum>", jsbinding.Sequence(jsbinding.ToEnum[mode]),
		row{`["open", "closed"]`, "[open closed]"},
		row{`["open", "bogus"]`, "TypeError"},
	)
	checkConversion(t, "record<DOMString, enum>", jsbinding.Record(jsbinding.ToDOMString[string], jsbinding.ToEnum[mode]),
		row{`({ a: "open" })`, "map[a:open]"},
		row{`({ a: "bogus" })`, "TypeError"},
	)
}

// EnumValue is the conversion for what is assigned to an attribute, which
// ignores a string that is no value where an argument refuses it: it says
// whether the string is one.
func TestEnumValue(t *testing.T) {
	type said struct {
		value mode
		ok    bool
	}
	checkConversion(t, "what is assigned to an enum attribute", func(c *jsbinding.Ctx, v goja.Value) said {
		value, ok := jsbinding.EnumValue[mode](c, v)
		return said{value, ok}
	},
		row{`"open"`, "{open true}"},
		row{`"bogus"`, "{bogus false}"},
		row{`5`, "{5 true}"},
		row{`null`, "{null false}"},
		// What ToString throws is thrown on.
		row{`Symbol()`, "TypeError"},
	)
}

// The value is converted to a string once.
func TestEnumValue_ConvertsOnce(t *testing.T) {
	ctx := newCtx()
	v, err := ctx.VM().RunString(`var n = 0; ({ toString() { n++; return "closed" } })`)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := jsbinding.EnumValue[mode](ctx, v); got != "closed" || !ok {
		t.Errorf("EnumValue is %q, %t; want closed, true", got, ok)
	}
	if n := ctx.VM().Get("n").ToInteger(); n != 1 {
		t.Errorf("the value was converted to a string %d times, want once", n)
	}
}
