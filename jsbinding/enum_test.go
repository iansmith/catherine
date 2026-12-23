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

// toMode is the conversion to mode, and toMaybeMode to a nullable one, each
// printed as the string it is.
func toMode(c *jsbinding.Ctx, v goja.Value) string { return string(jsbinding.ToEnum[mode](c, v)) }

func toMaybeMode(c *jsbinding.Ctx, v goja.Value) *string {
	m := jsbinding.Nullable(jsbinding.ToEnum[mode])(c, v)
	if m == nil {
		return nil
	}
	s := string(*m)
	return &s
}

func TestToEnum(t *testing.T) {
	checkConversion(t, "an enum", toMode,
		row{`"open"`, `"open"`},
		row{`"closed"`, `"closed"`},
		// The empty string is a value where the enumeration has it.
		row{`""`, `""`},
		// What is not a string is ToString of it, and then one of the values or not.
		row{`5`, `"5"`},
		row{`({ toString() { return "open" } })`, `"open"`},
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
	checkConversion(t, "a nullable enum", toMaybeMode,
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
// whether the string is one. The value is converted to a string once.
func TestEnumValue(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	for js, want := range map[string]struct {
		value mode
		ok    bool
	}{
		`"open"`:  {"open", true},
		`"bogus"`: {"bogus", false},
		`5`:       {"5", true},
		`null`:    {"null", false},
		`var n = 0; ({ toString() { n++; return "closed" } })`: {"closed", true},
	} {
		v, err := vm.RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := jsbinding.EnumValue[mode](ctx, v); got != want.value || ok != want.ok {
			t.Errorf("EnumValue of %s is %q, %t; want %q, %t", js, got, ok, want.value, want.ok)
		}
	}
	if n := vm.Get("n").ToInteger(); n != 1 {
		t.Errorf("the value was converted to a string %d times, want once", n)
	}
	// What ToString throws is thrown on.
	vm.Set("value", func(call goja.FunctionCall) goja.Value {
		_, ok := jsbinding.EnumValue[mode](ctx, call.Argument(0))
		return vm.ToValue(ok)
	})
	got, err := vm.RunString(`(function () { try { return value(Symbol()) } catch (e) { return e instanceof TypeError ? "TypeError" : "threw " + e } })()`)
	if err != nil || got.String() != "TypeError" {
		t.Errorf("EnumValue of a Symbol: %v, %v; want TypeError", got, err)
	}
}
