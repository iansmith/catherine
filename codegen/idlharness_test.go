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
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// runIdlharness generates layer 1 and the bindings from webref's dom.idl
// into a temporary module, with a stub engine, and runs idlharness.js against
// them under goja there. It returns what idlharness reports, in the order it
// ran the subtests.
func runIdlharness(t *testing.T, goBin string) []subtest {
	t.Helper()
	t.Fatal("runIdlharness: not implemented")
	return nil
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

// idlharnessGroup is what the subtest called name is counted under.
func idlharnessGroup(name string) string { return "" }

// renderIdlharnessBaseline is the baseline for tests.
func renderIdlharnessBaseline(tests []subtest) string { return "" }

// diffIdlharness is how what idlharness reported, got, differs from the
// baseline.
func diffIdlharness(got []subtest, baseline string) []string { return nil }
