package codegen_test

import "testing"

// CATH-151: an enum argument takes only the enumeration's values. It was
// converted as a string, so any string reached the engine as a value of the
// enum's Go type.

const cath151IDL = `
enum Mode { "open", "closed", "" };
typedef Mode Kind;

[Exposed=Window] interface Door {
  constructor(Mode m);

  undefined setMode(Mode m);
  undefined maybe(Mode? m);
  undefined opt(optional Mode m = "closed");
  undefined bare(optional Mode m);
  undefined each(sequence<Mode> ms);
  undefined named(record<DOMString, Mode> r);
  undefined rest(Mode... ms);
  undefined via(Kind k);

  attribute Mode mode;
  attribute Mode? maybeMode;
  attribute Kind kind;
  [PutForwards=mode] readonly attribute Door inner;
};
`

// Layer 1 gives each enum type the question the conversion asks of it.
func TestCATH151_AnEnumTypeSaysWhetherItIsAValue(t *testing.T) {
	layer1, diags := both(t, cath151IDL)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantSource(t, layer1, "func (e Mode) Valid() bool {", "_, ok := ParseMode(string(e))")
	// It asks the parser by the name the parser has, where that gave way.
	clash, _ := both(t, `
enum Color { "red" };
dictionary ParseColor { long x; };
`)
	wantSource(t, clash, "func (e Color) Valid() bool {", "_, ok := ParseColor_(string(e))")
}

func TestCATH151_AnEnumIsConvertedAsOne(t *testing.T) {
	src, diag := bindingsOf(t, cath151IDL)
	wantMessages(t, "bindings", diag)
	wantSource(t, src,
		"impl.SetMode(rt.ToEnum[Mode](ctx, call.Argument(0)))",
		"impl.Maybe(rt.Nullable(rt.ToEnum[Mode])(ctx, call.Argument(0)))",
		`impl.Opt(rt.OptionalOr(ctx, call.Argument(0), rt.ToEnum[Mode], "closed"))`,
		"impl.Bare(rt.Given(ctx, call.Argument(0), rt.ToEnum[Mode]))",
		"impl.Each(rt.Sequence(rt.ToEnum[Mode])(ctx, call.Argument(0)))",
		"impl.Named(rt.Record(rt.ToDOMString[string], rt.ToEnum[Mode])(ctx, call.Argument(0)))",
		"impl.Rest(rt.ConvertArgs(ctx, call.Arguments, 0, rt.ToEnum[Mode])...)",
		// A typedef of an enum is the enum: Kind is another name of the type.
		"impl.Via(rt.ToEnum[Mode](ctx, call.Argument(0)))",
		`ctx.Environment().Construct("Door", []any{rt.ToEnum[Mode](ctx, call.Argument(0))})`,
		// What is assigned to an attribute is ignored if it is no value:
		// that is the whole of the setter.
		"val goja.Value) {\n\t\tif v, ok := rt.EnumValue[Mode](ctx, val); ok {\n\t\t\timpl.SetModeAttr(v)\n\t\t}\n\t})",
		"val goja.Value) {\n\t\tif v, ok := rt.EnumValue[Mode](ctx, val); ok {\n\t\t\timpl.SetKindAttr(v)\n\t\t}\n\t})",
		// A nullable enum is no enumeration to that rule: it is converted.
		"impl.SetMaybeModeAttr(rt.Nullable(rt.ToEnum[Mode])(ctx, val))",
		// And so through [PutForwards], which assigns to the attribute.
		"val goja.Value) {\n\t\tif v, ok := rt.EnumValue[Mode](ctx, val); ok {\n\t\t\timpl.InnerAttr().SetModeAttr(v)\n\t\t}\n\t})",
	)
	wantCounts(t, src, map[string]int{"rt.Coerce[Mode]": 0, "rt.Coerce[Kind]": 0, "rt.Coerce[*Mode]": 0})
}

const cath151Runner = `package gen

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeDoor writes down each method called on it, with what it was given.
type fakeDoor struct {
	log   []string
	inner *fakeDoor
}

func (d *fakeDoor) say(format string, a ...any) { d.log = append(d.log, fmt.Sprintf(format, a...)) }

func maybe(m *Mode) string {
	if m == nil {
		return "nil"
	}
	return fmt.Sprintf("%q", *m)
}

func (d *fakeDoor) SetMode(m Mode)           { d.say("setMode(%q)", m) }
func (d *fakeDoor) Maybe(m *Mode)            { d.say("maybe(%s)", maybe(m)) }
func (d *fakeDoor) Opt(m Mode)               { d.say("opt(%q)", m) }
func (d *fakeDoor) Bare(m *Mode)             { d.say("bare(%q)", given(m)) }
func (d *fakeDoor) Each(ms []Mode)           { d.say("each(%q)", ms) }
func (d *fakeDoor) Named(r map[string]Mode)  { d.say("named(%q)", r) }
func (d *fakeDoor) Rest(ms ...Mode)          { d.say("rest(%q)", ms) }
func (d *fakeDoor) Via(k Kind)               { d.say("via(%q)", k) }
func (d *fakeDoor) ModeAttr() Mode           { return ModeOpen }
func (d *fakeDoor) SetModeAttr(m Mode)       { d.say("mode=%q", m) }
func (d *fakeDoor) MaybeModeAttr() *Mode     { return nil }
func (d *fakeDoor) SetMaybeModeAttr(m *Mode) { d.say("maybeMode=%s", maybe(m)) }
func (d *fakeDoor) KindAttr() Kind           { return ModeOpen }
func (d *fakeDoor) SetKindAttr(k Kind)       { d.say("kind=%q", k) }
func (d *fakeDoor) InnerAttr() Door          { return d.inner }

func TestE2E(t *testing.T) {
	vm := goja.New()
	door := &fakeDoor{}
	// What the inner door is told is written where the outer one's is.
	door.inner = door
	ctx := Register(vm, sayingEnv{say: door.say, made: door})
	vm.Set("d", jsbinding.WrapAs[Door](ctx, door))

	said(t, vm, &door.log, []saidRow{
		// A value of the enumeration reaches the engine as it did.
		{"d.setMode('open')", "setMode(\"open\")"},
		{"d.setMode('')", "setMode(\"\")"},
		{"d.setMode({ toString() { return 'closed' } })", "setMode(\"closed\")"},
		// Anything else is refused, and the engine is not called.
		{"d.setMode('bogus')", "TypeError"},
		// A value is matched exactly: one that differs in case is not it.
		{"d.setMode('Open')", "TypeError"},
		{"d.setMode(5)", "TypeError"},
		{"d.setMode(null)", "TypeError"},
		{"d.setMode(undefined)", "TypeError"},
		{"new Door('closed')", "new Door(gen.Mode:closed)"},
		{"new Door('bogus')", "TypeError"},

		// Null is null to a nullable one, and a default is the default.
		{"d.maybe(null)", "maybe(nil)"},
		{"d.maybe(undefined)", "maybe(nil)"},
		{"d.maybe('open')", "maybe(\"open\")"},
		{"d.maybe('bogus')", "TypeError"},
		{"d.opt()", "opt(\"closed\")"},
		{"d.opt(undefined)", "opt(\"closed\")"},
		{"d.opt('open')", "opt(\"open\")"},
		{"d.opt('bogus')", "TypeError"},
		{"d.opt(null)", "TypeError"},
		{"d.bare()", "bare(\"none\")"},
		{"d.bare('bogus')", "TypeError"},

		// Inside a sequence, a record and the rest of the arguments.
		{"d.each(['open', 'closed'])", "each([\"open\" \"closed\"])"},
		{"d.each(['open', 'bogus'])", "TypeError"},
		{"d.named({ a: 'closed' })", "named(map[\"a\":\"closed\"])"},
		{"d.named({ a: 'bogus' })", "TypeError"},
		{"d.rest('open', 'closed')", "rest([\"open\" \"closed\"])"},
		{"d.rest('open', 'bogus')", "TypeError"},
		{"d.rest()", "rest([])"},
		{"d.via('closed')", "via(\"closed\")"},
		{"d.via('bogus')", "TypeError"},

		// Assigning what is no value to an attribute does nothing: nothing
		// is thrown, and the engine's setter is not called.
		{"d.mode = 'closed'", "mode=\"closed\""},
		{"d.mode = 'bogus'", ""},
		{"d.mode = 5", ""},
		{"d.mode = null", ""},
		{"d.mode = { toString() { throw new RangeError('no') } }", "threw RangeError: no"},
		{"d.kind = 'open'", "kind=\"open\""},
		{"d.kind = 'bogus'", ""},
		{"d.inner = 'closed'", "mode=\"closed\""},
		{"d.inner = 'bogus'", ""},
		// A nullable enum is converted as an argument is.
		{"d.maybeMode = null", "maybeMode=nil"},
		{"d.maybeMode = 'open'", "maybeMode=\"open\""},
		{"d.maybeMode = 'bogus'", "TypeError"},
	})
}
`

func TestCATH151_EnumArgumentsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath151IDL, cath151Runner)
}
