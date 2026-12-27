package codegen_test

import "testing"

// CATH-234: a DOMString is UTF-16 code units, and a surrogate in it that is not
// half of a pair reaches the engine and comes back to the script. A USVString
// has U+FFFD in its place, and so has the name of a property.

const cath234IDL = `
typedef (DOMString or long) Name;
dictionary Init { DOMString text = ""; USVString url = ""; };
callback Told = DOMString (DOMString text);
[Exposed=Window]
interface Page {
  attribute DOMString title;
  attribute USVString url;
  [LegacyNullToEmptyString] attribute USVString base;
  [Reflect] attribute DOMString id;
  [Reflect=id] attribute USVString idURL;
  [LegacyNullToEmptyString] attribute DOMString text;
  stringifier;
  DOMString same(DOMString text);
  USVString sameURL(USVString url);
  DOMString? maybe(DOMString? text);
  DOMString all(DOMString... texts);
  sequence<DOMString> list(sequence<DOMString> texts);
  record<DOMString, DOMString> bag(record<DOMString, DOMString> texts);
  Name either(Name name);
  DOMString ofInit(Init init);
  DOMString urlOfInit(Init init);
  DOMString tell(Told told, DOMString text);
};
[Exposed=Window]
interface Store {
  readonly attribute unsigned long length;
  getter DOMString? getItem(DOMString name);
  setter undefined setItem(DOMString name, DOMString value);
  deleter undefined removeItem(DOMString name);
};
`

const cath234Runner = `package gen

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

type fakePage struct{ title, url, text, id, base string }

func (p *fakePage) BaseAttr() string     { return p.base }
func (p *fakePage) SetBaseAttr(v string) { p.base = v }

type fakeStore map[string]string

func (s fakeStore) LengthAttr() uint32 { return uint32(len(s)) }
func (s fakeStore) Named(name string) *string {
	if v, ok := s[name]; ok {
		return &v
	}
	return nil
}
func (s fakeStore) SetNamed(name, v string) { s[name] = v }
func (s fakeStore) DeleteNamed(name string) { delete(s, name) }
func (s fakeStore) SupportedNames() []string {
	return slices.Sorted(maps.Keys(s))
}

func (p *fakePage) TitleAttr() string       { return p.title }
func (p *fakePage) SetTitleAttr(v string)   { p.title = v }
func (p *fakePage) UrlAttr() string         { return p.url }
func (p *fakePage) SetUrlAttr(v string)     { p.url = v }
func (p *fakePage) TextAttr() string        { return p.text }
func (p *fakePage) SetTextAttr(v string)    { p.text = v }
func (p *fakePage) String() string          { return p.title }
func (p *fakePage) Same(s string) string    { return s }
func (p *fakePage) SameURL(s string) string { return s }
func (p *fakePage) Maybe(s *string) *string { return s }
func (p *fakePage) All(s ...string) string  { return strings.Join(s, "") }
func (p *fakePage) List(s []string) []string { return s }
func (p *fakePage) Bag(s map[string]string) map[string]string { return s }
func (p *fakePage) Either(v any) any        { return v }
func (p *fakePage) OfInit(i Init) string    { return *i.Text }
func (p *fakePage) UrlOfInit(i Init) string { return *i.Url }
func (p *fakePage) Tell(f Told, s string) string { return f.Call(s) }

func (p *fakePage) GetAttribute(string) (string, bool) { return p.id, true }
func (p *fakePage) SetAttribute(_, v string)           { p.id = v }
func (p *fakePage) HasAttribute(string) bool           { return true }
func (p *fakePage) RemoveAttribute(string)             {}

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	vm.Set("page", jsbinding.WrapAs[Page](ctx, &fakePage{}))
	vm.Set("store", jsbinding.WrapAs[Store](ctx, &fakeStore{}))
	if _, err := vm.RunString("var S = 'a\\ud800', U = 'a\\ufffd'"); err != nil {
		t.Fatal(err)
	}
	for _, js := range []string{
		"page.title = S; page.title === S && String(page) === S",
		"page.text = S; page.text === S",
		"page.id = S; page.id === S",
		"page.url = S; page.url === U",
		"page.base = S; page.base === U && (page.base = null, page.base === '')",
		"page.id = S; page.idURL === U",
		// The name of a property is the same whether an operation or the
		// property is asked for it.
		"store.setItem(S, S); store.getItem(S) === S && store[S] === S && S in store",
		"Object.keys(store).join() === U && store.getItem(Object.keys(store)[0]) === S && JSON.stringify(Object.entries(store)).length > 2",
		"Object.keys(store).forEach(function (name) { store.removeItem(name) }); store.length === 0",
		"page.same(S) === S && page.same('\\udc00\\ud800') === '\\udc00\\ud800'",
		"page.sameURL(S) === U && page.sameURL('\\ud83d\\ude00') === '\\ud83d\\ude00'",
		"page.maybe(S) === S && page.maybe(null) === null",
		"page.all('\\ud83d', '\\ude00') === '\\ud83d\\ude00'",
		"page.list([S])[0] === S",
		"Object.keys(page.bag({[S]: S})).join() === S && page.bag({[S]: S})[S] === S",
		"Object.keys(page.bag({'\\ud800': 1, '\\ud801': 2})).length === 2",
		"page.either(S) === S",
		"page.ofInit({text: S}) === S",
		"page.urlOfInit({url: S}) === U",
		"var heard; page.tell(function (s) { heard = s; return s + '\\udfff' }, S) === S + '\\udfff' && heard === S",
	} {
		holds(t, vm, js)
	}
}
` + "\n"

func TestCATH234_AnUnpairedSurrogateGoesThroughAndBack(t *testing.T) {
	runGeneratedJS(t, cath234IDL, cath234Runner)
}
