package codegen_test

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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
	corpusRoot = "../webref"
	// corpusIDLSubdir is where the IDL files sit inside the corpus.
	corpusIDLSubdir = "ed/idl"
	corpusIDLDir    = corpusRoot + "/" + corpusIDLSubdir
	corpusRevPath   = "../script/webref.rev"
	// corpusMeasured is the files of the corpus that are measured, as a git
	// pathspec: what its revision has to describe.
	corpusMeasured     = corpusIDLSubdir + "/*.idl"
	corpusBaselinePath = "testdata/corpus_baseline.txt"

	// stageCompile is the one stage that -short leaves out.
	stageCompile = "compile"
)

// corpusCounts maps "stage<TAB>category" to the number of occurrences.
type corpusCounts map[string]int

func (c corpusCounts) add(stage, category string) { c[stage+"\t"+category]++ }

func TestCorpusRatchet(t *testing.T) {
	if _, err := os.Stat(corpusIDLDir); err != nil {
		if *updateCorpusBaseline {
			t.Fatalf("-update-corpus-baseline needs the webref corpus at %s; run ./script/setup", corpusRoot)
		}
		t.Skip("webref corpus not present; run ./script/setup")
	}
	requirePinned(t, corpusRoot, corpusRevPath, corpusMeasured)
	t.Parallel()

	// The compile stage needs the go tool, and -short leaves it out.
	goBin, lookErr := exec.LookPath("go")
	compiled := !testing.Short() && lookErr == nil

	got := measureCorpus(t)
	if compiled {
		compileGenerated(t, goBin, got)
	}

	if *updateCorpusBaseline {
		if !compiled {
			t.Fatal("-update-corpus-baseline needs the compile stage: run without -short, with the go tool available")
		}
		// Say what moved, in both directions.
		moved, err := rewriteCorpusBaseline(corpusBaselinePath, got.counts)
		if err != nil {
			t.Fatal(err)
		}
		raised := 0
		for _, d := range moved {
			t.Log(d)
			if d.regression() {
				raised++
			}
		}
		t.Logf("wrote %s (%d categories)", corpusBaselinePath, len(got.counts))
		// A raised count is written (re-pinning the corpus can raise one), but
		// this run fails so that it is seen. The next run passes.
		if raised > 0 {
			t.Errorf("the baseline was written with %d count(s) raised, listed above; check that each is intended", raised)
		}
		return
	}

	want, goVersion, err := parseCorpusBaseline(corpusBaselinePath)
	if err != nil {
		t.Fatalf("%v (create the baseline with -update-corpus-baseline)", err)
	}
	diffs := diffCorpusCounts(got.counts, want, compiled)
	for _, d := range diffs {
		if d.regression() {
			t.Error(d)
		} else {
			t.Errorf("%s (the baseline is stale; rerun with -update-corpus-baseline)", d)
		}
	}
	// Compile categories are the compiler's own wording, which a new toolchain
	// may change. Say so when that could be the cause.
	if len(diffs) > 0 && compiled && goVersion != runtime.Version() {
		t.Logf("note: the baseline was written with %s and this is %s; a difference in a compile category may be the toolchain's wording",
			goVersion, runtime.Version())
	}
	// Not passing in silence: the stage with most of the counts did not run.
	// (A failure recorded above still fails the test.)
	if !testing.Short() && lookErr != nil {
		t.Skip("compile stage not run: the go tool is not on PATH (the other stages were compared)")
	}
}

// corpusMeasurement is what the generator stages produce: the counts so far,
// and the two files for the compile stage.
type corpusMeasurement struct {
	counts   corpusCounts
	layer1   *codegen.File
	bindings *codegen.File
}

// requirePinned fails when the corpus cloned at root is not at the revision
// that revPath pins, which a baseline was measured against: measured is the
// files of it that are read, as a git pathspec (corpusRevision). A count that
// moved because the corpus moved says nothing about the generators.
func requirePinned(t *testing.T, root, revPath, measured string) {
	t.Helper()
	raw, err := os.ReadFile(revPath)
	if err != nil {
		t.Fatalf("read the pinned corpus revision: %v", err)
	}
	want := strings.TrimSpace(string(raw))
	got, err := corpusRevision(root, measured)
	if err != nil {
		t.Fatalf("read the corpus revision: %v", err)
	}
	if got != want {
		t.Fatalf("%s is at %s but %s pins %s; run ./script/setup", filepath.Base(root), got, revPath, want)
	}
}

// corpusRevision reports the commit the clone at root is checked out at, or an
// error when no commit describes the files on disk that measured, a git
// pathspec, names.
//
// root must be a clone itself: asked from a plain directory, git would answer
// for whatever repository encloses it, which here is this project. And the
// files measured must be as that commit has them.
func corpusRevision(root, measured string) (string, error) {
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return "", fmt.Errorf("%s is not a git clone, so its revision cannot be checked; remove it and run ./script/setup", root)
	}
	rev, err := corpusGit(root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD in %s: %w", root, err)
	}
	// Only the files that are measured. Something else beside them, such as
	// a .DS_Store, changes nothing.
	changed, err := corpusGit(root, "status", "--porcelain", "--", measured).Output()
	if err != nil {
		return "", fmt.Errorf("git status in %s: %w", root, err)
	}
	if len(changed) > 0 {
		return "", fmt.Errorf("%s has local changes to %s, so no revision describes it:\n%s", root, measured, changed)
	}
	return strings.TrimSpace(string(rev)), nil
}

// corpusGit is a git command run in the clone at root. Variables that point git
// at a repository are dropped: git sets them for hooks, and with them set it
// would act on that repository instead of the one at root.
func corpusGit(root string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(gitLocationVars, name)
	})
	return cmd
}

// gitLocationVars are the environment variables that tell git which repository
// to act on.
var gitLocationVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY"}

// measureCorpus runs parse, merge and both generators over the corpus.
func measureCorpus(t *testing.T) corpusMeasurement {
	t.Helper()
	counts := corpusCounts{}

	paths, err := filepath.Glob(filepath.Join(corpusIDLDir, "*.idl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no IDL files under %s (err=%v)", corpusIDLDir, err)
	}
	slices.Sort(paths)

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

	// Stage 2: merge. What Merge settled by itself is counted apart from what
	// it could not resolve.
	ir, mergeErrs := webidl.MergeFiles(files)
	for _, e := range mergeErrs {
		stage := "merge"
		if settled := (*webidl.MergeWarning)(nil); errors.As(e, &settled) {
			stage = "merge-warning"
		}
		counts.add(stage, normalizeDiagnostic(e.Error()))
	}

	// Stages 3 and 4: the two generators. Their files are built even when the
	// diagnostics hold errors, which the public entry points refuse to do.
	opts := codegen.Options{PackageName: "gen"}
	layer1, layer1Diag := codegen.BuildGenerated(ir, opts)
	countDiagnostics(counts, "layer1", layer1Diag)
	bindings, bindingsDiag := codegen.BuildBindings(ir, opts)
	countDiagnostics(counts, "bindings", bindingsDiag)

	return corpusMeasurement{counts: counts, layer1: layer1, bindings: bindings}
}

// compileGenerated is stage 5: it renders the two generated files into a
// throwaway module, compiles it, and counts the compiler's errors.
func compileGenerated(t *testing.T, goBin string, m corpusMeasurement) {
	t.Helper()
	dir := t.TempDir()
	for name, f := range map[string]*codegen.File{"generated.go": m.layer1, "bindings.go": m.bindings} {
		// A file that does not render leaves nothing to compile. Counting that
		// as one failure would make every compile category read as fixed.
		src, err := f.Render()
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	writeTempModule(t, dir)
	// -e reports every error; without it the compiler stops after ten.
	out, err := tempModuleCmd(goBin, dir, "build", "-gcflags=-e", "./...").CombinedOutput()
	if err == nil {
		return
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if m2 := compileErrorLine.FindStringSubmatch(line); m2 != nil {
			m.counts.add(stageCompile, normalizeCompileError(m2[1]))
			n++
		}
	}
	if n == 0 {
		t.Fatalf("go build failed with output this test cannot read:\n%s", out)
	}
}

func countDiagnostics(counts corpusCounts, stage string, diag *codegen.Diagnostics) {
	for _, d := range diag.Entries() {
		counts.add(stage+"-"+d.Severity, normalizeDiagnostic(d.Message))
	}
}

var (
	quoted = regexp.MustCompile(`"[^"]*"`)
	// countNumber matches a number standing as a word of its own, with its
	// leading space. One joined to a word by a hyphen ("layer-1") is wording.
	countNumber = regexp.MustCompile(`(^|\s)\d+\b`)
	// bareNumber matches a number that is not part of a word.
	bareNumber = regexp.MustCompile(`\b\d+\b`)

	// compileErrorLine matches "./file.go:12:3: message". The compiler leaves
	// the column off for a position far along a line.
	compileErrorLine = regexp.MustCompile(`^\./[\w.]+\.go:\d+(?::\d+)?: (.*)$`)
	// undefinedName matches the name in "undefined: name".
	undefinedName = regexp.MustCompile(`^undefined: \S+`)
	// builtinSized matches a predeclared type that carries a size, such as
	// float64. It is the compiler's vocabulary, like int and string.
	builtinSized = regexp.MustCompile(`^(?:u?int|float|complex)\d+$`)
	// goToken matches an identifier or type expression: any pointer, slice or
	// map prefix, then a name with any dotted path.
	goToken = regexp.MustCompile(`(?:[*\[\]]|map\[[^\]]*\])*[A-Za-z_][\w.]*`)
)

// normalizeDiagnostic turns one generator or merge message into its category by
// removing what is specific to the definition it is about.
func normalizeDiagnostic(msg string) string {
	msg = quoted.ReplaceAllString(msg, `"_"`)
	return countNumber.ReplaceAllString(msg, "${1}N")
}

// normalizeCompileError does the same for a compiler message. Plain lower-case
// words are the compiler's own wording and are kept, along with predeclared
// types such as float64; anything that looks like a name from the generated
// code (it has an upper-case letter, a digit, a dot, an underscore, or a
// pointer or slice prefix) becomes X, and a bare number N.
//
// A name that is one lower-case word cannot be told from the compiler's
// wording, so it stays and the message keeps a category of its own. The one
// place the compiler's wording says a name follows, "undefined:", is handled.
func normalizeCompileError(msg string) string {
	msg = undefinedName.ReplaceAllString(msg, "undefined: X")
	// Quoted text is set aside while names are replaced, or the placeholder
	// would be taken for a name itself.
	parts := quoted.Split(msg, -1)
	for i, part := range parts {
		part = goToken.ReplaceAllStringFunc(part, func(tok string) string {
			if builtinSized.MatchString(tok) {
				return tok
			}
			for _, r := range tok {
				if r < 'a' || r > 'z' {
					return "X"
				}
			}
			return tok
		})
		parts[i] = bareNumber.ReplaceAllString(part, "N")
	}
	return strings.Join(parts, `"_"`)
}

// goVersionPrefix starts the baseline's header line naming the toolchain that
// produced the compile categories.
const goVersionPrefix = "# go: "

// formatCorpusBaseline renders counts as the baseline file: a header, then one
// "count<TAB>stage<TAB>category" line per category, sorted.
func formatCorpusBaseline(c corpusCounts) []byte {
	var sb strings.Builder
	sb.WriteString("# Corpus ratchet baseline. Written by:\n")
	sb.WriteString("#   go test ./codegen/ -run TestCorpusRatchet -update-corpus-baseline\n")
	sb.WriteString("# Columns: count, stage, category. Counts may only go down.\n")
	sb.WriteString(goVersionPrefix + runtime.Version() + "\n")
	for _, k := range slices.Sorted(maps.Keys(c)) {
		fmt.Fprintf(&sb, "%d\t%s\n", c[k], k)
	}
	return []byte(sb.String())
}

// rewriteCorpusBaseline writes counts to the baseline file at path, and reports
// every category that moved against the file it replaced.
//
// When there was a file and it could not be read as a baseline (a merge
// conflict left in it, say), the new one is still written, and the error says
// that nothing could be compared: a raised count may have gone in.
func rewriteCorpusBaseline(path string, counts corpusCounts) ([]corpusDiff, error) {
	old, _, oldErr := parseCorpusBaseline(path)
	if err := os.WriteFile(path, formatCorpusBaseline(counts), 0o644); err != nil {
		return nil, fmt.Errorf("write baseline: %w", err)
	}
	switch {
	case oldErr == nil:
		return diffCorpusCounts(counts, old, true), nil
	case errors.Is(oldErr, fs.ErrNotExist):
		return nil, nil
	default:
		return nil, fmt.Errorf("%s was rewritten, but the file it replaced could not be read, so nothing shows which counts went up; compare it with the last committed one: %w", path, oldErr)
	}
}

// parseCorpusBaseline reads the baseline file at path: its counts, and the Go
// version its header names.
func parseCorpusBaseline(path string) (want corpusCounts, goVersion string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", fmt.Errorf("read baseline: %w", err)
	}
	defer f.Close()
	want = corpusCounts{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, goVersionPrefix); ok {
			goVersion = v
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		count, key, ok := strings.Cut(line, "\t")
		n, convErr := strconv.Atoi(count)
		if !ok || convErr != nil || !strings.Contains(key, "\t") {
			return nil, "", fmt.Errorf("malformed baseline line %q", line)
		}
		want[key] = n
	}
	if err := sc.Err(); err != nil {
		return nil, "", fmt.Errorf("read baseline: %w", err)
	}
	return want, goVersion, nil
}

// corpusDiff is one category whose count differs from the baseline.
type corpusDiff struct {
	label     string // "stage: category"
	got, want int
}

// regression reports whether the count rose. Otherwise it fell.
func (d corpusDiff) regression() bool { return d.got > d.want }

func (d corpusDiff) String() string {
	kind := "improved"
	if d.regression() {
		kind = "regression"
	}
	return fmt.Sprintf("%s: %d, baseline %d: %s", kind, d.got, d.want, d.label)
}

// diffCorpusCounts reports, in sorted order, every category whose count differs
// from the baseline. When the compile stage did not run, its categories are
// left out of the comparison on both sides.
func diffCorpusCounts(got, want corpusCounts, compiled bool) []corpusDiff {
	all := maps.Clone(got)
	maps.Copy(all, want)

	var out []corpusDiff
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if !compiled && strings.HasPrefix(k, stageCompile+"\t") {
			continue
		}
		if got[k] != want[k] {
			out = append(out, corpusDiff{label: strings.Replace(k, "\t", ": ", 1), got: got[k], want: want[k]})
		}
	}
	return out
}

// TestCorpusRatchet_Diff pins the comparison itself, so the ratchet cannot
// quietly stop ratcheting.
func TestCorpusRatchet_Diff(t *testing.T) {
	want := corpusCounts{"merge\ta": 2, "compile\tb": 5, "layer1-error\tgone": 1}
	got := corpusCounts{"merge\ta": 3, "compile\tb": 4, "bindings-error\tnew": 1}

	withoutCompile := []string{
		"regression: 1, baseline 0: bindings-error: new",
		"improved: 0, baseline 1: layer1-error: gone",
		"regression: 3, baseline 2: merge: a",
	}
	withCompile := slices.Insert(slices.Clone(withoutCompile), 1, "improved: 4, baseline 5: compile: b")

	render := func(diffs []corpusDiff) []string {
		var out []string
		for _, d := range diffs {
			out = append(out, d.String())
		}
		return out
	}
	for _, tc := range []struct {
		compiled bool
		want     []string
	}{{true, withCompile}, {false, withoutCompile}} {
		if diffs := render(diffCorpusCounts(got, want, tc.compiled)); !slices.Equal(diffs, tc.want) {
			t.Errorf("compiled=%v:\n got:\n%s\nwant:\n%s", tc.compiled, strings.Join(diffs, "\n"), strings.Join(tc.want, "\n"))
		}
	}
	if diffs := diffCorpusCounts(want, want, true); len(diffs) != 0 {
		t.Errorf("identical counts produced differences: %v", diffs)
	}
}

// TestCorpusRatchet_Normalize pins the two category functions on the message
// shapes the corpus actually produces.
func TestCorpusRatchet_Normalize(t *testing.T) {
	for in, want := range map[string]string{
		`interface "Animation": attribute getter "startTime" dropped — collision (first wins)`: `interface "_": attribute getter "_" dropped — collision (first wins)`,
		`interface "CaptureController": overloads of "constructor" called with 0 or more argument(s): Web IDL does not tell "constructor 0" from "constructor 1" — a value both take reaches whichever the algorithm comes to first`: `interface "_": overloads of "_" called with N or more argument(s): Web IDL does not tell "_" from "_" — a value both take reaches whichever the algorithm comes to first`,
		`dict "EffectTiming": field "delay" dropped — collides with a prior field (both sanitize to "Delay")`:                                                                                                                        `dict "_": field "_" dropped — collides with a prior field (both sanitize to "_")`,
	} {
		if got := normalizeDiagnostic(in); got != want {
			t.Errorf("normalizeDiagnostic(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	// A number that is part of the wording, not a count, stays.
	for in, want := range map[string]string{
		`interface "A": named getter deferred (see CATH-71)`:        `interface "_": named getter deferred (see CATH-71)`,
		`interface "A": keeping the layer-1 accessor for "b"`:       `interface "_": keeping the layer-1 accessor for "_"`,
		`interface "A": maplike requires 2 type arguments, got 3`:   `interface "_": maplike requires N type arguments, got N`,
		`overloads of "f" at 2 argument(s) dropped, dropping 1 (x)`: `overloads of "_" at N argument(s) dropped, dropping N (x)`,
	} {
		if got := normalizeDiagnostic(in); got != want {
			t.Errorf("normalizeDiagnostic(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`invalid constant type any`: `invalid constant type any`,
		`duplicate method IdAttr`:   `duplicate method X`,
		`cannot use ctx.Unwrap(val) (value of interface type any) as *string value in argument to impl.SetCrossOriginAttr: need type assertion`: `cannot use X(val) (value of interface type any) as X value in argument to X: need type assertion`,
		`cannot use ctx.Unwrap(val) (value of interface type any) as map[string]any value in argument to impl.SetX: need type assertion`:        `cannot use X(val) (value of interface type any) as X value in argument to X: need type assertion`,
		`cannot use ctx.Unwrap(call.Argument(2)) (value of interface type any) as []any value in argument to impl.Take: need type assertion`:    `cannot use X(X(N)) (value of interface type any) as X value in argument to X: need type assertion`,
		// Quoted text is a name; it must not be taken for an identifier afterwards.
		`"fmt" imported and not used`: `"_" imported and not used`,
		// A lower-case name after "undefined:" is still a name.
		`undefined: fooBar`: `undefined: X`,
		`undefined: foo`:    `undefined: X`,
		// Predeclared types read the same with or without a size.
		`cannot use n (variable of type float64) as int value in assignment`: `cannot use n (variable of type float64) as int value in assignment`,
	} {
		if got := normalizeCompileError(in); got != want {
			t.Errorf("normalizeCompileError(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// TestCorpusRatchet_CompileErrorLine pins which compiler output lines count as
// errors. The compiler leaves the column off for a position on a very long
// line, and generated code has many of those.
func TestCorpusRatchet_CompileErrorLine(t *testing.T) {
	for line, want := range map[string]string{
		"./bindings.go:12:3: invalid constant type any": "invalid constant type any",
		"./bindings.go:34652: cannot use x as y value":  "cannot use x as y value",
		"# example.invalid/gen":                         "",
		"./bindings.go:12:3:":                           "",
	} {
		got := ""
		if m := compileErrorLine.FindStringSubmatch(line); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("compile error in %q: got %q, want %q", line, got, want)
		}
	}
}

// TestCorpusRatchet_RevisionNeedsItsOwnClone: a corpus directory that is not
// itself a git clone has no revision. Asking git from inside it would answer
// with the revision of whatever repository encloses it — this one.
func TestCorpusRatchet_RevisionNeedsItsOwnClone(t *testing.T) {
	// testdata is a plain directory inside this repository.
	if rev, err := corpusRevision("testdata", corpusMeasured); err == nil {
		t.Errorf("corpusRevision of a directory that is not a clone: got %q, want an error", rev)
	}
}

// standInCorpus makes a git clone with one committed IDL file and returns its
// root and the commit it is at.
func standInCorpus(t *testing.T) (root, rev string) {
	t.Helper()
	root = t.TempDir()
	idl := filepath.Join(root, filepath.FromSlash(corpusIDLSubdir))
	if err := os.MkdirAll(idl, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(idl, "a.idl"), []byte("interface A {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "."},
		{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "one"},
	} {
		if out, err := corpusGit(root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	out, err := corpusGit(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return root, strings.TrimSpace(string(out))
}

// TestCorpusRatchet_RevisionIgnoresGitDir: git exports GIT_DIR to hooks, and
// with it set git answers for that repository whatever directory it is run in.
func TestCorpusRatchet_RevisionIgnoresGitDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	root, want := standInCorpus(t)
	enclosing, err := filepath.Abs(filepath.Join("..", ".git"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", enclosing)
	got, err := corpusRevision(root, corpusMeasured)
	if err != nil || got != want {
		t.Errorf("corpusRevision with GIT_DIR set: got %q, %v; want %q", got, err, want)
	}
}

// TestCorpusRatchet_RevisionNeedsUnmodifiedIDL: a commit does not describe a
// corpus whose IDL files were edited afterwards.
func TestCorpusRatchet_RevisionNeedsUnmodifiedIDL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	root, want := standInCorpus(t)
	if got, err := corpusRevision(root, corpusMeasured); err != nil || got != want {
		t.Fatalf("corpusRevision of a clean clone: got %q, %v; want %q", got, err, want)
	}
	// A file outside the IDL directory does not matter (script/setup adds one).
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := corpusRevision(root, corpusMeasured); err != nil || got != want {
		t.Errorf("corpusRevision with an unrelated new file: got %q, %v; want %q", got, err, want)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(corpusIDLSubdir), "a.idl"), []byte("interface B {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := corpusRevision(root, corpusMeasured); err == nil {
		t.Errorf("corpusRevision with an edited IDL file: got %q, want an error", got)
	}
}

// TestCorpusRatchet_RevisionIgnoresFilesItDoesNotRead: only the IDL files are
// measured. Anything else that turns up beside them (Finder leaves .DS_Store)
// does not change what the revision describes.
func TestCorpusRatchet_RevisionIgnoresFilesItDoesNotRead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	root, want := standInCorpus(t)
	idl := filepath.Join(root, filepath.FromSlash(corpusIDLSubdir))
	if err := os.WriteFile(filepath.Join(idl, ".DS_Store"), []byte{0}, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := corpusRevision(root, corpusMeasured); err != nil || got != want {
		t.Errorf("corpusRevision with a stray non-IDL file: got %q, %v; want %q", got, err, want)
	}
	// A new IDL file would be measured, so it does count.
	if err := os.WriteFile(filepath.Join(idl, "new.idl"), []byte("interface N {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := corpusRevision(root, corpusMeasured); err == nil {
		t.Errorf("corpusRevision with a new IDL file: got %q, want an error", got)
	}
}

// TestCorpusRatchet_Rewrite pins what updating the baseline reports. A raised
// count must not get in unseen, and that includes the case where the old file
// cannot say what the counts were (a merge conflict left in it, say).
func TestCorpusRatchet_Rewrite(t *testing.T) {
	counts := corpusCounts{"merge\ta": 3, "compile\tb": 4}
	reread := func(t *testing.T, path string) {
		t.Helper()
		got, _, err := parseCorpusBaseline(path)
		if err != nil || !maps.Equal(got, counts) {
			t.Errorf("baseline after rewrite: got %v, %v; want %v", got, err, counts)
		}
	}

	t.Run("no file yet", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "baseline.txt")
		moved, err := rewriteCorpusBaseline(path, counts)
		if err != nil || len(moved) != 0 {
			t.Errorf("got %v, %v; want nothing moved and no error", moved, err)
		}
		reread(t, path)
	})

	t.Run("readable file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "baseline.txt")
		old := corpusCounts{"merge\ta": 2, "compile\tb": 5}
		if err := os.WriteFile(path, formatCorpusBaseline(old), 0o644); err != nil {
			t.Fatal(err)
		}
		moved, err := rewriteCorpusBaseline(path, counts)
		if err != nil || len(moved) != 2 || moved[0].regression() || !moved[1].regression() {
			t.Errorf("got %v, %v; want compile improved, merge raised, no error", moved, err)
		}
		reread(t, path)
	})

	t.Run("unreadable file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "baseline.txt")
		conflicted := append([]byte("<<<<<<< HEAD\n"), formatCorpusBaseline(counts)...)
		if err := os.WriteFile(path, conflicted, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := rewriteCorpusBaseline(path, counts); err == nil {
			t.Error("rewriting over a file that does not parse: got no error, want one saying the counts could not be compared")
		}
		// The file is still rewritten, so the next run has something to compare.
		reread(t, path)
	})
}

// TestBuildBindings_InterfaceExtAttrWarnedOnce: a problem in an interface's
// extended attributes is one warning, however many passes read them.
func TestBuildBindings_InterfaceExtAttrWarnedOnce(t *testing.T) {
	ir := mustIR(t, `[Exposed=Window, Bogus] interface Foo { undefined f(); };`)
	_, diag := codegen.BuildBindings(ir, codegen.Options{PackageName: "gen"})
	n := 0
	for _, d := range diag.Entries() {
		if strings.Contains(d.Message, "Bogus") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("warnings about [Bogus]: got %d, want 1\n%s", n, diag.Format())
	}
}

// TestCorpusRatchet_EnumCollisionIsOneCategory: the same problem in two enums
// is one category, so the name each message reports must normalize away.
func TestCorpusRatchet_EnumCollisionIsOneCategory(t *testing.T) {
	diag := codegen.NewDiagnostics()
	codegen.NewEnumDecl("Kind", []string{"x-y", "x_y"}, diag)
	codegen.NewEnumDecl("Mode", []string{"a-b", "a_b"}, diag)
	categories := map[string]bool{}
	for _, d := range diag.Entries() {
		categories[normalizeDiagnostic(d.Message)] = true
	}
	if len(categories) != 1 {
		t.Errorf("categories: got %d, want 1: %v", len(categories), slices.Sorted(maps.Keys(categories)))
	}
}
