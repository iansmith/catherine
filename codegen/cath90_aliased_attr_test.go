package codegen_test

import (
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-90: CSS descriptor interfaces declare each property twice, as fontFamily
// and as font-family. Both make the Go name FontFamily, so they are one property
// under two JavaScript names, with one pair of Go methods.

const cath90IDL = `
[Exposed=Window] interface Thing {};

[Exposed=Window]
interface Desc {
  attribute DOMString fontFamily;
  attribute DOMString font-family;
  readonly attribute long tabSize;
  readonly attribute long tab-size;
  attribute DOMString src;
  [SameObject] readonly attribute Thing ownerNode;
  [SameObject] readonly attribute Thing owner-node;
};
`

func TestCATH90_AliasedAttributesShareOneMethod(t *testing.T) {
	out, diags := both(t, cath90IDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	desc := goInterface(t, out, "Desc")
	for _, method := range []string{
		"FontFamilyAttr() string",
		"SetFontFamilyAttr(V string)",
		"TabSizeAttr() int32",
		"SrcAttr() string",
		"OwnerNodeAttr() Thing",
	} {
		if n := strings.Count(desc, method); n != 1 {
			t.Errorf("%q is declared %d times, want once, in:\n%s", method, n, desc)
		}
	}
}

// Two attributes with one Go name that are not the same property stay an error,
// and the error names both. The same name declared twice is another matter
// (CATH-91) and keeps the report it had.
func TestCATH90_AttributesThatCannotShareAreAnError(t *testing.T) {
	const mismatch = `interface "D": attribute "font-family" dropped — it has the Go methods of attribute "fontFamily", which differs in type, in being read-only or in being a stringifier`
	for name, c := range map[string]struct {
		members string
		layer1  string
		binding string
	}{
		"another type": {
			members: `attribute DOMString fontFamily; attribute long font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"read-only against writable": {
			members: `attribute DOMString fontFamily; readonly attribute DOMString font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"a stringifier against a plain attribute": {
			members: `attribute DOMString fontFamily; stringifier attribute DOMString font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"one name twice": {
			members: `attribute DOMString fontFamily; attribute DOMString fontFamily;`,
			layer1:  `interface "D": attribute getter "fontFamily" dropped — collision (first wins)`,
			binding: `interface "D": binding member "fontFamily" dropped — collision (first wins)`,
		},
	} {
		out, diags := both(t, `[Exposed=Window] interface D { `+c.members+` };`)
		for layer, want := range map[string]string{"layer 1": c.layer1, "bindings": c.binding} {
			errs := diags[layer].Errors()
			if len(errs) != 1 || errs[0].Message != want {
				t.Errorf("%s, %s: want the one error %q, got:\n%s", name, layer, want, diags[layer].Format())
			}
		}
		if n := strings.Count(goInterface(t, out, "D"), "FontFamilyAttr() string"); n != 1 {
			t.Errorf("%s: the first attribute's getter is declared %d times, want once", name, n)
		}
		// A dropped stringifier attribute leaves no toString behind: layer 1
		// declares no String for it.
		if src := bindingSource(t, `[Exposed=Window] interface D { `+c.members+` };`); strings.Contains(src, "b.impl.String()") {
			t.Errorf("%s: the binding calls String, which the interface does not declare", name)
		}
	}
}

// bindingSource is the bindings file the generator writes for idl, whatever it
// reported on the way.
func bindingSource(t *testing.T, idl string) string {
	t.Helper()
	f, _ := codegen.BuildBindings(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return string(src)
}

// The two generators decide from the same thing which attribute a name is
// another name for, so neither accepts what the other refused. Here the binding
// drops fontFamily, whose key the operation has, and layer 1 does not.
func TestCATH90_BothGeneratorsDecideAlike(t *testing.T) {
	_, diags := both(t, `[Exposed=Window] interface D {
  undefined fontFamily();
  attribute DOMString fontFamily;
  attribute long font-family;
};`)
	const want = `interface "D": attribute "font-family" dropped — it has the Go methods of attribute "fontFamily"`
	for layer, diag := range diags {
		found := false
		for _, e := range diag.Errors() {
			found = found || strings.HasPrefix(e.Message, want)
		}
		if !found {
			t.Errorf("%s: no error starting %q in:\n%s", layer, want, diag.Format())
		}
	}
}

const cath90Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fakeThing has a field so that two of them are two addresses.
type fakeThing struct{ n int }

type fakeDesc struct {
	family, src string
	tab         int32
}

// OwnerNodeAttr returns another Thing each time: only [SameObject] makes two
// reads the same object.
func (d *fakeDesc) OwnerNodeAttr() Thing       { return &fakeThing{} }

func (d *fakeDesc) FontFamilyAttr() string     { return d.family }
func (d *fakeDesc) SetFontFamilyAttr(v string) { d.family = v }
func (d *fakeDesc) TabSizeAttr() int32         { return d.tab }
func (d *fakeDesc) SrcAttr() string            { return d.src }
func (d *fakeDesc) SetSrcAttr(v string)        { d.src = v }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	desc := &fakeDesc{family: "serif", tab: 8}
	vm.Set("d", ctx.Wrap(desc, func() goja.DynamicObject { return &DescBinding{ctx: ctx, impl: desc} }))

	for _, js := range []string{
		// Either name reads the one value.
		"d.fontFamily === 'serif' && d['font-family'] === 'serif'",
		// A write through one name is seen through the other, both ways.
		"(d['font-family'] = 'mono', d.fontFamily === 'mono')",
		"(d.fontFamily = 'sans', d['font-family'] === 'sans')",
		// A read-only attribute is read-only under both names.
		"d.tabSize === 8 && d['tab-size'] === 8",
		"(d['tab-size'] = 2, d.tabSize === 8 && d['tab-size'] === 8)",
		// Both names are properties of the object.
		"'font-family' in d && 'fontFamily' in d && 'tab-size' in d",
		"Object.keys(d).join() === 'fontFamily,font-family,tabSize,tab-size,src,ownerNode,owner-node'",
		// [SameObject] holds across the two names: they are one property.
		"d.ownerNode === d.ownerNode && d.ownerNode === d['owner-node']",
	} {
		holds(t, vm, js)
	}
	if desc.family != "sans" {
		t.Errorf("the implementation holds %q, want what JavaScript last wrote", desc.family)
	}
}
`

func TestCATH90_AliasedAttributesEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath90IDL, cath90Runner)
}
