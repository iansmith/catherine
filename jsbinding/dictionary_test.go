package jsbinding_test

import (
	"fmt"
	"testing"

	"github.com/dop251/goja"

	"github.com/iansmith/catherine/jsbinding"
)

// CATH-153: a dictionary is converted member by member. These are the
// functions a generated dictionary's conversion is written with.

// point is a dictionary as the generator declares one: a required member is
// its type, and any other a pointer to it.
type (
	point struct {
		Tag  *string
		X    *int32
		Y    int32
		Size *size
		Fill *size
	}
	size struct{ W *int32 }
)

func pointFromJS(c *jsbinding.Ctx, v goja.Value) (p point) {
	obj := jsbinding.DictionaryObject(c, v, "Point")
	p.Fill = jsbinding.MemberOrEmpty(c, obj, "fill", sizeFromJS)
	p.Size = jsbinding.Member(c, obj, "size", sizeFromJS)
	p.Tag = jsbinding.MemberOr(c, obj, "tag", jsbinding.ToDOMString[string], "t")
	p.X = jsbinding.Member(c, obj, "x", jsbinding.ToInteger[int32])
	p.Y = jsbinding.RequiredMember(c, obj, "Point", "y", jsbinding.ToInteger[int32])
	return p
}

func sizeFromJS(c *jsbinding.Ctx, v goja.Value) (s size) {
	obj := jsbinding.DictionaryObject(c, v, "Size")
	s.W = jsbinding.MemberOr(c, obj, "w", jsbinding.ToInteger[int32], 1)
	return s
}

// shown is a member as the engine has it: "unset" for one that is not there.
func shown[T any](p *T) string {
	if p == nil {
		return "unset"
	}
	return fmt.Sprint(*p)
}

func (s size) String() string { return "{w=" + shown(s.W) + "}" }

func whichPoint(c *jsbinding.Ctx, v goja.Value) string {
	p := pointFromJS(c, v)
	return fmt.Sprintf("tag=%s x=%s y=%d size=%s fill=%s", shown(p.Tag), shown(p.X), p.Y, shown(p.Size), shown(p.Fill))
}

func TestDictionaryObject(t *testing.T) {
	checkConversion(t, "the dictionary point", whichPoint,
		row{"({ y: 2 })", `"tag=t x=unset y=2 size=unset fill={w=1}"`},
		row{"({ y: '2', x: 1.9, tag: 5 })", `"tag=5 x=1 y=2 size=unset fill={w=1}"`},
		// A member that is undefined is not there; one that is null is.
		row{"({ y: 2, x: undefined, tag: undefined })", `"tag=t x=unset y=2 size=unset fill={w=1}"`},
		row{"({ y: 2, x: null, tag: null })", `"tag=null x=0 y=2 size=unset fill={w=1}"`},
		// A member that is a dictionary, and one whose default is {}.
		row{"({ y: 2, size: {}, fill: { w: 7 } })", `"tag=t x=unset y=2 size={w=1} fill={w=7}"`},
		row{"({ y: 2, size: null, fill: null })", `"tag=t x=unset y=2 size={w=1} fill={w=1}"`},
		row{"({ y: 2, size: 5 })", "TypeError"},
		row{"({ y: 2, fill: 'x' })", "TypeError"},
		// Read from whatever object it is, inherited properties included.
		row{"Object.create({ y: 3 })", `"tag=t x=unset y=3 size=unset fill={w=1}"`},
		row{"Object.assign([], { y: 4 })", `"tag=t x=unset y=4 size=unset fill={w=1}"`},
		row{"Object.assign(function () {}, { y: 5 })", `"tag=t x=unset y=5 size=unset fill={w=1}"`},
		row{"new Proxy({}, { get: function (o, k) { return k === 'y' ? 6 : undefined } })", `"tag=t x=unset y=6 size=unset fill={w=1}"`},
		// The required member.
		row{"({})", "TypeError"},
		row{"({ y: undefined })", "TypeError"},
		row{"null", "TypeError"},
		row{"undefined", "TypeError"},
		// What is no object.
		row{"5", "TypeError"},
		row{"'y'", "TypeError"},
		row{"true", "TypeError"},
		row{"Symbol()", "TypeError"},
		row{"10n", "TypeError"},
		// What a getter throws, and what a member's conversion throws.
		row{"({ get y() { throw new RangeError('no') } })", "threw RangeError: no"},
		row{"({ y: Symbol() })", "TypeError"},
	)
	// With no required member, null and undefined are the dictionary with
	// nothing given.
	checkConversion(t, "the dictionary size", func(c *jsbinding.Ctx, v goja.Value) string {
		return sizeFromJS(c, v).String()
	},
		row{"null", `"{w=1}"`},
		row{"undefined", `"{w=1}"`},
		row{"({})", `"{w=1}"`},
		row{"({ w: 3 })", `"{w=3}"`},
		row{"3", "TypeError"},
	)
}

// The members are read in the order the conversion asks for them, each once, and none
// after one that throws.
func TestDictionaryObject_ReadsEachMemberOnceInOrder(t *testing.T) {
	const reads = `(function (throwsAt) {
		var seen = [], o = {};
		['y', 'x', 'tag', 'size', 'fill'].forEach(function (k) {
			Object.defineProperty(o, k, { get: function () { seen.push(k); if (k === throwsAt) throw new RangeError(k); return k === 'y' ? 1 : undefined } });
		});
		try { convert(o) } catch (e) {}
		return seen.join(',');
	})`
	ctx := newCtx()
	vm := ctx.VM()
	vm.Set("convert", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(whichPoint(ctx, call.Argument(0)))
	})
	for js, want := range map[string]string{
		reads + "()":      "fill,size,tag,x,y",
		reads + "('tag')": "fill,size,tag",
	} {
		got, err := vm.RunString(js)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != want {
			t.Errorf("read %s, want %s", got, want)
		}
	}
}
