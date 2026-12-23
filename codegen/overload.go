package codegen

import (
	"fmt"
	"slices"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// Which overload a call reaches, as Web IDL's overload resolution algorithm
// has it. The overloads that accept the number of arguments given are told
// apart by the value of one argument, the one at the distinguishing argument
// index, and the algorithm asks of that value a fixed list of things in a
// fixed order: is it undefined, is it null, is it a platform object of an
// interface one of the overloads takes, and so on down to "anything else is a
// string". The generator knows the overloads, so it emits only the questions
// some overload has a type for (resolutionTests), in that order.
//
// The validator has a distinguishability check too (webidl/validate.go). That
// one is webidl2.js's, over one file's definitions; this one is the
// specification's table over the merged IR, and it needs the categories
// themselves, which say what to ask at run time.

// typeCategory is where a type falls in Web IDL's distinguishability table.
// The order is the table's, which toldFrom goes by.
type typeCategory int

const (
	catAny        typeCategory = iota // any, a promise: nothing tells it from another type
	catUndefined                      // undefined
	catBoolean                        // boolean
	catNumeric                        // the integer and floating point types
	catBigInt                         // bigint
	catString                         // the string types, and an enum
	catObject                         // object
	catSymbol                         // symbol
	catInterface                      // interface-like: an interface, a buffer source type
	catCallback                       // a callback function
	catDictionary                     // dictionary-like: a dictionary, a record, a callback interface
	catSequence                       // sequence-like: a sequence, a frozen array
)

// memberType is one type a value of an argument may be of: the argument's
// type, or one flattened member of it where it is a union, in either case
// without its being nullable.
type memberType struct {
	cat typeCategory
	// name is the IDL name of an interface-like type, and goType the Go type
	// of an interface: "" for a buffer source type, which has none, and for a
	// name the IR does not define. def is the interface's definition, where
	// there is one.
	name, goType string
	def          *webidl.MergedDef
	bufferSource bool // one of webidl.BufferSourceTypes
	dictionary   bool // a dictionary itself, which null and undefined are values of
	// A callback function with [LegacyTreatNonObjectAsNull], which takes any
	// value and so is not told from a dictionary.
	nonObjectAsNull bool
	// of is the type itself, and on the extended attributes it has where it
	// is written, its own and those of the typedefs that lead to it: what a
	// value of it is converted by (unionConversion).
	of *webidl.IDLType
	on []*webidl.ExtAttr
}

// argType is an argument's type as overload resolution sees it.
type argType struct {
	members  []memberType
	nullable bool // it includes a nullable type: null and undefined are values of it
}

// names reports whether a member of a is the type called name.
func (a argType) names(name string) bool {
	return slices.ContainsFunc(a.members, func(m memberType) bool { return m.name == name })
}

// argTypeOf is t as overload resolution sees it: followed through its
// typedefs, a union flattened into its members.
func argTypeOf(t *webidl.IDLType, tm typemap.Mapper) argType {
	var a argType
	a.add(t, tm, nil)
	return a
}

// add adds t's member types to a. within is the unions t is a member of, each
// by its first member, so that one defined as a member of itself comes to an
// end.
func (a *argType) add(t *webidl.IDLType, tm typemap.Mapper, within []*webidl.IDLType) {
	u, nullable := tm.NonNull(t)
	if u == nil {
		return
	}
	a.nullable = a.nullable || nullable
	if !u.Union {
		m := memberTypeOf(u, tm)
		m.of, m.on = u, tm.TypeExtAttrs(t)
		a.members = append(a.members, m)
		return
	}
	// A union is known by its first member: NonNull gives a nullable one as a
	// copy of itself.
	if len(u.Subtypes) == 0 || slices.Contains(within, u.Subtypes[0]) {
		return
	}
	for _, sub := range u.Subtypes {
		a.add(sub, tm, append(within, u.Subtypes[0]))
	}
}

// memberTypeOf is the member type u is: u being no union, not nullable, and
// what its typedefs lead to.
func memberTypeOf(u *webidl.IDLType, tm typemap.Mapper) memberType {
	switch {
	case u.Generic == "":
	case u.IsSequenceLike():
		return memberType{cat: catSequence}
	case u.Generic == "record":
		return memberType{cat: catDictionary}
	default:
		// A promise is told from nothing. Nor is an async sequence here: the
		// validator does not accept one as an argument's type.
		return memberType{cat: catAny}
	}
	switch u.Base {
	case "any":
		return memberType{cat: catAny}
	case "undefined", "void":
		return memberType{cat: catUndefined}
	case "bigint":
		return memberType{cat: catBigInt}
	case "object":
		return memberType{cat: catObject}
	case "symbol":
		return memberType{cat: catSymbol}
	}
	// A buffer source type is interface-like, and has no definition: a value
	// is of one by what the language says it is.
	if slices.Contains(webidl.BufferSourceTypes, u.Base) {
		return memberType{cat: catInterface, name: u.Base, bufferSource: true}
	}
	held := goTypeOf(u, tm)
	switch classGoType(held) {
	case classString:
		return memberType{cat: catString}
	case classBoolean:
		return memberType{cat: catBoolean}
	case classNumber:
		return memberType{cat: catNumeric}
	}
	def, _ := tm.Definition(u)
	if def == nil {
		// A name the IR does not define is taken for an interface, which is
		// what most names are. Nothing is known of what implements it.
		return memberType{cat: catInterface, name: u.Base}
	}
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		if p.Variant == webidl.IfaceCallback {
			return memberType{cat: catDictionary}
		}
		return memberType{cat: catInterface, name: p.Name, goType: held, def: def}
	case *webidl.Enum:
		return memberType{cat: catString}
	case *webidl.Dictionary:
		return memberType{cat: catDictionary, dictionary: true}
	case *webidl.CallbackFunction:
		asNull := slices.ContainsFunc(p.ExtAttrs, func(ea *webidl.ExtAttr) bool { return ea.Name == "LegacyTreatNonObjectAsNull" })
		return memberType{cat: catCallback, nonObjectAsNull: asNull}
	}
	// A typedef that leads back to itself.
	return memberType{cat: catAny}
}

// has reports whether a value of a may be of a member type that is one of
// cats.
func (a argType) has(cats ...typeCategory) bool {
	return slices.ContainsFunc(a.members, func(m memberType) bool { return slices.Contains(cats, m.cat) })
}

// takesNull reports whether null and undefined are values of a, as the
// algorithm asks it: a includes a nullable type, or a dictionary.
func (a argType) takesNull() bool {
	return a.nullable || slices.ContainsFunc(a.members, func(m memberType) bool { return m.dictionary })
}

// toldFrom reports whether Web IDL tells a value of a from a value of b: the
// two types are distinguishable.
func (a argType) toldFrom(b argType) bool {
	if a.nullable && b.takesNull() || b.nullable && a.takesNull() {
		return false
	}
	for _, x := range a.members {
		for _, y := range b.members {
			if !x.toldFrom(y) {
				return false
			}
		}
	}
	return true
}

// toldFrom is the distinguishability table, for two types that are no union
// and not nullable.
func (x memberType) toldFrom(y memberType) bool {
	if x.cat > y.cat {
		x, y = y, x
	}
	if x.cat == y.cat {
		// Two of one category are not told apart, but for two interface-like
		// types that no object implements both of. Of two names nothing
		// defines that cannot be said: there is one test for both of them, is
		// it a platform object at all.
		return x.cat == catInterface && x.name != y.name && !x.inherits(y) && !y.inherits(x) && (x.known() || y.known())
	}
	// x comes before y in the table.
	switch x.cat {
	case catAny:
		return false
	case catUndefined:
		return y.cat != catDictionary
	case catObject:
		return y.cat == catSymbol
	case catCallback:
		return y.cat != catDictionary || !x.nonObjectAsNull
	}
	return true
}

// bufferTypes is Web IDL's buffer types: the buffer source types that are a
// buffer and not a view of one.
var bufferTypes = []string{"ArrayBuffer", "SharedArrayBuffer"}

// known reports whether something is known of the interface-like type x: it
// is a buffer source type, or an interface the IR defines.
func (x memberType) known() bool { return x.bufferSource || x.goType != "" }

// inherits reports whether the interface x inherits from the interface y, so
// that an object of x implements y too.
func (x memberType) inherits(y memberType) bool {
	if x.def == nil || y.def == nil {
		return false
	}
	// No further than a chain can be: Parent is nil at a cycle.
	for def := x.def.Parent; def != nil; def = def.Parent {
		if def == y.def {
			return true
		}
	}
	return false
}

// distinguishingIndex is the argument that tells apart sigs, each of which
// accepts n arguments: the lowest at which every two of them are told apart.
// Where there is none, Web IDL does not allow the overloads, and the index is
// the lowest at which the most pairs are told apart. -1 where no two are told
// apart at any, which is so of one overload and of none.
func distinguishingIndex(sigs []overloadSig, n int) int {
	d, best := -1, 0
	pairs := len(sigs) * (len(sigs) - 1) / 2
	for i := range n {
		apart := 0
		for j, a := range sigs {
			for _, b := range sigs[j+1:] {
				if a.typeAt(i).toldFrom(b.typeAt(i)) {
					apart++
				}
			}
		}
		if apart > best {
			d, best = i, apart
		}
		if apart == pairs {
			break
		}
	}
	return d
}

// overloadTest is one thing the algorithm asks of the value of the argument
// that tells the overloads apart, and the overload a call reaches where it is
// so.
type overloadTest struct {
	// conds is Go conditions on v, the value, any of which being true is the
	// answer yes.
	conds []string
	// ofObject is true of what only an object can be, so that asking whether
	// the value is an object at all makes it needless to ask.
	ofObject, isObject bool
	// alone is true of what no other test holds of too: null and undefined,
	// and a value that is no object. Where it leads is where the value goes
	// whatever is asked after it.
	alone bool
	sig   overloadSig
}

// resolutionTests is what a call with one of the numbers of arguments accept
// all accept does about the argument at d: the tests to make of its value, in
// order, the first that holds saying which overload is reached, and the
// overload for a value none holds of (nil where there is none, and the call is
// refused). ctx is the expression for the runtime context, which the tests
// are written against.
//
// The tests are the algorithm's steps, each left out where no overload has a
// type for it, and each naming the first overload declared that has. Web IDL
// allows no two that one step would both name, which dispatchOverloads reports
// where it finds them.
//
// The conversion to a union type asks the same things in the same order, of a
// value that is to be one of the union's members (unionConversion). It
// differs in two. There a buffer is of the buffer type it is, eachBuffer,
// where to overloads the two buffer types are one question. And there what is
// left for a numeric type, where bigint is a member too, is made a Number or
// a BigInt first: unionConversion writes that step itself.
func resolutionTests(ctx string, accept []overloadSig, d int, eachBuffer bool) (tests []overloadTest, otherwise *overloadSig) {
	first := func(is func(overloadSig) bool) *overloadSig {
		if i := slices.IndexFunc(accept, is); i >= 0 {
			return &accept[i]
		}
		return nil
	}
	withAny := func(cats ...typeCategory) *overloadSig {
		return first(func(s overloadSig) bool { return s.typeAt(d).has(cats...) })
	}
	ask := func(s *overloadSig, t overloadTest) {
		if s != nil {
			t.sig = *s
			tests = append(tests, t)
		}
	}
	kindIs := func(kind string) overloadTest {
		return overloadTest{conds: []string{fmt.Sprintf("%s.ArgKind(v) == rt.Kind%s", ctx, kind)}, alone: kind != "Object", isObject: kind == "Object"}
	}

	// undefined, for an argument that need not be given; then null and
	// undefined, for a type either is a value of.
	optional := first(func(s overloadSig) bool { return s.optionalAt(d) })
	ask(optional, overloadTest{conds: []string{"goja.IsUndefined(v)"}, alone: true})
	null := "goja.IsNull(v) || goja.IsUndefined(v)"
	if optional != nil {
		null = "goja.IsNull(v)"
	}
	ask(first(func(s overloadSig) bool { return s.typeAt(d).takesNull() }), overloadTest{conds: []string{null}, alone: true})

	// A platform object, by the interface it implements; then one of any, for
	// `object` and for an interface nothing is known of. Likewise an
	// ArrayBuffer, a DataView and a typed array, each by its own type.
	//
	// The two buffer types are one question to Web IDL, whether the object
	// has a buffer's data: which of them it is is the conversion's to refuse.
	// So an overload that takes one of them is asked for by the other's name
	// too, where no overload names the other. Two that each take one are told
	// apart by Web IDL, and each is asked for by its own.
	isBuffer := func(m memberType) bool { return slices.Contains(bufferTypes, m.name) }
	var unnamed []string
	for _, name := range bufferTypes {
		if !eachBuffer && !slices.ContainsFunc(accept, func(s overloadSig) bool { return s.typeAt(d).names(name) }) {
			unnamed = append(unnamed, name)
		}
	}
	var known, buffers []overloadTest
	for _, s := range accept {
		var ifaces, types []string
		for _, m := range s.typeAt(d).members {
			switch {
			case m.bufferSource:
				types = append(types, m.name)
			case m.cat == catInterface && m.goType != "":
				ifaces = append(ifaces, fmt.Sprintf("rt.Implements[%s](%s, v, %q)", m.goType, ctx, m.name))
			}
		}
		if len(ifaces) > 0 {
			known = append(known, overloadTest{conds: ifaces, ofObject: true, sig: s})
		}
		if slices.ContainsFunc(s.typeAt(d).members, isBuffer) {
			types = append(types, unnamed...)
		}
		if len(types) > 0 {
			cond := fmt.Sprintf("%s.IsBufferSource(v, %s)", ctx, quotedList(types))
			buffers = append(buffers, overloadTest{conds: []string{cond}, ofObject: true, sig: s})
		}
	}
	tests = append(tests, known...)
	ask(first(func(s overloadSig) bool {
		return slices.ContainsFunc(s.typeAt(d).members, func(m memberType) bool {
			return m.cat == catObject || m.cat == catInterface && !m.known()
		})
	}), overloadTest{conds: []string{ctx + ".IsPlatformObject(v)"}, ofObject: true})
	tests = append(tests, buffers...)
	ask(withAny(catObject), overloadTest{conds: []string{ctx + ".IsBufferSource(v)"}, ofObject: true})

	// A function, an object that can be iterated, and any other object.
	ask(withAny(catCallback, catObject), overloadTest{conds: []string{"rt.IsCallable(v)"}, ofObject: true})
	ask(withAny(catSequence), overloadTest{conds: []string{"rt.IsIterable(v)"}, ofObject: true})
	ask(withAny(catDictionary, catObject), kindIs("Object"))

	// A boolean, a number and a BigInt, each to its own type.
	ask(withAny(catBoolean), kindIs("Boolean"))
	ask(withAny(catNumeric), kindIs("Number"))
	ask(withAny(catBigInt), kindIs("BigInt"))

	// Any other value is converted: to a string where an overload takes one,
	// then to a number, a boolean, a BigInt, and last to `any`.
	for _, cat := range []typeCategory{catString, catNumeric, catBoolean, catBigInt, catAny} {
		if otherwise = withAny(cat); otherwise != nil {
			break
		}
	}
	return mergeTests(tests, otherwise), otherwise
}

// mergeTests is tests with nothing asked that need not be: no test for the
// overload a value reaches anyway (one at the end, or one that holds of
// nothing another test holds of), tests one after another for one overload
// made one, and nothing asked of an object that is asked of every object.
func mergeTests(tests []overloadTest, otherwise *overloadSig) []overloadTest {
	if otherwise != nil {
		anyway := func(t overloadTest) bool { return t.sig.decl == otherwise.decl }
		tests = slices.DeleteFunc(slices.Clone(tests), func(t overloadTest) bool { return t.alone && anyway(t) })
		for len(tests) > 0 && anyway(tests[len(tests)-1]) {
			tests = tests[:len(tests)-1]
		}
	}
	var merged []overloadTest
	for _, run := range groupRuns(tests, func(t overloadTest) int { return t.sig.decl }) {
		one := overloadTest{sig: run[0].sig}
		anyObject := slices.ContainsFunc(run, func(t overloadTest) bool { return t.isObject })
		for _, t := range run {
			if !anyObject || !t.ofObject {
				one.conds = append(one.conds, t.conds...)
			}
		}
		merged = append(merged, one)
	}
	return merged
}

// groupRuns splits items into the runs of items that come one after another
// with one key.
func groupRuns[T any, K comparable](items []T, key func(T) K) [][]T {
	var runs [][]T
	for i, item := range items {
		if i == 0 || key(items[i-1]) != key(item) {
			runs = append(runs, nil)
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], item)
	}
	return runs
}
