package jsbinding_test

import (
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-154: a dictionary the engine returns, a Go struct whose fields are
// tagged with the names IDL gives its members, is a new plain JavaScript
// object with a property for each member that is set, named as IDL names it.
// It was whatever goja makes of a Go struct: an object standing for the
// struct, its properties named as the Go fields are, one for every field.

// The shapes the generator gives a dictionary: a required member is a field
// of its type, any other a pointer to one, and the dictionary it inherits
// from is embedded.
type (
	DictInner struct {
		Depth *int32 `json:"depth,omitempty"`
	}
	DictBase struct {
		Tag *string `json:"tag,omitempty"`
		On  bool    `json:"on"`
	}
	DictDerived struct {
		DictBase
		Extra *int32  `json:"extra,omitempty"`
		Alpha *string `json:"alpha,omitempty"`
	}
	DictOpts struct {
		Name   string                `json:"name"`
		Level  *uint8                `json:"level,omitempty"`
		Mode   *mode                 `json:"mode,omitempty"`
		Node   *element              `json:"node,omitempty"`
		Nums   *[]float64            `json:"nums,omitempty"`
		Inner  *DictInner            `json:"inner,omitempty"`
		Label  **string              `json:"label,omitempty"`
		Inners *[]DictInner          `json:"inners,omitempty"`
		ByName *map[string]DictInner `json:"byName,omitempty"`
		Data   *any                  `json:"data,omitempty"`
	}
	DictEmpty struct{}
	DictLoop  struct {
		N    int32     `json:"n"`
		Next *DictLoop `json:"next,omitempty"`
	}
	DictTree struct {
		Kids *[]DictTree `json:"kids,omitempty"`
		Data *any        `json:"data,omitempty"`
	}
	DictOfBase struct {
		DictBase
		Parent *DictBase `json:"parent,omitempty"`
	}
)

const plainObject = "x !== null && typeof x === 'object' && Object.getPrototypeOf(x) === Object.prototype"

func TestWrap_ADictionaryIsAPlainObjectOfItsMembers(t *testing.T) {
	ctx := domCtx()
	node := &mute{id: 1}
	opts := DictOpts{
		Name:   "n",
		Level:  new(uint8(7)),
		Mode:   new(mode("closed")),
		Node:   new(element(node)),
		Nums:   &[]float64{1, 2.5},
		Inner:  &DictInner{Depth: new(int32(1))},
		Label:  new((*string)(nil)),
		Inners: &[]DictInner{{Depth: new(int32(2))}, {}},
		ByName: &map[string]DictInner{"a": {Depth: new(int32(3))}},
		Data:   new(any("d")),
	}
	x := jsbinding.WrapAs(ctx, opts)
	for _, js := range []string{
		plainObject,
		// A property for each member, by the name IDL gives it, in the order
		// of the names.
		"Object.keys(x).join() === 'byName,data,inner,inners,label,level,mode,name,node,nums'",
		"x.Name === undefined && x.Level === undefined",
		// Each value is what a result of its type is.
		"x.name === 'n' && x.level === 7 && x.mode === 'closed' && x.data === 'd'",
		"Array.isArray(x.nums) && x.nums.join() === '1,2.5'",
		"Object.getPrototypeOf(x.inner) === Object.prototype && x.inner.depth === 1",
		// A nullable member that is set to null is there, and is null.
		"x.label === null && 'label' in x",
		// A dictionary in a sequence, and one in a record.
		"x.inners.length === 2 && x.inners[0].depth === 2 && Object.keys(x.inners[1]).length === 0",
		"Object.getPrototypeOf(x.inners[1]) === Object.prototype",
		"Object.keys(x.byName).join() === 'a' && x.byName.a.depth === 3",
		// Each is an own data property that can be written, listed and removed.
		`(function () {
			var d = Object.getOwnPropertyDescriptor(x, 'name')
			return d.value === 'n' && d.writable && d.enumerable && d.configurable && !('get' in d)
		})()`,
		"(function () { x.name = 'z'; x.more = 1; return x.name === 'z' && x.more === 1 && delete x.level && !('level' in x) })()",
	} {
		isTrueOf(t, ctx, x, js)
	}
	// An interface member is the wrapper the object has anywhere else.
	if !x.ToObject(ctx.VM()).Get("node").SameAs(jsbinding.WrapAs[element](ctx, node)) {
		t.Error("an interface member of a dictionary is not the wrapper the object has elsewhere")
	}
	// The dictionary returned again is another object, unchanged by what a
	// script did to the first.
	again := jsbinding.WrapAs(ctx, opts)
	if again.SameAs(x) {
		t.Error("a dictionary returned again is the same object")
	}
	isTrueOf(t, ctx, again, "x.name === 'n' && x.level === 7 && !('more' in x)")
	if !again.ToObject(ctx.VM()).Get("node").SameAs(x.ToObject(ctx.VM()).Get("node")) {
		t.Error("the interface member of a dictionary returned again is another wrapper")
	}
}

func TestWrap_ADictionaryMemberThatIsNotSetHasNoProperty(t *testing.T) {
	ctx := newCtx()
	x := jsbinding.WrapAs(ctx, DictOpts{Name: "n"})
	isTrueOf(t, ctx, x, plainObject)
	isTrueOf(t, ctx, x, "Object.getOwnPropertyNames(x).join() === 'name' && !('level' in x) && x.node === undefined")
	// A required member is there whatever its value.
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, DictBase{}), "Object.keys(x).join() === 'on' && x.on === false")
	// A dictionary with no members, and one none of whose members is set.
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, DictEmpty{}), plainObject+" && Object.keys(x).length === 0")
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, DictInner{}), plainObject+" && Object.keys(x).length === 0")
}

// The members of the dictionary it inherits from come first, and each
// dictionary's own in the order of their names.
func TestWrap_AnInheritedDictionarysMembersComeFirst(t *testing.T) {
	ctx := newCtx()
	x := jsbinding.WrapAs(ctx, DictDerived{
		DictBase: DictBase{Tag: new("t"), On: true},
		Extra:    new(int32(2)),
		Alpha:    new("a"),
	})
	isTrueOf(t, ctx, x, plainObject)
	isTrueOf(t, ctx, x, "Object.keys(x).join() === 'on,tag,alpha,extra'")
	isTrueOf(t, ctx, x, "x.on === true && x.tag === 't' && x.alpha === 'a' && x.extra === 2 && x.DictBase === undefined")
}

// A nullable dictionary is a pointer to one, and one held as nothing in
// particular (a union's member, `any`) is a dictionary all the same.
func TestWrap_ADictionaryBehindAPointerOrHeldAsAny(t *testing.T) {
	ctx := newCtx()
	inner := DictInner{Depth: new(int32(4))}
	const isInner = plainObject + " && Object.keys(x).join() === 'depth' && x.depth === 4"
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, &inner), isInner)
	isTrueOf(t, ctx, jsbinding.WrapAs[*DictInner](ctx, nil), "x === null")
	isTrueOf(t, ctx, ctx.WrapAny(inner), isInner)
	isTrueOf(t, ctx, ctx.WrapAny(&inner), isInner)
	isTrueOf(t, ctx, ctx.WrapAny([]any{inner, "s"}), "x[0].depth === 4 && Object.getPrototypeOf(x[0]) === Object.prototype && x[1] === 's'")
	isTrueOf(t, ctx, jsbinding.WrapNullable(ctx, []DictInner{inner}), "x.length === 1 && x[0].depth === 4")
	// A pointer to one is not remembered: each time it is a new object.
	if jsbinding.WrapAs(ctx, &inner).SameAs(jsbinding.WrapAs(ctx, &inner)) {
		t.Error("a dictionary behind a pointer returned again is the same object")
	}
}

// A struct that is no dictionary (a field has no member's name, or cannot be
// read) is left as it was: what goja makes of it.
func TestWrap_AStructThatIsNoDictionaryIsLeftToGoja(t *testing.T) {
	ctx := newCtx()
	type untagged struct {
		Name  string `json:"name"`
		Other int
	}
	type hidden struct {
		Name string `json:"name"`
		n    int
	}
	type skipped struct {
		Name string `json:"-"`
	}
	for _, v := range []any{untagged{Name: "n"}, &untagged{Name: "n"}, hidden{Name: "n", n: 1}, skipped{Name: "n"}} {
		isTrueOf(t, ctx, ctx.WrapAny(v), "x.Name === 'n' && x.name === undefined")
	}
}

// A dictionary reached again from inside itself, through the pointer an
// optional member is, has no JavaScript value: the script gets a TypeError,
// and the program goes on.
func TestWrap_ADictionaryThatHoldsItself(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	loop := &DictLoop{N: 1}
	loop.Next = &DictLoop{N: 2, Next: loop}
	if err := vm.Set("make", func(goja.FunctionCall) goja.Value { return jsbinding.WrapAs(ctx, loop) }); err != nil {
		t.Fatal(err)
	}
	const refused = "(function () { try { make() } catch (e) { return e instanceof TypeError } return false })()"
	isTrue(t, vm, refused)
	// Through a sequence it holds, through a value it holds as nothing in
	// particular, and a sequence that holds itself.
	kids := []DictTree{{}}
	kids[0].Kids = &kids
	var data any
	held := DictTree{Data: &data}
	data = held
	list := []any{int32(1), nil}
	list[1] = list
	for _, loop := range []any{DictTree{Kids: &kids}, held, list} {
		if err := vm.Set("make", func(goja.FunctionCall) goja.Value { return ctx.WrapAny(loop) }); err != nil {
			t.Fatal(err)
		}
		isTrue(t, vm, refused)
	}
	// A member that points at the dictionary's own inherited part is at the
	// dictionary's address and is not the dictionary.
	own := &DictOfBase{DictBase: DictBase{On: true}}
	own.Parent = &own.DictBase
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, own), "x.on === true && x.parent.on === true && !('parent' in x.parent)")
	// The same dictionary twice, and not inside itself, is no loop; and one
	// is converted as before after one was refused.
	twice := &DictLoop{N: 3}
	isTrueOf(t, ctx, ctx.WrapAny([]any{twice, twice, &DictLoop{N: 4, Next: twice}}),
		"x[0].n === 3 && x[1].n === 3 && x[0] !== x[1] && x[2].next.n === 3 && !('next' in x[0])")
}

// A sequence that begins where one around it does is not that sequence: a
// part of a sequence held by a later element of it comes to an end, and is
// converted.
func TestWrap_APartOfASequenceInsideItIsNoLoop(t *testing.T) {
	ctx := newCtx()
	list := []any{int32(1), nil}
	list[1] = list[:1]
	isTrueOf(t, ctx, ctx.WrapAny(list), "JSON.stringify(x) === '[1,[1]]'")

	type step struct {
		N    int32  `json:"n"`
		Prev []step `json:"prev"`
	}
	steps := []step{{N: 1}, {N: 2}, {N: 3}}
	steps[1].Prev = steps[:1]
	steps[2].Prev = steps[:2]
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, steps),
		`JSON.stringify(x) === '[{"n":1,"prev":[]},{"n":2,"prev":[{"n":1,"prev":[]}]},{"n":3,"prev":[{"n":1,"prev":[]},{"n":2,"prev":[{"n":1,"prev":[]}]}]}]'`)

	// One that holds a part of itself in that part has no end, whatever the
	// length it is held at.
	vm := ctx.VM()
	loop := []any{nil, int32(2)}
	loop[0] = loop[:1]
	if err := vm.Set("make", func(goja.FunctionCall) goja.Value { return ctx.WrapAny(loop) }); err != nil {
		t.Fatal(err)
	}
	isTrue(t, vm, "(function () { try { make() } catch (e) { return e instanceof TypeError } return false })()")
}

// withMethod and itsPointer are structs an engine wrote, each with a method: a
// dictionary's struct has none.
type (
	withMethod struct {
		ID string `json:"id"`
	}
	itsPointer struct{}
)

func (withMethod) Hello() string  { return "hello" }
func (*itsPointer) Hello() string { return "hello" }

// A struct with a method is an engine's object and no dictionary, though
// every field of it has a member's name or it has no field at all: it stays
// what goja makes of it, its methods there to call.
func TestWrap_AStructWithAMethodIsNoDictionary(t *testing.T) {
	ctx := newCtx()
	for _, v := range []any{withMethod{ID: "a"}, &withMethod{ID: "a"}} {
		isTrueOf(t, ctx, ctx.WrapAny(v), "x.Hello() === 'hello' && x.ID === 'a' && x.id === undefined")
	}
	isTrueOf(t, ctx, ctx.WrapAny(&itsPointer{}), "x.Hello() === 'hello'")
}

// A required member is there whatever it holds: one whose type is nullable,
// a pointer with no omitempty, is null where the pointer is nil, and a
// sequence or a record that is nil has nothing in it.
func TestWrap_ARequiredMemberThatHoldsNothingIsStillThere(t *testing.T) {
	ctx := newCtx()
	type required struct {
		Count *int32            `json:"count"`
		Inner *DictInner        `json:"inner"`
		Node  *element          `json:"node"`
		Nums  []float64         `json:"nums"`
		Names map[string]string `json:"names"`
		Data  any               `json:"data"`
	}
	isTrueOf(t, ctx, jsbinding.WrapAs(ctx, required{}),
		`JSON.stringify(x) === '{"count":null,"data":null,"inner":null,"names":{},"node":null,"nums":[]}'`)
}

// What a dictionary's struct embeds is the struct of the dictionary it
// inherits from, as it is and by no other name: a struct that embeds anything
// else is no dictionary.
func TestWrap_AStructThatEmbedsWhatIsNoDictionaryIsLeftToGoja(t *testing.T) {
	ctx := newCtx()
	type plain struct{ Other int }
	type embedsPlain struct {
		plain
		Name string `json:"name"`
	}
	type Plain struct{ Other int }
	type embedsNoDictionary struct {
		Plain
		Name string `json:"name"`
	}
	type embedsTagged struct {
		DictBase `json:"base"`
		Name     string `json:"name"`
	}
	type embedsPointer struct {
		*DictBase
		Name string `json:"name"`
	}
	for _, v := range []any{
		embedsPlain{Name: "n"}, embedsNoDictionary{Name: "n"}, embedsTagged{Name: "n"},
		embedsPointer{DictBase: &DictBase{}, Name: "n"},
	} {
		isTrueOf(t, ctx, ctx.WrapAny(v), "x.Name === 'n' && x.name === undefined")
	}
}

// A record that holds itself has no end either.
func TestWrap_ARecordThatHoldsItself(t *testing.T) {
	ctx := newCtx()
	vm := ctx.VM()
	rec := map[string]any{"n": int32(1)}
	rec["self"] = rec
	if err := vm.Set("make", func(goja.FunctionCall) goja.Value { return ctx.WrapAny(rec) }); err != nil {
		t.Fatal(err)
	}
	isTrue(t, vm, "(function () { try { make() } catch (e) { return e instanceof TypeError } return false })()")
	// The same record twice, side by side, is no loop.
	side := map[string]any{"n": int32(1)}
	isTrueOf(t, ctx, ctx.WrapAny(map[string]any{"a": side, "b": side}), "x.a.n === 1 && x.b.n === 1")
}
