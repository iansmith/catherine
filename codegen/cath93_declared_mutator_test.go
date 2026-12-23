package codegen_test

import (
	"strings"
	"testing"
)

// CATH-93: maplike and setlike add set, add, delete and clear to an interface
// unless the interface declares an operation of that name itself, which then
// takes its place (FontFaceSet.add returns the set; setlike's own returns
// nothing). The declaration wins wherever it is written.

const cath93IDL = `
// The operations come after the setlike declaration.
[Exposed=Window]
interface Tags {
  setlike<DOMString>;
  Tags add(DOMString tag);
  boolean delete(DOMString tag);
};

// The operation comes before the maplike declaration.
[Exposed=Window]
interface Scores {
  boolean set(DOMString name, long score);
  maplike<DOMString, long>;
};

// Nothing declared: every member is the setlike's.
[Exposed=Window]
interface Plain {
  setlike<DOMString>;
};
`

func TestCATH93_DeclaredOperationReplacesTheGeneratedOne(t *testing.T) {
	out, diags := both(t, cath93IDL)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	for name, c := range map[string]struct {
		methods []string // each declared exactly once
		absent  []string
	}{
		"Tags": {
			methods: []string{
				"Add(Tag string) Tags", "Delete(Tag string) bool", "Clear()",
				"Has(V string) bool", "Size() int", "ForEach(Fn func(string, string))",
				"Keys() iter.Seq[string]", "Values() iter.Seq[string]", "Entries() iter.Seq2[string, string]",
			},
			absent: []string{"Add(V string)", "Delete(V string)"},
		},
		"Scores": {
			methods: []string{
				"Set(Name string, Score int32) bool", "Delete(K string)", "Clear()",
				"Get(K string) int32", "Has(K string) bool", "Size() int",
			},
			absent: []string{"Set(K string, V int32)"},
		},
		"Plain": {
			methods: []string{"Add(V string)", "Delete(V string)", "Clear()", "Has(V string) bool"},
		},
	} {
		decl := goInterface(t, out, name)
		for _, method := range c.methods {
			if n := strings.Count(decl, " "+method+"\n"); n != 1 {
				t.Errorf("%s: %q is declared %d times, want once, in:\n%s", name, method, n, decl)
			}
		}
		for _, method := range c.absent {
			if strings.Contains(decl, method) {
				t.Errorf("%s: %q is declared, though the interface declares its own, in:\n%s", name, method, decl)
			}
		}
	}
}

// Only the four members that change a map or a set give way. One that reads it
// (has, get, forEach and the rest) is the interface's own business with its
// declaration, and stays the conflict it was.
func TestCATH93_OnlyMutatorsGiveWay(t *testing.T) {
	_, diags := both(t, `[Exposed=Window] interface Odd {
  setlike<DOMString>;
  long has(DOMString tag, long more);
};`)
	if errs := diags["layer 1"].Errors(); len(errs) != 1 || !strings.Contains(errs[0].Message, `operation "has" dropped`) {
		t.Errorf("layer 1: want the one error for has, got:\n%s", diags["layer 1"].Format())
	}
}

// The same holds of a maplike: get reads the map, so it does not give way.
func TestCATH93_OnlyMutatorsGiveWayOnAMapToo(t *testing.T) {
	_, diags := both(t, `[Exposed=Window] interface OddMap {
  maplike<DOMString, long>;
  long get(DOMString name, long more);
};`)
	if errs := diags["layer 1"].Errors(); len(errs) != 1 || !strings.Contains(errs[0].Message, `operation "get" dropped`) {
		t.Errorf("layer 1: want the one error for get, got:\n%s", diags["layer 1"].Format())
	}
}

// What counts as the interface declaring the operation itself: any operation
// JavaScript calls by that name on an instance — one of several overloads, or a
// deleter that has the name — and not a static one, which is called on the
// interface object and leaves the instance's member alone.
func TestCATH93_WhatCountsAsDeclared(t *testing.T) {
	for name, c := range map[string]struct {
		idl     string
		methods []string // each declared exactly once
		absent  []string
	}{
		"overloads": {
			idl: `[Exposed=Window] interface T {
  setlike<DOMString>;
  T add(DOMString tag);
  T add(DOMString tag, long weight);
};`,
			methods: []string{"Add1(Tag string) T", "Add2(Tag string, Weight int32) T", "Delete(V string)", "Clear()"},
			absent:  []string{"Add(V string)"},
		},
		"a deleter with the name": {
			idl: `[Exposed=Window] interface T {
  maplike<DOMString, long>;
  deleter undefined delete(DOMString name);
};`,
			methods: []string{"DeleteNamed(Name string)", "Set(K string, V int32)", "Clear()"},
			absent:  []string{"Delete(K string)"},
		},
		"clear": {
			idl: `[Exposed=Window] interface T {
  setlike<DOMString>;
  boolean clear();
};`,
			methods: []string{"Clear() bool", "Add(V string)", "Delete(V string)"},
			absent:  []string{"Clear()\n"},
		},
		"a static operation does not count": {
			idl: `[Exposed=Window] interface T {
  setlike<DOMString>;
  static undefined add(DOMString tag, long weight);
};`,
			methods: []string{"Add(V string)", "Delete(V string)", "Clear()"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, diags := both(t, c.idl)
			for _, diag := range diags {
				wantNoDiagnostics(t, diag)
			}
			decl := goInterface(t, out, "T")
			for _, method := range c.methods {
				if n := strings.Count(decl, " "+method+"\n"); n != 1 {
					t.Errorf("%q is declared %d times, want once, in:\n%s", method, n, decl)
				}
			}
			for _, method := range c.absent {
				if strings.Contains(decl, method) {
					t.Errorf("%q is declared, though the interface declares its own, in:\n%s", method, decl)
				}
			}
		})
	}
}

// A read-only setlike adds no mutators, so there is nothing to replace: the
// declared operation is simply the interface's.
func TestCATH93_ReadonlyHasNothingToReplace(t *testing.T) {
	out, diags := both(t, `[Exposed=Window] interface Fixed {
  readonly setlike<DOMString>;
  undefined add(DOMString tag, long weight);
};`)
	for _, diag := range diags {
		wantNoDiagnostics(t, diag)
	}
	decl := goInterface(t, out, "Fixed")
	if !strings.Contains(decl, "Add(Tag string, Weight int32)") || strings.Contains(decl, "Clear()") {
		t.Errorf("want the declared add and no clear, in:\n%s", decl)
	}
}

const cath93Runner = `package gen

import (
	"iter"
	"slices"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeTags struct{ tags []string }

func (s *fakeTags) Add(tag string) Tags {
	if !slices.Contains(s.tags, tag) {
		s.tags = append(s.tags, tag)
	}
	return s
}
func (s *fakeTags) Delete(tag string) bool {
	i := slices.Index(s.tags, tag)
	if i < 0 {
		return false
	}
	s.tags = slices.Delete(s.tags, i, i+1)
	return true
}
func (s *fakeTags) Clear()                    { s.tags = nil }
func (s *fakeTags) Has(v string) bool         { return slices.Contains(s.tags, v) }
func (s *fakeTags) Size() int                 { return len(s.tags) }
func (s *fakeTags) Keys() iter.Seq[string]    { return slices.Values(s.tags) }
func (s *fakeTags) Values() iter.Seq[string]  { return slices.Values(s.tags) }
func (s *fakeTags) Entries() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, tag := range s.tags {
			if !yield(tag, tag) {
				return
			}
		}
	}
}
func (s *fakeTags) ForEach(fn func(string, string)) {
	for _, tag := range s.tags {
		fn(tag, tag)
	}
}

type fakeScores struct{ m map[string]int32 }

// Set reports whether the name was new: the declared operation's result, which
// maplike's own set does not have.
func (s *fakeScores) Set(name string, score int32) bool {
	_, had := s.m[name]
	s.m[name] = score
	return !had
}
func (s *fakeScores) Get(k string) int32 { return s.m[k] }
func (s *fakeScores) Has(k string) bool  { _, ok := s.m[k]; return ok }
func (s *fakeScores) Delete(k string)    { delete(s.m, k) }
func (s *fakeScores) Clear()             { clear(s.m) }
func (s *fakeScores) Size() int          { return len(s.m) }
func (s *fakeScores) Keys() iter.Seq[string]            { return func(func(string) bool) {} }
func (s *fakeScores) Values() iter.Seq[int32]           { return func(func(int32) bool) {} }
func (s *fakeScores) Entries() iter.Seq2[string, int32] { return func(func(string, int32) bool) {} }
func (s *fakeScores) ForEach(fn func(int32, string))    {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := jsbinding.NewCtx(vm, e2eEnv{})
	tags := &fakeTags{}
	vm.Set("tags", ctx.Wrap(tags, func() goja.DynamicObject { return &TagsBinding{ctx: ctx, impl: tags} }))
	scores := &fakeScores{m: map[string]int32{}}
	vm.Set("scores", ctx.Wrap(scores, func() goja.DynamicObject { return &ScoresBinding{ctx: ctx, impl: scores} }))

	for _, js := range []string{
		// The declared add returns the set, so calls chain.
		"tags.add('a') === tags && tags.add('b').add('c') === tags",
		"tags.has('a') && tags.has('c') && !tags.has('z')",
		// The setlike's own members are there beside it.
		"(function () { var seen = []; tags.forEach(function (v) { seen.push(v) }); return seen.join() === 'a,b,c' })()",
		// The declared delete says whether there was anything to delete.
		"tags.delete('b') === true && tags.delete('b') === false && !tags.has('b')",
		"(tags.clear(), !tags.has('a'))",
		// The declared set returns a boolean, and the maplike's get reads what it wrote.
		"scores.set('x', 4) === true && scores.set('x', 5) === false && scores.get('x') === 5",
		"(scores.delete('x'), !scores.has('x'))",
	} {
		holds(t, vm, js)
	}
}
`

func TestCATH93_DeclaredMutatorsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath93IDL, cath93Runner)
}
