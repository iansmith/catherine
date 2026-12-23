package codegen_test

import "testing"

// CATH-145: a record the engine returns is a plain object whose values are
// converted as results of the record's value type are: an interface value is
// its wrapper, a DOMException the runtime's exception. Each was whatever goja
// makes of a Go value, an object with the Go methods as properties.

const cath145IDL = `
[Exposed=Window]
interface DOMException {
  constructor(optional DOMString message = "", optional DOMString name = "Error");
  readonly attribute DOMString name;
  readonly attribute DOMString message;
  readonly attribute unsigned short code;
};
enum Speed { "fast", "slow" };
[Exposed=Window]
interface Node {
  readonly attribute DOMString tag;
};
[Exposed=Window]
interface Doc {
  readonly attribute Node body;
  record<DOMString, Node> byName();
  record<DOMString, DOMException> errors();
  record<DOMString, Node>? maybe(boolean some);
  record<USVString, Speed> speeds();
  record<DOMString, sequence<Node>> lists();
  record<DOMString, record<DOMString, long>> counts();
  sequence<record<DOMString, Node>> groups();
  readonly attribute record<DOMString, Node> named;
};
`

const cath145Runner = `package gen

import (
	"testing"

	"github.com/dop251/goja"
)

type fakeNode struct{ tag string }

func (n *fakeNode) TagAttr() string { return n.tag }

type fakeException struct{ name, message string }

func (e *fakeException) NameAttr() string    { return e.name }
func (e *fakeException) MessageAttr() string { return e.message }
func (e *fakeException) CodeAttr() uint16    { return 0 }

type fakeDoc struct {
	body, head *fakeNode
	gone       *fakeException
}

func (d *fakeDoc) BodyAttr() Node { return d.body }
func (d *fakeDoc) ByName() map[string]Node {
	return map[string]Node{"body": d.body, "head": d.head, "none": nil}
}
func (d *fakeDoc) Errors() map[string]DOMException {
	return map[string]DOMException{"gone": d.gone, "stopped": &fakeException{"AbortError", "stopped"}}
}
func (d *fakeDoc) Maybe(some bool) map[string]Node {
	if !some {
		return nil
	}
	return map[string]Node{}
}
func (d *fakeDoc) Speeds() map[string]Speed { return map[string]Speed{"a": SpeedFast, "b": SpeedSlow} }
func (d *fakeDoc) Lists() map[string][]Node {
	return map[string][]Node{"both": {d.body, d.head}, "none": nil}
}
func (d *fakeDoc) Counts() map[string]map[string]int32 {
	return map[string]map[string]int32{"x": {"b": 2, "a": 1}}
}
func (d *fakeDoc) Groups() []map[string]Node {
	return []map[string]Node{{"body": d.body}, {"head": d.head}}
}
func (d *fakeDoc) NamedAttr() map[string]Node { return map[string]Node{"body": d.body} }

func TestE2E(t *testing.T) {
	vm := goja.New()
	ctx := Register(vm, e2eEnv{})
	d := &fakeDoc{body: &fakeNode{"body"}, head: &fakeNode{"head"}, gone: &fakeException{"NotFoundError", "gone"}}
	vm.Set("doc", ctx.Wrap(d, func() goja.DynamicObject { return newDocBinding(ctx, d) }))

	for _, js := range []string{
		// A plain object with a property for each entry.
		"Object.getPrototypeOf(doc.byName()) === Object.prototype",
		"Object.keys(doc.byName()).join() === 'body,head,none'",
		// A value is the interface's wrapper: it has the interface's members,
		// and is the object the same engine object is anywhere else.
		"doc.byName().body.tag === 'body' && doc.byName().head.tag === 'head'",
		"doc.byName().body === doc.body",
		"doc.byName().head === doc.byName().head",
		"doc.byName().none === null",
		// Not an object with the Go methods on it.
		"doc.byName().body.TagAttr === undefined",
		// A DOMException is the runtime's exception.
		"doc.errors().gone instanceof DOMException && doc.errors().gone instanceof Error",
		"doc.errors().gone.name === 'NotFoundError' && doc.errors().gone.message === 'gone' && doc.errors().gone.code === 8",
		"doc.errors().gone === doc.errors().gone",
		"doc.errors().stopped.name === 'AbortError' && doc.errors().stopped.code === 20",
		// A nullable record that is nil is null, and one that is empty an
		// object with no properties.
		"doc.maybe(false) === null",
		"doc.maybe(true) !== null && Object.keys(doc.maybe(true)).length === 0",
		// An enum is a string.
		"typeof doc.speeds().a === 'string' && doc.speeds().a === 'fast' && doc.speeds().b === 'slow'",
		// A sequence inside a record, a record inside a record, and a record
		// inside a sequence.
		"Array.isArray(doc.lists().both) && doc.lists().both[0] === doc.body && doc.lists().both[1].tag === 'head'",
		"Array.isArray(doc.lists().none) && doc.lists().none.length === 0",
		"JSON.stringify(doc.counts()) === '{\"x\":{\"a\":1,\"b\":2}}'",
		"doc.groups().length === 2 && doc.groups()[0].body === doc.body && doc.groups()[1].head.tag === 'head'",
		// An attribute's value as an operation's result.
		"doc.named.body === doc.body",
		// The object is the script's own.
		"(function () { var r = doc.byName(); r.body = 1; delete r.head; return doc.byName().body === doc.body && 'head' in doc.byName() })()",
	} {
		holds(t, vm, js)
	}
}
` + "\n"

func TestCATH145_ARecordTheEngineReturnsEndToEnd(t *testing.T) {
	runGeneratedJS(t, cath145IDL, cath145Runner)
}
