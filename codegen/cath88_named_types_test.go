package codegen_test

// CATH-88: a type name the IR defines maps to the Go type generated for it,
// not to any.

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
)

// cath88IDL uses one name of each kind in type position: an interface, an
// enum, a dictionary, a typedef and a callback function.
const cath88IDL = `
[Exposed=Window] interface Element {};
enum Mode { "open", "closed" };
dictionary Init { Element? root; Mode mode; sequence<Element> more; };
typedef unsigned long GLenum;
callback Handler = undefined (Element target);
[Exposed=Window] interface Document {
  const GLenum DEPTH = 0x100;
  readonly attribute Element? documentElement;
  attribute Mode mode;
  undefined configure(Init init, Mode mode, Handler? onDone);
  sequence<Element> all(optional Element? from);
  GLenum? depth();
};
`

func TestCATH88_NamedTypesInLayer1(t *testing.T) {
	f, diag := codegen.BuildGenerated(mustIR(t, cath88IDL), codegen.Options{PackageName: "gen"})
	for _, e := range diag.Entries() {
		t.Errorf("unexpected diagnostic: %s: %s", e.Severity, e.Message)
	}
	src, err := f.Render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"DocumentElementAttr() Element\n",
		"ModeAttr() Mode\n",
		"SetModeAttr(V Mode)\n",
		"Configure(Init Init, Mode Mode, OnDone Handler)\n",
		"All(From Element) []Element\n",
		"Depth() *GLenum\n",
		"DocumentDEPTH GLenum = 0x100\n",
		"type Handler func(Element)\n",
		// An optional field is a pointer only when its type has no nil of its own.
		"Root Element `json:\"root,omitempty\"`\n",
		"Mode *Mode `json:\"mode,omitempty\"`\n",
		"More []Element `json:\"more,omitempty\"`\n",
	} {
		if !strings.Contains(squeezeSpaces(string(src)), want) {
			t.Errorf("layer-1 output lacks %q:\n%s", want, src)
		}
	}
}

// squeezeSpaces collapses each run of spaces to one, so an assertion does not
// depend on how gofmt aligned a column.
func squeezeSpaces(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

func TestCATH88_NamedTypesCompile(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping compile")
	}
	dir := t.TempDir()
	ir := mustIR(t, cath88IDL)
	opts := codegen.Options{OutputDir: dir, PackageName: "gen"}
	if err := codegen.Generate(ir, opts); err != nil {
		t.Fatalf("Generate (layer-1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, opts); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	if strings.Contains(readDir(t, dir), "DocumentDEPTH any") {
		t.Errorf("the constant is still typed any")
	}
	writeTempModule(t, dir)
	if out, err := tempModuleCmd(goBin, dir, "build", "./...").CombinedOutput(); err != nil {
		t.Fatalf("generated output does not compile:\n%s", out)
	}
}

// cath88UndefinedIDL uses nine names nothing defines, one in each position a
// type can appear.
const cath88UndefinedIDL = `
[Exposed=Window] interface Thing {
  constructor(Nowhere1 c);
  attribute Nowhere2 attr;
  Nowhere3 op(Nowhere4 arg);
  const Nowhere10 K = 1;
};
dictionary Opts { Nowhere5 field; };
typedef sequence<Nowhere6> Alias;
callback Cb = Nowhere7 (Nowhere8 arg);
[Exposed=Window] namespace Tools { undefined run((DOMString or Nowhere9) arg); };
`

// An undefined name is reported wherever it is used, by name, against the
// definition that uses it.
func TestCATH88_UndefinedNamesReportedEverywhere(t *testing.T) {
	_, diag := codegen.BuildGenerated(mustIR(t, cath88UndefinedIDL), codegen.Options{PackageName: "gen"})
	var warnings []string
	for _, e := range diag.Entries() {
		if e.Severity == "warning" {
			warnings = append(warnings, e.Message)
		}
	}
	for name, owner := range map[string]string{
		"Nowhere1": "Thing", "Nowhere2": "Thing", "Nowhere3": "Thing", "Nowhere4": "Thing", "Nowhere10": "Thing",
		"Nowhere5": "Opts", "Nowhere6": "Alias", "Nowhere7": "Cb", "Nowhere8": "Cb", "Nowhere9": "Tools",
	} {
		found := false
		for _, w := range warnings {
			if strings.Contains(w, `type "`+name+`" is not defined`) && strings.Contains(w, `"`+owner+`"`) {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning that %s (used by %s) is not defined; warnings:\n%s", name, owner, strings.Join(warnings, "\n"))
		}
	}
}

// A defined name raises no warning, whatever kind it is.
func TestCATH88_DefinedNamesRaiseNoWarning(t *testing.T) {
	_, diag := codegen.BuildBindings(mustIR(t, cath88IDL), codegen.Options{PackageName: "gen"})
	for _, e := range diag.Entries() {
		t.Errorf("unexpected binding diagnostic: %s: %s", e.Severity, e.Message)
	}
}
