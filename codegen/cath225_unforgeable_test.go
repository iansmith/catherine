package codegen_test

import (
	"strings"
	"testing"
)

// CATH-225: a member marked [LegacyUnforgeable] was the prototype's, for a
// script to replace. Web IDL makes it a property of each object, which is not
// configurable: Event.isTrusted is one, and every member of Location.

const cath225IDL = `
[Exposed=Window] interface Ev {
  constructor(DOMString type);
  readonly attribute DOMString type;
  [LegacyUnforgeable] readonly attribute boolean isTrusted;
};
[Exposed=Window] interface Custom : Ev {
  constructor(DOMString type);
  [LegacyUnforgeable] readonly attribute DOMString extra;
};
[Exposed=Window] interface Loc {
  [LegacyUnforgeable] stringifier attribute USVString href;
  [LegacyUnforgeable] undefined assign(USVString url, optional boolean now);
};
[Exposed=Window, LegacyOverrideBuiltIns] interface Doc : Ev {
  getter DOMString? (DOMString name);
  [LegacyUnforgeable, PutForwards=href] readonly attribute Loc location;
  [LegacyUnforgeable] long count();
};
[Exposed=Window] interface List : Loc {
  getter DOMString? item(unsigned long index);
  readonly attribute unsigned long length;
};
[Exposed=Window] interface Store : Loc {
  getter DOMString? (DOMString name);
  setter undefined (DOMString name, DOMString value);
  attribute DOMString plain;
};
[Exposed=Window] interface DOMException { };
[Exposed=Window] interface LocError : DOMException {
  [LegacyUnforgeable] readonly attribute DOMString where;
};
`

const cath225Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakeEv struct {
	Custom
	is, typ string
}

func (e *fakeEv) InterfaceName() string { return e.is }
func (e *fakeEv) TypeAttr() string      { return e.typ }
func (e *fakeEv) IsTrustedAttr() bool   { return e.typ == "trusted" }
func (e *fakeEv) ExtraAttr() string     { return "extra " + e.typ }

type fakeLoc struct {
	List
	is, href string
}

func (l *fakeLoc) InterfaceName() string { return l.is }
func (l *fakeLoc) HrefAttr() string      { return l.href }
func (l *fakeLoc) SetHrefAttr(v string)  { l.href = v }
func (l *fakeLoc) String() string        { return l.href }
func (l *fakeLoc) Assign(url string, now *bool) { l.href = "assigned " + url }
func (l *fakeLoc) LengthAttr() uint32    { return 1 }
func (l *fakeLoc) Index(uint32) *string  { return &l.href }

type fakeDoc struct {
	Doc
	loc *fakeLoc
}

func (d *fakeDoc) InterfaceName() string    { return "Doc" }
func (d *fakeDoc) TypeAttr() string         { return "doc" }
func (d *fakeDoc) IsTrustedAttr() bool      { return true }
func (d *fakeDoc) LocationAttr() Loc        { return d.loc }
func (d *fakeDoc) Count() int32             { return 7 }
func (d *fakeDoc) SupportedNames() []string { return []string{"location", "type", "form"} }
func (d *fakeDoc) Named(name string) *string {
	v := "named " + name
	return &v
}

type fakeStore struct {
	Store
	fakeLoc
	set string
}

func (s *fakeStore) InterfaceName() string            { return "Store" }
func (s *fakeStore) HrefAttr() string                 { return s.href }
func (s *fakeStore) SetHrefAttr(v string)             { s.href = v }
func (s *fakeStore) String() string                   { return s.href }
func (s *fakeStore) Assign(url string, now *bool)     {}
func (s *fakeStore) SupportedNames() []string         { return []string{"href"} }
func (s *fakeStore) Named(name string) *string        { return nil }
func (s *fakeStore) SetNamed(name string, val string) { s.set += name + "=" + val + ";" }
func (s *fakeStore) PlainAttr() string                { return s.set }

type fakeError struct{}

func (fakeError) InterfaceName() string { return "LocError" }
func (fakeError) WhereAttr() string     { return "there" }

type env struct{ e2eEnv }

func (env) Construct(name string, args []any) any { return &fakeEv{is: name, typ: args[0].(string)} }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, env{})
	loc := &fakeLoc{is: "Loc", href: "h"}
	vm.Set("loc", jsbinding.WrapAs[Loc](ctx, loc))
	vm.Set("list", jsbinding.WrapAs[Loc](ctx, &fakeLoc{is: "List", href: "l"}))
	vm.Set("doc", jsbinding.WrapAs[Doc](ctx, &fakeDoc{loc: loc}))
	vm.Set("store", jsbinding.WrapAs[Store](ctx, &fakeStore{}))
	vm.Set("locError", jsbinding.WrapAs[LocError](ctx, fakeError{}))
	if _, err := vm.RunString(` + "`" + `
		var e = new Ev('x'), trusted = new Ev('trusted'), c = new Custom('y');
		function d(o, key) {
			var p = Object.getOwnPropertyDescriptor(o, key);
			return p === undefined ? 'none' : ['get', 'set', 'value', 'writable', 'enumerable', 'configurable'].filter(function (k) { return p[k] }).join(' ');
		}
		function strict(js) { try { return String(Function('"use strict"; ' + js)()) } catch (e) { return e.name } }
	` + "`" + `); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ js, want string }{
		// The property is each object's, and no prototype's.
		{"d(e, 'isTrusted')", "get enumerable"},
		{"[d(Ev.prototype, 'isTrusted'), d(Ev.prototype, 'type'), d(e, 'type'), 'isTrusted' in Ev.prototype].join()", "none,get enumerable configurable,none,false"},
		{"[e.isTrusted, trusted.isTrusted].join()", "false,true"},
		{"Object.keys(e).join()", "isTrusted"},
		// One getter for all of them, with its name, that asks what its this is.
		{"var get = Object.getOwnPropertyDescriptor(e, 'isTrusted').get; [get === Object.getOwnPropertyDescriptor(trusted, 'isTrusted').get, get === Object.getOwnPropertyDescriptor(c, 'isTrusted').get, get.name, get.length, get.call(trusted)].join()", "true,true,get isTrusted,0,true"},
		{"strict('Object.getOwnPropertyDescriptor(e, \"isTrusted\").get.call({})')", "TypeError"},
		// A script cannot take it away or put another in its place.
		{"strict('delete e.isTrusted')", "TypeError"},
		{"strict('e.isTrusted = true')", "TypeError"},
		{"strict('Object.defineProperty(e, \"isTrusted\", {value: true})')", "TypeError"},
		{"e.isTrusted = true; delete e.isTrusted; e.isTrusted", "false"},
		// An object has those of the interfaces its own inherits from, theirs
		// first, and so has one of a script's class.
		{"Object.keys(c).join()", "isTrusted,extra"},
		{"class Mine extends Custom {}; var m = new Mine('trusted'); [Object.keys(m).join(), m.isTrusted, m.extra, m instanceof Mine].join()", "isTrusted,extra,true,extra trusted,true"},
		// An attribute that is not read only, an operation and a stringifier.
		{"[d(loc, 'href'), d(loc, 'assign'), d(loc, 'toString')].join('|')", "get set enumerable|value enumerable|value enumerable"},
		{"[d(Loc.prototype, 'href'), d(Loc.prototype, 'assign'), d(Loc.prototype, 'toString')].join()", "none,none,none"},
		{"[loc.assign.name, loc.assign.length].join()", "assign,1"},
		{"strict('loc.assign = 1')", "TypeError"},
		{"loc.href = 'to'; var a = String(loc); loc.assign('b'); [a, loc.href].join()", "to,assigned b"},
		// An object with indexed or named properties reports every property as
		// a data property (CATH-193), but it has these, they are what they are
		// at the time, and they cannot be deleted.
		{"[Object.keys(list).join(), list.href, list.hasOwnProperty('assign'), list.hasOwnProperty('length')].join('|')", "0,href,assign,toString|l|true|false"},
		{"list.href = 'm'; list.assign('n'); [list.href, String(list), strict('delete list.href'), strict('list.assign = 1'), typeof list.assign].join()", "assigned n,assigned n,TypeError,TypeError,function"},
		{"[doc.isTrusted, strict('doc.isTrusted = false'), doc.count(), doc.hasOwnProperty('isTrusted'), 'isTrusted' in Object.getPrototypeOf(doc)].join()", "true,TypeError,7,true,false"},
		// A named property does not hide one, where it hides the prototype's.
		{"[doc.type, doc.form, doc.location === loc].join()", "named type,named form,true"},
		{"doc.location = 'fwd'; [loc.href, doc.location === loc].join()", "fwd,true"},
		{"[strict('delete doc.location'), strict('return Reflect.defineProperty(doc, \"location\", {writable: true})')].join()", "TypeError,false"},
		{"Object.keys(doc).join()", "type,form,isTrusted,location,count"},
		// Nor is a named setter given its name, in an assignment or a
		// definition, where it is given any other member's.
		{"store.href = 'a'; store.plain = 'p'; store.other = 'o'; [store.href, store.plain].join()", "a,plain=p;other=o;"},
		{"[strict('store.assign = 1'), Reflect.defineProperty(store, 'assign', {value: 1}), typeof store.assign, store.plain].join()", "TypeError,false,function,plain=p;other=o;"},
		{"[Reflect.defineProperty(store, 'href', {value: 'b'}), store.href, store.plain].join()", "true,b,plain=p;other=o;"},
		// goja does not say which object is assigned to, so one that inherits
		// from store gets a property, where Web IDL throws (CATH-193).
		{"(() => { let k = Object.create(store); k.href = 'x'; return [k.hasOwnProperty('href'), k.href, store.href].join() })()", "true,x,b"},
		// An exception has them too.
		{"[d(locError, 'where'), locError.where, locError instanceof DOMException, 'where' in LocError.prototype].join()", "get enumerable,there,true,false"},
		// What a script gives such an object is still its own.
		{"doc.mine = 1; list.mine = 2; [doc.mine, list.mine, delete doc.mine, delete list.mine, 'mine' in doc, 'mine' in list].join()", "1,2,true,true,false,false"},
	} {
		v, err := vm.RunString(row.js)
		if err != nil {
			t.Errorf("%s: %v", row.js, err)
		} else if v.String() != row.want {
			t.Errorf("%s\n\tgave %s\n\twant %s", row.js, v, row.want)
		}
	}
}
`

func TestCATH225_UnforgeableMembersAreEachObjects(t *testing.T) {
	runGeneratedJS(t, cath225IDL, cath225Runner)
}

// A static member is the interface object's, and the mark is of no use on it,
// nor on a regular one of its name.
func TestCATH225_NotOnAStaticMember(t *testing.T) {
	src := bindingSource(t, `[Exposed=Window] interface A { [LegacyUnforgeable] static undefined f(); undefined f(); };`)
	if !strings.Contains(src, `i.StaticOperation("f", 0,`) || !strings.Contains(src, `rt.Operation(i, "f", 0,`) || strings.Contains(src, "Unforgeable") {
		t.Errorf("a static operation is given as:\n%s", src)
	}
}
