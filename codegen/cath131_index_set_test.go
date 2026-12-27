package codegen_test

import "testing"

// CATH-131: assigning to an array index reaches an indexed setter, the
// interface's own or one it inherits, before any named setter (Web IDL's
// [[Set]] for a legacy platform object, step 1.1). Only with no indexed setter
// is a named setter given the index, as the string it is (step 1.2). And the
// largest array index is 4294967294.

const cath131IDL = `
[Exposed=Window] interface Own {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface List { readonly attribute unsigned long length; getter DOMString (unsigned long index); };
[Exposed=Window] interface Kid : List {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface Names { getter DOMString (DOMString name); setter undefined (DOMString name, DOMString value); };
[Exposed=Window] interface Indexed : Names { getter DOMString (unsigned long index); };
[Exposed=Window] interface Settable {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  setter undefined (unsigned long index, DOMString value);
};
[Exposed=Window] interface SettableKid : Settable {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface SettableGrandKid : SettableKid { attribute DOMString own; };
[Exposed=Window] interface SettableNamesKid : SettableKid { setter undefined (DOMString name, DOMString value); };
[Exposed=Window] interface Root { attribute DOMString own; };
[Exposed=Window] interface MidSettable : Root {
  readonly attribute unsigned long length;
  getter DOMString (unsigned long index);
  setter undefined (unsigned long index, DOMString value);
};
[Exposed=Window] interface LeafNames : MidSettable {
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
[Exposed=Window] interface Retyped : Settable {
  setter undefined (unsigned long index, long value);
  getter DOMString (DOMString name);
  setter undefined (DOMString name, DOMString value);
};
`

func TestCATH131_AnInheritedIndexedSetterComesFirst(t *testing.T) {
	src := bindingSource(t, cath131IDL)
	wantSource(t, src,
		// (A method that uses them begins by naming the runtime context and
		// the engine object as a member's function has them: ctx, impl.)
		// An indexed setter it inherits is the ancestor's that declares it,
		// called on the object as that ancestor's (CATH-178; the parent's
		// binding was asked), and an index goes there before the interface's
		// own named setter.
		"func (b *SettableKidBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif i, ok := rt.AsArrayIndex(key); ok {\n\t\tSettable(impl).SetIndex(i, rt.ToDOMString[string](ctx, val))\n\t\treturn true\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		"func (b *SettableNamesKidBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif i, ok := rt.AsArrayIndex(key); ok {\n\t\tSettable(impl).SetIndex(i, rt.ToDOMString[string](ctx, val))\n\t\treturn true\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		// The nearest ancestor with an indexed setter is what counts: one
		// farther up that has none does not undo it.
		"func (b *LeafNamesBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif i, ok := rt.AsArrayIndex(key); ok {\n\t\tMidSettable(impl).SetIndex(i, rt.ToDOMString[string](ctx, val))\n\t\treturn true\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		// An indexed setter of its own comes before one it inherits.
		"func (b *RetypedBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif i, ok := rt.AsArrayIndex(key); ok {\n\t\timpl.RetypedSetIndex(i, rt.ToInteger[int32](ctx, val))\n\t\treturn true\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		// With no setter of its own it has the two it inherits, each from
		// the ancestor that declares it, in the same order.
		"func (b *SettableGrandKidBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif i, ok := rt.AsArrayIndex(key); ok {\n\t\tSettable(impl).SetIndex(i, rt.ToDOMString[string](ctx, val))\n\t\treturn true\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\tSettableKid(impl).SetNamed(",
		// With no indexed setter anywhere, the named setter takes every key.
		"func (b *OwnBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		"func (b *KidBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\timpl.SetNamed(",
		"func (b *IndexedBinding) Set(key string, val goja.Value) bool {\n\tctx := b.ctx\n\timpl := b.impl\n\tif val == nil {\n\t\treturn false\n\t}\n\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n\tNames(impl).SetNamed(",
		// With no setter at all, no index can be assigned, and any other key
		// is an ordinary property of the object (CATH-178: Web IDL's [[Set]],
		// steps 2 and 3; every assignment was refused).
		"func (b *ListBinding) Set(key string, val goja.Value) bool {\n\tif rt.IsArrayIndex(key) {\n\t\treturn false\n\t}\n\treturn b.own.Set(key, val)\n}",
	)
}

const cath131Runner = `package gen

import (
	"fmt"
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// fake is every interface of the fixture: three items, one name (the number
// past the largest index), and a note of each setter call.
type fake struct{ calls []string }

func (f *fake) LengthAttr() uint32    { return 3 }
func (f *fake) Index(I uint32) string { return fmt.Sprintf("i%d", I) }
func (f *fake) Named(N string) string { return "big" }
func (f *fake) OwnAttr() string       { return "own" }
func (f *fake) SetOwnAttr(string)     { f.calls = append(f.calls, "own") }
func (f *fake) SetNamed(N, V string)  { f.calls = append(f.calls, "named "+N+"="+V) }

func (f *fake) SetIndex(I uint32, V string) {
	f.calls = append(f.calls, fmt.Sprintf("index %d=%s", I, V))
}

func (f *fake) RetypedSetIndex(I uint32, V int32) {
	f.calls = append(f.calls, fmt.Sprintf("retyped index %d=%d", I, V))
}

func (f *fake) SupportedNames() []string { return []string{"4294967295"} }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	fakes := map[string]*fake{}
	for name, mk := range map[string]func(*fake) goja.Value{
		"own":              func(f *fake) goja.Value { return jsbinding.WrapAs[Own](ctx, f) },
		"list":             func(f *fake) goja.Value { return jsbinding.WrapAs[List](ctx, f) },
		"kid":              func(f *fake) goja.Value { return jsbinding.WrapAs[Kid](ctx, f) },
		"indexed":          func(f *fake) goja.Value { return jsbinding.WrapAs[Indexed](ctx, f) },
		"names":            func(f *fake) goja.Value { return jsbinding.WrapAs[Names](ctx, f) },
		"settable":         func(f *fake) goja.Value { return jsbinding.WrapAs[Settable](ctx, f) },
		"settableKid":      func(f *fake) goja.Value { return jsbinding.WrapAs[SettableKid](ctx, f) },
		"settableGrandKid": func(f *fake) goja.Value { return jsbinding.WrapAs[SettableGrandKid](ctx, f) },
		"settableNamesKid": func(f *fake) goja.Value { return jsbinding.WrapAs[SettableNamesKid](ctx, f) },
		"leafNames":        func(f *fake) goja.Value { return jsbinding.WrapAs[LeafNames](ctx, f) },
		"retyped":          func(f *fake) goja.Value { return jsbinding.WrapAs[Retyped](ctx, f) },
	} {
		f := &fake{}
		fakes[name] = f
		vm.Set(name, mk(f))
	}
	// told asserts js, and what the setters of the object named o were told
	// in the course of it.
	told := func(o, js string, want ...string) {
		t.Helper()
		f := fakes[o]
		f.calls = nil
		holds(t, vm, js)
		if !slices.Equal(f.calls, want) {
			t.Errorf("%s: the setters were told %q, want %q", js, f.calls, want)
		}
	}

	// An indexed setter the interface inherits is told of an index, whatever
	// the index, and the interface's own named setter of a name: through a
	// binding with a named setter of its own, and through one with none.
	for _, o := range []string{"settableKid", "settableGrandKid", "settableNamesKid", "leafNames"} {
		told(o, "("+o+"[0] = 'v', "+o+"[9] = 'w', "+o+".y = 'z', true)", "index 0=v", "index 9=w", "named y=z")
		told(o, "Reflect.set("+o+", '1', 'v') === true", "index 1=v")
	}

	// An indexed setter of its own is told, not the one it inherits, which
	// takes another type.
	told("retyped", "(retyped[0] = '7', retyped.y = 'z', true)", "retyped index 0=7", "named y=z")

	// With no indexed setter, a named setter is given every key: an index is
	// the string it is.
	for _, o := range []string{"own", "kid", "indexed", "names"} {
		told(o, "("+o+"[0] = 'v', "+o+".y = 'z', true)", "named 0=v", "named y=z")
	}
	// With no setter, an index cannot be assigned: nothing happens, and in
	// strict mode it is a TypeError.
	told("list", "(list[0] = 'v', list[9] = 'v', list[0] === 'i0') && Reflect.set(list, '1', 'v') === false")
	told("list", "(function () { 'use strict'; try { list[0] = 'v' } catch (e) { return e instanceof TypeError } return false })()")

	// The largest array index is 4294967294. The next number is a name: the
	// named getter's to read, and not the indexed setter's to write. Where
	// there is no named setter, assigning to it makes an ordinary property of
	// the object (CATH-178: Web IDL's [[Set]], steps 2 and 3, and
	// [[DefineOwnProperty]], step 3; it was refused).
	told("own", "own['4294967295'] === 'big' && '4294967295' in own && own['4294967294'] === undefined")
	told("settable", "(settable[4294967294] = 'v', true) && Reflect.set(settable, '4294967295', 'v') === true && settable['4294967295'] === 'v'", "index 4294967294=v")
	told("settableKid", "(settableKid['4294967295'] = 'v', settableKid['4294967295'] === 'big')", "named 4294967295=v")
}
`

func TestCATH131_IndexAssignmentEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath131IDL, cath131Runner)
}
