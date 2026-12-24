package codegen_test

// CATH-102: web-platform-tests' idlharness.js, run against the bindings
// generated from DOM's IDL. idlharness reads a spec's IDL and checks that
// every interface object, prototype, attribute and operation has the shape
// Web IDL requires. It checks shape only, so the engine behind the bindings is
// a stub (stubEngineSource) whose every method returns a zero value.
//
// What it reports is compared, subtest by subtest, with a checked-in
// baseline: a subtest that passed and now does not is a regression, and one
// that now passes, or is new, or is gone, means the baseline is stale. The
// baseline records, per interface, how many subtests pass and how many do not.
// Driving the count that do not to zero is other tickets' work.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

var updateIdlharnessBaseline = flag.Bool("update-idlharness-baseline", false,
	"rewrite testdata/idlharness_baseline.txt from what idlharness.js reports")

const (
	wptRoot    = "../wpt"
	wptRevPath = "../script/wpt.rev"
	// wptMeasured is what is read of web-platform-tests: the harness and the
	// IDL parser it uses, WPT's own copy of webidl2.js, all under resources.
	// script/setup checks out those and nothing else.
	wptMeasured = "resources"

	idlharnessBaselinePath = "testdata/idlharness_baseline.txt"
)

// idlharnessScripts are the files of web-platform-tests the runner loads, in
// the order it loads them.
var idlharnessScripts = []string{"resources/testharness.js", "resources/webidl2/lib/webidl2.js", "resources/idlharness.js"}

// idlharnessObjects are the objects idlharness checks the instances of, by
// interface: those of WPT's dom/idlharness.window.js that a constructor
// makes, since there is no document to make the others with.
const idlharnessObjects = `{
  EventTarget: ['new EventTarget()'],
  Event: ['new Event("foo")'],
  CustomEvent: ['new CustomEvent("foo")'],
  AbortController: ['new AbortController()'],
  AbortSignal: ['new AbortController().signal'],
  Document: ['new Document()'],
  DocumentFragment: ['new DocumentFragment()'],
  Text: ['new Text("abc")'],
  Comment: ['new Comment("abc")'],
  Range: ['new Range()'],
  XPathEvaluator: ['new XPathEvaluator()'],
}`

// subtestStatus is what testharness.js says of a subtest, by its number.
var subtestStatus = []string{"PASS", "FAIL", "TIMEOUT", "NOTRUN", "PRECONDITION_FAILED"}

// subtest is one subtest idlharness ran: its name, and its status, one of
// subtestStatus.
type subtest struct {
	name, status string
}

func TestIdlharness(t *testing.T) {
	for _, need := range []string{filepath.Join(wptRoot, "resources", "idlharness.js"), filepath.Join(corpusIDLDir, "dom.idl")} {
		if _, err := os.Stat(need); err != nil {
			if *updateIdlharnessBaseline {
				t.Fatalf("-update-idlharness-baseline needs %s; run ./script/setup", need)
			}
			t.Skipf("%s not present; run ./script/setup", need)
		}
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found; skipping idlharness run")
	}
	requirePinned(t, wptRoot, wptRevPath, wptMeasured)
	requirePinned(t, corpusRoot, corpusRevPath, corpusMeasured)
	t.Parallel()

	got := runIdlharness(t, goBin)
	raw, readErr := os.ReadFile(idlharnessBaselinePath)
	if *updateIdlharnessBaseline {
		// Say what moved. A subtest that passed and no longer does is
		// written (re-pinning a corpus can do that), but this run fails so
		// that it is seen. The next run passes.
		var regressions []string
		if readErr == nil {
			for _, d := range diffIdlharness(got, string(raw)) {
				t.Log(d)
				if strings.HasPrefix(d, "regression:") {
					regressions = append(regressions, d)
				}
			}
		}
		if err := os.WriteFile(idlharnessBaselinePath, []byte(renderIdlharnessBaseline(got)), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s: %d of %d subtests pass", idlharnessBaselinePath, passing(got), len(got))
		if len(regressions) > 0 {
			t.Errorf("the baseline was written with %d subtest(s) that passed and no longer do, listed above; check that each is intended", len(regressions))
		}
		return
	}
	if readErr != nil {
		t.Fatalf("%v (create the baseline with -update-idlharness-baseline)", readErr)
	}
	for _, d := range diffIdlharness(got, string(raw)) {
		t.Error(d)
	}
}

// TestIdlharnessBaseline_FlipFails: one entry of the baseline flipped, in
// either direction, is a difference, and the one that says a subtest passed
// that does not is the regression.
func TestIdlharnessBaseline_FlipFails(t *testing.T) {
	got := []subtest{
		{"Node interface: attribute nodeType", "PASS"},
		{"Node interface: operation contains(Node)", "FAIL"},
		{"Event interface object length", "PASS"},
		{"idl_test setup", "PASS"},
	}
	baseline := renderIdlharnessBaseline(got)
	if d := diffIdlharness(got, baseline); len(d) > 0 {
		t.Fatalf("the baseline rendered from the results differs from them: %v", d)
	}
	for _, c := range []struct {
		from, to   string
		regression bool
	}{
		{"PASS\tNode interface: attribute nodeType\n", "FAIL\tNode interface: attribute nodeType\n", false},
		{"FAIL\tNode interface: operation contains(Node)\n", "PASS\tNode interface: operation contains(Node)\n", true},
		{"Node\t1\t1\n", "Node\t2\t0\n", false},
	} {
		if !strings.Contains(baseline, c.from) {
			t.Fatalf("the baseline has no line %q:\n%s", c.from, baseline)
		}
		diffs := diffIdlharness(got, strings.Replace(baseline, c.from, c.to, 1))
		if len(diffs) == 0 {
			t.Errorf("baseline with %q in place of %q: no difference", c.to, c.from)
			continue
		}
		regression := slices.ContainsFunc(diffs, func(d string) bool { return strings.HasPrefix(d, "regression:") })
		if regression != c.regression {
			t.Errorf("baseline with %q in place of %q: %v, want a regression: %v", c.to, c.from, diffs, c.regression)
		}
	}
}

// TestIdlharnessGroup: what a subtest is counted under is the interface or
// namespace its name is of.
func TestIdlharnessGroup(t *testing.T) {
	for name, want := range map[string]string{
		"Node interface: attribute nodeType":                              "Node",
		"Node interface object length":                                    "Node",
		"Partial interface Document[2]: member names are unique":          "Document",
		"Partial interface Document: original interface defined":          "Document",
		"Partial interface mixin DocumentOrShadowRoot: member names":      "DocumentOrShadowRoot",
		"Document includes NonElementParentNode: member names are unique": "Document",
		"idl_test setup":                                             "idl_test",
		"Stringification of new Event(\"foo\")":                      "Stringification",
		"EventTarget must be primary interface of new EventTarget()": "EventTarget",
	} {
		if got := idlharnessGroup(name); got != want {
			t.Errorf("idlharnessGroup(%q) = %q, want %q", name, got, want)
		}
	}
}

// runIdlharness generates layer 1 and the bindings from webref's dom.idl
// into a temporary module, with a stub engine, and runs idlharness.js against
// them under goja there. It returns what idlharness reports, in the order it
// ran the subtests.
func runIdlharness(t *testing.T, goBin string) []subtest {
	t.Helper()
	dir := t.TempDir()
	dom, err := os.ReadFile(filepath.Join(corpusIDLDir, "dom.idl"))
	if err != nil {
		t.Fatal(err)
	}
	defs, err := webidl.Parse(string(dom))
	if err != nil {
		t.Fatalf("parse dom.idl: %v", err)
	}
	// dom.idl alone does not merge cleanly: it names types other specs define
	// (html.idl's Window, EventHandler). The generators take what did merge.
	ir, _ := webidl.Merge(defs)
	opts := codegen.Options{OutputDir: dir, PackageName: "gen"}
	if err := codegen.Generate(ir, opts); err != nil {
		t.Fatalf("Generate (layer 1): %v", err)
	}
	if err := codegen.GenerateBindings(ir, opts); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	layer1, err := os.ReadFile(filepath.Join(dir, "generated.go"))
	if err != nil {
		t.Fatal(err)
	}
	stub, err := stubEngineSource(layer1)
	if err != nil {
		t.Fatalf("stub engine: %v", err)
	}
	writeTempModule(t, dir)

	files := map[string][]byte{"zz_stub_test.go": stub, "zz_idlharness_test.go": []byte(idlharnessRunnerSrc), "dom.idl": dom}
	html, err := os.ReadFile(filepath.Join(corpusIDLDir, "html.idl"))
	if err != nil {
		t.Fatal(err)
	}
	files["html.idl"] = html
	for i, script := range idlharnessScripts {
		src, err := os.ReadFile(filepath.Join(wptRoot, filepath.FromSlash(script)))
		if err != nil {
			t.Fatal(err)
		}
		files[fmt.Sprintf("script%d.js", i)] = src
	}
	files["driver.js"] = []byte(idlharnessDriver)
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, runErr := tempModuleCmd(goBin, dir, "test", "-run", "TestE2E", "-v", "-count=1", ".").CombinedOutput()
	if runErr != nil || !strings.Contains(string(out), "--- PASS: TestE2E (") {
		t.Fatalf("idlharness run did not complete (exit: %v):\n%s", runErr, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "results.json"))
	if err != nil {
		t.Fatalf("idlharness wrote no results: %v\n%s", err, out)
	}
	var report struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Tests   []struct {
			Name    string `json:"name"`
			Status  int    `json:"status"`
			Message string `json:"message"`
		} `json:"tests"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("results.json: %v", err)
	}
	// The harness's own status: 0 is OK. An error there (a script that threw
	// outside any subtest) means the subtests are not all there.
	if report.Status != 0 {
		t.Fatalf("testharness.js status %d: %s", report.Status, report.Message)
	}
	got := make([]subtest, len(report.Tests))
	for i, r := range report.Tests {
		if r.Status < 0 || r.Status >= len(subtestStatus) {
			t.Fatalf("subtest %q has status %d, which testharness.js does not define", r.Name, r.Status)
		}
		got[i] = subtest{r.Name, subtestStatus[r.Status]}
		if testing.Verbose() && r.Status != 0 {
			t.Logf("%s %s: %s", subtestStatus[r.Status], r.Name, r.Message)
		}
	}
	return got
}

// passing is how many of tests pass.
func passing(tests []subtest) int {
	n := 0
	for _, s := range tests {
		if s.status == "PASS" {
			n++
		}
	}
	return n
}

// idlharnessGroupRE takes apart the names idlharness gives its subtests that
// are of an interface, a mixin or a namespace without starting with its name.
var idlharnessGroupRE = regexp.MustCompile(`^Partial (?:interface mixin|interface|namespace|dictionary) (\S+?)(?:\[\d+\])?:`)

// idlharnessGroup is what the subtest called name is counted under: the
// interface, mixin or namespace it is of, which its name starts with, or is
// named after "Partial interface" (idlharness numbers a second partial of
// one, "Document[2]"); otherwise the first word of its name.
func idlharnessGroup(name string) string {
	if m := idlharnessGroupRE.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	first, _, _ := strings.Cut(name, " ")
	return strings.TrimSuffix(first, ":")
}

// renderIdlharnessBaseline is the baseline for tests: per group
// (idlharnessGroup), in order of name, a line of how many of its subtests pass
// and how many do not, then a line for each of them, of its status and name,
// in the order they ran.
func renderIdlharnessBaseline(tests []subtest) string {
	groups := map[string][]subtest{}
	for _, s := range tests {
		g := idlharnessGroup(s.name)
		groups[g] = append(groups[g], s)
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("# What WPT's idlharness.js reports of the bindings generated from webref's\n")
	b.WriteString("# dom.idl, with a stub engine (codegen/idlharness_test.go). Written by\n")
	b.WriteString("#   go test ./codegen -run TestIdlharness -update-idlharness-baseline\n")
	b.WriteString(fmt.Sprintf("# %d of %d subtests pass.\n", passing(tests), len(tests)))
	b.WriteString("#\n# A group line is: group, subtests that pass, subtests that do not.\n")
	b.WriteString("# A subtest line is: status, name.\n")
	for _, g := range names {
		ss := groups[g]
		pass := passing(ss)
		fmt.Fprintf(&b, "\n%s\t%d\t%d\n", g, pass, len(ss)-pass)
		for _, s := range ss {
			fmt.Fprintf(&b, "%s\t%s\n", s.status, s.name)
		}
	}
	return b.String()
}

// diffIdlharness is how what idlharness reported, got, differs from the
// baseline: each difference, one that starts "regression:" for a subtest the
// baseline says passed that now does not, and one that starts "stale:"
// otherwise, for which the baseline is to be written again.
func diffIdlharness(got []subtest, baseline string) []string {
	const stale = "stale: %s (rerun with -update-idlharness-baseline)"
	var diffs []string
	want := map[string]string{}
	var wantOrder []string
	groupLines := map[string]string{}
	for _, line := range strings.Split(baseline, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		head, rest, ok := strings.Cut(line, "\t")
		if !ok {
			diffs = append(diffs, fmt.Sprintf(stale, "the baseline has a line that is no entry: "+line))
			continue
		}
		if slices.Contains(subtestStatus, head) {
			if _, dup := want[rest]; dup {
				diffs = append(diffs, fmt.Sprintf(stale, "the baseline has subtest "+rest+" twice"))
			}
			want[rest] = head
			wantOrder = append(wantOrder, rest)
			continue
		}
		groupLines[head] = line
	}

	have := map[string]string{}
	for _, s := range got {
		have[s.name] = s.status
		was, ok := want[s.name]
		switch {
		case !ok:
			diffs = append(diffs, fmt.Sprintf(stale, fmt.Sprintf("subtest %q is new, and is %s", s.name, s.status)))
		case was == s.status:
		case was == "PASS":
			diffs = append(diffs, fmt.Sprintf("regression: subtest %q passed and is now %s", s.name, s.status))
		default:
			diffs = append(diffs, fmt.Sprintf(stale, fmt.Sprintf("subtest %q was %s and is now %s", s.name, was, s.status)))
		}
	}
	for _, name := range wantOrder {
		if _, ok := have[name]; !ok {
			diffs = append(diffs, fmt.Sprintf(stale, fmt.Sprintf("subtest %q is in the baseline and was not run", name)))
		}
	}
	// The counts too: the baseline is what renderIdlharnessBaseline makes of
	// the results it lists.
	rendered := renderIdlharnessBaseline(got)
	for _, line := range strings.Split(rendered, "\n") {
		head, rest, ok := strings.Cut(line, "\t")
		if !ok || strings.HasPrefix(line, "#") || slices.Contains(subtestStatus, head) {
			continue
		}
		if groupLines[head] != line {
			diffs = append(diffs, fmt.Sprintf(stale, fmt.Sprintf("group %s is %q, and the baseline has %q", head, strings.ReplaceAll(rest, "\t", " pass, ")+" do not", groupLines[head])))
		}
		delete(groupLines, head)
	}
	for _, line := range groupLines {
		diffs = append(diffs, fmt.Sprintf(stale, "the baseline has a group no subtest is of: "+line))
	}
	return diffs
}

// stubEngineSource is a stub engine for the layer-1 package whose source is
// layer1: for each Go interface it declares, a type stubX that implements it,
// every method of which returns zero values, and stubEnv, an Env that
// constructs one of those for any interface, and has no root. A stub says
// which interface it is (ScriptWrappable).
func stubEngineSource(layer1 []byte) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "generated.go", layer1, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	ifaces := map[string]*ast.InterfaceType{}
	var order []string
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts := spec.(*ast.TypeSpec)
			if it, ok := ts.Type.(*ast.InterfaceType); ok && ts.TypeParams == nil {
				ifaces[ts.Name.Name] = it
				order = append(order, ts.Name.Name)
			}
		}
	}
	src := func(n ast.Node) string {
		var b bytes.Buffer
		_ = printer.Fprint(&b, fset, n)
		return b.String()
	}
	// methods is the method set of the interface called name: its own and
	// those of the interfaces it embeds, each once.
	var methods func(name string, seen map[string]bool) ([]*ast.Field, error)
	methods = func(name string, seen map[string]bool) ([]*ast.Field, error) {
		it, ok := ifaces[name]
		if !ok {
			return nil, fmt.Errorf("%s is no interface of the package", name)
		}
		var all []*ast.Field
		for _, m := range it.Methods.List {
			if len(m.Names) == 0 {
				embedded, ok := m.Type.(*ast.Ident)
				if !ok {
					return nil, fmt.Errorf("interface %s embeds %s, which is no interface of the package", name, src(m.Type))
				}
				if _, ok := ifaces[embedded.Name]; !ok {
					return nil, fmt.Errorf("interface %s embeds %s, which is no interface of the package", name, embedded.Name)
				}
				more, err := methods(embedded.Name, seen)
				if err != nil {
					return nil, err
				}
				all = append(all, more...)
				continue
			}
			if !seen[m.Names[0].Name] {
				seen[m.Names[0].Name] = true
				all = append(all, m)
			}
		}
		return all, nil
	}

	var body strings.Builder
	var construct strings.Builder
	for _, name := range order {
		ms, err := methods(name, map[string]bool{})
		if err != nil {
			return nil, err
		}
		stub := "stub" + name
		// A field, so that two stubs are two objects: pointers to a type of
		// size zero may be equal.
		fmt.Fprintf(&body, "\ntype %s struct{ _ byte }\n\n", stub)
		if !slices.ContainsFunc(ms, func(m *ast.Field) bool { return m.Names[0].Name == "InterfaceName" }) {
			fmt.Fprintf(&body, "func (*%s) InterfaceName() string { return %q }\n", stub, name)
		}
		for _, m := range ms {
			ft := m.Type.(*ast.FuncType)
			var params, results []string
			for _, p := range ft.Params.List {
				for range max(1, len(p.Names)) {
					params = append(params, "_ "+src(p.Type))
				}
			}
			if ft.Results != nil {
				for _, r := range ft.Results.List {
					for range max(1, len(r.Names)) {
						results = append(results, fmt.Sprintf("r%d %s", len(results), src(r.Type)))
					}
				}
			}
			fmt.Fprintf(&body, "func (*%s) %s(%s) (%s) { return }\n", stub, m.Names[0].Name, strings.Join(params, ", "), strings.Join(results, ", "))
		}
		fmt.Fprintf(&construct, "\tcase %q:\n\t\treturn &%s{}\n", name, stub)
	}

	var out strings.Builder
	out.WriteString("// Code generated by codegen/idlharness_test.go (stubEngineSource). DO NOT EDIT.\n\npackage gen\n")
	// The imports of layer 1 that the stubs' signatures use.
	var imports []string
	for _, imp := range f.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		local := filepath.Base(path)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if strings.Contains(body.String(), local+".") {
			imports = append(imports, src(imp))
		}
	}
	if len(imports) > 0 {
		fmt.Fprintf(&out, "\nimport (\n\t%s\n)\n", strings.Join(imports, "\n\t"))
	}
	out.WriteString(body.String())
	out.WriteString("\n// stubEnv constructs a stub of the interface it is asked for, and has no root.\ntype stubEnv struct{}\n\n")
	out.WriteString("func (stubEnv) Root() any { return nil }\n\n")
	fmt.Fprintf(&out, "func (stubEnv) Construct(name string, _ []any) any {\n\tswitch name {\n%s\t}\n\treturn nil\n}\n", construct.String())
	return []byte(out.String()), nil
}

// idlharnessRunnerSrc runs idlharness.js under goja, against the bindings
// Register makes with the stub engine, and writes what it reports to
// results.json. It loads the scripts runIdlharness writes beside it, in
// order, then driver.js.
const idlharnessRunnerSrc = `package gen

import (
	"fmt"
	"os"
	"testing"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

func TestE2E(t *testing.T) {
	vm := goja.New()
	// webidl2.js ends in a sourceMappingURL comment, which goja would follow.
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	Register(vm, stubEnv{})
	read := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	vm.Set("__domIDL", read("dom.idl"))
	vm.Set("__htmlIDL", read("html.idl"))
	reported := false
	vm.Set("__report", func(results string) {
		if err := os.WriteFile("results.json", []byte(results), 0o644); err != nil {
			t.Fatal(err)
		}
		reported = true
	})
	// testharness.js ends "})(self)", and picks the environment it runs in by
	// what self is.
	if _, err := vm.RunString("var self = globalThis;"); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		name := fmt.Sprintf("script%d.js", i)
		if _, err := os.Stat(name); err != nil {
			break
		}
		if _, err := vm.RunScript(name, read(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := vm.RunScript("driver.js", read("driver.js")); err != nil {
		t.Fatalf("driver.js: %v", err)
	}
	if !reported {
		t.Fatal("testharness.js did not complete")
	}
}
`

// idlharnessDriver is the script that has idlharness check DOM's IDL, with
// HTML's as what it depends on, and reports every subtest.
var idlharnessDriver = `'use strict';
// idlharness asks of the global whether it is a Window. The bindings have no
// Window: HTML defines it.
if (!('Window' in self)) {
  Object.defineProperty(self, 'Window', {value: function Window() {}, writable: true, configurable: true});
}
setup({explicit_done: true});
add_completion_callback(function (tests, status) {
  __report(JSON.stringify({
    status: status.status,
    message: String(status.message || ''),
    tests: tests.map(function (t) { return {name: t.name, status: t.status, message: String(t.message || '')}; }),
  }));
});
var idl_array = new IdlArray();
idl_array.add_idls(__domIDL);
idl_array.add_dependency_idls(__htmlIDL);
idl_array.add_objects(` + idlharnessObjects + `);
idl_array.test();
done();
`
