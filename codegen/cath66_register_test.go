package codegen_test

// CATH-66 Phase-0 red tests: the generated bindings must be RE-QUALIFIED against
// the jsbinding runtime package (rt.*), object args/returns must route through
// Unwrap/Wrap, and a Register entrypoint must be generated. These assert on the
// generated SOURCE and fail on the current (unqualified, Register-less) output.

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

const cath66IDL = `
interface Node {};

[Exposed=Window]
interface Element : Node {
  [Reflect] attribute DOMString id;
  Node appendChild(Node node);
  constructor(DOMString localName);
};
`

func cath66Generated(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ir := mustIR(t, cath66IDL)
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	return readGenerated(t, dir, "bindings.go")
}

// The shim symbols must be qualified against the runtime package, and the package
// imported — generated code no longer assumes package-local bindCtx/coerce.
func TestCATH66_QualifiedRuntimeRefs(t *testing.T) {
	t.Parallel()
	src := cath66Generated(t)
	for _, want := range []string{
		`"github.com/iansmith/catherine/jsbinding"`, // import of the runtime pkg
		"*rt.Ctx",         // struct field qualified
		"rt.ToInterface[", // arg conversion qualified
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated bindings must reference the runtime pkg — missing %q\n%s", want, src)
		}
	}
	if strings.Contains(src, "*bindCtx") {
		t.Errorf("generated bindings must not use the unqualified *bindCtx anymore\n%s", src)
	}
}

// Object-typed args unwrap to the impl; object-typed returns go through the cached
// wrap (not goja's identity-losing default ToValue), as the type they are
// declared (CATH-98).
func TestCATH66_ObjectArgsUnwrap_ReturnsWrap(t *testing.T) {
	t.Parallel()
	src := cath66Generated(t)
	if !strings.Contains(src, `rt.ToInterface[Node]("Node")(ctx, call.Argument(0))`) {
		t.Errorf("object-typed operation arg must arrive as the impl, typed as its interface\n%s", src)
	}
	// Object-typed returns route through the identity-preserving WrapAs.
	if !strings.Contains(src, "return rt.WrapAs[Node](ctx, impl.AppendChild(") {
		t.Errorf("object-typed return must go through the cached WrapAs\n%s", src)
	}
}

// A Register(vm, env) entrypoint is generated; a constructible interface wires
// the engine's Construct, and a non-constructible one is given no constructor:
// the runtime's interface object then throws an illegal-constructor TypeError
// (TestCATH66_Register_IllegalCtorAndArgCoercion).
func TestCATH66_RegisterGenerated(t *testing.T) {
	t.Parallel()
	src := cath66Generated(t)
	if !strings.Contains(src, "func Register(") {
		t.Errorf("a Register(vm, env) entrypoint must be generated\n%s", src)
	}
	if !strings.Contains(src, `ctx.Environment().Construct("Element"`) {
		t.Errorf("a constructible interface must wire the engine's Construct\n%s", src)
	}
}

// The reflected attribute still routes through the qualified reflect shim.
func TestCATH66_ReflectQualified(t *testing.T) {
	t.Parallel()
	src := cath66Generated(t)
	if !strings.Contains(src, `ctx.ReflectGetString(impl, "id")`) {
		t.Errorf("reflected getter must call the (qualified) reflect shim\n%s", src)
	}
}

// ===========================================================================
// CATH-66 adversary-gap tests — re-qualification COMPLETENESS.
// A richer fixture exercises overload (ArgKind + Kind labels), [SameObject],
// an iterable (ArrayIteration), and an indexed getter (AsArrayIndex) — none of which
// the simple cath66IDL hits. Generated code must compile against jsbinding, so
// NO unqualified shim symbol and NO unexported-field access may survive.
// ===========================================================================

const cath66RichIDL = `
interface Node {};

[Exposed=Window]
interface Doc {
  [SameObject] readonly attribute Node body;
  undefined add(DOMString s);
  undefined add(Node n);
  getter Node item(unsigned long index);
  iterable<Node>;
};

[Exposed=Window]
interface Range {};
`

func cath66RichGenerated(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ir := mustIR(t, cath66RichIDL)
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	return readGenerated(t, dir, "bindings.go")
}

// No unqualified shim symbol may survive — each would be a compile break against
// the runtime package.
func TestCATH66_NoUnqualifiedShimSymbols(t *testing.T) {
	t.Parallel()
	src := cath66RichGenerated(t)
	for _, bad := range []string{
		"coerce[",                 // → rt.Coerce[
		"asArrayIndex(",           // → rt.AsArrayIndex(
		"ctx.argKind",             // → ctx.ArgKind
		"ctx.sameObject",          // → ctx.SameObject
		"ctx.wrapSeq",             // → an iterator the shim makes (rt.PairIteration, rt.MapIterator, rt.SetIterator)
		"ctx.callbackFn",          // → ctx.Callback
		"ctx.vm.",                 // → ctx.VM().  (vm is unexported cross-package)
		"ctx.vm.NewDynamicObject", // manifest New → ctx.VM().NewDynamicObject
		" bindCtx",                // the local type is gone
	} {
		if strings.Contains(src, bad) {
			t.Errorf("generated source still contains unqualified/unexported %q — will not compile against jsbinding\n%s", bad, src)
		}
	}
}

// The unexported vm field must be reached via the VM() accessor.
func TestCATH66_UsesVMAccessor(t *testing.T) {
	t.Parallel()
	src := cath66RichGenerated(t)
	if !strings.Contains(src, "ctx.VM()") {
		t.Errorf("generated code must use the exported VM() accessor, not the unexported field\n%s", src)
	}
}

// Overload / collection paths must also be qualified.
func TestCATH66_QualifiedOverloadAndCollections(t *testing.T) {
	t.Parallel()
	src := cath66RichGenerated(t)
	for _, want := range []string{
		`rt.Implements[Node](ctx, v, "Node")`, // overload dispatch
		"ctx.SameObject(",
		"rt.AsArrayIndex(",  // indexed getter
		"i.ArrayIteration(", // iterable
	} {
		if !strings.Contains(src, want) {
			t.Errorf("re-qualified output missing %q\n%s", want, src)
		}
	}
}

// Register: non-constructible exposed interface throws; constructor coerces args.
func TestCATH66_Register_IllegalCtorAndArgCoercion(t *testing.T) {
	t.Parallel()
	src := cath66Generated(t) // Element (constructor) + Node (no constructor, lenient-exposed)
	// The interface object is the runtime's, and it is what throws where the
	// interface was given no constructor (rt.Interface.Constructor; from
	// JavaScript, `new Node()` in the end-to-end test of CATH-176). What is
	// generated gives one only to the interface that declares one.
	if strings.Contains(definition(t, src, "Node"), "i.Constructor(") || strings.Contains(src, `Construct("Node"`) {
		t.Errorf("a non-constructible exposed interface must be given no constructor\n%s", src)
	}
	element := definition(t, src, "Element")
	if !strings.Contains(element, "i.Constructor(1, func(call goja.FunctionCall) any {") {
		t.Errorf("a constructible interface must be given its constructor, which takes one argument\n%s", src)
	}
	if !strings.Contains(element, `return ctx.Environment().Construct("Element", []any{rt.ToDOMString[string](ctx, call.Argument(0))})`) {
		t.Errorf("the constructor must coerce its args before calling the engine's Construct\n%s", src)
	}
}

// Compile backstop (review G5): generate BOTH backends (layer-1 generated.go +
// bindings.go incl. Register) for a representative IDL into a temp module and
// `go build` it against the real jsbinding package. String asserts can't catch
// an unexported-field access or a leftover unqualified symbol; a real compile can.
const cath66CompileIDL = `
interface Node {};

[Exposed=Window]
interface Element : Node {
  [Reflect] attribute DOMString id;
  attribute long width;
  Node appendChild(Node node);
  constructor(DOMString localName);
  iterable<Node>;
};

[Exposed=Window]
interface StringNodeMap {
  maplike<DOMString, Node>;
};

[Exposed=Window]
interface NodeSet {
  setlike<Node>;
};
`

func TestCATH66_GeneratedCompiles(t *testing.T) {
	generateAndBuild(t, mustIR(t, cath66CompileIDL))
}

// generateAndBuild writes both layers for ir into a throwaway module, compiles
// it against jsbinding, and returns the generated source. The test is skipped
// when there is no go toolchain to compile with.
func generateAndBuild(t *testing.T, ir *webidl.IR) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping compile backstop")
	}
	dir := t.TempDir()
	opts := codegen.Options{OutputDir: dir, PackageName: "gen"}
	if err := codegen.Generate(ir, opts); err != nil {
		t.Fatalf("Generate (layer-1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, opts); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	src := readDir(t, dir)

	writeTempModule(t, dir)
	if out, err := tempModuleCmd(goBin, dir, "build", "./...").CombinedOutput(); err != nil {
		t.Fatalf("generated output does not compile against jsbinding:\n%s", out)
	}
	return src
}

// writeTempModule makes dir a throwaway module ("gentest") that can compile
// generated code: its go.mod is catherine's own, so that goja is the one
// catherine is built with, and replaces the catherine module with the local
// checkout. It reuses catherine's go.sum so goja (+ its deps) resolve from
// the module cache offline. The replaced local module needs no checksum.
func writeTempModule(t *testing.T, dir string) {
	t.Helper()
	cathRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	own, err := os.ReadFile(filepath.Join(cathRoot, "go.mod"))
	if err != nil {
		t.Fatalf("read catherine's go.mod: %v", err)
	}
	const module = "module github.com/iansmith/catherine\n"
	rest, ok := strings.CutPrefix(string(own), module)
	if !ok {
		t.Fatalf("catherine's go.mod does not start with %q", module)
	}
	gomod := "module gentest\n" + rest +
		"\nrequire github.com/iansmith/catherine v0.0.0\n" +
		"\nreplace github.com/iansmith/catherine => " + cathRoot + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if sum, err := os.ReadFile(filepath.Join(cathRoot, "go.sum")); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "go.sum"), sum, 0o644)
	}

	// The go command run in this module compiles the runtime package from the
	// checkout, in a subprocess the test cache cannot see into. Reading its
	// sources here makes them inputs of the calling test, so a change to the
	// runtime re-runs that test instead of reporting a cached pass.
	err = filepath.WalkDir(filepath.Join(cathRoot, "jsbinding"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		_, err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatalf("read the runtime package's sources: %v", err)
	}
}

// tempModuleCmd is a go command set up to run in a module writeTempModule made.
// -mod=mod lets it pull goja's indirect deps into the temp go.mod from the module
// cache; GOPROXY=off keeps it offline (the deps are already cached because
// catherine itself requires goja).
//
// -trimpath is what lets the Go build cache be of use to it. The module is in
// a directory made for the one test, and the go command keys what it compiles
// on the directory unless it is told to leave paths out: without the flag the
// same generated sources were compiled and stored again on every run, about
// half a gigabyte for one run of this package's tests (most of it the corpus
// ratchet's one compile), and never read back (CATH-162). The compiler's
// messages name the files as they did (./bindings.go:12:3).
func tempModuleCmd(goBin, dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod -trimpath", "GOPROXY=off")
	return cmd
}
