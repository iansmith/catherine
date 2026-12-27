# Handoff: catherine and its louis14 work

Written 2026-12-27. **The work is paused on the owner's instruction. Start nothing until the owner says to resume.**

## Current state

- Every pull request of this work is merged. No branch holds unfinished code, and nothing is running.
- catherine `master`: `b5ce309` (#246).
- louis14 (`iansmith/louis14`) `master`: `c603e1645`. It requires catherine `b5ce30986898`.
- goja fork: `iansmith/goja`, branch `catchable-stack-overflow`, head `b76d516f847f`.
  - louis14's `go.mod` replaces goja with `b76d516f847f`.
  - catherine's `go.mod` still replaces it with `699f51bb651f`, two commits behind (a test, and the change of an error message). Bump it with the next catherine change.
- louis14 [#869](https://github.com/iansmith/louis14/pull/869) (frames that navigate from script, not this work) is open and waits for the owner's decision to merge.

Merged in this campaign, in short: a script that recurses too deeply usually gets a catchable `RangeError` and does not end the process; `Event`, `CustomEvent`, `MessageEvent`, `ToggleEvent`, `ProgressEvent`, `TransitionEvent` and `AnimationEvent` are generated interfaces; wrappers and events cost less; finished animations are let go of.

## Next work, in this order

All three are louis14 tickets (Linear, team LOU). Each gets its own branch from louis14 `origin/master` and its own PR.

### 1. LOU-1629: the `ready` or `finished` promise of an animation never settles for the first of two frames that read it

Status: not started, although Linear says In Progress. Branch: `fix/LOU-1629`.

The bug is known only from reading the code. `AnimationPromise.Bind` (`pkg/html/animation.go`) keeps one set of callbacks. `animationWrapper.promise` (`pkg/js/dom_animation.go`) binds one for each JS promise, and the page and a frame have a wrapper each, so the second reader replaces the first one's callbacks.

1. A failing test first: page and frame both read `finished` and `ready` of one animation, and both promises must settle. Also a frame that has read a promise and goes away before it settles: its callbacks must not run and its engine must be collected (see `TestAnimationObjectsOfFrames` and `collectUntil` in `pkg/js/animation_wrapper_test.go`).
2. Record the same page from Chrome 159 and compare.
3. Fix: `Bind` keeps an entry for each reader, and an entry does not hold the engine of a document that has ended.
4. In the same PR, re-wrap the comment above `animationWrapper`.

Do not edit `pkg/js/{child_frame,event_loop,dom_window,dom_location}.go` without asking. #869 changes one comment in `dom_animation.go` and one in `pkg/html/frame_owner.go`; if it is merged first, keep its wording. Gate `css-animations`, `css-transitions`, `dom`.

### 2. LOU-1625: a CSS animation of `::before`, `::after` or `::marker` has no `Animation` and fires no events

Status: diagnosed, plan approved, no code. Start after LOU-1629 is merged.

Cause: The last part of `computePseudoElementStyle` (`pkg/css/cascade.go`) resolves a pseudo-element's animations itself, samples each at time 0 and never calls `calculateAnimationUpdate`. So there is no `html.CSSAnimation`, no clock and no event. Transitions work because `ApplyPseudoElementTransitions` (`pkg/css/transition.go`) runs them on the node of `EnsurePseudoElement`. `::marker` has no such node (`resolveMarkerStyle`, `pkg/layout/layout_tree_builder.go`), so its transitions do not run either.

Plan: `ApplyPseudoElementTransitions` handles a pseudo-element's animations as well as its transitions, as `applyAnimatedStyle` does for an element. Removing the node (`ClearPseudoElement`) already cancels them. `::marker` gets a node the same way.

Files: `pkg/css/{cascade,transition,animation}.go`, `pkg/layout/layout_tree_builder.go`, `pkg/html/pseudo_element.go`, and tests.

Conditions from the review:

1. Keep the name and signature of the exported `ApplyPseudoElementTransitions` and correct its doc comment.
2. `::marker`: `pkg/html`'s layout tree traversal already knows a "marker" pseudo-element. Check what a real marker node changes for traversal, counters, hit testing and DOM code. Prefer no new node on a page with no marker animation or transition, else state the cost.
3. Time a page with many `::before`, `::after` and list items and no animations, before and after. It must not get slower.
4. Record `::backdrop` from Chrome 159 too, including a dialog that closes while its animation runs.
5. The style at time 0 stays the same for pages without script. Gate at least `css-animations`, `css-transitions`, `css-pseudo`, `css-lists`, `css-position`.
6. In `pkg/js/chrome159_scenario_test.go` and `pkg/js/testdata/chrome159/README.md` only add lines (open PRs change them too). Ask before changing the scenario runner.

The test case goes into `pkg/js/testdata/chrome159/transition_animation_event.html`, which lacks the `::before` case for this reason. Chrome 159's behavior for it is recorded in appendix B and C.

### 3. LOU-1632: `Element.getAnimations()` ignores `{subtree: true}`

Blocked by LOU-1625. The fix is at `case "getAnimations"` in `pkg/js/dom.go`. Chrome lists the animations of descendants and of pseudo-elements.

## Open, not scheduled

- [CATH-233](https://github.com/iansmith/catherine/issues/233): what is left of the goja crashes and hangs. All need huge or contrived scripts.
- [CATH-238](https://github.com/iansmith/catherine/issues/238): unwinding an interrupt from thousands of nested calls takes seconds.
- LOU-1610, points 3 to 5, 7 and 8: smaller differences of the goja fork from Chrome. The panic in its title and point 6 are fixed.
- LOU-1614: `classList` turns lone surrogates into U+FFFD. Needs a decision on the string type of louis14's DOM.
- Upstreaming the goja fork: nothing has been sent to `dop251/goja`. The owner approves a draft first. Related upstream issues: dop251/goja #901 and #915.
- louis14's gate reports `css-ruby/ruby-justification-002.html` as passing but still listed in `expected_failures.txt`. It did so without this work's changes; the entry was left for a change of its own.

## How to work

### catherine

`CLAUDE.md` and `.claude/rules/universal.md` hold the rules. In short: tickets are GitHub issues titled `CATH-N: ...`; a failing test is committed before the implementation; one independent review of each PR by a context that did not write it; merge with a merge commit.

### louis14

- louis14's own `CLAUDE.md` applies. Work in a worktree under `.claude/worktrees/`, never in the main checkout, and run `scripts/setup-worktree.sh` in a new one.
- A louis14 orchestrator session (T3 Code thread "Finish the WPT") reviews each PR, runs the full check and merges. Do not merge yourself. Send it the PR and the head SHA, push nothing to the branch while its check runs, and ask before editing files that another lane holds. If that thread is gone or does not answer, ask the owner.
- The file reservations made for this work were released when it paused. Ask again.
- Environment: `go` and `gh` are in `/opt/homebrew/bin`; use `GOTOOLCHAIN=go1.26.2`.
- Tests: `go test ./pkg/js ./pkg/css ./pkg/html`.
- Gate: `scripts/wpt-gate.py . --base-tree <clean worktree at the merge base> <sections>`. The base worktree needs `scripts/setup-worktree.sh` too.
- Behavior is checked against Chrome 159 and Blink sources; a citation names the commit.

### goja fork

In a clone of `iansmith/goja`, `origin` may well point at `dop251/goja`: push only to the fork's remote. Run goja's own tests including tc39 before pushing. Then point `go.mod` at the new commit (appendix A, `bump.sh`), in louis14 and catherine.

## Tidying up, when convenient

These are on the machine where the work was done, not in any repository:

- louis14 worktrees `event` and `goja` (detached, clean).
- Local ticket notes in catherine's ignored `docs/tickets/`. This file supersedes them.
- A catherine stash from the CATH-140 branch (2026-12-23), never looked at.
- 28 older local louis14 branches with commits on no remote, from before this work. `fix/flow-dir-through-layout-node` alone has 134. Not this work's to push or delete without the owner.

## Appendix A: helper scripts

Put `record.sh`, `rectrans.sh` and `bump.sh` in a scratch directory and `slow.py` in its `chrome/` subdirectory. `mkdir -p <scratch>/chrome/www` first. `timeout` is from Homebrew's coreutils.

`record.sh`, run in `pkg/js`: writes Chrome's log of `testdata/chrome159/<name>.js` to `<scratch>/chrome/<name>.txt`.

```bash
#!/bin/bash
# record.sh name...
S=$(cd "$(dirname "$0")" && pwd)
CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
for n in "$@"; do
  { printf '<!DOCTYPE html><html><head><meta charset="utf-8"></head><body><div id="log"></div><script>function log(s) { document.getElementById("log").textContent += s + ";"; }\n'; cat testdata/chrome159/$n.js; printf '</script></body></html>'; } > "$S/chrome/$n.html"
  "$CHROME" --headless --disable-gpu --user-data-dir="$S/chrome/prof" --no-first-run --virtual-time-budget=2000 --dump-dom "file://$S/chrome/$n.html" 2>/dev/null | python3 -c '
import sys,re,html
d=sys.stdin.read(); print(html.unescape(re.search(r"<div id=\"log\">(.*?)</div>",d,re.S).group(1)))' > "$S/chrome/$n.txt"
done
```

`rectrans.sh`: the same for a page that waits for transitions or animations. Chrome dispatches none under `--virtual-time-budget`, so an image that takes 4 s holds the dump back. The page needs `<div id="log">` and one `onload = function () { ... };` just before `</script>`. Lone surrogates in the log crash `--dump-dom`; log them with `JSON.stringify`.

```bash
#!/bin/bash
# rectrans.sh page.html out.txt
export PATH=$PATH:/opt/homebrew/bin
S=$(cd "$(dirname "$0")" && pwd)
python3 - "$1" "$S/chrome/www/t.html" <<'E'
import sys
s=open(sys.argv[1]).read()
assert s.count('onload = function () {')==1
i=s.index('onload = function () {'); j=s.rindex('};\n</script>')
s=s[:i]+'addEventListener("DOMContentLoaded", function () {'+s[i+len('onload = function () {'):j]+'});\n</script><img src="http://127.0.0.1:8976/slow">'
open(sys.argv[2],'w').write(s)
E
python3 "$S/chrome/slow.py" "$S/chrome/www" 8976 2>/dev/null & P=$!; sleep 0.5
timeout 30 "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless --disable-gpu --user-data-dir="$S/chrome/prof" --no-first-run --dump-dom "file://$S/chrome/www/t.html" 2>/dev/null | python3 -c '
import sys,re,html
d=sys.stdin.read(); m=re.search(r"<div id=\"log\">(.*?)</div>",d,re.S); print(html.unescape(m.group(1)) if m else "NO LOG "+str(len(d)))' > "$2"; kill $P
```

`chrome/slow.py`:

```python
import http.server,time,sys,os
class H(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith('/slow'):
            time.sleep(4); self.send_response(404); self.end_headers(); return
        super().do_GET()
    def log_message(self,*a): pass
os.chdir(sys.argv[1]); http.server.ThreadingHTTPServer(('127.0.0.1',int(sys.argv[2])),H).serve_forever()
```

`bump.sh <pushed fork commit>`, run in a module directory:

```bash
#!/bin/bash
export PATH=/opt/homebrew/bin:$PATH
J=$(GOPROXY=direct GONOSUMDB='*' go mod download -json github.com/iansmith/goja@$1) || exit 1
python3 - "$J" <<'E'
import sys,json,re
j=json.loads(sys.argv[1]); v,s,m=j["Version"],j["Sum"],j["GoModSum"]
t=open("go.mod").read(); t,n=re.subn(r"(=> github.com/iansmith/goja) \S+",r"\1 "+v,t); assert n==1; open("go.mod","w").write(t)
t=open("go.sum").read(); t="".join(sorted([l for l in t.splitlines(True) if not l.startswith("github.com/iansmith/goja ")]+[f"github.com/iansmith/goja {v} {s}\n",f"github.com/iansmith/goja {v}/go.mod {m}\n"])); open("go.sum","w").write(t); print(v)
E
```

## Appendix B: the LOU-1625 page

Run with `rectrans.sh`.

```html
<!DOCTYPE html><html class="reftest-wait"><style>
@keyframes grow { from { margin-left: 0px; color: rgb(0,0,0) } to { margin-left: 100px; color: rgb(200,0,0) } }
.b::before, .a::after { content: "x"; display: block }
#b.on::before, #a.on::after { animation: grow 200ms linear 2 }
#m { display: list-item; margin-left: 40px } #m.on::marker { animation: grow 200ms linear 2 }
#c.on::before, #d.on::before, #p.on::before, #s.on::before { animation: grow 10s linear }
#c.none::before { content: none } #d.none::before { display: none } #p.none { display: none }
#n.on::before { animation: grow 200ms linear }
#h.on::before { animation: grow 10s -5s linear paused }
</style><div id="log"></div>
<div id="b" class="b"></div><div id="a" class="a"></div><div id="m">m</div>
<div id="c" class="b"></div><div id="d" class="b"></div><div id="p" class="b"></div><div id="s" class="b"></div><div id="n"></div><div id="h" class="b"></div>
<script>
function log(s) { document.getElementById("log").textContent += s + ";"; }
var ids = ["b","a","m","c","d","p","s","n","h"], pseudoOf = {a: "::after", m: "::marker"};
var heard = {};
["animationstart","animationiteration","animationend","animationcancel"].forEach(function (type) {
  document.addEventListener(type, function (e) { (heard[e.target.id] = heard[e.target.id] || []).push([type, e.pseudoElement, type === "animationcancel" ? "" : e.elapsedTime, e.animation.playState, e.animation.effect.target === e.target, e.animation.effect.pseudoElement].join(" ")); });
});
var elements = {}; ids.forEach(function (id) { elements[id] = document.getElementById(id); });
function $(id) { return elements[id]; }
function state(when) {
  log("# " + when);
  log("document " + document.getAnimations().map(function (x) { return x.effect.target.id + x.effect.pseudoElement; }).join());
  ids.forEach(function (id) {
    var own = $(id).getAnimations().length, sub = $(id).getAnimations({subtree: true}), pseudo = pseudoOf[id] || "::before", cs = getComputedStyle($(id), pseudo);
    log(id + " own " + own + " subtree " + sub.map(function (x) { return x.playState + " " + x.animationName; }) + " moving " + (parseFloat(cs.marginLeft) > 0) + " " + (cs.color !== "rgb(0, 0, 0)") + " " + cs.animationName);
  });
}
onload = function () {
  setTimeout(function () {
    state("before");
    ids.forEach(function (id) { $(id).classList.add("on"); });
    state("started");
    log("h at " + getComputedStyle($("h"), "::before").marginLeft);
    setTimeout(function () {
      state("running");
      $("c").classList.add("none"); $("d").classList.add("none"); $("p").classList.add("none"); $("s").remove();
      setTimeout(function () {
        $("c").classList.remove("none"); $("d").classList.remove("none"); $("p").classList.remove("none");
        state("back");
        setTimeout(function () {
          state("end");
          ids.forEach(function (id) { log(id + ": " + (heard[id] || []).join(" / ")); });
          document.documentElement.className = "";
        }, 800);
      }, 100);
    }, 100);
  }, 50);
};
</script>
```

## Appendix C: what Chrome 159 logs for it

One log entry per line.

The `moving` flags of `b`, `a` and `m` under `# back` fall on an iteration boundary and differ between runs, so a test must not assert them.

```text
# before
document 
b own 0 subtree  moving false false none
a own 0 subtree  moving false false none
m own 0 subtree  moving false false none
c own 0 subtree  moving false false none
d own 0 subtree  moving false false none
p own 0 subtree  moving false false none
s own 0 subtree  moving false false none
n own 0 subtree  moving false false none
h own 0 subtree  moving false false none
# started
document b::before,a::after,m::marker,c::before,d::before,p::before,s::before,h::before
b own 0 subtree running grow moving false false grow
a own 0 subtree running grow moving false false grow
m own 0 subtree running grow moving false false grow
c own 0 subtree running grow moving false false grow
d own 0 subtree running grow moving false false grow
p own 0 subtree running grow moving false false grow
s own 0 subtree running grow moving false false grow
n own 0 subtree  moving false false grow
h own 0 subtree paused grow moving true true grow
h at 50px
# running
document b::before,a::after,m::marker,c::before,d::before,p::before,s::before,h::before
b own 0 subtree running grow moving true true grow
a own 0 subtree running grow moving true true grow
m own 0 subtree running grow moving false true grow
c own 0 subtree running grow moving true true grow
d own 0 subtree running grow moving true true grow
p own 0 subtree running grow moving true true grow
s own 0 subtree running grow moving true true grow
n own 0 subtree  moving false false grow
h own 0 subtree paused grow moving true true grow
# back
document b::before,a::after,m::marker,c::before,d::before,p::before,h::before
b own 0 subtree running grow moving false false grow
a own 0 subtree running grow moving false false grow
m own 0 subtree running grow moving false false grow
c own 0 subtree running grow moving false false grow
d own 0 subtree running grow moving false false grow
p own 0 subtree running grow moving false false grow
s own 0 subtree  moving false true 
n own 0 subtree  moving false false grow
h own 0 subtree paused grow moving true true grow
# end
document c::before,d::before,p::before,h::before
b own 0 subtree  moving false false grow
a own 0 subtree  moving false false grow
m own 0 subtree  moving false false grow
c own 0 subtree running grow moving true true grow
d own 0 subtree running grow moving true true grow
p own 0 subtree running grow moving true true grow
s own 0 subtree  moving false true 
n own 0 subtree  moving false false grow
h own 0 subtree paused grow moving true true grow
b: animationstart ::before 0 running true ::before / animationiteration ::before 0.2 running true ::before / animationend ::before 0.4 finished true ::before
a: animationstart ::after 0 running true ::after / animationiteration ::after 0.2 running true ::after / animationend ::after 0.4 finished true ::after
m: animationstart ::marker 0 running true ::marker / animationiteration ::marker 0.2 running true ::marker / animationend ::marker 0.4 finished true ::marker
c: animationstart ::before 0 running true ::before / animationcancel ::before  idle true ::before / animationstart ::before 0 running true ::before
d: animationstart ::before 0 running true ::before / animationcancel ::before  idle true ::before / animationstart ::before 0 running true ::before
p: animationstart ::before 0 running true ::before / animationcancel ::before  idle true ::before / animationstart ::before 0 running true ::before
s: animationstart ::before 0 running true ::before
n: 
h: animationstart ::before 5 paused true ::before
```
