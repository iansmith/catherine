package codegen

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// This file is the single source of truth for how an interface's members map to
// Go names and which members survive. BOTH backends consume it: the layer-1
// interface generator (iface.go) emits the methods/consts, and the goja binding
// generator (binding.go) dispatches into them. They must agree exactly — a name
// or drop decision that differs between the two means the binding calls a method
// the interface never generated. Keeping the derivation here makes that drift a
// single-edit concern instead of a latent, compiler-invisible break.

// attrGetterName is the Go method name for an attribute's reader: `nodeType` →
// `NodeTypeAttr`.
func attrGetterName(idlName string) string { return IdentSanitize(idlName) + "Attr" }

// attrSetterName is the Go method name for a writable attribute's writer:
// `className` → `SetClassNameAttr`.
func attrSetterName(idlName string) string { return "Set" + IdentSanitize(idlName) + "Attr" }

// attrAliases says which attributes of an interface are further JavaScript
// names for an earlier attribute's property: font-family where fontFamily came
// first. Both make one Go name, so the property has one pair of Go methods, the
// first attribute's. A further name is the same declaration but for the name:
// the property is what its first declaration says, in every respect.
type attrAliases struct {
	names map[*webidl.Attribute][]string // an attribute → the further names of its property, as declared
	skip  map[*webidl.Attribute]bool     // the attributes that are emitted as part of an earlier one, or not at all
}

// resolveAttrAliases works the aliases out for both generators, so that they
// agree on them, and reports the attributes that have an earlier one's Go
// methods and cannot share them. A static attribute has functions of its own,
// and a reflected one (reflectedAttr) no methods at all: neither takes part.
// One name declared twice is not an alias, and is left to the generators to
// report (CATH-91).
func resolveAttrAliases(members []webidl.Member, tm typemap.Mapper, diag *Diagnostics, idlName string) attrAliases {
	al := attrAliases{names: make(map[*webidl.Attribute][]string), skip: make(map[*webidl.Attribute]bool)}
	byGetter := make(map[string]*webidl.Attribute)
	declared := make(map[string]bool)
	for _, mem := range members {
		a, ok := mem.(*webidl.Attribute)
		if !ok || a.Special == "static" || declared[a.Name] {
			continue
		}
		if _, _, reflected := reflectedAttr(a, tm); reflected {
			continue
		}
		declared[a.Name] = true
		getter := attrGetterName(a.Name)
		first := byGetter[getter]
		switch {
		case first == nil:
			byGetter[getter] = a
			continue
		case first.Readonly == a.Readonly && (first.Special == "stringifier") == (a.Special == "stringifier") &&
			reflect.DeepEqual(first.IDLType, a.IDLType) && reflect.DeepEqual(first.ExtAttrs, a.ExtAttrs):
			al.names[first] = append(al.names[first], a.Name)
		default:
			diag.Add("error", fmt.Sprintf("interface %q: attribute %q dropped — it has the Go methods of attribute %q and is declared differently (type, read-only, stringifier or extended attributes)", idlName, a.Name, first.Name))
		}
		al.skip[a] = true
	}
	return al
}

// opGoName is the Go method name for an operation: `appendChild` → `AppendChild`.
// One that would be scriptWrappableMethod has an underscore after it.
func opGoName(idlName string) string {
	if name := IdentSanitize(idlName); name != scriptWrappableMethod {
		return name
	}
	return scriptWrappableMethod + "_"
}

// scriptWrappableMethod is the method an engine object tells the runtime its
// interface with (rt.ScriptWrappable). No operation is declared under that
// name: `DOMString interfaceName()` would be that very method, and what the
// operation returns would be taken for the name of an interface.
const scriptWrappableMethod = "InterfaceName"

// constGoName is the package-level Go name for an interface constant:
// (`Node`, `ELEMENT_NODE`) → `NodeELEMENTNODE`.
func constGoName(typeName, idlName string) string { return typeName + IdentSanitize(idlName) }

// Go method names for the special operations: a getter, setter and deleter
// keyed by an index, and the same keyed by a name. Shared so the layer-1
// interface (which declares them) and the binding (which dispatches into them)
// cannot drift — a rename here is compiler-invisible across the two backends
// otherwise, since goja is not a dependency. idxKeyGoType and nameKeyGoType are
// the Go types of the two kinds of key. supportedNamesGoName is the method an
// interface with a named getter also has: the names it answers for now.
const (
	idxGetterGoName  = "Index"
	idxSetterGoName  = "SetIndex"
	idxDeleterGoName = "Delete"
	idxKeyGoType     = "uint32"

	namedGetterGoName    = "Named"
	namedSetterGoName    = "SetNamed"
	namedDeleterGoName   = "DeleteNamed"
	nameKeyGoType        = "string"
	supportedNamesGoName = "SupportedNames"
)

// specialOp is a getter, setter or deleter resolved to the layer-1 method that
// carries it: its name and its signature. The method takes the key, and a
// setter's the value as well, and only a getter's returns anything. Whatever
// else the operation is declared with (more arguments, a result for a setter
// or deleter) does not reach the method.
type specialOp struct {
	named      bool         // keyed by a name, not by an index
	goName     string       // the layer-1 method
	params     []ifaceParam // the key, then a setter's value
	returnType string       // a getter's result; "" when the method returns nothing
}

// assigned is how the value assigned to a property is made for sp, a setter:
// as the setter's value is as an argument, except for one held as `any`
// (conversion.kept).
func (sp specialOp) assigned() conversion { return sp.params[1].conv.kept() }

// specialOpGoNames is the layer-1 method of each special operation: first by
// whether it is keyed by a name, then by what it is.
var specialOpGoNames = map[bool]map[string]string{
	false: {"getter": idxGetterGoName, "setter": idxSetterGoName, "deleter": idxDeleterGoName},
	true:  {"getter": namedGetterGoName, "setter": namedSetterGoName, "deleter": namedDeleterGoName},
}

// resolveSpecialOp works out which special operation op is. What a getter,
// setter or deleter is keyed by is the type its first argument leads to,
// through any typedefs: an unsigned long makes it indexed, a string named.
// Anything else is an error, and ok is false. The layer-1 interface declares
// the method from what this returns and the binding calls it from the same, so
// they cannot disagree about which method an operation is or what it takes.
func resolveSpecialOp(op *webidl.Operation, tm typemap.Mapper, diag *Diagnostics, idlName string) (sp specialOp, ok bool) {
	keyType := ""
	if len(op.Arguments) > 0 {
		keyType = goTypeOf(tm.Underlying(op.Arguments[0].IDLType), tm)
	}
	key := ifaceParam{goName: "I", goType: idxKeyGoType}
	switch keyType {
	case idxKeyGoType:
	case nameKeyGoType:
		sp.named = true
		key = ifaceParam{goName: "Name", goType: nameKeyGoType}
	default:
		diag.Add("error", fmt.Sprintf("interface %q: %s is neither indexed nor named: its first argument must be an unsigned long or a string", idlName, op.Special))
		return specialOp{}, false
	}
	// Called by its identifier, the operation is given its key as an argument.
	key.conv = conversionOf(op.Arguments[0].IDLType, op.Arguments[0].ExtAttrs, tm)
	if sp.named {
		// The key of a property reaches the binding from goja as a USVString
		// is, whatever type it is declared, and the argument is the same key.
		key.conv = conversion(strings.Replace(string(key.conv), "rt.ToDOMString", "rt.ToUSVString", 1))
	}
	sp.goName = specialOpGoNames[sp.named][op.Special]
	sp.params = []ifaceParam{key}
	switch op.Special {
	case "getter":
		sp.returnType = buildReturnType(op.ReturnType, tm, diag, fmt.Sprintf("%q getter", idlName))
	case "setter":
		sp.params = append(sp.params, setterValue(op, tm, diag, idlName))
	}
	return sp, true
}

// setterValue is the value a setter is given, as its method takes it: the
// setter's second argument, or an any when it has none.
func setterValue(op *webidl.Operation, tm typemap.Mapper, diag *Diagnostics, idlName string) ifaceParam {
	val := ifaceParam{goName: "V", goType: "any"}
	if len(op.Arguments) > 1 {
		arg := op.Arguments[1]
		val.goType, _ = mapType(arg.IDLType, tm, diag, fmt.Sprintf("%q setter value", idlName))
		val.conv = conversionOf(arg.IDLType, arg.ExtAttrs, tm)
	}
	return val
}

// specialOpAlreadyDefined is the error for a second special operation of one
// kind, or one whose method name a member has taken.
func specialOpAlreadyDefined(idlName, goName string) string {
	return fmt.Sprintf("interface %q: special operation %q already defined — duplicate skipped", idlName, goName)
}

// resolvedMethod is the layer-1 method a value of an interface has for one of
// its members: the interface's own, or the nearest ancestor's.
type resolvedMethod struct {
	goName string // the method: not the member's usual name when the member was declared again with another type
	sig    string // its parameters and result (methodSig)
	owner  string // the Go type that declares it
}

// methodSig is what Go compares when two interfaces declare a method of one
// name: the parameter types and the result.
func methodSig(m ifaceMethod) string {
	var sb strings.Builder
	sb.WriteString("(")
	writeParamTypes(&sb, m.params)
	sb.WriteString(") " + m.returnType)
	return sb.String()
}

// ifaceMethodSet is the methods of the Go interface for one IDL interface.
type ifaceMethodSet struct {
	declared   []ifaceMethod             // the methods the interface declares itself
	byUsual    map[string]resolvedMethod // by a member's usual method name: the method to call for it, own or inherited
	goNames    map[string]bool           // every method name the Go interface has, the embedded parent's included
	needsEntry bool                      // a pair async iterable, which needs the Entry type
	diag       *Diagnostics              // what building the interface's own methods reported
}

// calls is the methods that are not under their usual name on a value of the
// interface: usual name → the method to call. The binding calls through it.
func (s *ifaceMethodSet) calls() map[string]string {
	calls := map[string]string{}
	for usual, m := range s.byUsual {
		if m.goName != usual {
			calls[usual] = m.goName
		}
	}
	return calls
}

// method is the method a value of the interface has for the member whose
// usual method name is usual: that name, unless the member was given another.
func (s *ifaceMethodSet) method(usual string) string {
	if m, ok := s.byUsual[usual]; ok {
		return m.goName
	}
	return usual
}

// methodSets works out each interface's ifaceMethodSet once, for itself and
// for every interface that inherits from it. One generator run shares one.
type methodSets struct {
	tm    typemap.Mapper
	names *packageNames // nil where one definition is built without its IR
	sets  map[*webidl.MergedDef]*ifaceMethodSet
}

func newMethodSets(tm typemap.Mapper, names *packageNames) *methodSets {
	return &methodSets{tm: tm, names: names, sets: map[*webidl.MergedDef]*ifaceMethodSet{}}
}

// of returns the method set of the regular interface def. Web IDL lets an
// interface declare an inherited member again with another type; a Go
// interface that embeds its parent cannot declare a method of the same name
// with another signature. So, of the methods def's members ask for
// (ownMethods):
//
//   - one nothing inherited has is declared as it is
//   - one an ancestor declares with the same signature is not declared again
//   - one an ancestor declares with another signature is declared under the
//     interface's own name (SVGElementClassNameAttr). The ancestor's method
//     stays, so a value of this interface is still one of the ancestor's
//
// The same name is given to a method whose usual name an ancestor's method of
// another member already has.
func (ms *methodSets) of(def *webidl.MergedDef) *ifaceMethodSet {
	if set, ok := ms.sets[def]; ok {
		return set
	}
	set := &ifaceMethodSet{byUsual: map[string]resolvedMethod{}, goNames: map[string]bool{}, diag: NewDiagnostics()}
	if def.Parent != nil {
		parent := ms.of(def.Parent)
		set.byUsual, set.goNames = maps.Clone(parent.byUsual), maps.Clone(parent.goNames)
	}
	typeName, idlName := goTypeName(def), def.Primary.(*webidl.Interface).Name
	var raw []ifaceMethod
	raw, set.needsEntry = ownMethods(def, ms.tm, ms.names, set.diag)
	for _, m := range raw {
		usual, sig := m.goName, methodSig(m)
		prev, shadows := set.byUsual[usual]
		if shadows && prev.sig == sig {
			continue
		}
		if shadows || set.goNames[usual] {
			own := typeName + usual
			if set.goNames[own] || slices.ContainsFunc(raw, func(o ifaceMethod) bool { return o.goName == own }) {
				set.diag.Add("error", fmt.Sprintf("interface %q: method %q cannot be declared again as %q: a member has that name", idlName, usual, own))
				continue
			}
			why := "an inherited method has that name"
			if shadows {
				why = prev.owner + "'s has another type"
			}
			m.comment = fmt.Sprintf("%s is %s as %s declares it: %s.", own, usual, typeName, why)
			m.goName = own
		}
		set.byUsual[usual] = resolvedMethod{goName: m.goName, sig: sig, owner: typeName}
		set.goNames[m.goName] = true
		set.declared = append(set.declared, m)
	}
	ms.sets[def] = set
	return set
}

// goTypeName is the name of the Go type generated for def: an interface, enum,
// dictionary, typedef or callback. It is the definition's own name, which
// gives way to nothing (packageNames), and the mapper's source for the type a
// name refers to. A callback interface with no operation is not declared at
// all.
func goTypeName(def *webidl.MergedDef) string {
	switch p := def.Primary.(type) {
	case *webidl.Interface:
		return IdentSanitize(p.Name)
	case *webidl.Enum:
		return enumIdent(p.Name)
	case *webidl.Dictionary:
		return IdentSanitize(p.Name)
	case *webidl.Typedef:
		return IdentSanitize(p.Name)
	case *webidl.CallbackFunction:
		return IdentSanitize(p.Name)
	}
	return ""
}

// callbackOps returns the operations of a callback interface.
func callbackOps(members []webidl.Member) []*webidl.Operation {
	var ops []*webidl.Operation
	for _, m := range members {
		if op, ok := m.(*webidl.Operation); ok {
			ops = append(ops, op)
		}
	}
	return ops
}

// callbackWithoutOperations reports, as an error, a callback interface that
// declares no operation: it is no type, and what names it names nothing. Both
// generators refuse one, since a file that names it would not compile.
func callbackWithoutOperations(def *webidl.MergedDef, diag *Diagnostics) bool {
	iface, ok := def.Primary.(*webidl.Interface)
	if !ok || iface.Variant != webidl.IfaceCallback || len(callbackOps(def.Members)) > 0 {
		return false
	}
	diag.Add("error", fmt.Sprintf("callback interface %q has no operations; skipping", iface.Name))
	return true
}

// typedefNamesItself reports, as an error, a typedef defined in terms of
// itself: the Go alias for it would name itself. Both generators refuse one,
// since the bindings would name a type that layer 1 does not declare.
func typedefNamesItself(td *webidl.Typedef, tm typemap.Mapper, diag *Diagnostics) bool {
	if !tm.NamesItself(td) {
		return false
	}
	diag.Add("error", fmt.Sprintf("typedef %q is defined in terms of itself", td.Name))
	return true
}

// mapType returns the Go type of t and reports what is wrong with it. user says
// what has the type: `"Node" attribute "x"`. A type that cannot be mapped at
// all is an error, and ok is false with "any" as the type. A name in t that has
// no Go type, because nothing defines it or it is a Web IDL type that is not
// mapped yet, is a warning; the Go type has any in its place.
func mapType(t *webidl.IDLType, tm typemap.Mapper, diag *Diagnostics, user string) (goType string, ok bool) {
	gt, err := tm.MapType(t)
	if err != nil {
		diag.Add("error", fmt.Sprintf("%s: cannot map type: %v", user, err))
		return "any", false
	}
	for _, name := range tm.UnresolvedNames(t) {
		diag.Add("warning", fmt.Sprintf("%s: type %q has no Go type", user, name))
	}
	return gt.String(), true
}

// isVoidReturn reports whether a return-position type carries no value — a nil
// node or the `undefined`/`void` sentinels. (In argument position `undefined`
// still maps to `any`; this rule applies only to returns.)
func isVoidReturn(t *webidl.IDLType) bool {
	return t == nil || t.Base == "undefined" || t.Base == "void"
}

// validGoIdentBase reports whether s is usable as a Go identifier base
// (non-empty and letter-led).
func validGoIdentBase(s string) bool {
	r := []rune(s)
	return len(r) > 0 && unicode.IsLetter(r[0])
}

// resolvedConst is one interface constant that survives resolution, carrying the
// JS-visible name, the package-level Go const name, its Go type ("" when it is
// declared without one), and the literal value.
type resolvedConst struct {
	jsName string
	goName string
	goType string
	value  *webidl.ConstValue
}

// iterRenderKind tells the binding how to render an iteration method's goja
// body, and for size that the member is not a method at all (renderAttr). It
// is set where the method is declared (resolveIterMethods) so the
// binding switches on intent rather than re-sniffing the rendered Go type
// string — decoupling it from iface.go's exact type spelling.
type iterRenderKind int

const (
	renderScalar  iterRenderKind = iota // convert the result as any other (wrapResult)
	renderSeq                           // an iter.Seq result: what an iterator the shim makes reads (rt.MapIterator, rt.SetIterator)
	renderEntry                         // the pair at an index: what the default iterator objects read (rt.PairIteration)
	renderVoid                          // statement (mutator); closure returns Undefined
	renderAttr                          // not a method: a read-only attribute, whose value the result is
	renderForEach                       // callback-adapted forEach
)

// iterMethod is one JS-visible iteration member of an iterable/maplike/setlike
// declaration (a method, or the size attribute, which is a method in layer 1
// all the same), in the form both backends need: iface.go reads goName + params +
// returnType to declare the layer-1 interface method; the binding reads jsName +
// goName + params + render to emit the accessor case. It is the single source of
// truth for the per-kind method set, the readonly gating, and the key/value type
// arity.
type iterMethod struct {
	jsName     string         // JS key (e.g. "values", "forEach", "set"); "" for async (binding skips)
	more       []string       // the further JS members that read the same method (renderEntry only)
	goName     string         // layer-1 Go method (e.g. "Values", "ForEach", "Set"); "" where the member asks the engine for none
	params     []ifaceParam   // layer-1 signature params
	returnType string         // layer-1 return type ("" for void)
	render     iterRenderKind // how the binding wraps the dispatch
	cbArgs     []ifaceParam   // typed closure args for the adapter (renderForEach only; nil for other renders)
}

// resolveIterMethods returns the ordered iteration methods an iterable/maplike/
// setlike exposes, with the key/value types already resolved and the readonly
// gating applied. Both addIterMethods (layer-1) and addIterable (binding)
// consume this so the two backends agree on the method set without each
// re-deriving the per-kind lists and arity.
//
// members is those of the interface. An operation among them named set, add,
// delete or clear takes the place of the member maplike or setlike would add,
// which is then not among the methods returned.
func resolveIterMethods(it *webidl.IterableLike, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string, members []webidl.Member) []iterMethod {
	declared := declaredOperations(members)
	typeStrs := make([]string, 0, len(it.Types))
	for _, t := range it.Types {
		goType, _ := mapType(t, tm, diag, fmt.Sprintf("%q %s", idlName, it.Kind))
		typeStrs = append(typeStrs, goType)
	}
	// arg is a parameter of the i'th type the declaration names, which a
	// script's value is converted to as an argument of that type is, or kept
	// as it was where the type is held as any (conversion.kept).
	arg := func(goName string, i int) ifaceParam {
		if i >= len(it.Types) {
			return ifaceParam{goName: goName, goType: "any"}
		}
		return ifaceParam{goName: goName, goType: typeStrs[i], conv: conversionOf(it.Types[i], nil, tm).kept()}
	}

	switch it.Kind {
	case webidl.IterIterable:
		if len(typeStrs) < 2 {
			// A value iterable's are Array.prototype's, which ask the engine
			// for length and the indices, and for nothing of the iterable's.
			return []iterMethod{{jsName: "values"}, {jsName: "keys"}, {jsName: "entries"}, {jsName: "forEach"}}
		}
		keyType, valType := typeStrs[0], typeStrs[1]
		return []iterMethod{
			// An iterator of a pair iterable is an index into the pairs the
			// object has when it is asked for the next, so that is what the
			// engine is asked: the pair at an index, and whether there is one.
			{jsName: "values", more: []string{"keys", "entries"}, goName: "EntryAt", params: []ifaceParam{{goName: "Index", goType: "int"}}, returnType: "(" + keyType + ", " + valType + ", bool)", render: renderEntry},
			{jsName: "forEach", goName: "ForEach", params: []ifaceParam{{goName: "Fn", goType: "func(" + valType + ", " + keyType + ")"}}, render: renderForEach, cbArgs: []ifaceParam{{goName: "_v", goType: valType}, {goName: "_k", goType: keyType}}},
		}

	case webidl.IterAsyncIterable:
		return asyncIterMethods(typeStrs, names.nameOf(entryType, entryType))

	case webidl.IterMaplike:
		if len(typeStrs) < 2 {
			diag.Add("error", fmt.Sprintf("interface %q: maplike requires 2 type arguments, got %d", idlName, len(typeStrs)))
			return nil
		}
		keyType, valType := typeStrs[0], typeStrs[1]
		out := []iterMethod{
			{jsName: "get", goName: "Get", params: []ifaceParam{arg("K", 0)}, returnType: valType, render: renderScalar},
			{jsName: "has", goName: "Has", params: []ifaceParam{arg("K", 0)}, returnType: "bool", render: renderScalar},
			{jsName: "keys", goName: "Keys", returnType: iterSeq(keyType), render: renderSeq},
			{jsName: "values", goName: "Values", returnType: iterSeq(valType), render: renderSeq},
			{jsName: "entries", goName: "Entries", returnType: iterSeq2(keyType, valType), render: renderSeq},
			{jsName: "size", goName: "Size", returnType: "int", render: renderAttr},
			// forEach is a reader (present regardless of readonly). WebIDL §3.6.9:
			// callback(value, key, map) — value-first, matching IterIterable.
			{jsName: "forEach", goName: "ForEach", params: []ifaceParam{{goName: "Fn", goType: "func(" + valType + ", " + keyType + ")"}}, render: renderForEach, cbArgs: []ifaceParam{{goName: "_v", goType: valType}, {goName: "_k", goType: keyType}}},
		}
		if !it.Readonly {
			out = append(out, undeclared(declared,
				iterMethod{jsName: "set", goName: "Set", params: []ifaceParam{arg("K", 0), arg("V", 1)}, render: renderVoid},
				iterMethod{jsName: "delete", goName: "Delete", params: []ifaceParam{arg("K", 0)}, render: renderVoid},
				iterMethod{jsName: "clear", goName: "Clear", render: renderVoid},
			)...)
		}
		return out

	case webidl.IterSetlike:
		valType := "any"
		if len(typeStrs) >= 1 {
			valType = typeStrs[0]
		}
		// keys is the function values is, and asks the engine for nothing of
		// its own, but where the interface has another values.
		keys := iterMethod{jsName: "keys", render: renderSeq}
		if len(declared["values"]) > 0 || hasAttribute(members, "values") {
			keys.goName, keys.returnType = "Keys", iterSeq(valType)
		}
		out := []iterMethod{
			{jsName: "has", goName: "Has", params: []ifaceParam{arg("V", 0)}, returnType: "bool", render: renderScalar},
			keys,
			{jsName: "values", goName: "Values", returnType: iterSeq(valType), render: renderSeq},
			{jsName: "entries", goName: "Entries", returnType: iterSeq2(valType, valType), render: renderSeq},
			{jsName: "size", goName: "Size", returnType: "int", render: renderAttr},
			// forEach is a reader (present regardless of readonly). WebIDL §3.6.10:
			// callback(value, value, set) — a set has no key, so both slots are the
			// value type.
			{jsName: "forEach", goName: "ForEach", params: []ifaceParam{{goName: "Fn", goType: "func(" + valType + ", " + valType + ")"}}, render: renderForEach, cbArgs: []ifaceParam{{goName: "_v", goType: valType}, {goName: "_k", goType: valType}}},
		}
		if !it.Readonly {
			out = append(out, undeclared(declared,
				iterMethod{jsName: "add", goName: "Add", params: []ifaceParam{arg("V", 0)}, render: renderVoid},
				iterMethod{jsName: "delete", goName: "Delete", params: []ifaceParam{arg("V", 0)}, render: renderVoid},
				iterMethod{jsName: "clear", goName: "Clear", render: renderVoid},
			)...)
		}
		return out
	}
	return nil
}

// hasAttribute reports whether members has an attribute of the name that is
// not static.
func hasAttribute(members []webidl.Member, name string) bool {
	return slices.ContainsFunc(members, func(m webidl.Member) bool {
		attr, ok := m.(*webidl.Attribute)
		return ok && attr.Name == name && attr.Special != "static"
	})
}

// undeclared returns those of mutators, the members maplike or setlike adds to
// change the map or set, that the interface declares no operation for.
func undeclared(declared map[string][]*webidl.Operation, mutators ...iterMethod) []iterMethod {
	return slices.DeleteFunc(mutators, func(m iterMethod) bool { return len(declared[m.jsName]) > 0 })
}

func iterSeq(elem string) string  { return "iter.Seq[" + elem + "]" }
func iterSeq2(k, v string) string { return "iter.Seq2[" + k + ", " + v + "]" }

// asyncIterMethods returns the async-iterable methods. These are layer-1 only —
// the binding defers JS async iteration (CATH-66+) and skips this kind — so no
// render kind / jsName is set. entry is the name of the type of a pair.
func asyncIterMethods(typeStrs []string, entry string) []iterMethod {
	valType := "any"
	if len(typeStrs) >= 1 {
		valType = typeStrs[len(typeStrs)-1]
	}
	ctx := []ifaceParam{{goName: "Ctx", goType: "context.Context"}}
	out := []iterMethod{
		{goName: "AsyncValues", params: ctx, returnType: iterSeq2(valType, "error")},
	}
	if len(typeStrs) >= 2 {
		keyType := typeStrs[0]
		out = append(out,
			iterMethod{goName: "AsyncKeys", params: ctx, returnType: iterSeq2(keyType, "error")},
			iterMethod{goName: "AsyncEntries", params: ctx, returnType: iterSeq2(entry+"["+keyType+", "+valType+"]", "error")},
		)
	}
	return out
}

// resolveConstants returns the constants an interface exposes, in declaration
// order, after the Go-name first-wins dedup and the type-mappability gate. Both
// buildConstBlock (which declares the consts) and the binding generator (which
// references them) call this so they cannot disagree on which constants exist or
// what they are named.
func resolveConstants(typeName string, members []webidl.Member, tm typemap.Mapper, names *packageNames, diag *Diagnostics, idlName string) []resolvedConst {
	seen := make(map[string]bool)
	var out []resolvedConst
	for _, mem := range members {
		c, ok := mem.(*webidl.Constant)
		if !ok {
			continue
		}
		goName := constGoName(typeName, c.Name)
		if seen[goName] {
			diag.Add("error", fmt.Sprintf("interface %q: constant %q dropped — collision (first wins)", idlName, c.Name))
			continue
		}
		seen[goName] = true
		goType, ok := mapType(c.IDLType, tm, diag, fmt.Sprintf("%q constant %q", idlName, c.Name))
		if !ok {
			continue
		}
		// A Go constant is a boolean, a number or a string. One whose type is
		// anything else is declared without a type, and a warning says so
		// unless mapType has already said the type has no Go type.
		if !tm.Primitive(c.IDLType) {
			if len(tm.UnresolvedNames(c.IDLType)) == 0 {
				diag.Add("warning", fmt.Sprintf("%q constant %q: its type is not a boolean, a number or a string; it is declared without a type", idlName, c.Name))
			}
			goType = ""
		}
		// Each generator declares or reads the constant, and each says so if
		// its name is not the one it asked for.
		goName = names.declare(constantOf{idlName, goName}, goName, diag)
		out = append(out, resolvedConst{jsName: c.Name, goName: goName, goType: goType, value: c.Value})
	}
	return out
}

// ===========================================================================
// CATH-65: extended-attribute helpers shared by both backends
//
// reflectedAttr, classifyArg, and resolveOverloads all live here for the same
// reason as the helpers above: iface.go and binding.go must make IDENTICAL
// decisions (which attrs are reflected → trimmed; how overloads are named and
// dispatched) or the binding calls a layer-1 method that does not exist. Keeping
// them here makes that agreement a single-edit invariant.
// ===========================================================================

// reflectKind identifies the reflected-attribute algorithm, keyed off the
// attribute's mapped Go type. The four kinds are the reflectable set for this
// ticket (CATH-65 D2); any other type is reflectNone and keeps its layer-1
// method (no hole).
type reflectKind int

const (
	reflectNone reflectKind = iota
	reflectString
	reflectBool
	reflectInt32
	reflectUint32
)

// shimSuffix is the typed CATH-66 reflect-shim method suffix:
// b.ctx.reflectGet<suffix> / reflectSet<suffix>.
func (k reflectKind) shimSuffix() string {
	switch k {
	case reflectString:
		return "String"
	case reflectBool:
		return "Bool"
	case reflectInt32:
		return "Int32"
	case reflectUint32:
		return "Uint32"
	}
	return ""
}

// reflectedAttr decides whether attribute a is reflected end-to-end (CATH-65
// D1/D2/D3). It returns the content-attribute (DOM) name, the algorithm kind,
// and ok=true ONLY when [Reflect] is present AND the attribute's type is one we
// can reflect fully. A [Reflect] on any other type returns ok=false so the
// caller keeps the layer-1 accessor as a fallback. The DOM name is the
// [Reflect=foo] value, else the IDL identifier ASCII-lowercased.
//
// This is the single gate consumed by BOTH iface.go (to trim the layer-1 method)
// and binding.go (to emit the reflected accessor), so they cannot disagree.
func reflectedAttr(a *webidl.Attribute, tm typemap.Mapper) (domName string, kind reflectKind, ok bool) {
	set := ParseExtAttrs(a.ExtAttrs, nil)
	if !set.ReflectPresent {
		return "", reflectNone, false
	}
	domName = set.ReflectAttr
	if domName == "" {
		domName = strings.ToLower(a.Name)
	}
	switch goTypeOf(a.IDLType, tm) {
	case "string":
		return domName, reflectString, true
	case "bool":
		return domName, reflectBool, true
	case "int32":
		return domName, reflectInt32, true
	case "uint32":
		return domName, reflectUint32, true
	}
	return "", reflectNone, false
}

// argClass is the coarse class of a Go type: a string, a number, a boolean, or
// anything else. It names overloads (resolveOverloads) and says how a result
// is wrapped (wrapResult). It does not say which overload a call reaches:
// that goes by the argument's IDL type (argType, in overload.go).
type argClass int

const (
	classObject  argClass = iota // interfaces, dicts, sequences, records, callbacks, object, any
	classString                  // DOMString/USVString/ByteString
	classNumber                  // integer and float types
	classBoolean                 // boolean
)

var numericGoTypes = map[string]bool{
	"int8": true, "uint8": true, "int16": true, "uint16": true,
	"int32": true, "uint32": true, "int64": true, "uint64": true,
	"int": true, "uint": true, "float32": true, "float64": true,
}

// goTypeOf maps an IDL type to its Go type string, degrading unmappable types to
// "any" (the binding's degrade-and-continue convention).
func goTypeOf(t *webidl.IDLType, tm typemap.Mapper) string {
	gt, err := tm.MapType(t)
	if err != nil {
		return "any"
	}
	return gt.String()
}

// classifyArg maps an argument's IDL type to the coarse class of its Go type.
func classifyArg(t *webidl.IDLType, tm typemap.Mapper) argClass {
	return classGoType(goTypeOf(t, tm))
}

// classGoType maps a Go type string to a coarse class. Anything that is not a
// string, boolean, or number is object: that takes in every named type, an
// enum or a typedef of a number among them. Overload dispatch therefore does
// not go by it (argTypeOf); the names of overloads of one declared count do
// (resolveOverloads). The class does not choose the coercion: see heldAsAny,
// conversionOf and wrapResult.
func classGoType(g string) argClass {
	switch {
	case g == "string":
		return classString
	case g == "bool":
		return classBoolean
	case numericGoTypes[g]:
		return classNumber
	default:
		return classObject
	}
}

// heldAsAny reports whether a value of Go type g is held as nothing in
// particular: g is `any`, which is what a union, `any`, `object` and a name
// with no Go type map to. A union argument is converted as the member the value
// matches (unionConversion), an `any` or `object` one is the script's value
// (scriptValue), and one of any other type is unwrapped to the impl behind it,
// whatever that impl is; and such a result is wrapped as whatever it says it
// is. Every other type that is not a primitive is
// converted by its type, in both directions: a named interface (an argument
// gets the impl only if it is of that interface; a result that says nothing is
// wrapped as it), an enum, a nullable primitive, a sequence. classGoType
// classes all of them as object.
func heldAsAny(g string) bool { return g == "any" }

// isObjectType reports whether an attribute's type is object-like (not a string,
// boolean, or number). Used to gate [SameObject], which is only meaningful for
// object-typed attributes.
func isObjectType(t *webidl.IDLType, tm typemap.Mapper) bool {
	return classifyArg(t, tm) == classObject
}

// overloadTypeTag is the disambiguating token for a same-arity overload's method
// name, derived from the argument that names the overloads. Primitive classes
// use a fixed readable token; object types use the IDL type name (which
// survives even when the type is unresolved, unlike the mapped Go type which
// degrades to "any").
func overloadTypeTag(t *webidl.IDLType, cls argClass, tm typemap.Mapper) string {
	switch cls {
	case classString:
		return "String"
	case classBoolean:
		return "Bool"
	case classNumber:
		return typeTag(goTypeOf(t, tm))
	default:
		// A nullable string, boolean or number is a pointer in Go, which
		// classes as an object, and so has the name of its IDL type
		// (`long?` is Long, where `long` is Int32). The two must differ: they
		// are told apart by class, and each needs a name (resolveOverloads).
		return typeTag(idlTypeName(t))
	}
}

// idlTypeName returns a readable name for an IDL type for use in a Go identifier.
func idlTypeName(t *webidl.IDLType) string {
	switch {
	case t == nil:
		return "X"
	case t.Base != "":
		return t.Base
	case t.Union:
		return "Union"
	case t.Generic != "":
		return t.Generic
	}
	return "X"
}

// typeTag is the readable Go-ident token that disambiguates same-arity overload
// method names: Add(DOMString)→Add1String, Add(Node)→Add1Node. Derived from the
// type of the argument that names them, stripped to letters/digits and
// title-cased.
func typeTag(goType string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, goType)
	if cleaned == "" {
		return "X"
	}
	r := []rune(cleaned)
	return string(unicode.ToUpper(r[0])) + string(r[1:])
}

// exposedTo reports whether an interface with the given [Exposed] scopes is
// exposed to global. Absent [Exposed] (nil) is lenient — exposed everywhere;
// ["*"] is always exposed; otherwise membership decides (CATH-65 D4).
func exposedTo(scopes []string, global string) bool {
	if scopes == nil {
		return true
	}
	for _, s := range scopes {
		if s == "*" || s == global {
			return true
		}
	}
	return false
}

// manifestGlobals normalizes an interface's [Exposed] scopes for the registry
// manifest: absent (nil) becomes ["*"] (lenient = everywhere).
func manifestGlobals(scopes []string) []string {
	if len(scopes) == 0 {
		return []string{"*"}
	}
	return scopes
}

// overloadSig is one resolved overload of a same-named operation, in the form
// both backends need: iface.go declares goName(params) returnType; binding.go
// builds the runtime dispatch from the argument counts the overload accepts and
// the types of its arguments.
//
// One of an interface's constructors is an overload too (constructorSigs), but
// only for the dispatch: its goName says which it is, and it has no params or
// returnType to call a method with.
type overloadSig struct {
	goName     string
	params     []ifaceParam
	returnType string    // "" for void
	as         resultAs  // what the result's IDL type says of making a JavaScript value of it
	types      []argType // the type of each argument the operation declares, as overload resolution sees it
	optional   []bool    // whether each of them is declared optional
	required   int       // how many of them a call has to give: all up to the last neither optional nor variadic (webidl.RequiredCount)
	variadic   bool      // the last one may be given any number of times
	decl       int       // where the overload comes among those of its name, as they are declared
	special    bool      // goName is a getter, setter or deleter's own method, declared where that is
}

// accepts reports whether a call with n arguments may be a call of s: one
// with at least the arguments s requires and no more than it declares, or any
// number more where the last is variadic.
func (s overloadSig) accepts(n int) bool {
	return n >= s.required && (n <= len(s.types) || s.variadic)
}

// typeAt is the type of the argument s takes at position p. Past the ones it
// declares, that is the variadic one's.
func (s overloadSig) typeAt(p int) argType {
	return s.types[min(p, len(s.types)-1)]
}

// optionalAt reports whether the argument s takes at position p is one it
// declares optional: Web IDL's optionality value "optional", which the
// variadic one is not. That is not whether a call may leave the argument out,
// which it may only where it may leave out every one after it (required).
func (s overloadSig) optionalAt(p int) bool {
	return p < len(s.optional) && s.optional[p]
}

// overloadable reports whether op is one of the overloads of its identifier:
// an ordinary operation, or a getter, setter or deleter that has an identifier
// and so is a method under it as well.
func overloadable(op *webidl.Operation) bool {
	if op.Name == "" {
		return false
	}
	switch op.Special {
	case "", "getter", "setter", "deleter":
		return true
	}
	return false
}

// staticOperation reports whether op is a static operation JavaScript calls by
// name: the ones layer 1 declares a function for (buildStaticDecls) and the
// bindings a function of the interface object (addStaticOperation).
func staticOperation(op *webidl.Operation) bool { return op.Special == "static" && op.Name != "" }

// keptFromMember reports whether Web IDL keeps name from a member of the
// interface object, which has a property of that name already: prototype from
// a static member, and name and length besides from a constant. Merge accepts
// a member so named, and the bindings leave it out, since defining it would
// replace the object's own property or, where that cannot be defined again,
// stop the package registering.
func keptFromMember(name string, constant bool) bool {
	return name == "prototype" || constant && (name == "name" || name == "length")
}

// keptName is the warning for a member that keptFromMember leaves out: owner
// is the interface as a diagnostic names it, and what the kind of member.
func keptName(owner, what, name string) string {
	return fmt.Sprintf("%s: %s %q skipped — Web IDL keeps the name for the interface object's own property", owner, what, name)
}

// operationsByName groups by identifier the operations among members that pick
// accepts, each group in the order written.
func operationsByName(members []webidl.Member, pick func(*webidl.Operation) bool) map[string][]*webidl.Operation {
	byName := map[string][]*webidl.Operation{}
	for _, mem := range members {
		if op, ok := mem.(*webidl.Operation); ok && pick(op) {
			byName[op.Name] = append(byName[op.Name], op)
		}
	}
	return byName
}

// groupOverloads returns the overloadable operations grouped by name, but only
// for names with MORE THAN ONE such operation (true overloads).
// Single-signature ops are not returned — callers handle them on the normal
// path. Shared so both backends detect the same overload sets.
func groupOverloads(members []webidl.Member) map[string][]*webidl.Operation {
	out := declaredOperations(members)
	maps.DeleteFunc(out, func(_ string, ops []*webidl.Operation) bool { return len(ops) < 2 })
	return out
}

// declaredOperations returns, by identifier, the operations an interface
// declares that JavaScript calls by name (overloadable): the regular ones and
// the getters, setters and deleters that have an identifier. Static operations
// and stringifiers are not among them.
func declaredOperations(members []webidl.Member) map[string][]*webidl.Operation {
	return operationsByName(members, overloadable)
}

// resolveOverloads turns the overload set for one operation name into the
// per-overload signatures both backends emit. What it settles is each
// overload's method name, which goes by the number of arguments the overload
// declares (ascending for deterministic output): a number only one overload
// declares gives an arity-suffixed name (DrawImage3); one that several declare
// gives each a name tagged with the type of one argument (Add1String/Add1Node,
// Take1A/Take1B). A getter, setter or deleter among them is not one of the
// several: it has its own method, and one operation beside it has the
// arity-suffixed name unless a class tells the two apart. Of overloads the tag
// does not tell apart the first has the name, and the rest are dropped with a
// diagnostic: DOMString and USVString are both "String", two sequences both
// "Sequence". Web IDL has overloads of one count told apart by one argument, so
// nothing valid is dropped that the tag is not too coarse for.
//
// Which overload a call reaches is not settled here: an overload accepts a
// range of argument counts, and dispatchOverloads works that out from what
// this returns. An overload dropped here is not among them, though, so no
// call reaches it, with any number of arguments.
//
// The operations are those of one name that are called the same way: an
// interface's regular operations, its static ones, or a namespace's. kind says
// what idlName names, ownerInterface or ownerNamespace, for the diagnostics.
func resolveOverloads(name string, ops []*webidl.Operation, tm typemap.Mapper, diag *Diagnostics, kind, idlName string) []overloadSig {
	base := opGoName(name)

	// A getter, setter or deleter among the overloads is called as the method it
	// already is, with that method's signature. One that is neither indexed nor
	// named has no method and is left out. What is wrong with either is
	// reported where the operation itself is handled, not a second time here.
	special := map[*webidl.Operation]specialOp{}
	ops = slices.DeleteFunc(slices.Clone(ops), func(op *webidl.Operation) bool {
		if op.Special == "" || op.Special == "static" {
			return false
		}
		sp, ok := resolveSpecialOp(op, tm, NewDiagnostics(), idlName)
		special[op] = sp
		return !ok
	})
	shapes := make(map[*webidl.Operation]overloadSig, len(ops))
	for i, op := range ops {
		shape := overloadShape(op.Arguments, tm)
		shape.decl = i
		shapes[op] = shape
	}
	// A getter, setter or deleter is the method it already is, whatever name
	// its place among the overloads would give it.
	goNameOf := func(op *webidl.Operation, usual string) string {
		if sp, isSpecial := special[op]; isSpecial {
			return sp.goName
		}
		return usual
	}
	sigFor := func(op *webidl.Operation, goName string) overloadSig {
		if sp, isSpecial := special[op]; isSpecial {
			sig := shapes[op]
			sig.goName, sig.params, sig.returnType, sig.special = goName, sp.params, sp.returnType, true
			if sp.returnType != "" {
				sig.as = resultAsOf(op.ReturnType, tm)
			}
			return sig
		}
		return overloadSigFor(op, shapes[op], goName, tm, diag, idlName, name)
	}

	byArity := map[int][]*webidl.Operation{}
	for _, op := range ops {
		a := len(op.Arguments)
		byArity[a] = append(byArity[a], op)
	}
	arities := make([]int, 0, len(byArity))
	for a := range byArity {
		arities = append(arities, a)
	}
	sort.Ints(arities)

	var sigs []overloadSig
	for _, a := range arities {
		group := byArity[a]

		// Overloads that declare one number of arguments are each named for
		// the type of one argument. Which one is scored: an argument is worth
		// the number of type names the overloads named here have at it (a
		// getter, setter or deleter is the method it already is, and is not
		// one of them), and the first of the most is taken. An argument at
		// which a class tells every overload of the count apart, with a name
		// for each, is worth more than any other: that one named them before
		// there was any other rule, and still does, so no such name has moved.
		// The class is that of the argument's Go type, not what overload
		// resolution makes of its IDL type (argTypeOf), for the same reason.
		//
		// Two classes may yet have one tag, which is why the names are counted
		// there too and not taken as read. And what a lone operation has to
		// beat is 1: beside a setter it has a tag where a class tells the two
		// apart, as it had, and otherwise none, there being nothing to tell it
		// from. A count only one overload declares needs no tag either.
		named := 0
		for _, op := range group {
			if _, isSpecial := special[op]; !isSpecial {
				named++
			}
		}
		tags, best := make([]string, len(group)), 0
		if named == 1 {
			best = 1
		}
		for p := 0; p < a && len(group) > 1; p++ {
			at := make([]string, len(group))
			classes, names := map[argClass]bool{}, map[string]bool{}
			for i, op := range group {
				t := op.Arguments[p].IDLType
				class := classifyArg(t, tm)
				at[i] = overloadTypeTag(t, class, tm)
				classes[class] = true
				if _, isSpecial := special[op]; !isSpecial {
					names[at[i]] = true
				}
			}
			score := len(names)
			if len(classes) == len(group) && len(names) == named {
				score = named + 1
			}
			if score > best {
				tags, best = at, score
			}
		}

		// Overloads the tag does not tell apart would have one name: the first
		// has it.
		taken := map[string]bool{}
		dropped := 0
		for i, op := range group {
			goName := goNameOf(op, fmt.Sprintf("%s%d%s", base, a, tags[i]))
			if taken[goName] {
				dropped++
				continue
			}
			taken[goName] = true
			sigs = append(sigs, sigFor(op, goName))
		}
		if dropped > 0 {
			diag.Add("warning", fmt.Sprintf("%s %q: %d overload(s) of %q at %d argument(s) dropped — each would have the Go method name of an earlier overload: no one argument has a type name for each of them (DOMString and USVString are both \"String\")", kind, idlName, dropped, name, a))
		}
	}
	return sigs
}

// What owns a set of overloads, as resolveOverloads says it in a diagnostic.
const (
	ownerInterface = "interface"
	ownerNamespace = "namespace"
)

// operationSigs returns the signatures to declare where op is written, for an
// owner that declares its operations one at a time (an interface's static
// operations, a namespace's). group is the operations of op's name: op's own
// signature if it is the only one, every overload's if it is the first of
// several, and nothing if it is a later one, which the first has spoken for.
func operationSigs(op *webidl.Operation, group []*webidl.Operation, tm typemap.Mapper, diag *Diagnostics, kind, idlName string) []overloadSig {
	if len(group) < 2 {
		return []overloadSig{overloadSigFor(op, overloadShape(op.Arguments, tm), opGoName(op.Name), tm, diag, idlName, op.Name)}
	}
	if group[0] != op {
		return nil
	}
	return resolveOverloads(op.Name, group, tm, diag, kind, idlName)
}

// overloadSigFor is op, whose shape is shape, as the overload of opName that
// is the method goName.
func overloadSigFor(op *webidl.Operation, shape overloadSig, goName string, tm typemap.Mapper, diag *Diagnostics, idlName, opName string) overloadSig {
	shape.goName = goName
	shape.params = buildParams(op.Arguments, tm, diag, idlName)
	shape.returnType = buildReturnType(op.ReturnType, tm, diag, operationUser(idlName, opName))
	shape.as = resultAsOf(op.ReturnType, tm)
	return shape
}

// overloadShape is what a call is matched by to something that takes args, an
// operation or a constructor: how many arguments it accepts and the type of
// each. The method that is called is not filled in.
func overloadShape(args []*webidl.Argument, tm typemap.Mapper) overloadSig {
	sig := overloadSig{types: make([]argType, len(args)), optional: make([]bool, len(args))}
	for i, arg := range args {
		sig.types[i] = argTypeOf(arg.IDLType, tm)
		sig.optional[i] = arg.Optional
		sig.variadic = sig.variadic || arg.Variadic
	}
	sig.required = webidl.RequiredCount(args)
	return sig
}

// constructorsOf is the constructors among an interface's members, in the
// order they are declared: the order both generators number them in.
func constructorsOf(members []webidl.Member) []*webidl.Constructor {
	var ctors []*webidl.Constructor
	for _, m := range members {
		if c, ok := m.(*webidl.Constructor); ok {
			ctors = append(ctors, c)
		}
	}
	return ctors
}

// constructorFuncName is the name the layer-1 function for constructor i of
// the n that typeName's interface declares asks for: New<T> for the only one,
// and New<T>0, New<T>1 and so on for several, i being the number the engine is
// told (rt.OverloadEnv). Layer 1 says so if one of them is named otherwise.
func constructorFuncName(typeName string, i, n int) string {
	if n == 1 {
		return "New" + typeName
	}
	return fmt.Sprintf("New%s%d", typeName, i)
}

// constructorSigs is an interface's constructors as the overloads of one
// call, for dispatchOverloads: each with the counts and types of arguments it
// accepts and its place among them as decl. No Go method stands for one (the
// engine is told decl), so what a warning says it by, in goName's place, is
// that number.
func constructorSigs(ctors []*webidl.Constructor, tm typemap.Mapper) []overloadSig {
	sigs := make([]overloadSig, len(ctors))
	for i, c := range ctors {
		sigs[i] = overloadShape(c.Arguments, tm)
		sigs[i].decl = i
		sigs[i].goName = fmt.Sprintf("constructor %d", i)
	}
	return sigs
}

// noOverloadTakes is the message of the TypeError for a call of what, an
// overloaded operation or an interface's constructor, with a number of
// arguments no overload accepts.
func noOverloadTakes(what string) string {
	return what + ": no overload takes this many arguments"
}

// noOverloadTakesValue is the message of the TypeError for a call of what
// with, for the argument at pos that tells its overloads apart, a value none
// of them takes.
func noOverloadTakesValue(what string, pos int) string {
	return fmt.Sprintf("%s: no overload takes the value given for argument %d", what, pos+1)
}

// groupInOrder groups items by key: the groups in the order their keys first
// come, and each group's items in the order they come.
func groupInOrder[T any, K comparable](items []T, key func(T) K) [][]T {
	var groups [][]T
	at := map[K]int{}
	for _, item := range items {
		k := key(item)
		i, seen := at[k]
		if !seen {
			i = len(groups)
			at[k] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], item)
	}
	return groups
}

// overloadCase is what a call with one of certain numbers of arguments does.
type overloadCase struct {
	counts []int // the numbers of arguments, ascending
	// accept is the overloads that accept those counts, as they are declared.
	// A call reaches the only one, and where there are several the one that
	// the value of the argument at pos says (resolutionTests). None where no
	// overload accepts the counts.
	accept []overloadSig
	// pos is the argument that tells several apart (distinguishingIndex): -1
	// where there is one overload or none, and where nothing tells them
	// apart, in which case the first declared is the one called.
	pos int
}

// dispatchOverloads says which of sigs, the overloads of the operation name
// (or an interface's constructors, for the name "constructor"), a call
// reaches, as Web IDL's overload resolution algorithm does: by its number of
// arguments, and by the value of the argument that tells apart the overloads
// that accept that number (distinguishingIndex). cases is the counts that
// each do something of their own, and rest is every other count: the
// highest any overload declares (one more, where an overload is variadic),
// any above it, and any below it that does the same. Arguments past the most
// any overload declares are ignored, unless an overload is variadic, in which
// case only the variadic ones accept them.
//
// Overloads that accept one count and that Web IDL does not tell apart are
// reported to diag, for kind and idlName as resolveOverloads has them.
func dispatchOverloads(name string, sigs []overloadSig, diag *Diagnostics, kind, idlName string) (cases []overloadCase, rest overloadCase) {
	// Of overloads nothing tells apart, the first declared is the one called.
	sigs = slices.Clone(sigs)
	slices.SortStableFunc(sigs, func(a, b overloadSig) int { return a.decl - b.decl })
	top := 0
	for _, s := range sigs {
		top = max(top, len(s.types))
	}
	if slices.ContainsFunc(sigs, func(s overloadSig) bool { return s.variadic }) {
		top++
	}
	byCount := make([]overloadCase, top+1)
	for n := range byCount {
		c := overloadCase{counts: []int{n}}
		c.accept = slices.DeleteFunc(slices.Clone(sigs), func(s overloadSig) bool { return !s.accepts(n) })
		c.pos = distinguishingIndex(c.accept, n)
		byCount[n] = c
	}

	// Counts that do the same thing are one case.
	same := groupInOrder(byCount, func(c overloadCase) string {
		key := strconv.Itoa(c.pos)
		for _, s := range c.accept {
			key += "|" + s.goName
		}
		return key
	})
	for _, counts := range same {
		c := counts[0]
		for _, more := range counts[1:] {
			c.counts = append(c.counts, more.counts...)
		}
		isRest := c.counts[len(c.counts)-1] == top
		for i, s := range c.accept {
			var untold []string
			for _, later := range c.accept[i+1:] {
				if c.pos < 0 || !s.typeAt(c.pos).toldFrom(later.typeAt(c.pos)) {
					untold = append(untold, later.goName)
				}
			}
			if len(untold) > 0 {
				diag.Add("warning", fmt.Sprintf("%s %q: overloads of %q called with %s argument(s): Web IDL does not tell %q from %s — a value both take reaches whichever the algorithm comes to first",
					kind, idlName, name, countsLabel(c.counts, isRest), s.goName, quotedList(untold)))
			}
		}
		if isRest {
			rest = c
		} else {
			cases = append(cases, c)
		}
	}
	return cases, rest
}

// itoas is each of ns in decimal.
func itoas(ns []int) []string {
	said := make([]string, len(ns))
	for i, n := range ns {
		said[i] = strconv.Itoa(n)
	}
	return said
}

// countsLabel says counts as a diagnostic does: "1", "1 or 2", "1, 2 or 4",
// and where orMore, which is any number above the last as well, "4 or more".
func countsLabel(counts []int, orMore bool) string {
	said := itoas(counts)
	switch {
	case orMore:
		return strings.Join(said, ", ") + " or more"
	case len(said) == 1:
		return said[0]
	}
	return strings.Join(said[:len(said)-1], ", ") + " or " + said[len(said)-1]
}
