package jsbinding_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// A host stops a script in the middle of a regular expression that backtracks
// for longer than anyone waits, and promise jobs that make each other without
// a function of the script. The script cannot catch that (CATH-236, CATH-243).
func TestInterruptStopsWhatRunsNoScript(t *testing.T) {
	for name, script := range map[string]string{
		"a regular expression": `try { /(a+)+$/.test("a".repeat(60) + "b") } catch (e) {}`,
		"promise jobs":         `var p = {}; p.then = Promise.resolve.bind(Promise, p); Promise.resolve(p)`,
	} {
		t.Run(name, func(t *testing.T) {
			vm := newCtx().VM()
			timer := time.AfterFunc(20*time.Millisecond, func() { vm.Interrupt("budget") })
			defer timer.Stop()
			ended := make(chan error, 1)
			go func() {
				_, err := vm.RunString(script)
				ended <- err
			}()
			select {
			case err := <-ended:
				var interrupted *goja.InterruptedError
				if !errors.As(err, &interrupted) || interrupted.Value() != "budget" {
					t.Errorf("the script ended with %v, want the interrupt", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the script did not stop")
			}
		})
	}
}

// The characters above U+FFFF of a pattern without the u flag are two code
// units each, and a group is one of ECMAScript's, as in Chrome 159 (CATH-236).
func TestRegExpAsInChrome(t *testing.T) {
	vm := newCtx().VM()
	for script, want := range map[string]string{
		`"a😀b".replace(/[😀]/g, "")`:                         "ab",
		`String(/😀b|😁c/.exec("😀c😁c").index)`:                "3",
		`String(/^(?:😀|😎)$/.test("😂"))`:                     "false",
		`try { RegExp("(?i)a") } catch (e) { e.name }`:      "SyntaxError",
		`try { RegExp("[\\B]", "u") } catch (e) { e.name }`: "SyntaxError",
		`RegExp("(?i:a)").source`:                           "(?i:a)",
	} {
		if got, err := vm.RunString(script); err != nil || got.String() != want {
			t.Errorf("%s: %v, %v, want %s", script, got, err, want)
		}
	}
}

// A pattern that ignores case and has sets of nearly all characters compiles
// in milliseconds, not in a tenth of a second (CATH-239).
func TestRegExpThatIgnoresCaseCompilesFast(t *testing.T) {
	start := time.Now()
	if _, err := newCtx().VM().RunString(`
		for (let i = 0; i < 50; i++) new RegExp("^\\S+@\\S+\\.\\W." + i, "i").test("a@b.-c")`); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("50 patterns took %v", elapsed)
	}
}

// The consumer of a generator reads "done" of a result its yield* passes on
// again, and a generator cannot be entered while it runs, as in Chrome 159
// (CATH-239).
func TestYieldStarAsInChrome(t *testing.T) {
	for script, want := range map[string]string{
		`let reads = [], n = 0;
		const inner = { [Symbol.iterator]() { return this }, next() {
			const i = ++n;
			return { get done() { reads.push("d" + i); return i > 1 }, get value() { reads.push("v" + i); return i } };
		} };
		for (const x of (function* () { yield* inner })());
		reads.join()`: "d1,d1,v1,d2,v2",
		`const g = (function* () { yield* g })();
		try { g.next() } catch (e) { String(e) }`: "TypeError: Generator is already running",
		`const h = (function* () { yield* { [Symbol.iterator]() { return {} } } })();
		try { h.next() } catch (e) { e.name }`: "TypeError",
	} {
		if got, err := newCtx().VM().RunString(script); err != nil || got.String() != want {
			t.Errorf("%s: %v, %v, want %s", script, got, err, want)
		}
	}
}
