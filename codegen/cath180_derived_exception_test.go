package codegen_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/jsbinding"
)

// CATH-180: an interface that inherits from DOMException is a DOMException.
// Its prototype inherits from the runtime's DOMException.prototype and its
// interface object from the runtime's DOMException, and an object of it is
// made as the runtime makes an exception: it is instanceof its interface,
// each one above it, DOMException and Error, and name, message and code are
// DOMException's own accessors. Such an interface was an interface of its
// own, with DOMException's members on its prototype again, and an object of
// it was neither a DOMException nor an Error.

const cath180IDL = domExceptionIDL + `
[Exposed=Window]
interface RTCError : DOMException {
  constructor(DOMString detail, optional DOMString message = "");
  readonly attribute DOMString errorDetail;
  const unsigned short OWN = 7;
};
[Exposed=Window]
interface DeepError : RTCError {
  constructor(long depth);
  readonly attribute long depth;
};
callback Thrower = undefined ();
[RaisesException] callback Quiet = undefined ();
callback interface Watcher { [RaisesException] undefined notice(); };
[Exposed=Window]
interface Peer {
  readonly attribute RTCError? error;
  readonly attribute DeepError? deep;
  readonly attribute any reason;
  undefined fail();
  undefined failDeep();
  boolean isError(DOMException e);
  boolean isRTC(RTCError e);
  undefined run(Thrower f);
  DOMString quiet(Quiet f);
  DOMString watch(Watcher w);
};
`

const cath180Runner = `package gen

import (
	"strconv"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)
` + fakeExceptionSrc + `
type fakeRTC struct {
	fakeException
	detail string
}

func (e *fakeRTC) ErrorDetailAttr() string { return e.detail }

// fakeDeep says what it is, as an object held as nothing in particular has
// to.
type fakeDeep struct {
	fakeRTC
	depth int32
}

func (*fakeDeep) InterfaceName() string { return "DeepError" }
func (e *fakeDeep) DepthAttr() int32    { return e.depth }

// makingEnv is an engine that makes the exceptions a script constructs, and
// keeps the last.
type makingEnv struct {
	e2eEnv
	made *any
}

func (e makingEnv) Construct(name string, args []any) any {
	var made any
	switch name {
	case "RTCError":
		made = &fakeRTC{fakeException{"OperationError", args[1].(string)}, args[0].(string)}
	case "DeepError":
		made = &fakeDeep{fakeRTC{fakeException{"DataCloneError", "deep"}, "made"}, args[0].(int32)}
	}
	*e.made = made
	return made
}

type fakePeer struct {
	ctx    *jsbinding.Ctx
	err    *fakeRTC
	deep   *fakeDeep
	reason *fakeDeep
	given  any
}

func (p *fakePeer) ErrorAttr() RTCError {
	// Not a nil pointer in an interface: the engine has no error.
	if p.err == nil {
		return nil
	}
	return p.err
}
func (p *fakePeer) DeepAttr() DeepError { return p.deep }
func (p *fakePeer) ReasonAttr() any     { return p.reason }

// Fail raises the engine's own exception: the wrapper of its object.
func (p *fakePeer) Fail()     { panic(jsbinding.WrapAs[RTCError](p.ctx, p.err)) }
func (p *fakePeer) FailDeep() { panic(jsbinding.WrapAs[DeepError](p.ctx, p.deep)) }
func (p *fakePeer) IsError(e DOMException) bool {
	p.given = e
	return true
}
func (p *fakePeer) IsRTC(e RTCError) bool {
	p.given = e
	return true
}
func (p *fakePeer) Run(f Thrower) { f.Call() }

// Quiet says what the callback threw, and Watch what the callback
// interface's operation did: the detail of the engine's object for it, where
// it is an RTCError.
func (p *fakePeer) Quiet(f Quiet) string   { return p.threw(f.Call()) }
func (p *fakePeer) Watch(w Watcher) string { return p.threw(w.Notice()) }

func (p *fakePeer) threw(err error) string {
	thrown, ok := err.(*goja.Exception)
	if !ok {
		return "nothing thrown"
	}
	p.given = p.ctx.Unwrap(thrown.Value())
	if e, ok := p.given.(RTCError); ok {
		return "an RTCError: " + e.ErrorDetailAttr()
	}
	return "no RTCError"
}

func TestE2E(t *testing.T) {
	vm := goja.New()
	var made any
	ctx := Register(vm, makingEnv{made: &made})
	peer := &fakePeer{
		ctx:    ctx,
		err:    &fakeRTC{fakeException{"DataCloneError", "boom"}, "dtls-failure"},
		deep:   &fakeDeep{fakeRTC{fakeException{"AbortError", "far"}, "sctp-failure"}, 2},
		reason: &fakeDeep{fakeRTC{fakeException{"NotFoundError", "why"}, "data-channel-failure"}, 3},
	}
	vm.Set("peer", jsbinding.WrapAs[Peer](ctx, peer))
	vm.Set("e", jsbinding.WrapAs[RTCError](ctx, peer.err))
	vm.Set("d", jsbinding.WrapAs[DeepError](ctx, peer.deep))

	check := func(js, want string) {
		t.Helper()
		got, err := vm.RunString("(function () { try { return String((0, eval)(" + strconv.Quote(js) + ")) } catch (e) { return 'threw ' + (e instanceof Error ? e.name : e) } })()")
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		if got.String() != want {
			t.Errorf("%s\n\tgot  %s\n\twant %s", js, got, want)
		}
	}
	for _, row := range []struct{ js, want string }{
		// The ticket's table, for an RTCError the engine returned.
		{"[e instanceof DOMException, e instanceof Error, e instanceof RTCError].join()", "true,true,true"},
		{"[e.name, e.message, e.code].join()", "DataCloneError,boom,25"},
		{"Object.getPrototypeOf(RTCError.prototype) === DOMException.prototype", "true"},

		// 1. The prototype inherits from the runtime's, and the interface
		// object from the runtime's; DOMException's members are not the
		// interface's own again.
		{"Object.getPrototypeOf(RTCError) === DOMException", "true"},
		{"Object.getOwnPropertyNames(RTCError.prototype).sort().join()", "OWN,constructor,errorDetail"},
		{"Object.getOwnPropertyNames(RTCError).sort().join()", "OWN,length,name,prototype"},
		{"[RTCError.OWN, e.OWN, RTCError.NOT_FOUND_ERR, e.NOT_FOUND_ERR, DOMException.OWN].join()", "7,7,8,8,"},
		{"Object.getPrototypeOf(DeepError.prototype) === RTCError.prototype && Object.getPrototypeOf(DeepError) === RTCError", "true"},
		{"Object.getOwnPropertyNames(DeepError.prototype).sort().join()", "constructor,depth"},

		// 2. name, message and code are DOMException's accessors, which
		// know the object; its interface's members are its prototype's.
		{"Object.getPrototypeOf(e) === RTCError.prototype", "true"},
		// (An Error of goja's has its stack, and nothing else, as its own.)
		{"Object.getOwnPropertyNames(e).join() + '|' + Object.getOwnPropertyNames(new Error()).join()", "stack|stack"},
		{"Object.getOwnPropertyDescriptor(DOMException.prototype, 'name').get.call(e)", "DataCloneError"},
		{"Object.getOwnPropertyDescriptor(DOMException.prototype, 'code').get.call(e)", "25"},
		{"e.errorDetail", "dtls-failure"},
		{"Object.prototype.toString.call(e)", "[object RTCError]"},
		{"String(e)", "DataCloneError: boom"},
		{"e === peer.error && peer.error === peer.error", "true"},
		{"peer.error.name", "DataCloneError"},
		// An interface that inherits from one that inherits from it.
		{"[d instanceof DeepError, d instanceof RTCError, d instanceof DOMException, d instanceof Error].join()", "true,true,true,true"},
		{"[d.name, d.message, d.code, d.errorDetail, d.depth].join()", "AbortError,far,20,sctp-failure,2"},
		{"Object.getPrototypeOf(d) === DeepError.prototype && d === peer.deep", "true"},
		{"Object.prototype.toString.call(d)", "[object DeepError]"},
		// Held as nothing in particular, the object says what it is.
		{"[peer.reason instanceof DeepError, peer.reason instanceof DOMException, peer.reason.name, peer.reason.code, peer.reason.depth].join()", "true,true,NotFoundError,8,3"},
		// The brand check of the interface's own members is the
		// interface's: a DOMException is no RTCError.
		{"Object.getOwnPropertyDescriptor(RTCError.prototype, 'errorDetail').get.call(d)", "sctp-failure"},
		{"Object.getOwnPropertyDescriptor(RTCError.prototype, 'errorDetail').get.call(new DOMException('m'))", "threw TypeError"},
		{"Object.getOwnPropertyDescriptor(DeepError.prototype, 'depth').get.call(e)", "threw TypeError"},
		// And an object that only has the prototype is no exception.
		{"Object.create(RTCError.prototype).name", "threw TypeError"},
		// A plain DOMException is what it was.
		{"[new DOMException('m', 'AbortError') instanceof RTCError, peer.isRTC.length].join()", "false,1"},

		// 3. One a script constructs is the same.
		{"var c = new RTCError('ice', 'made'); [c instanceof RTCError, c instanceof DOMException, c instanceof Error].join()", "true,true,true"},
		{"[c.name, c.message, c.code, c.errorDetail].join()", "OperationError,made,0,ice"},
		{"Object.getPrototypeOf(c) === RTCError.prototype && Object.getOwnPropertyNames(c).join() === 'stack'", "true"},
		{"[RTCError.name, RTCError.length, DeepError.length].join()", "RTCError,1,1"},
		{"RTCError('ice')", "threw TypeError"},
		{"new RTCError()", "threw TypeError"},
		{"var Mine = class extends RTCError {}; var m = new Mine('x', 'y'); [m instanceof Mine, m instanceof RTCError, m instanceof DOMException, m instanceof Error, m.message, m.errorDetail, Object.getPrototypeOf(m) === Mine.prototype].join()", "true,true,true,true,y,x,true"},
		{"var n = new DeepError(4); [n instanceof DeepError, n instanceof RTCError, n instanceof DOMException, n instanceof Error, n.name, n.message, n.code, n.depth].join()", "true,true,true,true,DataCloneError,deep,25,4"},

		// 4. Raised by the engine, it is the object a script catches: the
		// wrapper its engine object has.
		{"var caught; try { peer.fail() } catch (x) { caught = x }; [caught === peer.error, caught instanceof RTCError, caught instanceof DOMException, caught.errorDetail].join()", "true,true,true,dtls-failure"},
		// Thrown through a callback it is the object that was thrown.
		{"try { peer.run(function () { throw c }) } catch (x) { caught = x }; caught === c", "true"},
		{"try { peer.run(function () { throw d }) } catch (x) { caught = x }; caught === d", "true"},
		// And so is one of the interface under it.
		{"try { peer.failDeep() } catch (x) { caught = x }; [caught === peer.deep, caught === d, caught instanceof DeepError, caught instanceof DOMException, caught.depth].join()", "true,true,true,true,2"},
		{"var Deeper = class extends DeepError {}; var dd = new Deeper(6); [dd instanceof Deeper, dd instanceof DeepError, dd instanceof RTCError, dd instanceof DOMException, dd instanceof Error, dd.depth, Object.getPrototypeOf(dd) === Deeper.prototype].join()", "true,true,true,true,true,6,true"},
		{"try { peer.run(function () { throw dd }) } catch (x) { caught = x }; caught === dd", "true"},
	} {
		check(row.js, row.want)
	}

	// The engine is given its own object where a script passes one back: the
	// one it returned, and the one its constructor made.
	for _, row := range []struct {
		js   string
		want func() any
	}{
		{"peer.isError(e)", func() any { return DOMException(peer.err) }},
		{"peer.isRTC(e)", func() any { return RTCError(peer.err) }},
		{"peer.isRTC(d)", func() any { return RTCError(peer.deep) }},
		{"peer.isError(peer.reason)", func() any { return DOMException(peer.reason) }},
		{"var k = new RTCError('k'); peer.isRTC(k)", func() any { return made }},
		{"peer.isError(k)", func() any { return made }},
		{"var o = new Mine('o'); peer.isError(o)", func() any { return made }},
		// What a callback threw, the engine has as an error, whose value is
		// its object again.
		{"peer.quiet(function () { throw o }) === 'an RTCError: o'", func() any { return made }},
		// And through the operation of a callback interface.
		{"peer.watch({ notice: function () { throw o } }) === 'an RTCError: o'", func() any { return made }},
		{"peer.watch(function () { throw e }) === 'an RTCError: dtls-failure'", func() any { return RTCError(peer.err) }},
		// The same of the interface under it: the object the engine
		// returned, one its constructor made, and one of a class that
		// extends it.
		{"peer.isError(d)", func() any { return DOMException(peer.deep) }},
		{"var n2 = new DeepError(5); peer.isRTC(n2)", func() any { return made }},
		{"peer.isError(n2)", func() any { return made }},
		{"peer.watch({ notice: function () { throw n2 } }) === 'an RTCError: made'", func() any { return made }},
		{"var d2 = new Deeper(7); peer.isRTC(d2) && d2.depth === 7", func() any { return made }},
		{"peer.quiet(function () { throw d2 }) === 'an RTCError: made'", func() any { return made }},
		{"peer.quiet(function () { throw d }) === 'an RTCError: sctp-failure'", func() any { return RTCError(peer.deep) }},
	} {
		peer.given = nil
		check(row.js, "true")
		if want := row.want(); peer.given != want {
			t.Errorf("%s: the engine was given %v, want its own object %v", row.js, peer.given, want)
		}
	}
	// An exception that is no RTCError is refused where one is required.
	check("peer.isRTC(new DOMException('m'))", "threw TypeError")
	check("peer.quiet(function () { throw new DOMException('m') })", "no RTCError")
	check("peer.watch({ notice: function () { throw new DOMException('m') } })", "no RTCError")
}
` + "\n"

func TestCATH180_AnInterfaceUnderDOMExceptionEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath180IDL, cath180Runner)
}

// Nothing of DOMException's is defined again for an interface that inherits
// from it: the interface has its own members, and the list says what it
// inherits from. There is no binding type for DOMException.
func TestCATH180_GeneratedText(t *testing.T) {
	src := bindingSource(t, cath180IDL)
	def := definition(t, src, "RTCError")
	for _, again := range []string{`"name"`, `"message"`, `"code"`, "NameAttr", "MessageAttr", "CodeAttr"} {
		if strings.Contains(def, again) {
			t.Errorf("RTCError is given DOMException's %s again:\n%s", again, def)
		}
	}
	wantSource(t, def,
		`rt.Attribute(i, "errorDetail", `,
		`i.Constant("OWN", ctx.VM().ToValue(RTCErrorOWN))`)
	wantCounts(t, src, map[string]int{
		"DOMExceptionBinding":  0,
		"OMExceptionInterface": 0,
		`{Name: "RTCError", Parent: "DOMException", Globals: []string{"Window"}, Type: reflect.TypeFor[RTCError](), Define: rTCErrorInterface},`: 1,
		`{Name: "DeepError", Parent: "RTCError", Globals: []string{"Window"}, Type: reflect.TypeFor[DeepError](), Define: deepErrorInterface},`:  1,
	})
}

// An interface under DOMException whose objects have indexed or named
// properties cannot have them be the runtime's exceptions too, and the
// generator says so. One that has neither is said nothing of.
func TestCATH180_AnExceptionWithNamedPropertiesIsReported(t *testing.T) {
	const warning = `interface "Bag": it inherits from DOMException and has indexed or named properties — its objects answer for those and are no exceptions`
	_, diag := bindingsOf(t, domExceptionIDL+`
[Exposed=Window] interface Mid : DOMException {};
[Exposed=Window] interface Bag : Mid { getter DOMString? (DOMString name); };
[Exposed=Window] interface Plain { getter DOMString? (DOMString name); };`)
	wantWarning(t, diag, warning)
	for _, m := range messages(diag) {
		if strings.Contains(m, "no exceptions") && m != "warning: "+warning {
			t.Errorf("reported of an interface that is not one: %s", m)
		}
	}
}

// It is reported where the generator is not told what is exposed too, which is
// a definition by itself (NewBindingDecls).
func TestCATH180_AnExceptionWithNamedPropertiesByItselfIsReported(t *testing.T) {
	ir := mustIR(t, domExceptionIDL+`
[Exposed=Window] interface Bag : DOMException { getter DOMString? (DOMString name); };`)
	diag := codegen.NewDiagnostics()
	codegen.NewBindingDecls(ir.Lookup("Bag"), tm, diag)
	wantWarning(t, diag, `interface "Bag": it inherits from DOMException and has indexed or named properties — its objects answer for those and are no exceptions`)
}

// DOMException itself is said nothing of, whatever it has: it is the
// runtime's, and inherits from no DOMException.
func TestCATH180_DOMExceptionItselfIsNotUnderIt(t *testing.T) {
	_, diag := bindingsOf(t, strings.Replace(domExceptionIDL, "readonly attribute DOMString name;", "readonly attribute DOMString name;\n  getter DOMString? (DOMString key);", 1)+`
[Exposed=Window] interface Under : DOMException {};`)
	for _, m := range messages(diag) {
		if strings.Contains(m, "no exceptions") && !strings.Contains(m, `interface "Under"`) {
			t.Errorf("reported of DOMException itself: %s", m)
		}
	}
}

// An interface whose DOMException is not exposed to the global is under no
// DOMException there (it is said not to inherit its members), and is not
// said to be one whose objects are no exceptions.
func TestCATH180_UnderADOMExceptionThatIsNotExposed(t *testing.T) {
	_, diag := bindingsOf(t, strings.Replace(domExceptionIDL, "[Exposed=Window]", "[Exposed=Worker]", 1)+`
[Exposed=Window] interface Bag : DOMException { getter DOMString? (DOMString name); };`)
	wantWarning(t, diag, `interface "Bag": parent "DOMException" is not exposed to "Window"; "Bag" does not inherit its members`)
	for _, m := range messages(diag) {
		if strings.Contains(m, "no exceptions") {
			t.Errorf("reported of an interface whose DOMException is not exposed: %s", m)
		}
	}
}

// What the IDL's DOMException declares that the runtime's does not have is
// in no binding, the interface object and the prototype being the runtime's:
// the generator says which. Of the standard's declaration it says nothing.
func TestCATH180_WhatTheRuntimesDOMExceptionHasNotIsReported(t *testing.T) {
	const left = "the runtime provides it, and has no "
	_, diag := bindingsOf(t, strings.Replace(domExceptionIDL, "readonly attribute DOMString name;", `readonly attribute DOMString name;
  readonly attribute DOMString extra;
  DOMString describe();
  static undefined made();
  const unsigned short NEW_ERR = 99;
  const unsigned short NOT_FOUND_ERR = 8;`, 1)+`
[Exposed=Window] interface Under : DOMException {};`)
	wantWarning(t, diag, `interface "DOMException": `+left+`NEW_ERR, describe, extra, made — what the IDL declares under those names is in no binding`)
	if n := strings.Count(diag.Format(), left); n != 1 {
		t.Errorf("said %d times, want once:\n%s", n, diag.Format())
	}
	_, diag = bindingsOf(t, domExceptionIDL)
	if strings.Contains(diag.Format(), left) {
		t.Errorf("said of a DOMException that declares nothing more:\n%s", diag.Format())
	}
}

// What the IDL declares under a name the runtime's DOMException has, and that
// is not what the runtime has there, is left out as much as what it has no
// name for: a member of another kind, a constant of another value, an
// attribute a script may assign, and indexed and named properties.
func TestCATH180_WhatTheRuntimesDOMExceptionHasOtherwiseIsReported(t *testing.T) {
	const name = "readonly attribute DOMString name;"
	for _, tc := range []struct{ declared, left string }{
		{name + " const unsigned short NOT_FOUND_ERR = 99;", "NOT_FOUND_ERR = 99"},
		{name + " const unsigned short NOT_FOUND_ERR = 0x8; const unsigned short INDEX_SIZE_ERR = 1; const unsigned short DATA_CLONE_ERR = 25;", ""},
		{name + " static unsigned short TIMEOUT_ERR();", "static TIMEOUT_ERR"},
		{name + " static readonly attribute long stat; static DOMString at();", "at, stat"},
		{name + " undefined ABORT_ERR();", "ABORT_ERR()"},
		{name + " readonly attribute long ABORT_ERR;", "attribute ABORT_ERR"},
		{"attribute DOMString name;", "setter of name"},
		{name + " getter DOMString? (DOMString key);", "named properties"},
		{name + " getter DOMString (unsigned long index); readonly attribute unsigned long length;", "indexed properties, length"},
		{name + " undefined x(); static undefined x();", "static x, x"},
		{name + " setter undefined (DOMString key, DOMString v);", "named properties"},
		{name + " deleter undefined (unsigned long index);", "indexed properties"},
		{name + " const boolean ABORT_ERR = true;", "ABORT_ERR = true"},
		{name + " iterable<DOMString, DOMString>;", "entries, forEach, keys, values"},
		{name + " iterable<DOMString>; getter DOMString (unsigned long index);", "entries, forEach, indexed properties, keys, values"},
	} {
		_, diag := bindingsOf(t, strings.Replace(domExceptionIDL, name, tc.declared, 1))
		var got []string
		for _, m := range messages(diag) {
			if _, left, ok := strings.Cut(m, "the runtime provides it, and has no "); ok {
				got = append(got, strings.TrimSuffix(left, " — what the IDL declares under those names is in no binding"))
			}
		}
		if strings.Join(got, "|") != tc.left {
			t.Errorf("%s\n\tleft out: %q, want %q", tc.declared, got, tc.left)
		}
	}
}

// The runtime's DOMException has no indexed or named properties, whatever the
// IDL's declares, and so an interface under it inherits none: its objects are
// exceptions, and the generated text names no binding type of DOMException.
func TestCATH180_AnInterfaceUnderADOMExceptionWithAGetter(t *testing.T) {
	for _, getter := range []string{"getter DOMString? (DOMString key);", "getter DOMString (unsigned long index);"} {
		idl := strings.Replace(domExceptionIDL, "readonly attribute DOMString name;", "readonly attribute DOMString name;\n  "+getter, 1) + `
[Exposed=Window] interface Under : DOMException { readonly attribute long own; };
[Exposed=Window] interface Lower : Under { getter boolean (DOMString key); };`
		src, diag := bindingsOf(t, idl)
		wantCounts(t, src, map[string]int{
			"DOMExceptionBinding": 0, "UnderBinding": 0, "rt.Instances(": 1, "Indexed: true": 0, "DOMException(impl)": 0,
		})
		for _, m := range messages(diag) {
			if strings.Contains(m, "no exceptions") && !strings.Contains(m, `interface "Lower"`) {
				t.Errorf("reported of an interface whose objects are exceptions: %s", m)
			}
		}
		generateAndBuild(t, mustIR(t, idl))
	}
}

// A constant under the name of an attribute is no constant the runtime has,
// whatever its value.
func TestCATH180_AConstantNamedAsAnAttributeIsReported(t *testing.T) {
	_, diag := bindingsOf(t, strings.Replace(domExceptionIDL, "readonly attribute unsigned short code;", "const unsigned short code = 0;", 1))
	wantWarning(t, diag, `interface "DOMException": the runtime provides it, and has no code = 0 — what the IDL declares under those names is in no binding`)
}

// Nor does an attribute of the IDL's DOMException count the indices of an
// interface under it: a script finds no length there, and that none counts
// them is said.
func TestCATH180_ALengthOfTheIDLsDOMExceptionCountsNothing(t *testing.T) {
	src, diag := bindingsOf(t, strings.Replace(domExceptionIDL, "readonly attribute DOMString name;", "readonly attribute DOMString name;\n  readonly attribute unsigned long length;", 1)+`
[Exposed=Window] interface NoLen : DOMException { getter DOMString (unsigned long index); };`)
	wantCounts(t, src, map[string]int{"LengthAttr()": 0})
	wantWarning(t, diag, `interface "NoLen": no "length" attribute counts its indexed properties — the getter is asked for every index`)
}

// nothingEnv is an engine with no root object, which constructs nothing.
type nothingEnv struct{}

func (nothingEnv) Root() any                   { return nil }
func (nothingEnv) Construct(string, []any) any { return nil }

// The members the generator takes the runtime's DOMException to have are the
// ones it has: on its prototype, and the constants on its interface object
// too.
func TestCATH180_GeneratorAndRuntimeHaveOneDOMException(t *testing.T) {
	vm := goja.New()
	jsbinding.NewCtx(vm, nothingEnv{})
	want := slices.Sorted(slices.Values(codegen.RuntimeDOMExceptionMembers))
	for at, name := range codegen.RuntimeDOMExceptionMembers[codegen.RuntimeDOMExceptionAttributes:] {
		if got, err := vm.RunString("DOMException." + name); err != nil || got.ToInteger() != int64(at+1) {
			t.Errorf("DOMException.%s is %v (%v), and the generator takes it to be %d", name, got, err, at+1)
		}
	}
	for of, js := range map[string]string{
		"prototype":        `Object.getOwnPropertyNames(DOMException.prototype).filter(function (n) { return n !== "constructor" }).sort().join()`,
		"interface object": `Object.getOwnPropertyNames(DOMException).filter(function (n) { return ["length", "name", "prototype"].indexOf(n) < 0 }).concat(["name", "message", "code"]).sort().join()`,
	} {
		got, err := vm.RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != strings.Join(want, ",") {
			t.Errorf("the runtime's DOMException has, on its %s,\n\t%s\nand the generator takes it to have\n\t%s", of, got, strings.Join(want, ","))
		}
	}
}
