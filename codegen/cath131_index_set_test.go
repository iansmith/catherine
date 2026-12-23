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
`

func TestCATH131_AnInheritedIndexedSetterComesFirst(t *testing.T) {
	src := bindingSource(t, cath131IDL)
	wantSource(t, src,
		// An indexed setter it inherits is the parent's binding's, and an
		// index goes there before the interface's own named setter.
		"func (b *SettableKidBinding) Set(key string, val goja.Value) bool {\n\tif rt.IsArrayIndex(key) {\n\t\treturn b.parent.Set(key, val)\n\t}\n\tb.impl.SetNamed(",
		"func (b *SettableNamesKidBinding) Set(key string, val goja.Value) bool {\n\tif rt.IsArrayIndex(key) {\n\t\treturn b.parent.Set(key, val)\n\t}\n\tb.impl.SetNamed(",
		// With no named setter of its own there is nothing to come before.
		"func (b *SettableGrandKidBinding) Set(key string, val goja.Value) bool {\n\treturn b.parent.Set(key, val)\n}",
		// With no indexed setter anywhere, the named setter takes every key.
		"func (b *OwnBinding) Set(key string, val goja.Value) bool {\n\tb.impl.SetNamed(",
		"func (b *KidBinding) Set(key string, val goja.Value) bool {\n\tb.impl.SetNamed(",
		"func (b *IndexedBinding) Set(key string, val goja.Value) bool {\n\treturn b.parent.Set(key, val)\n}",
		// With no setter at all, nothing can be assigned.
		"func (b *ListBinding) Set(key string, val goja.Value) bool {\n\treturn false\n}",
	)
}

const cath131Runner = `package gen

import (
	"fmt"
	"slices"
	"testing"

	"github.com/dop251/goja"
)

// fake is every interface of the fixture: three items, some names, and a note
// of each setter call.
type fake struct {
	names map[string]string
	calls []string
}

func (f *fake) LengthAttr() uint32    { return 3 }
func (f *fake) Index(I uint32) string { return fmt.Sprintf("i%d", I) }
func (f *fake) Named(N string) string { return f.names[N] }
func (f *fake) OwnAttr() string       { return "own" }
func (f *fake) SetOwnAttr(string)     { f.calls = append(f.calls, "own") }
func (f *fake) SetNamed(N, V string)  { f.calls = append(f.calls, "named "+N+"="+V) }

func (f *fake) SetIndex(I uint32, V string) {
	f.calls = append(f.calls, fmt.Sprintf("index %d=%s", I, V))
}

func (f *fake) SupportedNames() []string {
	out := make([]string, 0, len(f.names))
	for n := range f.names {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	fakes := map[string]*fake{}
	for name, mk := range map[string]func(*fake) goja.DynamicObject{
		"own":              func(f *fake) goja.DynamicObject { return newOwnBinding(ctx, f) },
		"list":             func(f *fake) goja.DynamicObject { return newListBinding(ctx, f) },
		"kid":              func(f *fake) goja.DynamicObject { return newKidBinding(ctx, f) },
		"indexed":          func(f *fake) goja.DynamicObject { return newIndexedBinding(ctx, f) },
		"names":            func(f *fake) goja.DynamicObject { return newNamesBinding(ctx, f) },
		"settable":         func(f *fake) goja.DynamicObject { return newSettableBinding(ctx, f) },
		"settableKid":      func(f *fake) goja.DynamicObject { return newSettableKidBinding(ctx, f) },
		"settableGrandKid": func(f *fake) goja.DynamicObject { return newSettableGrandKidBinding(ctx, f) },
		"settableNamesKid": func(f *fake) goja.DynamicObject { return newSettableNamesKidBinding(ctx, f) },
	} {
		f := &fake{names: map[string]string{"x": "X", "4294967295": "big"}}
		fakes[name] = f
		vm.Set(name, ctx.Wrap(f, func() goja.DynamicObject { return mk(f) }))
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
	for _, o := range []string{"settableKid", "settableGrandKid", "settableNamesKid"} {
		told(o, "("+o+"[0] = 'v', "+o+"[9] = 'w', "+o+".y = 'z', true)", "index 0=v", "index 9=w", "named y=z")
		told(o, "Reflect.set("+o+", '1', 'v') === true", "index 1=v")
	}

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
	// named getter's to read, and not the indexed setter's to write.
	told("own", "own['4294967295'] === 'big' && '4294967295' in own && own['4294967294'] === undefined")
	told("settable", "(settable[4294967294] = 'v', true) && Reflect.set(settable, '4294967295', 'v') === false", "index 4294967294=v")
	told("settableKid", "(settableKid['4294967295'] = 'v', settableKid['4294967295'] === 'big')", "named 4294967295=v")
}
` + "\n"

func TestCATH131_IndexAssignmentEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath131IDL, cath131Runner)
}
