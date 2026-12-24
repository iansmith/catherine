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
  attribute DOMString src;
  readonly attribute long tab-size;
  [SameObject] readonly attribute Thing ownerNode;
  [SameObject] readonly attribute Thing owner-node;
};

// Kid declares the pair again, as it is, and inherits the rest.
[Exposed=Window]
interface Kid : Desc {
  attribute DOMString fontFamily;
  attribute DOMString font-family;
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
// and the error names both.
func TestCATH90_AttributesThatCannotShareAreAnError(t *testing.T) {
	const mismatch = `interface "D": attribute "font-family" dropped — it has the Go methods of attribute "fontFamily" and is declared differently (type, read-only, stringifier or extended attributes)`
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
		"another IDL type that has the same Go type": {
			members: `attribute DOMString fontFamily; attribute USVString font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"two types that have no Go type": {
			members: `attribute Nope1 fontFamily; attribute Nope2 font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"an extended attribute on the type": {
			members: `attribute DOMString fontFamily; attribute [LegacyNullToEmptyString] DOMString font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
		"an extended attribute on one of them": {
			members: `readonly attribute Thing fontFamily; [SameObject] readonly attribute Thing font-family;`,
			layer1:  mismatch, binding: mismatch,
		},
	} {
		idl := `[Exposed=Window] interface Thing {}; [Exposed=Window] interface D { ` + c.members + ` };`
		out, diags := both(t, idl)
		for layer, want := range map[string]string{"layer 1": c.layer1, "bindings": c.binding} {
			errs := diags[layer].Errors()
			if len(errs) != 1 || errs[0].Message != want {
				t.Errorf("%s, %s: want the one error %q, got:\n%s", name, layer, want, diags[layer].Format())
			}
		}
		if n := strings.Count(goInterface(t, out, "D"), " FontFamilyAttr() "); n != 1 {
			t.Errorf("%s: the first attribute's getter is declared %d times, want once", name, n)
		}
		// A dropped stringifier attribute leaves no toString behind: layer 1
		// declares no String for it.
		if src := bindingSource(t, idl); strings.Contains(src, "impl.String()") {
			t.Errorf("%s: the binding calls String, which the interface does not declare", name)
		}
	}
}

// One name twice is not another name for a property. Merge keeps one of the two
// declarations (CATH-91), so the generators meet this only in a definition that
// did not come from Merge, and there it is the collision it always was.
func TestCATH90_OneNameTwiceIsACollision(t *testing.T) {
	def := regularMergedDef("D", "",
		attr("fontFamily", false, idlAttrType("DOMString")),
		attr("fontFamily", false, idlAttrType("DOMString")))
	for layer, c := range map[string]struct {
		generate func(*codegen.Diagnostics)
		want     string
	}{
		"layer 1": {
			generate: func(diag *codegen.Diagnostics) { codegen.NewInterfaceDecls(def, tm, diag) },
			want:     `interface "D": attribute getter "fontFamily" dropped — collision (first wins)`,
		},
		"bindings": {
			generate: func(diag *codegen.Diagnostics) { codegen.NewBindingDecls(def, tm, diag) },
			want:     `interface "D": binding member "fontFamily" dropped — collision (first wins)`,
		},
	} {
		diag := codegen.NewDiagnostics()
		c.generate(diag)
		if errs := diag.Errors(); len(errs) != 1 || errs[0].Message != c.want {
			t.Errorf("%s: want the one error %q, got:\n%s", layer, c.want, diag.Format())
		}
	}
}

// bindingSource is the bindings file the generator writes for idl, whatever it
// reported on the way.
func bindingSource(t *testing.T, idl string) string {
	t.Helper()
	src, _ := bindingsOf(t, idl)
	return src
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

// What is and is not another name for a property.
func TestCATH90_WhatCountsAsAnotherName(t *testing.T) {
	out, diags := both(t, `[Exposed=Window] interface D {
  // inherit is how the attribute came to be declared, not another kind of attribute.
  inherit attribute DOMString fooBar;
  attribute DOMString foo-bar;
  // A reflected attribute has no Go methods: the two are two content attributes.
  [Reflect] attribute DOMString reFlected;
  [Reflect] attribute DOMString re-flected;
  // A static attribute has functions of its own.
  static attribute DOMString staTic;
  attribute DOMString sta-tic;
};`)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	d := goInterface(t, out, "D")
	for method, want := range map[string]int{"FooBarAttr() string": 1, "StaTicAttr() string": 1, "ReFlectedAttr()": 0} {
		if n := strings.Count(d, method); n != want {
			t.Errorf("%q is declared %d times, want %d, in:\n%s", method, n, want, d)
		}
	}
	src := bindingSource(t, `[Exposed=Window] interface D {
  [Reflect] attribute DOMString reFlected;
  [Reflect] attribute DOMString re-flected;
};`)
	wantSource(t, src, `(i, "reFlected", `, `(i, "re-flected", `)
}

// A property is the same under every name it has, the setter as the getter:
// [PutForwards] writes a setter of its own.
func TestCATH90_EveryCaseHasEveryName(t *testing.T) {
	src := bindingSource(t, `
[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface D {
  [PutForwards=href] readonly attribute Loc myLoc;
  [PutForwards=href] readonly attribute Loc my-loc;
};`)
	const forwards = "impl.MyLocAttr().SetHrefAttr(rt.ToDOMString[string](ctx, val))"
	for _, name := range []string{"myLoc", "my-loc"} {
		wantSource(t, definition(t, src, "D"), "rt.Attribute(i, \""+name+"\", func(impl D) goja.Value {\n\t\treturn rt.WrapAs[Loc](ctx, impl.MyLocAttr())\n\t}, ")
		wantSetter(t, src, "D", name, forwards)
	}
}

// A name that something else has is not a name of the property: it would be
// a second property of that key, which would take the first one's place.
func TestCATH90_ANameThatIsTaken(t *testing.T) {
	const idl = `[Exposed=Window] interface D {
  undefined font-family();
  attribute DOMString fontFamily;
  attribute DOMString font-family;
};`
	_, diags := both(t, idl)
	wantNoDiagnostics(t, diags["layer 1"])
	const want = `interface "D": binding member "font-family" dropped — collision (first wins)`
	if errs := diags["bindings"].Errors(); len(errs) != 1 || errs[0].Message != want {
		t.Errorf("bindings: want the one error %q, got:\n%s", want, diags["bindings"].Format())
	}
	src := bindingSource(t, idl)
	if n := strings.Count(src, `"font-family"`); n != 1 || !strings.Contains(src, `rt.Operation(i, "font-family", `) {
		t.Errorf("want one property font-family, the operation's, found %d in:\n%s", n, src)
	}
}

// A stringifier attribute that is dropped leaves no toString: layer 1 declares
// no String for it. Here the operation has the attribute's Go name.
func TestCATH90_DroppedStringifierHasNoToString(t *testing.T) {
	const idl = `[Exposed=Window] interface D {
  undefined hrefAttr();
  stringifier attribute DOMString href;
};`
	out, _ := both(t, idl)
	if strings.Contains(goInterface(t, out, "D"), "String() string") {
		t.Fatalf("layer 1 declares String for the dropped attribute")
	}
	if src := bindingSource(t, idl); strings.Contains(src, "impl.String()") {
		t.Errorf("the binding calls String, which the interface does not declare:\n%s", src)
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
	ctx := Register(vm, e2eEnv{})
	desc := &fakeDesc{family: "serif", tab: 8}
	vm.Set("d", jsbinding.WrapAs[Desc](ctx, desc))
	kid := &fakeDesc{family: "kid", tab: 4}
	vm.Set("kid", jsbinding.WrapAs[Kid](ctx, kid))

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
		// The keys are in the order the names were declared. They are the
		// prototype's, and the object has none of its own (CATH-176: they
		// were the object's).
		"Object.keys(Object.getPrototypeOf(d)).join() === 'fontFamily,font-family,tabSize,src,tab-size,ownerNode,owner-node'",
		"Object.keys(d).length === 0",
		// [SameObject] holds across the two names: they are one property.
		"d.ownerNode === d.ownerNode && d.ownerNode === d['owner-node']",
		// A child that declares the pair again has both names too, and what it
		// does not declare comes from its parent under both of that one's.
		"kid.fontFamily === 'kid' && (kid['font-family'] = 'k2', kid.fontFamily === 'k2')",
		"(kid.fontFamily = 'k3', kid['font-family'] === 'k3')",
		"kid['tab-size'] === 4 && (kid['tab-size'] = 9, kid.tabSize === 4)",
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
