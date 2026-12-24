package codegen_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// CATH-113: [PutForwards=x] on a read-only attribute forwards an assignment to
// attribute x of the object the attribute returns. The binding wrote that call
// whatever the attribute's type was, as a string, under the setter's usual
// name. cssom's CSSMarginRule.style is of a type nothing defines, so its Go
// type is any and the call did not compile.

const cath113IDL = `
[Exposed=Window]
interface Loc {
  attribute DOMString href;
  attribute long depth;
  readonly attribute DOMString fixed;
};
[Exposed=Window] interface Base { attribute DOMString text; };
[Exposed=Window] interface Kid : Base {};

[Exposed=Window]
interface Doc {
  [PutForwards=href] readonly attribute Loc loc;
  [PutForwards=depth] readonly attribute Loc deep;
  [PutForwards=text] readonly attribute Kid kid;
  [PutForwards=href] readonly attribute Nowhere lost;
  [PutForwards=nope] readonly attribute Loc missing;
  [PutForwards=fixed] readonly attribute Loc frozen;
  [PutForwards=href] readonly attribute Loc? maybe;
};
`

// setMethod returns the body of the Set method of iface's binding: what an
// object with indexed or named properties does with an assignment to one.
func setMethod(t *testing.T, src, iface string) string {
	t.Helper()
	set := sliceBetween(src, "func (b *"+iface+"Binding) Set(", "\n}\n")
	if set == "" {
		t.Fatalf("no Set method for %s in:\n%s", iface, src)
	}
	return set
}

// definition returns the function that defines iface: what gives the
// interface's prototype its members.
func definition(t *testing.T, src, iface string) string {
	t.Helper()
	def := sliceBetween(src, "func "+strings.ToLower(iface[:1])+iface[1:]+"Interface(ctx *rt.Ctx, i *rt.Interface) {", "\n}\n")
	if def == "" {
		t.Fatalf("no function defines %s in:\n%s", iface, src)
	}
	return def
}

// attrSetter returns the statements of the setter the attribute attr of iface
// is given, as they are written, and whether it is given one: an assignment
// to an attribute that has none does nothing.
func attrSetter(t *testing.T, src, iface, attr string) (stmts string, has bool) {
	t.Helper()
	def := definition(t, src, iface)
	accessor := sliceBetween(def, `rt.Attribute(i, "`+attr+`", `, "\n\t})")
	if accessor == "" {
		t.Fatalf("%s has no attribute %q in:\n%s", iface, attr, def)
	}
	// The getter ends, and the setter is nil or begins, on one line.
	if _, rest, ok := strings.Cut(accessor, "\n\t}, "); ok && strings.HasPrefix(rest, "nil)") {
		return "", false
	}
	_, stmts, ok := strings.Cut(accessor, "\n\t}, func(impl "+iface+", val goja.Value) {\n\t\t")
	if !ok {
		t.Fatalf("attribute %q of %s has a setter that is not written as one in:\n%s", attr, iface, accessor)
	}
	return stmts, true
}

// wantSetter fails unless assigning to the attribute attr of iface carries
// out exactly the statements want.
func wantSetter(t *testing.T, src, iface, attr, want string) {
	t.Helper()
	got, has := attrSetter(t, src, iface, attr)
	if !has {
		t.Errorf("attribute %q of %s has no setter, want:\n%s", attr, iface, want)
	} else if got != want {
		t.Errorf("assigning to %q of %s:\n%s\nwant:\n%s", attr, iface, got, want)
	}
}

// wantNoSetter fails if the attribute attr of iface is given a setter.
func wantNoSetter(t *testing.T, src, iface, attr string) {
	t.Helper()
	if got, has := attrSetter(t, src, iface, attr); has {
		t.Errorf("assigning to %q of %s is carried out:\n%s", attr, iface, got)
	}
}

// bindingsOf returns the bindings for idl and what generating them reported.
func bindingsOf(t *testing.T, idl string) (string, *codegen.Diagnostics) {
	t.Helper()
	f, diag := codegen.BuildBindings(mustIR(t, idl), codegen.Options{PackageName: "gen"})
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return string(src), diag
}

// wantWarning fails unless the warning want is among what diag holds.
func wantWarning(t *testing.T, diag *codegen.Diagnostics, want string) {
	t.Helper()
	if !slices.Contains(messages(diag), "warning: "+want) {
		t.Errorf("no warning %q in:\n%s", want, diag.Format())
	}
}

// The assignment goes to the attribute named, converted as an assignment to
// that attribute is: a string to a string attribute as before, a number to a
// long, and to an attribute the type inherits as to one of its own.
func TestCATH113_ForwardsToTheAttributeNamed(t *testing.T) {
	src, diag := bindingsOf(t, cath113IDL)
	for _, c := range []struct{ attr, want string }{
		{"loc", "impl.LocAttr().SetHrefAttr(rt.ToDOMString[string](ctx, val))"},
		{"deep", "impl.DeepAttr().SetDepthAttr(rt.ToInteger[int32](ctx, val))"},
		{"kid", "impl.KidAttr().SetTextAttr(rt.ToDOMString[string](ctx, val))"},
		// The attribute may be null (Document.location is Location?). Web IDL
		// has the assignment throw a TypeError then, and forward otherwise.
		{"maybe", "fwd1 := impl.MaybeAttr()\n\t\tif fwd1 == nil {\n\t\t\trt.ThrowType(ctx.VM(), \"cannot assign to \\\"maybe\\\": it is null\")\n\t\t}\n\t\tfwd1.SetHrefAttr(rt.ToDOMString[string](ctx, val))"},
	} {
		wantSetter(t, src, "Doc", c.attr, c.want)
	}
	if errs := diag.Errors(); len(errs) != 0 {
		t.Errorf("unexpected errors:\n%s", diag.Format())
	}
}

// Where there is nothing to forward to, nothing is forwarded: the attribute is
// read-only and assignment does what it does to any read-only attribute. A
// warning says which, and why.
func TestCATH113_NothingToForwardTo(t *testing.T) {
	src, diag := bindingsOf(t, cath113IDL)
	for _, key := range []string{"lost", "missing", "frozen"} {
		wantNoSetter(t, src, "Doc", key)
	}
	for _, want := range []string{
		`interface "Doc": [PutForwards=href] on attribute "lost" ignored — its type is not an interface`,
		`interface "Doc": [PutForwards=nope] on attribute "missing" ignored — interface "Loc" has no attribute "nope"`,
		`interface "Doc": [PutForwards=fixed] on attribute "frozen" ignored — attribute "fixed" of interface "Loc" is read-only`,
	} {
		wantWarning(t, diag, want)
	}
	if n := strings.Count(diag.Format(), "[PutForwards="); n != 3 {
		t.Errorf("%d warnings about [PutForwards], want the 3 that have nothing to forward to:\n%s", n, diag.Format())
	}
}

func TestCATH113_Compiles(t *testing.T) {
	generateAndBuild(t, mustIR(t, cath113IDL))
}

func TestCATH113_WhatIsForwardedTo(t *testing.T) {
	for name, c := range map[string]struct {
		idl, iface string
		attr       string // the attribute of iface that is assigned to
		want       string // the statements of its setter; "" for no setter at all
		warning    string
	}{
		// The attribute named may itself forward: the assignment follows it.
		"an attribute that forwards in its turn": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface Doc { [PutForwards=href] readonly attribute Loc loc; };
[Exposed=Window] interface Win { [PutForwards=loc] readonly attribute Doc doc; };`,
			iface: "Win",
			attr:  "doc",
			want:  "impl.DocAttr().LocAttr().SetHrefAttr(rt.ToDOMString[string](ctx, val))",
		},
		// Each attribute on the way that may be null is looked at before the
		// next is asked for.
		"through attributes that may be null": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface Doc { [PutForwards=href] readonly attribute Loc? loc; };
[Exposed=Window] interface Win { [PutForwards=loc] readonly attribute Doc? doc; };`,
			iface: "Win",
			attr:  "doc",
			want: "fwd1 := impl.DocAttr()\n\t\tif fwd1 == nil {\n\t\t\trt.ThrowType(ctx.VM(), \"cannot assign to \\\"doc\\\": it is null\")\n\t\t}\n\t\t" +
				"fwd2 := fwd1.LocAttr()\n\t\tif fwd2 == nil {\n\t\t\trt.ThrowType(ctx.VM(), \"cannot assign to \\\"loc\\\": it is null\")\n\t\t}\n\t\t" +
				"fwd2.SetHrefAttr(rt.ToDOMString[string](ctx, val))",
		},
		"attributes that forward to each other": {
			idl: `[Exposed=Window] interface A { [PutForwards=b] readonly attribute B b; };
[Exposed=Window] interface B { [PutForwards=b] readonly attribute A b; };`,
			iface:   "A",
			warning: `interface "A": [PutForwards=b] on attribute "b" ignored — the attributes it forwards to lead back to it`,
		},
		// The type may be a typedef of an interface.
		"through a typedef": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
typedef Loc Place;
[Exposed=Window] interface Doc { [PutForwards=href] readonly attribute Place loc; };`,
			iface: "Doc",
			attr:  "loc",
			want:  "impl.LocAttr().SetHrefAttr(rt.ToDOMString[string](ctx, val))",
		},
		// The method called is the one a value of the type has for the
		// attribute, which is not always the usual name (CATH-92).
		"a setter the type has under another name": {
			idl: `[Exposed=Window] interface P { attribute long v; };
[Exposed=Window] interface C : P { attribute DOMString v; };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute C c; };`,
			iface: "H",
			attr:  "c",
			want:  "impl.CAttr().CSetVAttr(rt.ToDOMString[string](ctx, val))",
		},
		// A reflected attribute has no Go method: it is written as its own
		// binding writes it, to the object the attribute returns.
		"a reflected attribute": {
			idl: `[Exposed=Window] interface El { [Reflect] attribute DOMString title; };
[Exposed=Window] interface H { [PutForwards=title] readonly attribute El el; };`,
			iface: "H",
			attr:  "el",
			want:  "ctx.ReflectSetString(impl.ElAttr(), \"title\", rt.ToDOMString[string](ctx, val))",
		},
		// An object with a named setter gives every name assigned to it to
		// that setter, its attributes' names among them: so does an
		// assignment forwarded to it.
		"a named setter takes the assignment": {
			idl: `[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
  attribute long size;
};
[Exposed=Window] interface H { [PutForwards=size] readonly attribute Bag bag; };`,
			iface: "H",
			attr:  "bag",
			want:  "impl.BagAttr().SetNamed(\"size\", rt.ToDOMString[string](ctx, val))",
		},
		"a named setter the type inherits": {
			idl: `[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface Sack : Bag { readonly attribute long size; };
[Exposed=Window] interface H { [PutForwards=size] readonly attribute Sack sack; };`,
			iface: "H",
			attr:  "sack",
			want:  "impl.SackAttr().SetNamed(\"size\", rt.ToDOMString[string](ctx, val))",
		},
		// The method is the one the attribute found has, in the interface that
		// declares it. A nearer member of the type may have a method of the
		// same usual name, which is not it: an operation named for the setter,
		// an attribute of another spelling.
		"an operation of the type named for the setter": {
			idl: `[Exposed=Window] interface P { attribute DOMString v; };
[Exposed=Window] interface C : P { undefined setVAttr(long x); };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute C c; };`,
			iface: "H",
			attr:  "c",
			want:  "impl.CAttr().SetVAttr(rt.ToDOMString[string](ctx, val))",
		},
		"an attribute of the type with the same Go name": {
			idl: `[Exposed=Window] interface P { attribute DOMString myHref; };
[Exposed=Window] interface C : P { attribute long my-href; };
[Exposed=Window] interface H { [PutForwards=myHref] readonly attribute C c; };`,
			iface: "H",
			attr:  "c",
			want:  "impl.CAttr().SetMyHrefAttr(rt.ToDOMString[string](ctx, val))",
		},
		"a getter on the way with the same Go name as a nearer one": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface P { [PutForwards=href] readonly attribute Loc myLoc; };
[Exposed=Window] interface D : P { readonly attribute long my-loc; };
[Exposed=Window] interface W { [PutForwards=myLoc] readonly attribute D d; };`,
			iface: "W",
			attr:  "d",
			want:  "impl.DAttr().MyLocAttr().SetHrefAttr(rt.ToDOMString[string](ctx, val))",
		},
		"an operation of the type named for the named setter": {
			idl: `[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
  attribute long size;
};
[Exposed=Window] interface Sack : Bag { undefined setNamed(long a); };
[Exposed=Window] interface H { [PutForwards=size] readonly attribute Sack sack; };`,
			iface: "H",
			attr:  "sack",
			want:  "impl.SackAttr().SetNamed(\"size\", rt.ToDOMString[string](ctx, val))",
		},
		// A named setter takes every name, whatever else the type has under
		// it: the type's own binding gives it an operation's name too.
		"a named setter, and an operation of the name": {
			idl: `[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
  attribute long size;
};
[Exposed=Window] interface Sack : Bag { undefined size(); };
[Exposed=Window] interface H { [PutForwards=size] readonly attribute Sack sack; };`,
			iface: "H",
			attr:  "sack",
			want:  "impl.SackAttr().SetNamed(\"size\", rt.ToDOMString[string](ctx, val))",
		},
		// A named setter beyond an ancestor that has no binding is not the
		// type's: its binding stops at that ancestor, and so does this.
		"a named setter beyond an ancestor that is not exposed": {
			idl: `[Exposed=Window] interface Bag {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Worker] interface Mid : Bag {};
[Exposed=Window] interface Sack : Mid { attribute long size; };
[Exposed=Window] interface H { [PutForwards=size] readonly attribute Sack sack; };`,
			iface: "H",
			attr:  "sack",
			want:  "impl.SackAttr().SetSizeAttr(rt.ToInteger[int32](ctx, val))",
		},
		// What a name is to the type is what its binding makes of it. A
		// stringifier's identifier is no property; an attribute is kept and a
		// constant of its name dropped, whichever is written first; and the
		// names a maplike adds are read-only properties.
		"a stringifier operation of the name": {
			idl: `[Exposed=Window] interface P { attribute DOMString v; };
[Exposed=Window] interface C : P { stringifier DOMString v(); };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute C c; };`,
			iface: "H",
			attr:  "c",
			want:  "impl.CAttr().SetVAttr(rt.ToDOMString[string](ctx, val))",
		},
		"a constant written before an attribute of the name": {
			idl: `[Exposed=Window] interface P { const long v = 1; attribute DOMString v; };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute P p; };`,
			iface: "H",
			attr:  "p",
			want:  "impl.PAttr().SetVAttr(rt.ToDOMString[string](ctx, val))",
		},
		"a name a maplike adds": {
			idl: `[Exposed=Window] interface P { attribute long size; };
[Exposed=Window] interface C : P { readonly maplike<DOMString, long>; };
[Exposed=Window] interface H { [PutForwards=size] readonly attribute C c; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=size] on attribute "c" ignored — attribute "size" of interface "C" is read-only`,
		},
		// The type may be a typedef whose own name Web IDL gives a Go type.
		"a typedef named as a string type is": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
typedef Loc CSSOMString;
[Exposed=Window] interface H { [PutForwards=href] readonly attribute CSSOMString s; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=href] on attribute "s" ignored — its type is not an interface`,
		},
		// The type's nearest member of the name is what an assignment to the
		// name reaches. Where that is an operation or a constant, declared in
		// place of an attribute the type inherits, there is nothing to assign
		// to: the type's own binding refuses the assignment (CATH-92).
		"an operation in place of the attribute": {
			idl: `[Exposed=Window] interface P { attribute DOMString v; };
[Exposed=Window] interface C : P { undefined v(); };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute C c; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=v] on attribute "c" ignored — "v" of interface "C" is not an attribute`,
		},
		"a constant in place of the attribute": {
			idl: `[Exposed=Window] interface P { attribute DOMString v; };
[Exposed=Window] interface K : P { const long v = 1; };
[Exposed=Window] interface H { [PutForwards=v] readonly attribute K k; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=v] on attribute "k" ignored — "v" of interface "K" is not an attribute`,
		},
		// What is wrong on the way is said of the attribute it is wrong with.
		"an attribute on the way whose type is not an interface": {
			idl: `[Exposed=Window] interface Doc { [PutForwards=href] readonly attribute Nowhere loc; };
[Exposed=Window] interface W { [PutForwards=loc] readonly attribute Doc doc; };`,
			iface:   "W",
			warning: `interface "W": [PutForwards=loc] on attribute "doc" ignored — the type of attribute "loc" of interface "Doc" is not an interface`,
		},
		"attributes on the way that forward to each other": {
			idl: `[Exposed=Window] interface A { [PutForwards=b] readonly attribute B b; };
[Exposed=Window] interface B { [PutForwards=b] readonly attribute A b; };
[Exposed=Window] interface X { [PutForwards=b] readonly attribute A a; };`,
			iface:   "X",
			warning: `interface "X": [PutForwards=b] on attribute "a" ignored — the attributes it forwards to forward to one another without end`,
		},
		// [PutForwards] is for a read-only attribute of an object. On any
		// other it does nothing, and that is said.
		"on a reflected attribute": {
			idl:     `[Exposed=Window] interface H { [Reflect, PutForwards=href] readonly attribute DOMString loc; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=href] on attribute "loc" ignored — the attribute is reflected`,
		},
		"on a static attribute": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface H { [PutForwards=href] static readonly attribute Loc loc; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=href] on attribute "loc" ignored — the attribute is static`,
		},
		"on an attribute that is not read-only": {
			idl: `[Exposed=Window] interface Loc { attribute DOMString href; };
[Exposed=Window] interface H { [PutForwards=href] attribute Loc loc; };`,
			iface:   "H",
			attr:    "loc",
			want:    "impl.SetLocAttr(rt.ToInterface[Loc](\"Loc\")(ctx, val))",
			warning: `interface "H": [PutForwards=href] on attribute "loc" ignored — the attribute is not read-only`,
		},
		"a dictionary is not an interface": {
			idl: `dictionary Opts { DOMString href; };
[Exposed=Window] interface H { [PutForwards=href] readonly attribute Opts o; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=href] on attribute "o" ignored — its type is not an interface`,
		},
		"a static attribute is not forwarded to": {
			idl: `[Exposed=Window] interface Loc { static attribute DOMString href; };
[Exposed=Window] interface H { [PutForwards=href] readonly attribute Loc loc; };`,
			iface:   "H",
			warning: `interface "H": [PutForwards=href] on attribute "loc" ignored — interface "Loc" has no attribute "href"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			src, diag := bindingsOf(t, c.idl)
			if c.want != "" {
				wantSetter(t, src, c.iface, c.attr, c.want)
			} else if def := definition(t, src, c.iface); strings.Contains(def, "val goja.Value") {
				t.Errorf("want no assignment carried out, got:\n%s", def)
			}
			if c.warning != "" {
				wantWarning(t, diag, c.warning)
			} else if strings.Contains(diag.Format(), "[PutForwards=") {
				t.Errorf("unexpected diagnostic:\n%s", diag.Format())
			}
			generateAndBuild(t, mustIR(t, c.idl))
		})
	}
}

const cath113Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeLoc struct {
	href  string
	depth int32
}

func (l *fakeLoc) HrefAttr() string      { return l.href }
func (l *fakeLoc) SetHrefAttr(v string)  { l.href = v }
func (l *fakeLoc) DepthAttr() int32      { return l.depth }
func (l *fakeLoc) SetDepthAttr(v int32)  { l.depth = v }
func (l *fakeLoc) FixedAttr() string     { return "fixed" }

type fakeDoc struct {
	loc   *fakeLoc
	maybe Loc // nil until set
}

func (d *fakeDoc) LocAttr() Loc     { return d.loc }
func (d *fakeDoc) DeepAttr() Loc    { return d.loc }
func (d *fakeDoc) FrozenAttr() Loc  { return d.loc }
func (d *fakeDoc) LostAttr() any    { return nil }
func (d *fakeDoc) MaybeAttr() Loc   { return d.maybe }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	doc := &fakeDoc{loc: &fakeLoc{href: "start"}}
	vm.Set("doc", jsbinding.WrapAs[Doc](ctx, doc))

	for _, js := range []string{
		"(doc.loc = 'https://example.test/', true)",
		"(doc.deep = 7.9, true)",
		// Nothing to forward to: the assignment does nothing, and does not throw.
		"(doc.lost = 'x', doc.frozen = 'y', true)",
	} {
		holds(t, vm, js)
	}
	// A null attribute: the assignment throws a TypeError, and forwards once
	// there is an object.
	holds(t, vm, "(function () { try { doc.maybe = 'a'; return false } catch (e) { return e instanceof TypeError } })()")
	other := &fakeLoc{}
	doc.maybe = other
	holds(t, vm, "(doc.maybe = 'b', true)")
	if other.href != "b" {
		t.Errorf("after the assignment the object's href = %q, want b", other.href)
	}
	if doc.loc.href != "https://example.test/" || doc.loc.depth != 7 {
		t.Errorf("after the assignments href = %q and depth = %d, want the URL and 7", doc.loc.href, doc.loc.depth)
	}
}
`

func TestCATH113_ForwardingEndToEnd(t *testing.T) {
	runGeneratedJS(t, `
[Exposed=Window]
interface Loc {
  attribute DOMString href;
  attribute long depth;
  readonly attribute DOMString fixed;
};
[Exposed=Window]
interface Doc {
  [PutForwards=href] readonly attribute Loc loc;
  [PutForwards=depth] readonly attribute Loc deep;
  [PutForwards=fixed] readonly attribute Loc frozen;
  [PutForwards=href] readonly attribute Nowhere lost;
  [PutForwards=href] readonly attribute Loc? maybe;
};`, cath113Runner)
}
