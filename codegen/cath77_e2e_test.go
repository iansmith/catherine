package codegen_test

// CATH-77 Phase 0: red tests — a true end-to-end harness that runs the REAL
// generator, compiles its output with a hand-written fake impl, executes a JS
// program in goja against the generated bindings, and asserts the JS behavior.
//
// This closes the gap between TestCATH66_GeneratedCompiles (generate → go build,
// never runs JS) and jsbinding's TestEndToEnd_* (runs JS, but against
// hand-written bindings, not generated ones).
//
// RED until runGeneratedJS is implemented: the helper is a stub that fails.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath77MaplikeIDL is the seed fixture: a bare maplike interface (no
// constructor, so the runner seeds it via ctx.Wrap rather than env.Construct).
const cath77MaplikeIDL = `
[Exposed=Window]
interface StringMap {
  maplike<DOMString, long>;
};
`

// cath77RunnerPrefix is the shared head of every package-gen runner dropped into
// the generated temp module: it must be package gen to construct
// StringMapBinding (unexported fields). It defines a fake Env and a fake
// StringMap impl backed by ordered slices (so ForEach iterates in insertion
// order — a Go map would be random). Per-case test functions are appended.
const cath77RunnerPrefix = `package gen

import (
	"iter"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeStringMap struct {
	keys []string
	vals []int32
}

func (m *fakeStringMap) Get(k string) int32 {
	for i, kk := range m.keys {
		if kk == k {
			return m.vals[i]
		}
	}
	return 0
}
func (m *fakeStringMap) Has(k string) bool {
	for _, kk := range m.keys {
		if kk == k {
			return true
		}
	}
	return false
}
func (m *fakeStringMap) Keys() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, k := range m.keys {
			if !yield(k) {
				return
			}
		}
	}
}
func (m *fakeStringMap) Values() iter.Seq[int32] {
	return func(yield func(int32) bool) {
		for _, v := range m.vals {
			if !yield(v) {
				return
			}
		}
	}
}
func (m *fakeStringMap) Entries() iter.Seq2[string, int32] {
	return func(yield func(string, int32) bool) {
		for i := range m.keys {
			if !yield(m.keys[i], m.vals[i]) {
				return
			}
		}
	}
}
func (m *fakeStringMap) Size() int { return len(m.keys) }
func (m *fakeStringMap) ForEach(fn func(int32, string)) {
	for i := range m.keys {
		fn(m.vals[i], m.keys[i]) // (value, key) — value-first per the generated signature
	}
}
func (m *fakeStringMap) Set(k string, v int32) { m.keys = append(m.keys, k); m.vals = append(m.vals, v) }
func (m *fakeStringMap) Delete(string)         {}
func (m *fakeStringMap) Clear()                { m.keys, m.vals = nil, nil }

func seed(t *testing.T) (*goja.Runtime, *jsbinding.Ctx) {
	t.Helper()
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	impl := &fakeStringMap{}
	impl.Set("a", 1)
	impl.Set("b", 2)
	m := jsbinding.WrapAs[StringMap](ctx, impl)
	vm.Set("m", m)
	return vm, ctx
}

var _ = strings.Contains
`

// cath77ForEachHappyTest asserts value-first callback arg order end-to-end: the
// pushed string is "<key>=<value>", so out == "a=1,b=2" proves v is the number
// and k the key (a swapped binding would yield "1=a,2=b").
const cath77ForEachHappyTest = `
func TestE2E(t *testing.T) {
	vm, _ := seed(t)
	res, err := vm.RunString("var o=[]; m.forEach(function(v,k){o.push(k+'='+v)}); o.join(',')")
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if got := res.String(); got != "a=1,b=2" {
		t.Fatalf("forEach output = %q, want \"a=1,b=2\"", got)
	}
}
`

// cath77ForEachThrowTest exercises the generated forEach's *goja.Exception
// re-panic path end-to-end: a throwing JS callback must surface as a RunString
// error (not a swallowed throw, not a Go panic/crash).
const cath77ForEachThrowTest = `
func TestE2E(t *testing.T) {
	vm, _ := seed(t)
	_, err := vm.RunString("m.forEach(function(v,k){ throw new Error('boom '+k) })")
	if err == nil {
		t.Fatalf("a throwing forEach callback must surface as a RunString error, got nil")
	}
	if !strings.Contains(err.Error(), "boom a") {
		t.Fatalf("thrown error must propagate to JS caller; got %q, want it to contain \"boom a\"", err.Error())
	}
}
`

// TestCATH77_EndToEnd_MaplikeForEach_RunsJS is the headline: generate a real
// maplike IDL, compile the output with the fake impl + runner, run the JS
// forEach program in goja, and assert it produces "a=1,b=2".
func TestCATH77_EndToEnd_MaplikeForEach_RunsJS(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found; skipping end-to-end run")
	}
	runGeneratedJS(t, cath77MaplikeIDL, cath77RunnerPrefix+cath77ForEachHappyTest)
}

// TestCATH77_EndToEnd_MaplikeForEach_ThrowPropagates asserts a thrown JS
// exception from the callback propagates out through the generated adapter.
func TestCATH77_EndToEnd_MaplikeForEach_ThrowPropagates(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found; skipping end-to-end run")
	}
	runGeneratedJS(t, cath77MaplikeIDL, cath77RunnerPrefix+cath77ForEachThrowTest)
}

// e2eEnvSrc is what every runner shares: the Env it constructs its Ctx with (no
// root object and no constructors); holds, which asserts a JavaScript
// expression, and throwsTypeError; pairs, an ordered map with the methods
// layer 1 asks of a maplike, a setlike or an iterable; sayingEnv, an Env that
// writes down what it is asked to construct; and said, which runs scripts
// against a fake that writes down what it is called with. runGeneratedJS
// writes it beside the runner.
const e2eEnvSrc = `package gen

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

type e2eEnv struct{}

func (e2eEnv) Root() any                   { return nil }
func (e2eEnv) Construct(string, []any) any { return nil }

// holds fails the test unless the JavaScript expression js is exactly true. One
// that throws ends the test.
func holds(t *testing.T, vm *goja.Runtime, js string) {
	t.Helper()
	v, err := vm.RunString(js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	if v.Export() != true {
		t.Errorf("%s: got %v, want true", js, v)
	}
}

// throwsTypeError fails the test unless running the JavaScript js throws a
// TypeError.
func throwsTypeError(t *testing.T, vm *goja.Runtime, js string) {
	t.Helper()
	v, err := vm.RunString("(function () { try { " + js + " } catch (e) { return e instanceof TypeError ? '' : 'threw ' + e } return 'did not throw' })()")
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	if said := v.String(); said != "" {
		t.Errorf("%s %s, want a TypeError", js, said)
	}
}

type pairs[K comparable, V any] struct {
	keys []K
	vals []V
}

func (p *pairs[K, V]) Get(k K) (v V) {
	if i := slices.Index(p.keys, k); i >= 0 {
		return p.vals[i]
	}
	return v
}
func (p *pairs[K, V]) Has(k K) bool         { return slices.Contains(p.keys, k) }
func (p *pairs[K, V]) Keys() iter.Seq[K]    { return slices.Values(p.keys) }
func (p *pairs[K, V]) Values() iter.Seq[V]  { return slices.Values(p.vals) }
func (p *pairs[K, V]) Size() int            { return len(p.keys) }
func (p *pairs[K, V]) Set(k K, v V)         { p.keys, p.vals = append(p.keys, k), append(p.vals, v) }
func (p *pairs[K, V]) Delete(K)             {}
func (p *pairs[K, V]) Clear()               { p.keys, p.vals = nil, nil }
func (p *pairs[K, V]) Entries() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for i, k := range p.keys {
			if !yield(k, p.vals[i]) {
				return
			}
		}
	}
}
func (p *pairs[K, V]) EntryAt(i int) (k K, v V, ok bool) {
	if i >= len(p.keys) {
		return k, v, false
	}
	return p.keys[i], p.vals[i], true
}
func (p *pairs[K, V]) ForEach(fn func(V, K)) {
	for i, k := range p.keys {
		fn(p.vals[i], k)
	}
}

// given is what a call gave for an optional argument the engine has as a
// pointer, and "none" where it gave nothing. What is no pointer to a string,
// boolean or number is itself.
func given(v any) any {
	p := reflect.ValueOf(v)
	if p.Kind() != reflect.Pointer || p.Type().Elem().Kind() == reflect.Struct {
		return v
	}
	if p.IsNil() {
		return "none"
	}
	return p.Elem().Interface()
}

// sayingEnv is an engine that writes down, with say, what it is asked to
// construct and the Go type of each argument it is given, and gives made.
type sayingEnv struct {
	e2eEnv
	say  func(format string, a ...any)
	made any
}

func (e sayingEnv) Construct(name string, args []any) any {
	said := make([]string, len(args))
	for i, arg := range args {
		said[i] = fmt.Sprintf("%T:%v", arg, arg)
	}
	e.say("new %s(%s)", name, strings.Join(said, ","))
	return e.made
}

// saidRow is a script and what running it says: what the fake wrote down,
// then "TypeError" if it threw one, or "threw " and what it threw. An
// assignment the object refused, which strict mode makes a TypeError of goja's
// own, is "not set": it is not the TypeError of a value that was refused.
type saidRow struct{ js, want string }

// said runs each row's script, in strict mode, and fails the test unless it
// says what the row wants. log is where the fake writes; it is emptied before
// each row.
func said(t *testing.T, vm *goja.Runtime, log *[]string, rows []saidRow) {
	t.Helper()
	for _, row := range rows {
		*log = nil
		got, err := vm.RunString("(function () { 'use strict'; try { " + row.js + "; return '' } catch (e) { return !(e instanceof TypeError) ? 'threw ' + e : /returned false/.test(e.message) ? 'not set' : 'TypeError' } })()")
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
			continue
		}
		if says := strings.Join(*log, " ") + got.String(); says != row.want {
			t.Errorf("%s: %q, want %q", row.js, says, row.want)
		}
	}
}
`

// runGeneratedJS is the reusable harness: given a WebIDL fixture and a package-gen
// runner test source, it generates layer-1 + bindings into a temp module, drops
// the runner in, and runs `go test` — failing t (with the captured output) if the
// generated code doesn't compile, the runner test does not actually execute, or
// the JS assertion doesn't hold.
func runGeneratedJS(t *testing.T, idl, runnerSrc string) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping end-to-end run")
	}

	dir := t.TempDir()
	ir := mustIR(t, idl)
	if err := codegen.Generate(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("Generate (layer-1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}

	// Same temp module as TestCATH66_GeneratedCompiles.
	writeTempModule(t, dir)

	// The runner is package gen (reaches the binding's unexported fields) and runs
	// under `go test`. Every runner gets the same do-nothing Env.
	for name, src := range map[string]string{"zz_e2e_test.go": runnerSrc, "zz_env_test.go": e2eEnvSrc} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	out, runErr := tempModuleCmd(goBin, dir, "test", "-run", "TestE2E", "-v", "-count=1", ".").CombinedOutput()

	// Integrity: `go test` exits 0 even when -run matches nothing ("no tests to
	// run"), so a passing exit code is NOT sufficient — require the runner test to
	// have actually executed and passed. Anchor on the trailing " (" of the `go
	// test -v` pass line ("--- PASS: TestE2E (0.00s)") so a differently-named
	// sibling test (e.g. TestE2Extra) can't satisfy the guard by prefix match.
	if runErr != nil || !strings.Contains(string(out), "--- PASS: TestE2E (") {
		t.Fatalf("end-to-end run did not pass (exit: %v):\n%s", runErr, out)
	}
}
