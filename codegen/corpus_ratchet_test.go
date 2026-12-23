package codegen_test

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

// The corpus ratchet measures how far the generators are from handling real
// specs. It runs every stage of the pipeline over the whole webref corpus and
// counts what goes wrong at each one, grouped into categories. Those counts are
// compared with a checked-in baseline:
//
//   - a count above the baseline is a regression;
//   - a count below it means the baseline is stale and has to be lowered.
//
// So the numbers can only go down, and each fix shows up as a diff to the
// baseline file.

var updateCorpusBaseline = flag.Bool("update-corpus-baseline", false,
	"rewrite testdata/corpus_baseline.txt from the current measurement")

const (
	corpusRoot         = "../webref"
	corpusIDLDir       = corpusRoot + "/ed/idl"
	corpusRevPath      = "../script/webref.rev"
	corpusBaselinePath = "testdata/corpus_baseline.txt"

	// stageCompile is the one stage that -short leaves out.
	stageCompile = "compile"
)

// corpusCounts maps "stage<TAB>category" to the number of occurrences.
type corpusCounts map[string]int

func (c corpusCounts) add(stage, category string) { c[stage+"\t"+category]++ }

func TestCorpusRatchet(t *testing.T) {
	if _, err := os.Stat(corpusIDLDir); err != nil {
		t.Skip("webref corpus not present; run ./script/setup")
	}
	requirePinnedCorpus(t)

	got, compiled := measureCorpus(t)

	if *updateCorpusBaseline {
		if !compiled {
			t.Fatal("-update-corpus-baseline needs the compile stage: run without -short, with the go tool available")
		}
		if err := os.WriteFile(corpusBaselinePath, formatCorpusCounts(got), 0o644); err != nil {
			t.Fatalf("write baseline: %v", err)
		}
		t.Logf("wrote %s (%d categories)", corpusBaselinePath, len(got))
		return
	}

	want := readCorpusBaseline(t)
	for _, d := range diffCorpusCounts(got, want, compiled) {
		t.Error(d)
	}
}

// requirePinnedCorpus fails when the cloned corpus is not at the revision the
// baseline was measured against. A count that moved because the specs moved
// says nothing about the generators.
func requirePinnedCorpus(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile(corpusRevPath)
	if err != nil {
		t.Fatalf("read the pinned corpus revision: %v", err)
	}
	want := strings.TrimSpace(string(raw))
	out, err := exec.Command("git", "-C", corpusRoot, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read the corpus revision: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("webref is at %s but %s pins %s; run ./script/setup", got, corpusRevPath, want)
	}
}

// measureCorpus runs the pipeline over the corpus. compiled reports whether the
// compile stage ran.
func measureCorpus(t *testing.T) (counts corpusCounts, compiled bool) {
	t.Helper()
	counts = corpusCounts{}

	paths, err := filepath.Glob(filepath.Join(corpusIDLDir, "*.idl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no IDL files under %s (err=%v)", corpusIDLDir, err)
	}
	sort.Strings(paths)

	// Stage 1: parse. A file that does not parse is counted and left out; the
	// parser's own corpus test says which files those are and why.
	var files [][]webidl.Definition
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		defs, err := webidl.Parse(string(src))
		if err != nil {
			counts.add("parse", "file does not parse")
			continue
		}
		files = append(files, defs)
	}

	// Stage 2: merge.
	ir, mergeErrs := webidl.MergeFiles(files)
	for _, e := range mergeErrs {
		counts.add("merge", normalizeDiagnostic(e.Error()))
	}

	// Stages 3 and 4: the two generators. Their files are built even when the
	// diagnostics hold errors, which the public entry points refuse to do.
	opts := codegen.Options{PackageName: "gen"}
	layer1, layer1Diag := codegen.BuildGenerated(ir, opts)
	countDiagnostics(counts, "layer1", layer1Diag)
	bindings, bindingsDiag := codegen.BuildBindings(ir, opts)
	countDiagnostics(counts, "bindings", bindingsDiag)

	// Stage 5: compile what was generated.
	if testing.Short() {
		return counts, false
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return counts, false
	}
	dir := t.TempDir()
	rendered := true
	for name, f := range map[string]*codegen.File{"generated.go": layer1, "bindings.go": bindings} {
		src, err := f.Render()
		if err != nil {
			counts.add(stageCompile, "render failed: "+normalizeDiagnostic(err.Error()))
			rendered = false
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if !rendered {
		return counts, true
	}
	writeTempModule(t, dir)
	// -e reports every error; without it the compiler stops after ten.
	cmd := exec.Command(goBin, "build", "-gcflags=-e", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		n := 0
		for _, line := range strings.Split(string(out), "\n") {
			if m := compileErrorLine.FindStringSubmatch(line); m != nil {
				counts.add(stageCompile, normalizeCompileError(m[1]))
				n++
			}
		}
		if n == 0 {
			t.Fatalf("go build failed with output this test cannot read:\n%s", out)
		}
	}
	return counts, true
}

func countDiagnostics(counts corpusCounts, stage string, diag *codegen.Diagnostics) {
	for _, d := range diag.Entries() {
		counts.add(stage+"-"+d.Severity, normalizeDiagnostic(d.Message))
	}
}

var (
	quoted         = regexp.MustCompile(`"[^"]*"`)
	sanitizeTarget = regexp.MustCompile(`sanitize to \w+`)
	number         = regexp.MustCompile(`\d+`)

	// compileErrorLine matches "./file.go:12:3: message".
	compileErrorLine = regexp.MustCompile(`^\./[\w.]+\.go:\d+:\d+: (.*)$`)
	// goToken matches an identifier or type expression: any pointer, slice or
	// map prefix, then a name with any dotted path.
	goToken = regexp.MustCompile(`(?:[*\[\]]|map\[[^\]]*\])*[A-Za-z_][\w.]*`)
)

// normalizeDiagnostic turns one generator or merge message into its category by
// removing what is specific to the definition it is about.
func normalizeDiagnostic(msg string) string {
	msg = quoted.ReplaceAllString(msg, `"_"`)
	msg = sanitizeTarget.ReplaceAllString(msg, "sanitize to _")
	return number.ReplaceAllString(msg, "N")
}

// normalizeCompileError does the same for a compiler message. Plain lower-case
// words are the compiler's own wording and are kept; anything that looks like a
// name from the generated code (it has an upper-case letter, a digit, a dot, an
// underscore, or a pointer or slice prefix) becomes X, and a bare number N.
func normalizeCompileError(msg string) string {
	msg = quoted.ReplaceAllString(msg, `"_"`)
	msg = goToken.ReplaceAllStringFunc(msg, func(tok string) string {
		for _, r := range tok {
			if r < 'a' || r > 'z' {
				return "X"
			}
		}
		return tok
	})
	return number.ReplaceAllString(msg, "N")
}

// formatCorpusCounts renders counts as the baseline file: one
// "count<TAB>stage<TAB>category" line per category, sorted.
func formatCorpusCounts(c corpusCounts) []byte {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString("# Corpus ratchet baseline. Written by:\n")
	sb.WriteString("#   go test ./codegen/ -run TestCorpusRatchet -update-corpus-baseline\n")
	sb.WriteString("# Columns: count, stage, category. Counts may only go down.\n")
	for _, k := range keys {
		fmt.Fprintf(&sb, "%d\t%s\n", c[k], k)
	}
	return []byte(sb.String())
}

func readCorpusBaseline(t *testing.T) corpusCounts {
	t.Helper()
	f, err := os.Open(corpusBaselinePath)
	if err != nil {
		t.Fatalf("read baseline: %v (create it with -update-corpus-baseline)", err)
	}
	defer f.Close()
	want := corpusCounts{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		count, key, ok := strings.Cut(line, "\t")
		n, err := strconv.Atoi(count)
		if !ok || err != nil || !strings.Contains(key, "\t") {
			t.Fatalf("malformed baseline line %q", line)
		}
		want[key] = n
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	return want
}

// diffCorpusCounts reports every category whose count differs from the
// baseline. When the compile stage did not run, its categories are left out of
// the comparison on both sides.
func diffCorpusCounts(got, want corpusCounts, compiled bool) []string {
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	var out []string
	for _, k := range sorted {
		if !compiled && strings.HasPrefix(k, stageCompile+"\t") {
			continue
		}
		g, w := got[k], want[k]
		label := strings.Replace(k, "\t", ": ", 1)
		switch {
		case g > w:
			out = append(out, fmt.Sprintf("regression: %d, baseline %d: %s", g, w, label))
		case g < w:
			out = append(out, fmt.Sprintf("improved: %d, baseline %d: %s (the baseline is stale; rerun with -update-corpus-baseline)", g, w, label))
		}
	}
	return out
}

// TestCorpusRatchet_Diff pins the comparison itself, so the ratchet cannot
// quietly stop ratcheting.
func TestCorpusRatchet_Diff(t *testing.T) {
	want := corpusCounts{"merge\ta": 2, "compile\tb": 5, "layer1-error\tgone": 1}
	got := corpusCounts{"merge\ta": 3, "compile\tb": 4, "bindings-error\tnew": 1}

	diffs := diffCorpusCounts(got, want, true)
	for _, sub := range []string{
		"regression: 3, baseline 2: merge: a",
		"improved: 4, baseline 5: compile: b",
		"improved: 0, baseline 1: layer1-error: gone",
		"regression: 1, baseline 0: bindings-error: new",
	} {
		if !containsLine(diffs, sub) {
			t.Errorf("diff with the compile stage is missing %q in:\n%s", sub, strings.Join(diffs, "\n"))
		}
	}
	if len(diffs) != 4 {
		t.Errorf("want 4 differences, got %d:\n%s", len(diffs), strings.Join(diffs, "\n"))
	}

	// Without the compile stage its categories are not compared at all.
	for _, d := range diffCorpusCounts(got, want, false) {
		if strings.Contains(d, "compile: ") {
			t.Errorf("compile category compared although the stage did not run: %s", d)
		}
	}
	if n := len(diffCorpusCounts(want, want, true)); n != 0 {
		t.Errorf("identical counts produced %d differences", n)
	}
}

func containsLine(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// TestCorpusRatchet_Normalize pins the two category functions on the message
// shapes the corpus actually produces.
func TestCorpusRatchet_Normalize(t *testing.T) {
	for in, want := range map[string]string{
		`interface "Animation": attribute getter "startTime" dropped — collision (first wins)`:              `interface "_": attribute getter "_" dropped — collision (first wins)`,
		`interface "MediaStream": 2 constructor overload(s) dropped (first wins)`:                           `interface "_": N constructor overload(s) dropped (first wins)`,
		`dict "EffectTiming": field "delay" dropped — collides with a prior field (both sanitize to Delay)`: `dict "_": field "_" dropped — collides with a prior field (both sanitize to _)`,
	} {
		if got := normalizeDiagnostic(in); got != want {
			t.Errorf("normalizeDiagnostic(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`invalid constant type any`: `invalid constant type any`,
		`duplicate method IdAttr`:   `duplicate method X`,
		`cannot use b.ctx.Unwrap(val) (value of interface type any) as *string value in argument to b.impl.SetCrossOriginAttr: need type assertion`: `cannot use X(val) (value of interface type any) as X value in argument to X: need type assertion`,
		`cannot use b.ctx.Unwrap(val) (value of interface type any) as map[string]any value in argument to b.impl.SetX: need type assertion`:        `cannot use X(val) (value of interface type any) as X value in argument to X: need type assertion`,
		`cannot use b.ctx.Unwrap(call.Argument(2)) (value of interface type any) as []any value in argument to b.impl.Take: need type assertion`:    `cannot use X(X(N)) (value of interface type any) as X value in argument to X: need type assertion`,
	} {
		if got := normalizeCompileError(in); got != want {
			t.Errorf("normalizeCompileError(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}
