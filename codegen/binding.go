package codegen

import (
	"fmt"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// This file is the goja JS-binding backend (CATH-64, under CATH-62). For each
// regular interface it emits a function that defines the interface as Web IDL
// has one (CATH-176): the attributes and the operations on the interface's
// prototype object, each coercing JS values and dispatching into the
// already-generated layer-1 Go interface (see iface.go), the constructor and
// the static members on the interface object, and the constants on both
// (CATH-177). The binding is the "second backend": it is emitted
// to its own output (GenerateBindings → bindings.go), not mixed into the
// layer-1 generated.go.
//
// Shape (interface I):
//
//	func iInterface(ctx *rt.Ctx, i *rt.Interface) {
//		rt.Attribute(i, "name", func(impl I) goja.Value { … }, func(impl I, val goja.Value) { … })
//		rt.Operation(i, "name", length, func(impl I, call goja.FunctionCall) goja.Value { … })
//		rt.UnforgeableAttribute(i, …), rt.UnforgeableOperation(i, …), as those two
//		i.Constant("NAME", ctx.VM().ToValue(INAME))
//		i.StaticAttribute("name", func() goja.Value { … }, func(val goja.Value) { … })
//		i.StaticOperation("name", length, func(call goja.FunctionCall) goja.Value { … })
//		i.Constructor(length, func(call goja.FunctionCall) any { … })
//	}
//
// A static member calls nothing of layer 1's: the engine is asked for it by
// name (rt.StaticEnv), as it is asked to construct an object. A callback
// interface that declares constants has such a function too, which gives its
// object the constants and nothing else (callbackInterfaceDecl).
//
// The runtime makes the interface object and the prototype object, the
// parent's before the child's, and an object of the interface is an ordinary
// object with that prototype (an exception of the runtime's with it, where
// the interface inherits from DOMException): inheritance is the prototype
// chain, and nothing here repeats what an interface inherits.
//
// Only an interface whose objects have indexed or named properties (it has a
// getter, a setter or a deleter, or inherits from one that has) also has a
// type implementing goja's DynamicObject (Get/Set/Has/Delete/Keys), which
// answers for the object as Web IDL has a legacy platform object answer: for
// its indices, its names, and the properties a script gives it. Its define
// function says so (rt.Instances). One type answers for an object, with the
// getter, setter and deleter of each kind that its interface has, its own or
// the nearest it inherits, and asks no other type:
//
//	type IBinding struct {
//		ctx  *rt.Ctx            // runtime context (vm, identity cache) — jsbinding pkg
//		impl I                  // the engine object satisfying the layer-1 interface
//		own  *rt.OwnProperties  // its unforgeable members, what a script gave it, and what its prototypes have
//	}
//
//	func newIBinding(ctx *rt.Ctx, impl I, own *rt.OwnProperties) *IBinding
//
// # Runtime shim
//
// The generated bodies call into the hand-written runtime shim — the jsbinding
// package (CATH-66), imported under the alias `rt` (configurable via
// Options.RuntimeImportPath). That package defines Ctx, Coerce[T], the Web IDL
// conversions (ToInteger[T] and its Clamp and EnforceRange forms, ToFloat[T],
// ToUnrestrictedFloat[T], ToDOMString[T], ToDOMStringNullEmpty[T],
// ToUSVString[T], ToUSVStringNullEmpty[T], USVString, ToByteString[T], ToEnum[T] and EnumValue[T], ToInterface[T], ToNumeric,
// Sequence, Record, DictionaryObject with Member, MemberOr, MemberOrEmpty and
// RequiredMember, ToCallback, ToCallbackOrNull and ToCallbackInterface with
// the Callback that the generated type of a callback embeds (its Ctx, Invoke
// and TryInvoke) and TryCallAs, ToBuffer[T] with WrapBufferAs for a buffer source,
// Nullable, Nilable, Given, Optional, OptionalOr, ConvertArgs,
// Infinity[T], NaN[T], NegativeZero[T]),
// WrapAs[T], WrapNullable[T], AsArrayIndex, IsArrayIndex, IndexKeys, HasName,
// NewCtx, (Ctx)
// Expose/Environment/ConstructOverload/WrapAny/Unwrap/RequireArgs/
// Callback/SameObject/ReflectGet|Set*/CallStatic/GetStatic/SetStatic with
// StaticResult[T], Interface (its Constructor, Constant, StaticAttribute,
// StaticOperation, IteratedBy, SameAs and ArrayIteration) with
// Attribute, Operation, NamedSetter, PairIteration, MapIterator and
// SetIterator, and Instances with the OwnProperties it gives,
// what overload resolution asks of a value (the Kind enum and
// (Ctx) ArgKind, Implements[T], (Ctx) IsPlatformObject/IsBufferSource,
// IsCallable, IsIterable), ExposedBinding (with its Adopt field, which the
// entry of DOMException sets, and its Callback field, which that of a
// callback interface sets), ThrowType, NewDOMException, and the
// Env/AttrStore interfaces the engine
// supplies, with StaticEnv, which it may. goja is a real dependency (the shim compiles against it); the
// generated bindings + the manifest's Register entrypoint compile against both.

// NewBindingDecls emits the decls that define the interface in def: its define
// function, and the DynamicObject type where its objects have indexed or named
// properties. Returns nil for a nil def, a non-interface primary, or a
// mixin/callback interface (only regular interfaces are defined).
func NewBindingDecls(def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	// Standalone callers target the default global; GenerateBindings overrides it
	// from Options.ExposureGlobal. exposed=nil → no parent-exposure filtering
	// (the caller, not this function, decides which bindings are emitted).
	return newBindingDeclsFor(def, newMethodSets(tm, nil), diag, "Window", nil)
}

// newBindingDeclsFor is NewBindingDecls parameterized by the target [Exposed]
// global and the set of exposed Go type names (an interface takes nothing of
// an ancestor that is not one of them; nil is every type). An interface not
// exposed to global gets no binding (CATH-65 D4).
func newBindingDeclsFor(def *webidl.MergedDef, ms *methodSets, diag *Diagnostics, global string, exposed map[string]bool) []Decl {
	if def == nil {
		return nil
	}
	tm := ms.tm
	iface, ok := def.Primary.(*webidl.Interface)
	if !ok || iface.Variant != webidl.IfaceRegular {
		return nil
	}
	if !hasAlnum(iface.Name) {
		diag.Add("error", fmt.Sprintf("interface name %q has no letter or digit content; cannot produce a binding type", iface.Name))
		return nil
	}
	if !exposedTo(ParseExtAttrs(iface.ExtAttrs, diag).ExposedScopes, global) {
		return nil
	}

	b := newBindingBuilder(def, ms, diag, exposed)
	isKeyed := keyed(def, tm, exposed)
	if isKeyed {
		// The type is declared, and so its name is said if it is not the
		// one it asked for.
		ms.names.declare(def, bindingGoName(b.typeName), diag)
		// An object of an interface under DOMException is the runtime's
		// exception (rt.Ctx.Expose), and a dynamic object is not one.
		if underRuntimeException(def, exposed) {
			diag.Add("warning", fmt.Sprintf("interface %q: it inherits from %s and has indexed or named properties — its objects answer for those and are no exceptions", iface.Name, runtimeDOMException))
		}
	}
	b.addMembers(def)
	if parent := parentTypeName(def); parent != "" {
		// The prototype an interface inherits from is the runtime's to find
		// (rt.Ctx.Expose): that of the nearest interface above it that has
		// one. What is decided here is what only the generator knows of the
		// parent. With [Exposed] filtering a child can be exposed while its
		// parent is not (reachable only under spec-invalid IDL — GenerateBindings
		// does not re-validate the exposure-subset rule), and then nothing of
		// the parent's is the child's. exposed == nil (standalone
		// NewBindingDecls) is every interface exposed.
		if exposed != nil && !exposed[parent] {
			diag.Add("warning", fmt.Sprintf("interface %q: parent %q is not exposed to %q; %q does not inherit its members", iface.Name, iface.Inheritance, global, b.typeName))
		}
	}
	d := b.toDecl()
	d.define = definer(b.typeName)
	if d.indexed.get != "" {
		// Said of the interface that declares the getter, and of no child.
		d.indexed = d.indexed.counted(def, tm, exposed)
		if d.indexed.count == "" {
			diag.Add("warning", fmt.Sprintf("interface %q: no \"length\" attribute counts its indexed properties — the getter is asked for every index", iface.Name))
		}
	}
	if isKeyed {
		// One answer for the whole object (Web IDL's legacy platform object):
		// the getter, setter and deleter of each kind are the interface's own
		// or the nearest it inherits, wherever each is declared.
		for p := range lineage(def, exposed) {
			if p == def {
				continue
			}
			above := newBindingBuilder(p, ms, NewDiagnostics(), exposed)
			above.addMembers(p)
			typeName, calls := goTypeName(p), ms.of(p).calls()
			d.indexed = d.indexed.over(above.indexed.counted(p, tm, exposed).inheritedFrom(typeName, calls))
			d.named = d.named.over(above.named.inheritedFrom(typeName, calls))
		}
		d.overrideBuiltIns = overridesBuiltIns(def, exposed)
	}
	if len(b.arrayIteration) > 0 {
		// A value iterable iterates the object's indexed properties, and its
		// methods are defined where the interface has an indexed getter
		// (Web IDL's "define the iteration methods", step 1). "A value
		// iterator must only be declared on an interface that supports
		// indexed properties", which is one that "defines an indexed
		// property getter": one whose getter is an ancestor's has the
		// methods all the same, and that is said.
		switch {
		case d.indexed.get == "":
			diag.Add("warning", fmt.Sprintf("interface %q: a value iterable is of the indexed properties, and the interface has no indexed property getter — it is given no iteration methods", iface.Name))
		case b.indexed.get == "":
			diag.Add("warning", fmt.Sprintf("interface %q: a value iterable is declared on an interface that inherits an indexed property getter — it is given the iteration methods of the indexed properties all the same", iface.Name))
			fallthrough
		default:
			d.members = append(d.members, arrayIteration(b.arrayIteration))
		}
	}
	// "A pair iterator must not be declared on an interface that supports
	// indexed properties", and "a maplike interface and its inherited
	// interfaces must not have … an indexed property getter", as a setlike
	// one. One that is has its entries, or its values, as Symbol.iterator,
	// over what its indexed getter gives it (ExposedBinding.Indexed). An
	// interface supports indexed properties where it "defines an indexed
	// property getter", so of a pair iterable whose getter is an ancestor's
	// only what is done is said, and not that it is not allowed.
	if b.notOfIndices != "" && d.indexed.get != "" {
		has := "with an indexed property getter, which Web IDL does not allow"
		if b.notOfIndices == pairIterable && b.indexed.get == "" {
			has = "that inherits an indexed property getter"
		}
		said := fmt.Sprintf("interface %q: %s is declared on an interface %s", iface.Name, b.notOfIndices, has)
		if b.iteratedBy != "" {
			said += fmt.Sprintf(" — it is iterated by its %s and not by its indices", b.iteratedBy)
		}
		diag.Add("warning", said)
	}
	d.keyed = isKeyed
	d.calls = ms.of(def).calls()
	return []Decl{d}
}

// underRuntimeException reports whether def's interface inherits, at any
// remove, from DOMException, whose interface object and prototype are the
// runtime's: the runtime has it inherit from those, and makes an object of
// it as it makes an exception (rt.Ctx.Expose). exposed is the types that are
// exposed (nil: all of them): a DOMException that is not is in no list, and
// nothing is under it.
func underRuntimeException(def *webidl.MergedDef, exposed map[string]bool) bool {
	for p := def.Parent; p != nil; p = p.Parent {
		if isRuntimeDOMException(p) {
			return exposed == nil || exposed[goTypeName(p)]
		}
	}
	return false
}

// isRuntimeDOMException reports whether def's interface is DOMException,
// which the runtime provides.
func isRuntimeDOMException(def *webidl.MergedDef) bool {
	return def.Primary.(*webidl.Interface).Name == runtimeDOMException
}

// notTheRuntimes is what the IDL declares of DOMException, whose binding d
// would be, that the runtime's DOMException does not have, sorted, each as a
// warning says it: a member under a name the runtime's has none under, one
// that is of another kind there, a constant that has another value, an
// attribute a script may assign, and indexed and named properties.
func notTheRuntimes(def *webidl.MergedDef, d *bindingDecl) []string {
	values := map[string]string{}
	for _, m := range def.Members {
		if c, ok := m.(*webidl.Constant); ok && c.Value != nil {
			values[c.Name] = c.Value.Number
			if c.Value.Kind == webidl.CVBoolean {
				values[c.Name] = strconv.FormatBool(c.Value.Bool)
			}
		}
	}
	var not []string
	for _, m := range d.members {
		at := slices.Index(runtimeDOMExceptionMembers, m.name)
		// The constants come after the attributes, and count from 1.
		code := at - runtimeDOMExceptionAttributes + 1
		switch {
		case m.static && slices.ContainsFunc(d.members, func(o member) bool { return o.name == m.name && !o.static }),
			m.static && at >= 0:
			not = append(not, "static "+m.name)
		case at < 0:
			not = append(append(not, m.name), m.more...)
		case m.call != "":
			not = append(not, m.name+"()")
		case m.constant != "":
			if v, err := strconv.ParseInt(values[m.name], 0, 64); err != nil || code < 1 || v != int64(code) {
				not = append(not, m.name+" = "+values[m.name])
			}
		case code >= 1:
			not = append(not, "attribute "+m.name)
		case m.set != "":
			not = append(not, "setter of "+m.name)
		}
	}
	for has, props := range map[string]keyedProps{"indexed properties": d.indexed, "named properties": d.named} {
		if props.get != "" || props.set != "" || props.del != "" {
			not = append(not, has)
		}
	}
	// The declaration of an iterable is two members of one name, its method
	// and what it is iterated by.
	slices.Sort(not)
	return slices.Compact(not)
}

// newBindingBuilder is a builder for def's interface, which has none of its
// members yet (addMembers).
func newBindingBuilder(def *webidl.MergedDef, ms *methodSets, diag *Diagnostics, exposed map[string]bool) *bindingBuilder {
	iface := def.Primary.(*webidl.Interface)
	return &bindingBuilder{
		typeName:   IdentSanitize(iface.Name),
		idlName:    iface.Name,
		name:       ms.names.bindingType(def),
		tm:         ms.tm,
		ms:         ms,
		exposed:    exposed,
		diag:       diag,
		goSeen:     make(map[string]bool),
		jsSeen:     make(map[string]bool),
		staticSeen: make(map[string]bool),
		aliased:    make(map[string]member),
		aliases:    resolveAttrAliases(def.Members, ms.tm, diag, iface.Name),
	}
}

// lineage is def's interface and then the ones it inherits from, the nearest
// first, as far as it has anything of theirs: exposed is the types that are
// exposed (nil: all of them), and what is beyond an ancestor that is not one
// of them is not this interface's. Nor is what the IDL declares of
// DOMException, whose objects are the runtime's: an interface under it has
// what the runtime's has (underRuntimeException), which is no indexed or
// named property.
func lineage(def *webidl.MergedDef, exposed map[string]bool) iter.Seq[*webidl.MergedDef] {
	return func(yield func(*webidl.MergedDef) bool) {
		for d := def; d != nil && (d == def || exposed == nil || exposed[goTypeName(d)]); d = d.Parent {
			if d != def && isRuntimeDOMException(d) {
				return
			}
			if !yield(d) {
				return
			}
		}
	}
}

// overridesBuiltIns reports whether def's interface, or one it inherits from
// (lineage), is [LegacyOverrideBuiltIns]: a named property of its objects
// then comes before what their prototypes have.
func overridesBuiltIns(def *webidl.MergedDef, exposed map[string]bool) bool {
	for d := range lineage(def, exposed) {
		if ParseExtAttrs(d.ExtAttrs, NewDiagnostics()).LegacyOverrideBuiltIns {
			return true
		}
	}
	return false
}

// keyed reports whether an object of def's interface has properties of its own
// that are no members: def, or an interface it inherits from, declares an
// indexed or a named special operation. Such an object is a dynamic object,
// and its interface has a type for what the object answers (bindingDecl).
// The interfaces it inherits from are those of its lineage.
func keyed(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) bool {
	for d := range lineage(def, exposed) {
		if own, _ := ownNamedOps(d, tm); own != (namedOps{}) {
			return true
		}
	}
	return false
}

// bindingBuilder accumulates the rendered fragments of one binding type as it
// walks an interface's members. It enforces the SAME drop decisions the layer-1
// generator (iface.go) makes — using the shared name derivations in members.go —
// so the binding never dispatches into a method the interface did not generate.
//
// Two dedup namespaces are tracked:
//   - goSeen: Go method names actually emitted by the layer-1 interface (mirrors
//     iface.go's per-method seen set). A member whose Go name is already claimed
//     is dropped, exactly as iface.go drops it.
//   - jsSeen: the JS keys of the members the prototype is given. This is the
//     binding's own constraint: a key is one property of the prototype, so
//     the first member of a name has it.
//
// What it writes is the body of a function of the runtime's: ctx is the
// runtime context there, impl the engine object, and in an operation's
// function call is the call.
type bindingBuilder struct {
	typeName string
	name     string // the type of what an object answers for itself, where the interface is keyed
	idlName  string
	tm       typemap.Mapper
	ms       *methodSets
	exposed  map[string]bool // the types that are exposed; nil: all of them
	diag     *Diagnostics
	// arrayIteration is the iteration methods a value iterable adds, which
	// are Array.prototype's where the interface has an indexed getter.
	arrayIteration []string
	// notOfIndices is the declaration the interface has that is not of its
	// indices, and that is reported where it has an indexed getter: a pair
	// iterable, a maplike or a setlike ("a maplike"). iteratedBy is the
	// method an object of it is iterated by in place of its indices: none
	// where that is a member the interface declares itself.
	notOfIndices, iteratedBy string
	goSeen                   map[string]bool // Go method names (mirrors iface.go)
	aliases                  attrAliases     // the attributes that are further names for another's property
	jsSeen                   map[string]bool // the keys of the prototype's members
	staticSeen               map[string]bool // the keys of the interface object's: static members, and constants

	members []member // what the prototype is given, in declaration order
	// aliased is the attributes that have a further name (font-family beside
	// fontFamily), by that name: the property is defined again under it where
	// the name is declared.
	aliased map[string]member

	stringifier bool
	indexed     keyedProps                     // what the interface's own indexed special operations give: key variable i
	named       keyedProps                     // and its named ones: key variable key
	overloads   map[string][]*webidl.Operation // the identifiers more than one operation has (groupOverloads)
	declared    []webidl.Member                // the interface's own members
	statics     map[string][]*webidl.Operation // the interface's own static operations, by identifier
}

// member is a property the interface is given. On its prototype: an attribute,
// which has get, or an operation, which has call. On the interface object: a
// static one of either (static). On both: a constant, which has constant. On
// each object, and neither of the two: one that is unforgeable.
type member struct {
	// name is the property's key, and more the keys of the further properties
	// the one member gives: iteration methods the runtime makes together.
	name string
	more []string
	// static is a member of the interface object: nothing of an object of the
	// interface is asked, and get, set and call have no impl.
	static bool
	// unforgeable is an attribute or an operation that is [LegacyUnforgeable].
	unforgeable bool
	// constant is the expression for a constant's value.
	constant string
	// marker is an optional line comment after the first line.
	marker string
	// get is the expression for an attribute's value, and set the statements
	// that assign val to it: "" for an attribute nothing assigns to.
	get, set string
	// call is the statements of an operation's function, which return its
	// result, and length how many arguments the function says it takes.
	call   string
	length int
	// define is the whole statement that gives the interface the member,
	// where it is none of the above: one of the methods an iterable, a
	// maplike or a setlike adds, which the runtime makes.
	define string
}

// addMembers gives the builder the members of def, as the prototype of def's
// interface has them.
func (b *bindingBuilder) addMembers(def *webidl.MergedDef) {
	// Overloaded operations (same name, >1 signature) are emitted once as a
	// single arg-shape dispatcher rather than dropped first-wins; detect them up
	// front so the member walk skips the duplicates.
	b.overloads = groupOverloads(def.Members)
	b.declared = def.Members
	b.statics = operationsByName(def.Members, staticOperation)
	emittedOverload := make(map[string]bool)
	for _, mem := range def.Members {
		if op, ok := mem.(*webidl.Operation); ok && overloadable(op) {
			if grp, multi := b.overloads[op.Name]; multi {
				if !emittedOverload[op.Name] {
					emittedOverload[op.Name] = true
					b.addOverloadedOperation(op.Name, grp)
				}
				if op.Special == "" {
					continue
				}
				// A getter, setter or deleter among the overloads is still the
				// special operation it is, below.
			}
		}
		b.add(mem)
	}
	b.addConstants(def.Members)
}

// keyedProps is what an interface's special operations of one kind, indexed or
// named, let JavaScript do with a property key.
type keyedProps struct {
	get string // the statements that answer a get, given the key; "" when there is no getter
	// count is the expression for how many indices the object has, for the
	// indexed getter: the indices are 0 to one less. "" when nothing counts
	// them (lengthGetter), and the getter is then asked for every index.
	count string
	// names is the expression for the names the object has, for the named
	// getter.
	names string
	// setter is how the value a setter takes is made of what is assigned
	// (specialOp.assigned), and set the method that takes it, as it is
	// called (impl.SetNamed); "" when there is no setter.
	setter conversion
	set    string
	// del is the deleter's method, as it is called; "" when there is none.
	del string
}

// over is k with what it has none of taken from above, an ancestor's: each
// of the getter, the setter and the deleter is the nearest there is.
func (k keyedProps) over(above keyedProps) keyedProps {
	if k.get == "" {
		k.get, k.count, k.names = above.get, above.count, above.names
	}
	if k.setter == "" {
		k.setter, k.set = above.setter, above.set
	}
	if k.del == "" {
		k.del = above.del
	}
	return k
}

// counted is k with the count of its indices, for the indexed special
// operations def's interface declares: what its length attribute says.
func (k keyedProps) counted(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) keyedProps {
	if getter := lengthGetter(def, tm, exposed); k.get != "" && getter != "" {
		k.count = "uint32(impl." + getter + "())"
	}
	return k
}

// inheritedFrom is k, what the special operations an ancestor declares do,
// for an interface that inherits them: each is called on the engine object as
// a value of the ancestor's type, typeName, under the name the ancestor has
// for the method (calls: ifaceMethodSet.calls). A member the interface itself
// declares, which may have taken the name of an operation's method on a value
// of its own type, has no say in it.
func (k keyedProps) inheritedFrom(typeName string, calls map[string]string) keyedProps {
	on := func(src string) string {
		return implAs(callMethods(src, calls), typeName+"(impl)")
	}
	method := func(callee string) string {
		if callee == "" {
			return ""
		}
		return strings.TrimSuffix(on(callee+"("), "(")
	}
	k.get, k.count, k.names = on(k.get), on(k.count), on(k.names)
	k.set, k.del = method(k.set), method(k.del)
	return k
}

// implAs is src, Go source that names the engine object impl, with as in its
// place wherever something of impl's is asked for (impl.).
func implAs(src, as string) string {
	var sb strings.Builder
	for {
		at := strings.Index(src, "impl.")
		if at < 0 {
			sb.WriteString(src)
			return sb.String()
		}
		sb.WriteString(src[:at])
		if at > 0 && (isIdentByte(src[at-1]) || src[at-1] == '.') {
			sb.WriteString("impl.")
		} else {
			sb.WriteString(as + ".")
		}
		src = src[at+len("impl."):]
	}
}

// claim reserves the names a member needs: its JS key, its Go method name, or
// both. An empty name is one the member does not have. When either is taken
// nothing is reserved, and problem is reported at the given severity.
func (b *bindingBuilder) claim(jsName, goName, severity, problem string) bool {
	if (jsName != "" && b.jsSeen[jsName]) || (goName != "" && b.goSeen[goName]) {
		b.diag.Add(severity, problem)
		return false
	}
	if jsName != "" {
		b.jsSeen[jsName] = true
	}
	if goName != "" {
		b.goSeen[goName] = true
	}
	return true
}

// collision is the error for a member whose JS key or Go name is taken.
func (b *bindingBuilder) collision(what, jsName string) string {
	return fmt.Sprintf("interface %q: %s %q dropped — collision (first wins)", b.idlName, what, jsName)
}

// claimMethod reserves a declared member's (attribute/operation) Go name + JS
// key. A collision is malformed IDL (duplicate member name / Go-name clash) — an
// error, first-wins — matching iface.go's behaviour for attributes/operations.
// goName is "" for the identifier of a special operation, whose Go name
// claimGoName has reserved, and for a further name of an attribute's property,
// whose methods the attribute has claimed.
func (b *bindingBuilder) claimMethod(jsName, goName string) bool {
	return b.claim(jsName, goName, "error", b.collision("binding member", jsName))
}

// claimInjected reserves a member the binding INJECTS (iteration methods, a
// maplike's size, toString) that legitimately collides with a declared member
// on real interfaces (e.g. a maplike `get` vs a declared `get()` operation).
// iface.go drops the injected member with a warning in this case; the binding
// does the same — non-fatal, so the rest of the interface still generates.
func (b *bindingBuilder) claimInjected(jsName, goName string) bool {
	return b.claim(jsName, goName, "warning", fmt.Sprintf("interface %q: binding %q skipped — collides with an existing member", b.idlName, jsName))
}

// claimGoName reserves a special operation's Go method name (Index, Named and
// the rest). The property access itself has no JS name, so only the Go-name
// namespace is claimed. A collision with an already-claimed member
// (e.g. an operation `delete` → Delete) drops the special op, first-wins, exactly
// as iface.go's addSpecialMethod does. Without this the two backends could
// disagree and the binding would dispatch into a method the interface lacks.
func (b *bindingBuilder) claimGoName(goName string) bool {
	return b.claim("", goName, "error", specialOpAlreadyDefined(b.idlName, goName))
}

// claimConstKey reserves a constant's JS key, on the interface object and on
// the prototype, since a constant is a property of both: one that a member of
// either has is skipped, with a warning, and so is one the interface object
// has a property of already (keptFromMember). The constant's Go name is
// already deduped by resolveConstants (its own namespace).
func (b *bindingBuilder) claimConstKey(jsName string) bool {
	if keptFromMember(jsName, true) {
		b.diag.Add("warning", keptName(fmt.Sprintf("interface %q", b.idlName), "constant", jsName))
		return false
	}
	taken := fmt.Sprintf("interface %q: binding constant %q skipped — collides with an existing member", b.idlName, jsName)
	if b.staticSeen[jsName] {
		b.diag.Add("warning", taken)
		return false
	}
	if !b.claim(jsName, "", "warning", taken) {
		return false
	}
	b.staticSeen[jsName] = true
	return true
}

func (b *bindingBuilder) add(mem webidl.Member) {
	switch m := mem.(type) {
	case *webidl.Attribute:
		b.addAttribute(m)
	case *webidl.Operation:
		b.addOperation(m)
	case *webidl.IterableLike:
		b.addIterable(m)
	}
	// *webidl.Constant is handled in a separate pass via resolveConstants so the
	// binding and the layer-1 const block agree on which constants survive.
}

func (b *bindingBuilder) addAttribute(a *webidl.Attribute) {
	if a.Special == "static" {
		b.ignorePutForwards(a, "the attribute is static")
		b.addStaticAttribute(a)
		return
	}
	// A further name for an earlier attribute's property is that property
	// again, under this name: the same getter and setter, where the name is
	// declared.
	if b.aliases.skip[a] {
		if m, ok := b.aliased[a.Name]; ok {
			m.name = a.Name
			b.members = append(b.members, m)
			delete(b.aliased, a.Name)
		}
		return
	}

	// [Reflect] (CATH-65 D1/D3): read/write the content attribute directly via
	// the CATH-66 reflect shim, bypassing layer-1. iface.go trims the layer-1
	// method for the same attrs (gated on the shared reflectedAttr predicate), so
	// there is no Go method name to claim — only the JS name.
	//
	// This MUST run before the stringifier flag below: iface.go reflect-trims the
	// attr before its own stringifier branch, so a reflected `stringifier
	// attribute` has no layer-1 String(). Were we to set b.stringifier here, the
	// binding would emit a toString dispatching into an impl.String() the
	// interface never declares — a cross-backend divergence.
	if domName, kind, ok := reflectedAttr(a, b.tm); ok {
		b.ignorePutForwards(a, "the attribute is reflected")
		b.addReflectedAttr(a, domName, kind)
		return
	}

	if !validGoIdentBase(IdentSanitize(a.Name)) {
		b.diag.Add("error", fmt.Sprintf("interface %q: attribute %q sanitizes to invalid Go identifier; skipping", b.idlName, a.Name))
		return
	}

	set := ParseExtAttrs(a.ExtAttrs, b.diag)
	if set.ReflectPresent {
		b.diag.Add("warning", fmt.Sprintf("interface %q: [Reflect] on attribute %q of non-reflectable type — keeping the layer-1 accessor", b.idlName, a.Name))
	}

	getter := attrGetterName(a.Name)
	if !b.claimMethod(a.Name, getter) {
		return
	}
	// Only now, as in iface.go: an attribute that is dropped declares no String.
	if a.Special == "stringifier" {
		b.stringifier = true
	}
	// The further names of the property (font-family beside fontFamily) are
	// properties with the same getter and setter, claimed here: what is
	// declared between this attribute and one of them does not have the name.
	var further []string
	for _, alias := range b.aliases.names[a] {
		if b.claimMethod(alias, "") {
			further = append(further, alias)
		}
	}

	// Getter — wrapped in the identity cache for [SameObject] (CATH-65 D7), which
	// is only meaningful on a readonly object-typed attribute; otherwise the
	// directive is dropped with a diagnostic.
	objGet := b.returnExpr(fmt.Sprintf("impl.%s()", getter), a.IDLType)
	m := member{name: a.Name, marker: noopMarker(set), get: objGet}
	if set.SameObject {
		if a.Readonly && isObjectType(a.IDLType, b.tm) {
			m.get = fmt.Sprintf("ctx.SameObject(impl, %q, func() goja.Value { return %s })", a.Name, objGet)
		} else {
			b.diag.Add("warning", fmt.Sprintf("interface %q: [SameObject] on attribute %q ignored — requires a readonly object-typed attribute", b.idlName, a.Name))
		}
	}

	if a.Readonly {
		// [PutForwards=x] (CATH-65 D8): assignment forwards to attribute x of
		// the object the attribute returns. Where there is no such attribute
		// to write, the attribute is the read-only one it is declared as.
		if set.PutForwards != "" {
			if stmts, why := b.forwardedSet(a); why == "" {
				m.set = stmts
			} else {
				b.ignorePutForwards(a, why)
			}
		}
		// [Replaceable] (CATH-65 D8): deferred — own-data-property-on-assign needs
		// the CATH-66 runtime (a replaceProperty shim). Diagnostic marker only.
		if set.Replaceable {
			b.diag.Add("warning", fmt.Sprintf("interface %q: [Replaceable] on attribute %q not implemented — deferred (see CATH-65)", b.idlName, a.Name))
		}
	} else {
		b.ignorePutForwards(a, "the attribute is not read-only")
		m.set = b.setterCall("impl", attrSetterName(a.Name), a)
	}
	b.members = append(b.members, m)
	for _, alias := range further {
		b.aliased[alias] = m
	}
}

// ignorePutForwards reports that the [PutForwards] of a, if it has one, does
// nothing, and why.
func (b *bindingBuilder) ignorePutForwards(a *webidl.Attribute, why string) {
	if name := ParseExtAttrs(a.ExtAttrs, nil).PutForwards; name != "" {
		b.diag.Add("warning", fmt.Sprintf("interface %q: [PutForwards=%s] on attribute %q ignored — %s", b.idlName, name, a.Name, why))
	}
}

// setterCall is the statement that assigns val to the attribute a of obj
// through method, the layer-1 setter obj has for it.
//
// What is assigned to an attribute whose type is an enumeration, and is none
// of its values, is ignored where an argument would be refused. A nullable
// enum is no enumeration to that rule of Web IDL's: it is converted.
func (b *bindingBuilder) setterCall(obj, method string, a *webidl.Attribute) string {
	return b.assignment(a, func(v string) string { return fmt.Sprintf("%s.%s(%s)", obj, method, v) })
}

// assignment is the statement that assigns val to the attribute a: store is
// the call that takes the value, given the expression for it.
func (b *bindingBuilder) assignment(a *webidl.Attribute, store func(v string) string) string {
	if u, nullable := b.tm.NonNull(a.IDLType); !nullable && b.tm.Enum(u) {
		return fmt.Sprintf("if v, ok := rt.EnumValue[%s](ctx, val); ok {\n\t\t\t%s\n\t\t}", goTypeOf(u, b.tm), store("v"))
	}
	return store(b.assigned(a))
}

// assigned is the expression for val, the value assigned to the attribute a,
// converted as a's type has it.
func (b *bindingBuilder) assigned(a *webidl.Attribute) string {
	// [LegacyTreatNonObjectAsNull] is a rule of this place and no other: of
	// what is assigned to an attribute whose type is the callback function,
	// nullable. A value that is no object is null, and nothing is refused.
	if u, nullable := b.tm.NonNull(a.IDLType); nullable {
		if cb := callbackFunctionOf(u, b.tm); cb != nil && ParseExtAttrs(cb.ExtAttrs, nil).LegacyTreatNonObjectAsNull {
			held := goTypeOf(u, b.tm)
			return fmt.Sprintf("rt.ToCallbackOrNull[%s, %s](ctx, val)", held, callbackAdapter(held))
		}
	}
	return conversionOf(a.IDLType, a.ExtAttrs, b.tm).of("ctx", "val")
}

// reflectedSet is the statement that assigns val to the content attribute
// domName of obj, for a, an attribute that is reflected and has no setter. The
// content attribute is written as a's own Go type (reflectedAttr), so the
// value is converted as a's type has it.
func (b *bindingBuilder) reflectedSet(obj, domName string, kind reflectKind, a *webidl.Attribute) string {
	return fmt.Sprintf("ctx.ReflectSet%s(%s, %q, %s)", kind.shimSuffix(), obj, domName, b.assigned(a))
}

// forwardedSet is the statements that carry out an assignment to a, an
// attribute with [PutForwards]: they write the attribute [PutForwards] names
// on the object a returns. That attribute may be read-only and forward in its
// turn, and the assignment follows it. Where there is nothing to write at the
// end, why says so and there are no statements.
//
// Web IDL has the assignment throw a TypeError where an attribute on the way
// does not return an object. A nullable interface type is the one way that
// can be so, and the statements then say it before going on.
func (b *bindingBuilder) forwardedSet(a *webidl.Attribute) (stmts, why string) {
	// A call on impl is written under the usual name (callOwnMethods). One
	// on another interface's value is written under the name the interface
	// that declares the member has for it.
	obj := "impl." + attrGetterName(a.Name) + "()"
	through := []*webidl.Attribute{a}
	for from, itsType := a, "its type"; ; {
		name := ParseExtAttrs(from.ExtAttrs, nil).PutForwards
		target, nullable := b.tm.Interface(from.IDLType)
		if target == nil {
			return "", itsType + " is not an interface"
		}
		if nullable {
			v := fmt.Sprintf("fwd%d", len(through))
			stmts += fmt.Sprintf("%s := %s\n\t\tif %s == nil {\n\t\t\trt.ThrowType(ctx.VM(), %q)\n\t\t}\n\t\t",
				v, obj, v, fmt.Sprintf("cannot assign to %q: it is null", from.Name))
			obj = v
		}
		owner := target.Primary.(*webidl.Interface).Name
		mem, declaring := b.memberNamed(target, name)
		if mem == nil {
			return "", fmt.Sprintf("interface %q has no attribute %q", owner, name)
		}
		// An object with a named setter gives it every name it is assigned,
		// whatever the object has under the name (writeSet).
		if setter, val := namedSetter(target, b.tm, b.exposed); setter != nil {
			return stmts + namedSet(obj, b.ms.of(setter).method(namedSetterGoName), fmt.Sprintf("%q", name), val), ""
		}
		to, isAttribute := mem.(*webidl.Attribute)
		if !isAttribute {
			// The size of a maplike or setlike is an attribute, and read-only.
			if it, adds := mem.(*webidl.IterableLike); adds {
				if m, _ := b.addedMember(declaring, it, name); m.render == renderAttr {
					return "", fmt.Sprintf("attribute %q of interface %q is read-only", name, owner)
				}
			}
			return "", fmt.Sprintf("%q of interface %q is not an attribute", name, owner)
		}
		methods := b.ms.of(declaring)
		if !to.Readonly {
			if domName, kind, ok := reflectedAttr(to, b.tm); ok {
				return stmts + b.reflectedSet(obj, domName, kind, to), ""
			}
			return stmts + b.setterCall(obj, methods.method(attrSetterName(to.Name)), to), ""
		}
		switch {
		case ParseExtAttrs(to.ExtAttrs, nil).PutForwards == "":
			return "", fmt.Sprintf("attribute %q of interface %q is read-only", name, owner)
		case to == a:
			return "", "the attributes it forwards to lead back to it"
		case slices.Contains(through, to):
			return "", "the attributes it forwards to forward to one another without end"
		}
		obj += "." + methods.method(attrGetterName(to.Name)) + "()"
		through = append(through, to)
		from, itsType = to, fmt.Sprintf("the type of attribute %q of interface %q", name, owner)
	}
}

// memberNamed is the member that is the property name of a value of def, and
// the interface that declares it, def or an ancestor. It is the nearest
// interface's that has one, and in an interface what that interface's own
// binding makes of the name: an attribute or an operation that is not static,
// then a constant, then a declaration (a maplike, say) that adds a member of
// the name. A stringifier's identifier is no property. So an operation
// declared in place of an attribute the interface inherits is the answer, and
// the attribute is not.
func (b *bindingBuilder) memberNamed(def *webidl.MergedDef, name string) (webidl.Member, *webidl.MergedDef) {
	for d := def; d != nil; d = d.Parent {
		var constant, adds webidl.Member
		for _, mem := range d.Members {
			switch m := mem.(type) {
			case *webidl.Attribute:
				if m.Name == name && m.Special != "static" {
					return m, d
				}
			case *webidl.Operation:
				if m.Name == name && m.Special != "static" && m.Special != "stringifier" {
					return m, d
				}
			case *webidl.Constant:
				if m.Name == name && constant == nil {
					constant = m
				}
			case *webidl.IterableLike:
				if adds == nil && m.Kind != webidl.IterAsyncIterable && b.addsMember(d, m, name) {
					adds = m
				}
			}
		}
		if constant != nil {
			return constant, d
		}
		if adds != nil {
			return adds, d
		}
	}
	return nil, nil
}

// addedMember is the member of the name that it, a declaration of def, adds
// to the values of def: a method, or the size of a maplike or setlike. ok is
// false where it adds none.
func (b *bindingBuilder) addedMember(def *webidl.MergedDef, it *webidl.IterableLike, name string) (m iterMethod, ok bool) {
	methods := resolveIterMethods(it, b.tm, b.ms.names, NewDiagnostics(), "", def.Members)
	i := slices.IndexFunc(methods, func(m iterMethod) bool { return m.jsName == name || slices.Contains(m.more, name) })
	if i < 0 {
		return iterMethod{}, false
	}
	return methods[i], true
}

// addsMember reports whether addedMember finds one.
func (b *bindingBuilder) addsMember(def *webidl.MergedDef, it *webidl.IterableLike, name string) bool {
	_, ok := b.addedMember(def, it, name)
	return ok
}

// namedSetter is the interface that declares the named setter the binding of
// def carries out, def or its nearest ancestor with one, and how the value the
// setter takes is made. There is no interface where there is no such
// setter. The ancestors are those of its lineage: a setter beyond one that
// is not exposed is not carried out.
func namedSetter(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) (declaring *webidl.MergedDef, val conversion) {
	for d := range lineage(def, exposed) {
		if own, val := ownNamedOps(d, tm); own.set {
			return d, val
		}
	}
	return nil, ""
}

// namedSet is the statement that gives val, converted as the setter's value
// is, to the named setter method of obj, for the name key is the expression
// of.
func namedSet(obj, method, key string, val conversion) string {
	return setCall(obj+"."+method, key, val)
}

// setCall is the statement that gives val, converted as a setter's value is,
// to the setter method set (keyedProps.set), for the key the expression key
// is of.
func setCall(set, key string, val conversion) string {
	return fmt.Sprintf("%s(%s, %s)", set, key, val.of("ctx", "val"))
}

// addReflectedAttr gives the prototype an attribute that is read (and, where
// it is writable, written) through the CATH-66 reflect shim instead of any
// layer-1 method.
func (b *bindingBuilder) addReflectedAttr(a *webidl.Attribute, domName string, kind reflectKind) {
	if !b.claim(a.Name, "", "error", b.collision("reflected attribute", a.Name)) {
		return
	}
	get := fmt.Sprintf("ctx.ReflectGet%s(impl, %q)", kind.shimSuffix(), domName)
	if u, _ := b.tm.NonNull(a.IDLType); kind == reflectString && u.Base == "USVString" {
		// Another attribute, a DOMString, can be the same content attribute.
		get = "rt.USVString(" + get + ")"
	}
	m := member{name: a.Name, get: b.returnExpr(get, a.IDLType)}
	if !a.Readonly {
		m.set = b.reflectedSet("impl", domName, kind, a)
	}
	b.members = append(b.members, m)
}

// addValue gives the prototype a property that is read as an attribute is and
// that nothing assigns to: value is the expression for what it is.
func (b *bindingBuilder) addValue(jsName, value string) {
	b.members = append(b.members, member{name: jsName, get: value})
}

// quotedList writes names quoted, with commas between: "fontFamily",
// "font-family".
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	return strings.Join(quoted, ", ")
}

// noopMarker returns a trailing line-comment naming the recognized-but-no-op
// extended attributes present (CEReactions/NewObject/Unscopable), or "" if none.
// They have no binding behavior in CATH-65 (D9) — the comment keeps them
// greppable in the generated source.
func noopMarker(set ExtAttrSet) string {
	var names []string
	if set.CEReactions {
		names = append(names, "[CEReactions]")
	}
	if set.NewObject {
		names = append(names, "[NewObject]")
	}
	if set.Unscopable {
		names = append(names, "[Unscopable]")
	}
	if len(names) == 0 {
		return ""
	}
	return " // " + strings.Join(names, " ") + " recognized, not implemented (CATH-65)"
}

// addOperation emits the function for an operation that is not overloaded. A
// call with fewer arguments than it requires is refused (emitCallable), as an
// overloaded operation refuses a count no overload accepts
// (addOverloadedOperation).
func (b *bindingBuilder) addOperation(op *webidl.Operation) {
	if op.Special != "" {
		b.addSpecialOp(op)
		return
	}
	if op.Name == "" {
		return // anonymous, non-special — nothing to dispatch
	}
	goName := opGoName(op.Name)
	if !validGoIdentBase(goName) {
		b.diag.Add("error", fmt.Sprintf("interface %q: operation %q sanitizes to invalid Go identifier; skipping", b.idlName, op.Name))
		return
	}
	if !b.claimMethod(op.Name, goName) {
		return
	}
	marker := noopMarker(ParseExtAttrs(op.ExtAttrs, b.diag))
	// What cannot be mapped is layer 1's to report, where the method is declared.
	body, void := methodCall(goName, buildParams(op.Arguments, b.tm, NewDiagnostics(), b.idlName)), true
	if !isVoidReturn(op.ReturnType) {
		body, void = b.returnExpr(body, op.ReturnType), false
	}
	b.emitCallable(op.Name, body, void, marker, webidl.RequiredCount(op.Arguments))
}

// returnExpr renders the goja.Value expression for a non-void return of IDL
// type ret: wrapResult, for the Go type ret maps to.
func (b *bindingBuilder) returnExpr(call string, ret *webidl.IDLType) string {
	return wrapResult("ctx", call, goTypeOf(ret, b.tm), resultAsOf(ret, b.tm))
}

// resultAs is what the IDL type of a result says of how its Go value is made
// a JavaScript value, where the Go type does not say it (wrapResult).
type resultAs struct {
	// nilIsNull is what nilIsNull says of the type.
	nilIsNull bool
	// buffer is the buffer source type the type is, where it is one and no
	// more: the Go type of every one is the same struct, and the object made
	// of it is of the type declared.
	buffer string
}

func resultAsOf(t *webidl.IDLType, tm typemap.Mapper) resultAs {
	as := resultAs{nilIsNull: nilIsNull(t, tm)}
	if types, ok := tm.BufferSource(t); ok && len(types) == 1 {
		as.buffer = types[0]
	}
	return as
}

// nilIsNull reports whether a nil result of IDL type t is null: t is a
// nullable sequence or record. The Go type of one, a slice or a map, is that
// of the type that is not nullable, whose nil is the one with nothing in it;
// so the call the binding makes has to say which the type is (wrapResult).
func nilIsNull(t *webidl.IDLType, tm typemap.Mapper) bool {
	u, nullable := tm.NonNull(t)
	return nullable && u != nil && (u.IsSequenceLike() || u.Generic == "record")
}

// wrapResult renders the goja.Value for a non-void return expression call whose
// Go type is goType, using recv as the runtime-context expression. Primitives
// go through VM().ToValue, a string through WrapString. Everything else goes through rt.WrapAs, which keeps
// an object's identity, wraps one it has not seen as the interface it says it
// is or else as goType, and turns a nullable primitive, a sequence or a
// record into its JS value. A result held as `any` has no type to be wrapped
// as: WrapAny.
//
// as is what the result's IDL type says besides: for a nullable sequence or
// record the call is rt.WrapNullable, and for a buffer source type
// rt.WrapBufferAs, which makes an object of that type. A buffer source whose
// type is more than one (BufferSource) is what its kind says, by rt.WrapAs.
func wrapResult(recv, call, goType string, as resultAs) string {
	switch {
	case as.buffer != "":
		return fmt.Sprintf("rt.WrapBufferAs(%s, %s, %q)", recv, call, as.buffer)
	case goType == "string":
		return fmt.Sprintf("%s.WrapString(%s)", recv, call)
	case classGoType(goType) != classObject:
		return fmt.Sprintf("%s.VM().ToValue(%s)", recv, call)
	case heldAsAny(goType):
		return fmt.Sprintf("%s.WrapAny(%s)", recv, call)
	case as.nilIsNull:
		return fmt.Sprintf("rt.WrapNullable[%s](%s, %s)", goType, recv, call)
	}
	return fmt.Sprintf("rt.WrapAs[%s](%s, %s)", goType, recv, call)
}

// addOverloadedOperation emits a single arg-shape dispatcher for an operation
// name that has multiple signatures (CATH-65 D6). resolveOverloads (members.go)
// is the shared source of truth for the per-overload Go method names, so the
// layer-1 methods iface.go declares and the calls emitted here cannot drift.
// dispatchOverloads says which of them a call reaches, by its number of
// arguments (CATH-115) and the value of the one that tells them apart
// (CATH-135).
func (b *bindingBuilder) addOverloadedOperation(name string, ops []*webidl.Operation) {
	if !validGoIdentBase(opGoName(name)) {
		b.diag.Add("error", fmt.Sprintf("interface %q: operation %q sanitizes to invalid Go identifier; skipping", b.idlName, name))
		return
	}
	if !b.claim(name, "", "error", b.collision("overloaded operation", name)) {
		return
	}

	sigs := resolveOverloads(name, ops, b.tm, b.diag, ownerInterface, b.idlName)
	for _, s := range sigs {
		if !s.special {
			b.goSeen[s.goName] = true // mirror the layer-1 methods iface.go will declare
		}
	}

	cases, rest := dispatchOverloads(name, sigs, b.diag, ownerInterface, b.idlName)
	body := overloadSwitch(b.idlName+"."+name, "ctx", cases, rest, overloadBranch, refuseWith("goja.Undefined()"))

	// The function says it takes the fewest arguments any overload requires.
	length := fewestRequired(ops, operationArgs)
	marker := noopMarker(ParseExtAttrs(ops[0].ExtAttrs, b.diag))
	b.members = append(b.members, member{name: name, marker: marker, call: body, length: length})
}

// overloadSwitch renders what a call of what does where cases and rest say
// which overload it reaches (dispatchOverloads), for an operation or a
// constructor: call is the call, and ctx the expression for the runtime
// context. By the number of arguments, and where several overloads accept that
// number by what the value of the argument that tells them apart is
// (resolutionTests), it runs reach for the overload the call reaches, or
// refuse with the TypeError's message where it reaches none.
func overloadSwitch(what, ctx string, cases []overloadCase, rest overloadCase, reach func(overloadSig) string, refuse func(msg string) string) string {
	body := func(c overloadCase) string {
		if len(c.accept) == 0 {
			return refuse(noOverloadTakes(what))
		}
		if c.pos < 0 {
			return reach(c.accept[0])
		}
		tests, otherwise := resolutionTests(ctx, c.accept, c.pos, false)
		last := refuse(noOverloadTakesValue(what, c.pos))
		if otherwise != nil {
			last = reach(*otherwise)
		}
		if len(tests) == 0 {
			return last
		}
		var sw strings.Builder
		fmt.Fprintf(&sw, "switch v := call.Argument(%d); {\n", c.pos)
		for _, t := range tests {
			fmt.Fprintf(&sw, "case %s:\n%s", strings.Join(t.conds, ", "), reach(t.sig))
		}
		fmt.Fprintf(&sw, "default:\n%s}\n", last)
		return sw.String()
	}
	// One case for the counts that do something of their own, and the default
	// for the rest: the highest count, any above it, and any that does what
	// they do. (Two counts can do one thing with different overloads to
	// choose from, where Web IDL does not tell the overloads apart.)
	last := body(rest)
	var sw strings.Builder
	for _, c := range cases {
		if does := body(c); does != last {
			fmt.Fprintf(&sw, "case %s:\n%s", strings.Join(itoas(c.counts), ", "), does)
		}
	}
	if sw.Len() == 0 {
		return last
	}
	return fmt.Sprintf("switch len(call.Arguments) {\n%sdefault:\n%s}\n", sw.String(), last)
}

// methodCall renders a call of the layer-1 method goName from inside a JS
// function, with the values the call gives its parameters (callArgs). A
// variadic one's are spread into the method's own variadic parameter.
func methodCall(goName string, params []ifaceParam) string {
	args := callArgs("ctx", params)
	if n := len(params); n > 0 && params[n-1].variadic {
		args[n-1] += "..."
	}
	return fmt.Sprintf("impl.%s(%s)", goName, strings.Join(args, ", "))
}

// overloadBranch renders the coercion + dispatch (+ return) for one overload.
func overloadBranch(s overloadSig) string {
	call := methodCall(s.goName, s.params)
	if s.returnType == "" {
		return fmt.Sprintf("%s\nreturn goja.Undefined()\n", call)
	}
	return "return " + wrapResult("ctx", call, s.returnType, s.as) + "\n"
}

// addSpecialOp records a special operation (static/stringifier/getter/setter/
// deleter). A getter, setter or deleter claims its Go name through the shared
// dedup so it mirrors iface.go's drop decisions; a static operation is a
// function of the interface object (addStaticOperation), and stringifiers
// surface a toString key.
func (b *bindingBuilder) addSpecialOp(op *webidl.Operation) {
	switch op.Special {
	case "static":
		// Those of one name are one function, given where the first is declared.
		if group := b.statics[op.Name]; len(group) > 0 && group[0] == op {
			b.addStaticOperation(op.Name, group)
		}
	case "stringifier":
		b.stringifier = true
	case "getter", "setter", "deleter":
		sp, ok := resolveSpecialOp(op, b.tm, b.diag, b.idlName)
		if !ok || !b.claimGoName(sp.goName) {
			return
		}
		props, key := &b.indexed, "i"
		if sp.named {
			props, key = &b.named, "key"
		}
		switch op.Special {
		case "getter":
			// A named getter answers only for the names the object has, which
			// layer 1 declares a method for when it declares the getter.
			if sp.named {
				if !b.claimGoName(supportedNamesGoName) {
					return
				}
				props.names = "impl." + supportedNamesGoName + "()"
			}
			call := fmt.Sprintf("impl.%s(%s)", sp.goName, key)
			if sp.returnType == "" {
				// The getter has no result: call it, then give the no-value result.
				props.get = call + "\n\t\treturn goja.Undefined()"
			} else {
				props.get = "return " + b.returnExpr(call, op.ReturnType)
			}
		case "setter":
			props.setter, props.set = sp.assigned(), "impl."+sp.goName
		case "deleter":
			props.del = "impl." + sp.goName
		}
		// An identifier makes the same method callable by name: c.item(0). It
		// is called with the method's own signature, not the operation's. One
		// that other operations have too is emitted with them, as an overload.
		if _, overloaded := b.overloads[op.Name]; op.Name != "" && !overloaded && b.claimMethod(op.Name, "") {
			marker := noopMarker(ParseExtAttrs(op.ExtAttrs, b.diag))
			// What a call has to give is the operation's to say, all the same.
			body, void := methodCall(sp.goName, sp.params), true
			if sp.returnType != "" {
				body, void = b.returnExpr(body, op.ReturnType), false
			}
			b.emitCallable(op.Name, body, void, marker, webidl.RequiredCount(op.Arguments))
		}
	}
}

// claimStatic reserves the key of a static attribute or a static operation,
// which is a property of the interface object. The first of a name has it and
// a later one is dropped, with an error, as a second regular member of a name
// is (claimMethod). Layer 1 keeps both: its functions for the two are named
// apart. The keys are their own namespace: a static member and a regular one
// of the same name are two properties, of two objects. A name the interface
// object has a property of already is left out, with a warning
// (keptFromMember).
func (b *bindingBuilder) claimStatic(what, jsName string) bool {
	if keptFromMember(jsName, false) {
		b.diag.Add("warning", keptName(fmt.Sprintf("interface %q", b.idlName), what, jsName))
		return false
	}
	if b.staticSeen[jsName] {
		b.diag.Add("error", b.collision(what, jsName))
		return false
	}
	b.staticSeen[jsName] = true
	return true
}

// staticResult is the expression for the Go value of type goType that the
// engine answered a static member with (rt.StaticEnv), answer being the call
// that asks it and what the member, as an error names it.
func staticResult(goType, answer, what string) string {
	return fmt.Sprintf("rt.StaticResult[%s](ctx, %s, %q)", goType, answer, what)
}

// addStaticAttribute gives the interface object a static attribute. Nothing
// of layer 1 is called: the engine is asked for the value by the interface's
// name and the attribute's (rt.StaticEnv), and what it answers is made a
// JavaScript value as a regular attribute's is. What cannot be mapped is layer
// 1's to report, where the attribute's functions are declared.
func (b *bindingBuilder) addStaticAttribute(a *webidl.Attribute) {
	if !b.claimStatic("static attribute", a.Name) {
		return
	}
	what := b.idlName + "." + a.Name
	answer := fmt.Sprintf("ctx.GetStatic(%q, %q)", b.idlName, a.Name)
	goType := goTypeOf(a.IDLType, b.tm)
	m := member{
		name:   a.Name,
		static: true,
		marker: noopMarker(ParseExtAttrs(a.ExtAttrs, NewDiagnostics())),
		get:    wrapResult("ctx", staticResult(goType, answer, what), goType, resultAsOf(a.IDLType, b.tm)),
	}
	if !a.Readonly {
		m.set = b.assignment(a, func(v string) string {
			return fmt.Sprintf("ctx.SetStatic(%q, %q, %s)", b.idlName, a.Name, v)
		})
	}
	b.members = append(b.members, m)
}

// addStaticOperation gives the interface object the function for the static
// operations ops, which are those of one name. A call reaches the overload
// Web IDL's algorithm says, as a call of a regular operation does
// (dispatchOverloads), and the engine is told which by its place among them
// as they are declared (rt.StaticEnv): no function of layer 1's is called, so
// every overload is one a call can reach, whatever layer 1 names it. What
// cannot be mapped is layer 1's to report, where the functions are declared.
func (b *bindingBuilder) addStaticOperation(name string, ops []*webidl.Operation) {
	if !b.claimStatic("static operation", name) {
		return
	}
	what := b.idlName + "." + name
	sigs := make([]overloadSig, len(ops))
	for n, op := range ops {
		// In goName's place, what a warning says the overload by: its number.
		sigs[n] = overloadSigFor(op, overloadShape(op.Arguments, b.tm), fmt.Sprintf("overload %d", n), b.tm, NewDiagnostics(), b.idlName, name)
		sigs[n].decl = n
	}
	// The function says it takes the fewest arguments any overload requires.
	length := fewestRequired(ops, operationArgs)
	reach := func(s overloadSig) string {
		answer := fmt.Sprintf("ctx.CallStatic(%q, %q, %d, []any{%s})", b.idlName, name, s.decl, strings.Join(callArgs("ctx", s.params), ", "))
		if s.returnType == "" {
			return fmt.Sprintf("%s\nreturn goja.Undefined()\n", answer)
		}
		return "return " + wrapResult("ctx", staticResult(s.returnType, answer, what), s.returnType, s.as) + "\n"
	}
	var body string
	if len(sigs) == 1 {
		// One with fewer arguments than it requires is refused; with several
		// overloads, that is a count none of them accepts.
		body = requireArgs("ctx", length, what) + reach(sigs[0])
	} else {
		cases, rest := dispatchOverloads(name, sigs, b.diag, ownerInterface, b.idlName)
		body = overloadSwitch(what, "ctx", cases, rest, reach, refuseWith("goja.Undefined()"))
	}
	marker := noopMarker(ParseExtAttrs(ops[0].ExtAttrs, NewDiagnostics()))
	b.members = append(b.members, member{name: name, static: true, marker: marker, call: body, length: length})
}

// pairIterable is what a diagnostic calls an iterable<K, V> declaration.
const pairIterable = "a pair iterable"

// addIterable gives the prototype the members an iterable, maplike or setlike
// declaration adds, each over the layer-1 method iface.go emits for it where it
// has one (a value iterable's, and keys of a setlike, have none). Each
// is an INJECTED member (claimInjected): if its Go name was already claimed by
// a declared member, it is dropped with a warning — exactly as iface.go does.
//
// entries, keys and values return iterators, which the runtime makes of the
// sequence the layer-1 method gives (rt.MapIterator, rt.SetIterator), or of
// the pair a pair iterable has at an index, which one layer-1 method gives for
// all three (rt.PairIteration). One of them is what the object is iterated by:
// entries, or values of a setlike, whose keys is its values too. A value
// iterable has Array.prototype's instead, and none of its own
// (arrayIteration).
func (b *bindingBuilder) addIterable(it *webidl.IterableLike) {
	// Async iteration (Symbol.asyncIterator) is deferred (CATH-66+); the layer-1
	// interface still gets AsyncValues/etc., but the binding has no JS surface
	// for it yet.
	if it.Kind == webidl.IterAsyncIterable {
		return
	}
	// resolveIterMethods (members.go) is the shared source of truth for the
	// method set / readonly gating / arity; here we only render each into a
	// member of the prototype over the matching layer-1 method.
	methods := resolveIterMethods(it, b.tm, b.ms.names, b.diag, b.idlName, b.declared)
	if it.Kind == webidl.IterIterable && len(it.Types) == 1 {
		for _, m := range methods {
			if b.claimInjected(m.jsName, m.goName) {
				b.arrayIteration = append(b.arrayIteration, m.jsName)
			}
		}
		return
	}
	b.notOfIndices = map[webidl.IterableKind]string{
		webidl.IterIterable: pairIterable, webidl.IterMaplike: "a maplike", webidl.IterSetlike: "a setlike",
	}[it.Kind]
	iterator := map[webidl.IterableKind]string{
		webidl.IterMaplike: "MapIterator", webidl.IterSetlike: "SetIterator",
	}[it.Kind]
	// by is the method an object is iterated by, and same the one that is
	// another under a second name.
	by, same, of := "entries", "", ""
	if it.Kind == webidl.IterSetlike {
		by, same, of = "values", "keys", "values"
	}
	has := map[string]bool{}
	makes := func(m iterMethod) member {
		return member{name: m.jsName, define: fmt.Sprintf(
			"rt.%s(i, %q, func(impl %s) any { return %s })", iterator, m.jsName, b.typeName, methodCall(m.goName, m.params))}
	}
	var second *iterMethod
	for _, m := range methods {
		switch {
		case m.render == renderAttr:
			// size is read as an attribute is: the property is the value,
			// not a function that gives it. Nothing assigns to it.
			if b.claimInjected(m.jsName, m.goName) {
				b.addValue(m.jsName, iterCallBody(m))
			}
		case m.render == renderSeq:
			if !b.claimInjected(m.jsName, m.goName) {
				continue
			}
			has[m.jsName] = true
			if m.jsName == same {
				second = &m
				continue
			}
			b.members = append(b.members, makes(m))
		case m.render == renderEntry:
			all := append([]string{m.jsName}, m.more...)
			// One method for all the members that read it: each whose name
			// the interface does not have is given, and none is where the
			// method's own name is taken.
			if !b.claim("", m.goName, "warning", fmt.Sprintf("interface %q: iterable method %q conflicts with existing member — this declaration gives it no %s", b.idlName, m.goName, strings.Join(all, ", "))) {
				continue
			}
			var names []string
			for _, name := range all {
				if b.claimInjected(name, "") {
					has[name] = true
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				b.members = append(b.members, member{name: names[0], more: names[1:], define: fmt.Sprintf(
					"rt.PairIteration(i, func(impl %s, index int) %s { return impl.%s(index) }, %s)", b.typeName, m.returnType, m.goName, quotedList(names))})
			}
		default:
			// Each takes what its method does, and requires all of it.
			b.addInjected(m.jsName, m.goName, iterCallBody(m), iterMethodVoid(m), len(m.params))
		}
	}
	switch {
	case second == nil:
	case has[of]:
		b.members = append(b.members, member{name: same, define: fmt.Sprintf("i.SameAs(%q, %q)", same, of)})
	case second.goName == "":
		// Not a member that has the name in JavaScript: one that has the
		// engine's method's (an operation called Values).
		b.diag.Add("warning", fmt.Sprintf("interface %q: binding %q skipped — the setlike's %q is not there to be it", b.idlName, same, of))
	default:
		// What it is a second name of is a member the interface declares
		// instead: it returns an iterator of its own.
		b.members = append(b.members, makes(*second))
	}
	if has[by] {
		b.members = append(b.members, member{name: by, define: fmt.Sprintf("i.IteratedBy(%q)", by)})
		b.iteratedBy = by
	}
}

// arrayIteration is the member that gives a value iterable's prototype the
// iteration methods named, Array.prototype's own.
func arrayIteration(names []string) member {
	return member{name: names[0], more: names[1:], define: fmt.Sprintf("i.ArrayIteration(%s)", quotedList(names))}
}

// iterCallBody renders the goja call body for an iteration method, dispatching
// into the layer-1 method m.goName. The wrap shape comes from m.render (set in
// resolveIterMethods), not from sniffing the rendered Go type — so the binding
// stays decoupled from iface.go's exact type spelling.
func iterCallBody(m iterMethod) string {
	if m.render == renderForEach {
		parts := make([]string, len(m.cbArgs))
		wraps := make([]string, len(m.cbArgs))
		for i, a := range m.cbArgs {
			parts[i] = a.goName + " " + a.goType
			// Not null for nil: see below, where a method's result is wrapped.
			wraps[i] = wrapResult("ctx", a.goName, a.goType, resultAs{})
		}
		if len(m.cbArgs) == 0 {
			panic("iterCallBody: renderForEach requires non-empty cbArgs")
		}
		return fmt.Sprintf(
			"_cb := ctx.Callback(call.Argument(0))\n\tif _cb == nil {\n\t\trt.ThrowType(ctx.VM(), \"forEach argument 1 is not a function\")\n\t\treturn goja.Undefined()\n\t}\n\timpl.ForEach(func(%s) {\n\t\tctx.Invoke(_cb, call.Argument(1), %s, call.This)\n\t})",
			strings.Join(parts, ", "),
			strings.Join(wraps, ", "),
		)
	}
	call := methodCall(m.goName, m.params)
	switch m.render {
	case renderVoid:
		return call
	default: // renderScalar, renderAttr
		// What an iterable, a maplike or a setlike holds is inside it, as an
		// element is inside a sequence: a nil one is empty, here as in what
		// values() and forEach give.
		return wrapResult("ctx", call, m.returnType, resultAs{})
	}
}

// iterMethodVoid reports whether the rendered closure body is a statement (void)
// rather than an expression returning a goja.Value.
func iterMethodVoid(m iterMethod) bool {
	return m.render == renderForEach || m.render == renderVoid
}

// addInjected claims an injected member by (jsName, goName) and, if it survives
// the collision check, gives the prototype its function.
func (b *bindingBuilder) addInjected(jsName, goName, body string, void bool, required int) {
	if !b.claimInjected(jsName, goName) {
		return
	}
	b.emitCallable(jsName, body, void, "", required)
}

// emitCallable gives the prototype an operation's function. body is either an
// expression returning a goja.Value (void=false) or a statement (void=true),
// in which case the function returns goja.Undefined(). marker is an optional
// trailing line-comment (recognized no-op ext-attrs). required is how many
// arguments a call has to give, which is how many the function says it takes:
// a call with fewer throws a TypeError before anything is converted or called.
// It does NOT claim — the caller has already reserved the name.
func (b *bindingBuilder) emitCallable(jsName, body string, void bool, marker string, required int) {
	call := requireArgs("ctx", required, b.idlName+"."+jsName)
	if void {
		call += fmt.Sprintf("%s\nreturn goja.Undefined()\n", body)
	} else {
		call += fmt.Sprintf("return %s\n", body)
	}
	b.members = append(b.members, member{name: jsName, marker: marker, call: call, length: required})
}

// addConstants gives the interface a constant per constant it declares, using
// the shared resolver so the binding references exactly the consts the layer-1
// const block declares (same Go-name dedup + type-mappability gate). A
// constant is a property of the interface object and of the prototype
// (rt.Interface.Constant), so its key is claimed on both (claimConstKey).
func (b *bindingBuilder) addConstants(members []webidl.Member) {
	for _, rc := range resolveConstants(b.typeName, members, b.tm, b.ms.names, b.diag, b.idlName) {
		if !b.claimConstKey(rc.jsName) {
			continue
		}
		b.members = append(b.members, member{name: rc.jsName, constant: constantValue(rc.goName, rc)})
	}
}

// constantValue is the expression for the JavaScript value of the constant
// rc, where value is the Go expression for what it is.
func constantValue(value string, rc resolvedConst) string {
	if rc.goType == "" && rc.value != nil && rc.value.Kind == webidl.CVNumber {
		// A constant declared without a type is an untyped Go constant,
		// which would be taken for an int. A JS number is a float64.
		value = "float64(" + value + ")"
	}
	return "ctx.VM().ToValue(" + value + ")"
}

// lengthGetter is the layer-1 getter that counts an interface's indexed
// properties: that of its `length` attribute, the nearest one if it is
// declared more than once on the way up (lineage). "" when there is none or it does not
// give a count: its type is not a number (which may be a typedef of one), or
// it is reflected and so has no layer-1 getter. The indices are then not
// listed as keys, and the getter is asked for every index.
func lengthGetter(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) string {
	var members []webidl.Member
	for d := range lineage(def, exposed) {
		members = append(members, d.Members...)
	}
	getter, _ := attrGetterOf(members, "length", tm, isGoNumber)
	return getter
}

// attrGetterOf is the usual name of the layer-1 method that reads the
// attribute name of an object of an interface that has members, its own and
// then the ones it inherits, the nearest first, and the Go type of the
// attribute, where that is one that ok accepts: "" where the interface has no
// such attribute, the nearest declaration of it is of another type, or it is
// reflected and so has no method. A static attribute is not the object's.
func attrGetterOf(members []webidl.Member, name string, tm typemap.Mapper, ok func(goType string) bool) (getter, goType string) {
	for _, mem := range members {
		a, isAttr := mem.(*webidl.Attribute)
		if !isAttr || a.Name != name || a.Special == "static" {
			continue
		}
		goType = goTypeOf(tm.Underlying(a.IDLType), tm)
		if _, _, reflected := reflectedAttr(a, tm); reflected || !ok(goType) {
			return "", ""
		}
		return attrGetterName(a.Name), goType
	}
	return "", ""
}

// namedOps says which special operations an interface declares: the named
// getter, setter and deleter, and the indexed getter, setter and deleter.
type namedOps struct{ get, set, del, indexed, indexedSet, indexedDel bool }

// ownNamedOps is the named special operations def itself declares, whether it
// declares an indexed getter, setter or deleter, and how the value its named
// setter takes is made, if it declares one. It goes by what is declared: an
// operation the binding of def leaves out because its method's name was taken
// (an error, which the public entry points refuse to generate from) is counted
// all the same.
func ownNamedOps(def *webidl.MergedDef, tm typemap.Mapper) (n namedOps, setter conversion) {
	for _, mem := range def.Members {
		op, ok := mem.(*webidl.Operation)
		if !ok || (op.Special != "getter" && op.Special != "setter" && op.Special != "deleter") {
			continue
		}
		sp, ok := resolveSpecialOp(op, tm, NewDiagnostics(), "")
		if !ok {
			continue
		}
		if !sp.named {
			n.indexed = n.indexed || op.Special == "getter"
			n.indexedSet = n.indexedSet || op.Special == "setter"
			n.indexedDel = n.indexedDel || op.Special == "deleter"
			continue
		}
		switch op.Special {
		case "getter":
			n.get = true
		case "setter":
			if !n.set {
				n.set, setter = true, sp.assigned()
			}
		case "deleter":
			n.del = true
		}
	}
	return n, setter
}

// unforgeableNames is the names of the members, an interface's own, that are
// [LegacyUnforgeable]: a stringifier gives toString besides the name it has.
// A static member is the interface object's, marked or not.
func unforgeableNames(members []webidl.Member) map[string]bool {
	names := map[string]bool{}
	for _, mem := range members {
		var name, special string
		var attrs []*webidl.ExtAttr
		switch m := mem.(type) {
		case *webidl.Attribute:
			name, special, attrs = m.Name, m.Special, m.ExtAttrs
		case *webidl.Operation:
			name, special, attrs = m.Name, m.Special, m.ExtAttrs
		}
		if special == "static" || !ParseExtAttrs(attrs, nil).LegacyUnforgeable {
			continue
		}
		names[name] = true
		if special == "stringifier" {
			names["toString"] = true
		}
	}
	return names
}

func (b *bindingBuilder) toDecl() *bindingDecl {
	if b.stringifier {
		b.addInjected("toString", "String", "ctx.WrapString(impl.String())", false, 0)
	}
	unforgeable := unforgeableNames(b.declared)
	for i := range b.members {
		b.members[i].unforgeable = unforgeable[b.members[i].name]
	}
	return &bindingDecl{
		name:     b.name,
		idlName:  b.idlName,
		typeName: b.typeName,
		members:  b.members,
		indexed:  b.indexed,
		named:    b.named,
	}
}

// bindingDecl is what is generated for one interface: the function that
// defines it (rt.ExposedBinding.Define), which gives the interface's
// prototype its members and the interface its constructor; and, where an
// object of the interface has indexed or named properties (keyed), the type of
// what such an object answers for itself, a DynamicObject.
type bindingDecl struct {
	define   string // the function that defines the interface
	name     string // the type of what an object answers for itself; declared where keyed
	idlName  string // the IDL interface
	typeName string // the layer-1 interface
	members  []member
	// construct is the statements that have the engine build the object a
	// call of the constructor is for, and return it; "" for an interface with
	// no constructor. constructLength is how many arguments the interface
	// object says it takes.
	construct       string
	constructLength int
	keyed           bool // an object has properties that are no members (keyed)
	// indexed and named are what the interface's special operations of each
	// kind do: its own, and where it is keyed the nearest it inherits of each
	// it does not declare. A named setter takes what is assigned to any name.
	indexed keyedProps
	named   keyedProps
	// overrideBuiltIns is whether a name comes before what the prototypes of
	// an object have ([LegacyOverrideBuiltIns]).
	overrideBuiltIns bool
	// calls is the layer-1 methods that are not under their usual name on a
	// value of this interface, because it or an ancestor declares an inherited
	// member again with another type (ifaceMethodSet.calls).
	calls map[string]string
}

func (d *bindingDecl) declName() string { return d.define }

func (d *bindingDecl) recv() string { return "b *" + d.name }

func (d *bindingDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s(ctx *rt.Ctx, i *rt.Interface) {\n", d.define)
	if d.named.setter != "" {
		// Before the attributes, whose accessors are made knowing of it.
		fmt.Fprintf(&sb, "\trt.NamedSetter(i, func(impl %s, key string, val goja.Value) {\n\t\t%s\n\t})\n",
			d.typeName, setCall(d.named.set, "key", d.named.setter))
	}
	for _, m := range d.members {
		d.writeMember(&sb, m)
	}
	if d.construct != "" {
		fmt.Fprintf(&sb, "\ti.Constructor(%d, func(call goja.FunctionCall) any {\n%s\t})\n", d.constructLength, d.construct)
	}
	if d.keyed {
		fmt.Fprintf(&sb, "\trt.Instances(i, func(impl %s, own *rt.OwnProperties) goja.DynamicObject { return %s(ctx, impl, own) })\n", d.typeName, bindingMaker(d.name))
	}
	sb.WriteString("}\n")
	if d.keyed {
		sb.WriteString("\n")
		d.writeKeyed(&sb)
	}
	return d.callOwnMethods(sb.String())
}

// writeMember writes the call that gives the interface the member m. On the
// prototype: an accessor property for an attribute, with no setter where
// nothing assigns to it, and a function for an operation. On the interface
// object, the same for a static one. On both, a constant. On each object, an
// attribute or an operation that is unforgeable.
func (d *bindingDecl) writeMember(sb *strings.Builder, m member) {
	name := fmt.Sprintf("%q", m.name)
	switch {
	case m.define != "":
		fmt.Fprintf(sb, "\t%s\n", m.define)
		return
	case m.constant != "":
		writeConstant(sb, m)
		return
	case m.static && m.call != "":
		fmt.Fprintf(sb, "\ti.StaticOperation(%s, %d, func(call goja.FunctionCall) goja.Value {%s\n%s\t})\n",
			name, m.length, m.marker, m.call)
		return
	case m.static:
		// No named setter has a say: it is asked of an object of the
		// interface, and this is a property of the interface object.
		set := "nil"
		if m.set != "" {
			set = fmt.Sprintf("func(val goja.Value) {\n%s\n\t}", m.set)
		}
		fmt.Fprintf(sb, "\ti.StaticAttribute(%s, func() goja.Value {%s\nreturn %s\n\t}, %s)\n",
			name, m.marker, m.get, set)
		return
	}
	kind := ""
	if m.unforgeable {
		kind = "Unforgeable"
	}
	if m.call != "" {
		fmt.Fprintf(sb, "\trt.%sOperation(i, %s, %d, func(impl %s, call goja.FunctionCall) goja.Value {%s\n%s\t})\n",
			kind, name, m.length, d.typeName, m.marker, m.call)
		return
	}
	assign := m.set
	// The name of an unforgeable one is not for a named setter (writeSet).
	if d.named.setter != "" && !m.unforgeable {
		// An assignment to an attribute's name is the named setter's, as one
		// to any other name is (Web IDL's [[Set]] for a legacy platform
		// object, step 1.2). goja asks the prototypes about a key before a
		// dynamic object that has no property under it, and an accessor
		// there is the whole answer: so it is the accessor that gives the
		// name to the named setter of the object it is called on
		// (rt.NamedSetter, rt.Attribute), and the attribute of an interface
		// that has the setter is never set: it is given no setter of its
		// own, and a read-only one has an accessor that sets all the same.
		// What that leaves wrong is a read-only attribute of an ancestor
		// that has no named setter itself, which has no setter to give the
		// name with, and a constant, which nothing can write; and the
		// accessor gives the name however it was reached, a call of the
		// setter function included, which Web IDL has set the attribute
		// (CATH-193). An assignment [PutForwards] makes does not come this
		// way at all: it is written from the declared type (forwardedSet,
		// CATH-199).
		assign = ""
	}
	set := "nil"
	if assign != "" {
		set = fmt.Sprintf("func(impl %s, val goja.Value) {\n%s\n\t}", d.typeName, assign)
	}
	fmt.Fprintf(sb, "\trt.%sAttribute(i, %s, func(impl %s) goja.Value {%s\nreturn %s\n\t}, %s)\n",
		kind, name, d.typeName, m.marker, m.get, set)
}

// writeConstant writes the call that gives an interface the constant m, in
// the function that defines it.
func writeConstant(sb *strings.Builder, m member) {
	fmt.Fprintf(sb, "\ti.Constant(%q, %s)\n", m.name, m.constant)
}

// writeKeyed writes the type of what an object of the interface answers for
// itself, as Web IDL has a legacy platform object answer: its indices, its
// names, its unforgeable members, and the properties a script gave it
// (rt.OwnProperties). Every other member is the prototype's, which goja asks
// where the object says it has no property of the key.
func (d *bindingDecl) writeKeyed(sb *strings.Builder) {
	fmt.Fprintf(sb, "type %s struct {\n\tctx *rt.Ctx\n\timpl %s\n\town *rt.OwnProperties\n}\n\n", d.name, d.typeName)

	// The one place a value of the type is made.
	fmt.Fprintf(sb, "func %s(ctx *rt.Ctx, impl %s, own *rt.OwnProperties) *%s {\n\treturn &%s{ctx: ctx, impl: impl, own: own}\n}\n\n",
		bindingMaker(d.name), d.typeName, d.name, d.name)

	d.writeGet(sb)
	d.writeSet(sb)
	d.writeHas(sb)
	d.writeDelete(sb)
	d.writeKeys(sb)
	if d.named.get != "" {
		d.writeNameHelpers(sb)
	}
}

// callOwnMethods rewrites the calls in src, what is generated for the
// interface, that are to a layer-1 method a value of this interface has under
// another name (calls). Everything that writes a call on impl writes it as
// `impl.Method(`, under the member's usual name, and means the method this
// interface has for that member: its own, or the nearest ancestor's. So
// putting the names right here covers every such call there is, and any
// written later. A call on a value of another interface (forwardedSet) is not
// one of them: it is written under the name the interface that declares the
// member has for it (ifaceMethodSet.method).
func (d *bindingDecl) callOwnMethods(src string) string {
	return callMethods(src, d.calls)
}

// callMethods rewrites the calls in src of the layer-1 methods that are under
// another name on the value they are called on (calls: ifaceMethodSet.calls).
func callMethods(src string, calls map[string]string) string {
	pairs := make([]string, 0, 2*len(calls))
	for usual, own := range calls {
		pairs = append(pairs, "impl."+usual+"(", "impl."+own+"(")
	}
	return strings.NewReplacer(pairs...).Replace(src)
}

// method writes a method of the type of what an object answers for itself:
// signature is what follows the receiver, and body its statements, which have
// the runtime context as ctx and the engine object as impl, as a member's
// function has them.
func (d *bindingDecl) method(sb *strings.Builder, signature, body string) {
	fmt.Fprintf(sb, "func (%s) %s {\n", d.recv(), signature)
	if usesIdent(body, "ctx") {
		sb.WriteString("\tctx := b.ctx\n")
	}
	if usesIdent(body, "impl") {
		sb.WriteString("\timpl := b.impl\n")
	}
	sb.WriteString(body)
	sb.WriteString("}\n\n")
}

// usesIdent reports whether src, Go statements, names the variable ident: the
// word, where it is not a field or a method of something (b.impl).
func usesIdent(src, ident string) bool {
	for from := 0; ; {
		at := strings.Index(src[from:], ident)
		if at < 0 {
			return false
		}
		at += from
		from = at + len(ident)
		if at > 0 && (isIdentByte(src[at-1]) || src[at-1] == '.') {
			continue
		}
		if from < len(src) && isIdentByte(src[from]) {
			continue
		}
		return true
	}
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// The five methods below are the internal methods of a legacy platform
// object (Web IDL), as far as goja's dynamic object lets them be said. A key
// is an index the object has, then a name it has that nothing hides, then a
// property a script gave the object, or an unforgeable member of its interface
// (b.own). Any other member is no property of the object: the prototype has
// it, and goja asks the prototypes for every key the object says it has nothing
// under (Get gives nil, Has false). Where the interface has an indexed getter an
// array index is never a name, whether or not the object has the index.

// writeGet writes [[GetOwnProperty]], which a dynamic object answers with a
// value: nil is no property.
func (d *bindingDecl) writeGet(sb *strings.Builder) {
	var body strings.Builder
	if d.indexed.get != "" {
		get := "\t\t" + d.indexed.get + "\n"
		if d.indexed.count != "" {
			// An index the object does not have is no property of it, and is
			// not a name either.
			get = fmt.Sprintf("\t\tif i >= %s {\n\t\t\treturn nil\n\t\t}\n", d.indexed.count) + get
		}
		body.WriteString(ifIndex(get))
	}
	if d.named.get != "" {
		fmt.Fprintf(&body, "\tif b.hasName(key) {\n\t\t%s\n\t}\n", d.named.get)
	}
	body.WriteString("\treturn b.own.Get(key)\n")
	d.method(sb, "Get(key string) goja.Value", body.String())
}

// writeSet writes what an assignment does that goja has not given to the
// prototypes: [[Set]], and [[DefineOwnProperty]], which goja asks the same
// way.
func (d *bindingDecl) writeSet(sb *strings.Builder) {
	var body strings.Builder
	// A setter is for a value. goja gives none (nil) for a definition whose
	// descriptor has no value, which is no data descriptor and so is
	// refused where a setter would have been called
	// ([[DefineOwnProperty]], steps 1.1 and 2.2.2.1); an assignment always
	// has one. Where there is a named setter every key is for a setter, and
	// this is said once.
	const noValue = "if val == nil {\n\t\treturn false\n\t}\n"
	guard := noValue
	if d.named.setter != "" {
		body.WriteString("\t" + noValue)
		guard = ""
	}
	switch {
	case d.indexed.setter != "":
		// An index goes to an indexed setter before any named one ([[Set]],
		// step 1.1).
		body.WriteString(ifIndex(fmt.Sprintf("\t\t%s\t\t%s\n\t\treturn true\n", guard, setCall(d.indexed.set, "i", d.indexed.setter))))
	case d.indexed.get != "" && d.named.setter == "":
		// With no setter to take it, an index is refused: one the object has
		// cannot be written, and one it has not cannot be made
		// ([[DefineOwnProperty]], step 1.2).
		body.WriteString(returnIfIndex("false"))
	}
	if d.named.setter != "" {
		// Every other key that comes here goes to the named setter (step
		// 1.2). So does an index where there is no indexed setter: it is a
		// string like any other. What does not come here is the name of an
		// attribute: goja gives that to the prototype's accessor first,
		// which gives it to the object's named setter in its turn
		// (rt.NamedSetter). An unforgeable member's name is not for it:
		// it cannot be defined ([[DefineOwnProperty]], step 2), and is
		// assigned as the member it is, though the step of [[Set]] above
		// has no such exception, since what comes here may be either.
		body.WriteString("\tif b.own.Unforgeable(key) {\n\t\treturn b.own.Set(key, val)\n\t}\n")
		fmt.Fprintf(&body, "\t%s\n\treturn true\n", setCall(d.named.set, "key", d.named.setter))
	} else {
		if d.named.get != "" {
			// A name the object has cannot be written where there is no
			// setter ([[DefineOwnProperty]], step 2.2.1): not as a property
			// of the object's own, which is all that is left of an
			// assignment that comes here, goja having asked the prototypes
			// about a key the object says it has no property under.
			refuse := "false"
			under := "!b.own.Has(key) && "
			if d.overrideBuiltIns {
				// Here a name is the object's whatever the prototypes have,
				// so they have not been asked, and an assignment to it is
				// theirs first all the same ([[Set]], steps 2 and 3, which do
				// not look at the names): a setter they have is called. A
				// property of the object's own under the name is found
				// before them, and is not written.
				// (And a definition with no value is no assignment.) An
				// unforgeable member is no name, whatever the names are.
				refuse, under = "val != nil && !b.own.Has(key) && b.own.SetInherited(key, val)", "!b.own.Unforgeable(key) && "
			}
			fmt.Fprintf(&body, "\tif %srt.HasName(%s, key) {\n\t\treturn %s\n\t}\n", under, d.named.names, refuse)
		}
		// What is left is an ordinary property of the object.
		body.WriteString("\treturn b.own.Set(key, val)\n")
	}
	d.method(sb, "Set(key string, val goja.Value) bool", body.String())
}

// ifIndex is the statement that carries out body where key is an index, which
// body has as i.
func ifIndex(body string) string {
	return "\tif i, ok := rt.AsArrayIndex(key); ok {\n" + body + "\t}\n"
}

// returnIfIndex is the statement that returns result where key is an index,
// for an answer that does not depend on which.
func returnIfIndex(result string) string {
	return "\tif rt.IsArrayIndex(key) {\n\t\treturn " + result + "\n\t}\n"
}

// hasIndex is the statement that returns whether the object has the index
// key is, where key is one: has is what to return of an index it has, and
// the opposite is returned of one it has not. Only where the interface has an
// indexed getter. Where nothing counts the indices every index is one.
func (d *bindingDecl) hasIndex(has bool) string {
	if d.indexed.count == "" {
		return returnIfIndex(fmt.Sprint(has))
	}
	compare := map[bool]string{true: "<", false: ">="}[has]
	return ifIndex(fmt.Sprintf("\t\treturn i %s %s\n", compare, d.indexed.count))
}

// writeHas writes whether the object has a property of its own under the
// key: an index it has, a name it has that nothing hides, or what a script
// gave it.
func (d *bindingDecl) writeHas(sb *strings.Builder) {
	var body strings.Builder
	if d.indexed.get != "" {
		body.WriteString(d.hasIndex(true))
	}
	name := ""
	if d.named.get != "" {
		name = "b.hasName(key) || "
	}
	fmt.Fprintf(&body, "\treturn %sb.own.Has(key)\n", name)
	d.method(sb, "Has(key string) bool", body.String())
}

// writeDelete writes [[Delete]].
func (d *bindingDecl) writeDelete(sb *strings.Builder) {
	var body strings.Builder
	// An indexed deleter, which Web IDL has none of, takes an index.
	indexDeleter := ""
	if d.indexed.del != "" {
		indexDeleter = fmt.Sprintf("\t\t%s(i)\n\t\treturn true\n", d.indexed.del)
	}
	switch {
	case d.indexed.get == "":
		// Where nothing is read by index, a key that reads as one is a name
		// like any other, and a script can make a property of the object
		// under it: an indexed deleter is given what is neither, below.
		if indexDeleter != "" {
			indexDeleter = "\tif i, ok := rt.AsArrayIndex(key); ok && !b.own.Has(key) {\n" + indexDeleter + "\t}\n"
		}
	case indexDeleter != "":
		body.WriteString(ifIndex(indexDeleter))
		indexDeleter = ""
	default:
		// An index the object has cannot be deleted, and one it has not is
		// deleted already (step 1). The deleter of names is not asked.
		body.WriteString(d.hasIndex(false))
	}
	if d.named.get != "" {
		// A name the object has that nothing hides is the named deleter's,
		// and cannot be deleted where there is none (step 2).
		deleted := "return false"
		if d.named.del != "" {
			deleted = fmt.Sprintf("%s(key)\n\t\treturn true", d.named.del)
		}
		fmt.Fprintf(&body, "\tif b.hasName(key) {\n\t\t%s\n\t}\n", deleted)
	}
	body.WriteString(indexDeleter)
	// What is left is an ordinary delete: of a property a script gave the
	// object, or of nothing, which is not a refusal. A member is such a key,
	// the prototype's and not the object's.
	body.WriteString("\treturn b.own.Delete(key)\n")
	d.method(sb, "Delete(key string) bool", body.String())
}

// writeKeys writes [[OwnPropertyKeys]]: the indices, then the names nothing
// hides, then its unforgeable members, then what a script gave the object, in
// the order it was made.
func (d *bindingDecl) writeKeys(sb *strings.Builder) {
	var body strings.Builder
	body.WriteString("\tvar keys []string\n")
	if d.indexed.count != "" {
		fmt.Fprintf(&body, "\tkeys = append(keys, rt.IndexKeys(%s)...)\n", d.indexed.count)
	}
	if d.named.get != "" {
		fmt.Fprintf(&body, "\tfor _, name := range %s {\n\t\tif !b.hidesName(name) {\n\t\t\tkeys = append(keys, name)\n\t\t}\n\t}\n", d.named.names)
	}
	body.WriteString("\treturn append(keys, b.own.Keys()...)\n")
	d.method(sb, "Keys() []string", body.String())
}

// writeNameHelpers writes the methods that say what a named property is, for
// an interface with a named getter: Web IDL's named property visibility
// algorithm. hidesName is whether the key means something else first: the
// object has a property of its own under it, or an object it inherits from
// has one (unless the interface is [LegacyOverrideBuiltIns]), or it is an
// index, where the interface has an indexed getter (whether or not the object
// has this index). hasName is whether the object has the name now and nothing
// hides it.
func (d *bindingDecl) writeNameHelpers(sb *strings.Builder) {
	hides := "b.own.Has(key)"
	if !d.overrideBuiltIns {
		hides += " || b.own.Inherited(key)"
	}
	if d.indexed.get != "" {
		hides = "rt.IsArrayIndex(key) || " + hides
	}
	d.method(sb, "hidesName(key string) bool", "\treturn "+hides+"\n")
	d.method(sb, "hasName(key string) bool", fmt.Sprintf("\treturn rt.HasName(%s, key) && !b.hidesName(key)\n", d.named.names))
}

// exposedTypeNames returns the sanitized Go type names of the regular interfaces
// exposed to global, so a binding never takes an indexed or named operation
// from an ancestor that is not exposed. Uses a throwaway Diagnostics — the real emit
// pass records any warnings.
func exposedTypeNames(ir *webidl.IR, global string) map[string]bool {
	out := map[string]bool{}
	for _, def := range ir.All() {
		iface, ok := def.Primary.(*webidl.Interface)
		if !ok || iface.Variant != webidl.IfaceRegular || !hasAlnum(iface.Name) {
			continue
		}
		if exposedTo(ParseExtAttrs(iface.ExtAttrs, NewDiagnostics()).ExposedScopes, global) {
			out[IdentSanitize(iface.Name)] = true
		}
	}
	return out
}

// GenerateBindings runs the binding backend over ir: for each regular interface
// exposed to the target global it emits the function that defines it (but for
// DOMException, which is the runtime's), and a DynamicObject type where the
// interface's objects have indexed or named properties, and writes them all to
// bindings.go in opts.OutputDir. It is independent of Generate (which emits the layer-1
// generated.go); the two backends do not share an output file.
func GenerateBindings(ir *webidl.IR, opts Options) error {
	if ir == nil {
		return fmt.Errorf("codegen.GenerateBindings: ir is nil")
	}
	if opts.PackageName == "" {
		return fmt.Errorf("codegen.GenerateBindings: Options.PackageName is required")
	}
	// Validate the output dir up front, before doing any rendering work.
	if fi, err := os.Stat(opts.OutputDir); err != nil {
		return fmt.Errorf("codegen.GenerateBindings: OutputDir %q: %w", opts.OutputDir, err)
	} else if !fi.IsDir() {
		return fmt.Errorf("codegen.GenerateBindings: OutputDir %q: not a directory", opts.OutputDir)
	}

	f, diag := buildBindings(ir, opts)
	if err := diag.settle("codegen.GenerateBindings", "codegen: binding warnings"); err != nil {
		return err
	}

	src, err := f.Render()
	if err != nil {
		return fmt.Errorf("codegen.GenerateBindings: render: %w", err)
	}
	outPath := filepath.Join(opts.OutputDir, "bindings.go")
	if err := os.WriteFile(outPath, src, 0o644); err != nil {
		return fmt.Errorf("codegen.GenerateBindings: write %q: %w", outPath, err)
	}
	return nil
}

// buildBindings builds the bindings file for ir and the diagnostics raised while
// building it. It writes nothing and does not stop on an error diagnostic:
// GenerateBindings decides what an error means.
func buildBindings(ir *webidl.IR, opts Options) (*File, *Diagnostics) {
	names := newPackageNames(ir)
	tm := names.mapper(ir)
	ms := newMethodSets(tm, names)
	diag := NewDiagnostics()
	names.reportClashes(diag)
	global := opts.exposureGlobalOrDefault()
	exposed := exposedTypeNames(ir, global)

	var all []Decl
	converters := map[string]bool{} // the dictionaries' conversions, by name
	var manifest []manifestEntry
	for _, def := range ir.All() {
		if td, ok := def.Primary.(*webidl.Typedef); ok {
			typedefNamesItself(td, tm, diag)
			continue
		}
		if callbackWithoutOperations(def, diag) {
			continue
		}
		if p, ok := def.Primary.(*webidl.Dictionary); ok {
			// Two dictionaries with one name in Go are an error reported
			// already (reportClashes): the first has the conversion.
			if converter := newDictConverter(p, def, tm, diag); !converters[converter.declName()] {
				converters[converter.declName()] = true
				all = append(all, converter)
			}
			continue
		}
		if object := newCallbackInterfaceObject(def, tm, diag, global); object != nil {
			all = append(all, object)
			manifest = append(manifest, object.entry)
		}
		if adapter := newCallbackAdapter(def, tm); adapter != nil {
			all = append(all, adapter)
			continue
		}
		decls := newBindingDeclsFor(def, ms, diag, global, exposed)
		if len(decls) == 0 {
			// An interface with no binding here that inherits from one that
			// has: an object that says it is one is wrapped as that one.
			if iface, ok := def.Primary.(*webidl.Interface); ok && inheritsBinding(def, exposed) {
				manifest = append(manifest, newManifestEntry(exposedEntry{idlName: iface.Name}, def))
			}
			continue
		}
		// Non-empty decls ⇒ def.Primary is a regular, exposed interface, and
		// they are its one bindingDecl.
		iface := def.Primary.(*webidl.Interface)
		binding := decls[0].(*bindingDecl)
		entry := exposedEntry{
			idlName:  iface.Name,
			typeName: IdentSanitize(iface.Name),
			define:   binding.define,
		}
		listed := newManifestEntry(entry, def)
		listed.indexed = binding.indexed.get != ""
		if isRuntimeDOMException(def) {
			// The exceptions engine code raises are the runtime's objects, so
			// the interface object has to be the one they were made by, and
			// an exception the engine returns has to be made by it too.
			// Nothing of the generator's defines the interface.
			diag.Add("warning", fmt.Sprintf("interface %q: the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered", iface.Name))
			// Nor is anything else the IDL declares of it that the
			// runtime's has not: an interface under it inherits the
			// runtime's members, and no others.
			if left := notTheRuntimes(def, binding); len(left) > 0 {
				diag.Add("warning", fmt.Sprintf("interface %q: the runtime provides it, and has no %s — what the IDL declares under those names is in no binding", iface.Name, strings.Join(left, ", ")))
			}
			listed.define, listed.indexed = "", false
			listed.wrap = runtimeException(def, entry.typeName, ms.of(def), tm)
			// And one the engine did not make is given to it as an object
			// of the interface, where the interface asks nothing more of one
			// than an exception has.
			if adopted, unanswered := newScriptException(def, entry.typeName, ms.of(def), tm); adopted != nil {
				all = append(all, adopted)
				listed.adopt = adopted.declName()
			} else {
				diag.Add("warning", fmt.Sprintf("interface %q: an exception a script made has nothing to answer the method %s with — one passed to the engine is a TypeError", iface.Name, unanswered))
			}
		} else {
			binding.construct, binding.constructLength = constructorOf(iface.Name, def.Members, tm, diag)
			all = append(all, binding)
		}
		manifest = append(manifest, listed)
	}

	f := NewFile(opts.PackageName)
	// Import what the declarations use, and no more: an unused import does not
	// compile. Every declaration names the runtime. All but the type of a
	// callback function name goja, and that one does where its method has a
	// value of goja's to write.
	if len(all) > 0 {
		tr := NewImportTracker()
		// Register, which is there wherever the list is, takes goja's runtime.
		usesGoja := len(manifest) > 0 || slices.ContainsFunc(all, func(d Decl) bool { return strings.Contains(d.declSource(), "goja.") })
		if usesGoja {
			tr.Add("github.com/dop251/goja")
		}
		tr.AddAlias("rt", opts.runtimeImportPathOrDefault())
		// The list of bindings names the Go type of each interface that has
		// one. Where there is no list (the conversion of a dictionary or of a
		// callback function is declared though nothing is exposed), or nothing
		// in it but callback interfaces, which have none, nothing uses the
		// package.
		if slices.ContainsFunc(manifest, func(e manifestEntry) bool { return e.typeName != "" }) {
			tr.Add("reflect")
		}
		f.SetImports(tr)
	}
	// No DedupeDecls: binding decls are one-per-interface with no shared
	// singletons, so a repeated declName means two interfaces collided under
	// IdentSanitize — let File.Render surface that as a hard error rather than
	// silently dropping an interface.
	for _, d := range all {
		f.AddDecl(d)
	}
	// The [Exposed] registry (CATH-65 D4/D5) + the generated Register entrypoint
	// (CATH-66): emitted only when there is at least one exposed interface, so
	// an IR with none carries neither.
	if len(manifest) > 0 {
		// In this order: it is the order the two are named in.
		registerName := names.declare(registerFunc, registerFunc, diag)
		manifestName := names.declare(manifestVar, manifestVar, diag)
		f.AddDecl(&registerDecl{name: registerName, manifest: manifestName})
		f.AddDecl(&manifestDecl{name: manifestName, entries: manifest})
	}
	return f, diag
}

// exposedEntry is an exposed interface, as the list of exposed bindings knows
// it. The list also has interfaces with no binding (manifestEntry): of those
// only idlName is set.
type exposedEntry struct {
	idlName  string // JS global name (the IDL interface name)
	typeName string // sanitized Go type name
	define   string // the function that defines the interface
}

// constructorOf is the statements that have the engine build the object a
// call of the constructor of the interface idlName is for, and return it, and
// how many arguments the interface object says it takes: the fewest a
// constructor requires. The statements are "" for an interface with no
// constructor, whose interface object throws an illegal-constructor TypeError
// (rt.Interface). They are the body of a function of the runtime's: ctx is
// the runtime context, and call the call.
//
// An interface with one constructor has the engine build the object by
// Env.Construct; one with several by ctx.ConstructOverload for the constructor
// the call matches, as a call matches an operation's overloads, or throws a
// TypeError where it matches none (CATH-94). Constructors that Web IDL does
// not tell apart are reported to diag.
func constructorOf(idlName string, members []webidl.Member, tm typemap.Mapper, diag *Diagnostics) (construct string, length int) {
	ctors := constructorsOf(members)
	// The arguments the engine is given for the constructor c: each one it
	// declares, converted as an operation's is (callArgs). A variadic one is
	// one slice among them. What cannot be mapped is layer 1's to report.
	args := func(c *webidl.Constructor) string {
		params := buildParams(c.Arguments, tm, NewDiagnostics(), idlName)
		return "[]any{" + strings.Join(callArgs("ctx", params), ", ") + "}"
	}
	switch len(ctors) {
	case 0:
		return "", 0
	case 1:
		// One with fewer arguments than it requires is refused; with several
		// constructors, that is a count none of them accepts.
		length = webidl.RequiredCount(ctors[0].Arguments)
		return requireArgs("ctx", length, idlName+" constructor") +
			fmt.Sprintf("return ctx.Environment().Construct(%q, %s)\n", idlName, args(ctors[0])), length
	}
	// An overload's decl is its place in ctors, and the number the engine is told.
	cases, rest := dispatchOverloads("constructor", constructorSigs(ctors, tm), diag, ownerInterface, idlName)
	reach := func(s overloadSig) string {
		return fmt.Sprintf("return ctx.ConstructOverload(%q, %d, %s)\n", idlName, s.decl, args(ctors[s.decl]))
	}
	return overloadSwitch(idlName+" constructor", "ctx", cases, rest, reach, refuseWith("nil")), fewestRequired(ctors, constructorArgs)
}

// callbackInterfaceDecl is what is generated for a callback interface that
// declares constants and is exposed to the target global: the function that
// gives its object the constants (rt.ExposedBinding.Callback). It is not what
// makes a script's object one of the interface: that is the callback's own
// type (callbackAdapterDecl), which every callback interface of one operation
// has.
type callbackInterfaceDecl struct {
	constants []member
	entry     manifestEntry // the interface's entry in the list of exposed bindings
}

// newCallbackInterfaceObject is the declaration for def, where def is a
// callback interface exposed to global that declares a constant the generator
// can write: nil for anything else. Web IDL gives no object to a callback
// interface that declares none.
//
// Layer 1 declares no constant for a callback interface, so each is written
// here as the value the IDL gives it, of the Go type its IDL type maps to.
func newCallbackInterfaceObject(def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics, global string) *callbackInterfaceDecl {
	iface, ok := def.Primary.(*webidl.Interface)
	if !ok || iface.Variant != webidl.IfaceCallback || !hasAlnum(iface.Name) {
		return nil
	}
	// Nothing is said of an interface this global has not, nor of the extended
	// attributes of one that is given no object: what is wrong with those is
	// said below, once it has one. What is wrong with a constant is said.
	if !exposedTo(ParseExtAttrs(iface.ExtAttrs, NewDiagnostics()).ExposedScopes, global) {
		return nil
	}
	owner := fmt.Sprintf("callback interface %q", iface.Name)
	// One name is one constant: a second declaration of it is not among the
	// members (webidl.Merge keeps the first).
	var constants []member
	for _, mem := range def.Members {
		c, ok := mem.(*webidl.Constant)
		if !ok {
			continue
		}
		if keptFromMember(c.Name, true) {
			diag.Add("warning", keptName(owner, "constant", c.Name))
			continue
		}
		value := constantLit(c, tm)
		if value == "" {
			diag.Add("warning", fmt.Sprintf("callback interface %q: constant %q is not a value of its type the generator can write — its object does not have it", iface.Name, c.Name))
			continue
		}
		constants = append(constants, member{name: c.Name, constant: "ctx.VM().ToValue(" + value + ")"})
	}
	if len(constants) == 0 {
		return nil
	}
	scopes := ParseExtAttrs(iface.ExtAttrs, diag).ExposedScopes
	define := definer(goTypeName(def))
	return &callbackInterfaceDecl{constants: constants, entry: manifestEntry{
		exposedEntry: exposedEntry{idlName: iface.Name, define: define},
		callback:     true,
		globals:      manifestGlobals(scopes),
	}}
}

// constantLit is the Go expression for the value the constant c is given, as
// a value of the Go type c's type maps to: "" where there is none, the value
// not being one of that type or the type not one of Go's own.
func constantLit(c *webidl.Constant, tm typemap.Mapper) string {
	u, nullable := tm.NonNull(c.IDLType)
	if c.Value == nil || u == nil || nullable {
		return ""
	}
	held := goTypeOf(u, tm)
	lit, valid := scalarLit(c.Value, u, held, tm)
	if !valid || lit == "" {
		return ""
	}
	if c.Value.Kind == webidl.CVNumber {
		// An untyped Go constant would be taken for an int, or a float64.
		return held + "(" + lit + ")"
	}
	return lit
}

func (d *callbackInterfaceDecl) declName() string { return d.entry.define }

func (d *callbackInterfaceDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s(ctx *rt.Ctx, i *rt.Interface) {\n", d.entry.define)
	for _, m := range d.constants {
		writeConstant(&sb, m)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// registerDecl emits the generated Register(vm, env) entrypoint (CATH-66 D4): it
// makes the context and tells it of the list of exposed bindings, which makes
// each exposed interface: its interface object, the global of its name, and
// its prototype (rt.Ctx.Expose).
type registerDecl struct {
	name     string // the function's name: Register, unless a definition has that
	manifest string // the list of exposed bindings, which the context is told of
}

func (d *registerDecl) declName() string { return d.name }

func (d *registerDecl) declSource() string {
	return fmt.Sprintf("func %s(vm *goja.Runtime, env rt.Env) *rt.Ctx {\n\tctx := rt.NewCtx(vm, env)\n\tctx.Expose(%s)\n\treturn ctx\n}\n", d.name, d.manifest)
}

// manifestEntry is one interface in the [Exposed] registry: an exposed one, or
// one with no binding (its binding field is empty) that inherits from one.
type manifestEntry struct {
	exposedEntry
	parent  string // the IDL name of the interface it inherits from, if any
	indexed bool   // it has an indexed property getter, its own or inherited
	// callback is a callback interface that declares constants: define gives
	// its object the constants, and it has no Go type an object is wrapped by.
	callback bool
	globals  []string // normalized exposure scopes (["*"] for absent/star)
	// wrap is the Go expression for the JavaScript object of impl, the engine
	// object held as any: what New returns. Only DOMException has it: every
	// other interface with a binding says how it is defined (define).
	wrap string
	// adopt is the Go type of the engine's object for an exception no engine
	// object was made into (scriptExceptionDecl): what Adopt makes. "" for
	// every interface but DOMException, and for that one where it has none.
	adopt string
}

// runtimeException is the Go expression for the runtime's exception made from
// impl, an engine object of the interface DOMException, which def declares
// and typeName is the Go type of, or of an interface that inherits from it,
// whose Go type has that one's methods: the runtime gives the exception the
// prototype of the object's own interface (rt.Ctx.Expose). The exception has
// the name and the message the object gives, each where the interface has it
// as a string attribute,
// and otherwise what the constructor gives an exception that is told neither.
// Its code is the one Web IDL gives the name: the object is not asked for one.
func runtimeException(def *webidl.MergedDef, typeName string, methods *ifaceMethodSet, tm typemap.Mapper) string {
	said := func(attr, otherwise string) string {
		getter, _ := attrGetterOf(def.AllMembers(), attr, tm, isGoString)
		if getter == "" {
			return fmt.Sprintf("%q", otherwise)
		}
		return fmt.Sprintf("impl.(%s).%s()", typeName, methods.method(getter))
	}
	return fmt.Sprintf("rt.NewDOMException(ctx.VM(), %s, %s)", said("name", "Error"), said("message", ""))
}

// isGoString and isGoNumber are what attrGetterOf is asked for: an attribute
// held as a Go string, and one held as a number.
func isGoString(goType string) bool { return goType == "string" }
func isGoNumber(goType string) bool { return numericGoTypes[goType] }

// scriptExceptionDecl declares the engine's object for a DOMException that no
// engine object was made into: one a script made, or one the runtime raised
// (rt.ThrowDOM). It is a value of the layer-1 interface, typeName, that
// answers with what the exception says of itself, and the entry of
// DOMException makes one (ExposedBinding.Adopt).
type scriptExceptionDecl struct {
	typeName string
	answers  []exceptionAnswer
}

// exceptionAnswer is a method of the interface an exception has an answer
// for: the Go type the method returns, and the expression for the answer.
type exceptionAnswer struct{ method, goType, value string }

// newScriptException is the declaration for def, which declares DOMException,
// with a method for each of name, message and code that the interface has as
// an attribute of the type an exception has it as: a string, and for the code
// a number. Where the Go interface has any other method there is nothing to
// answer it with, and so no object: unanswered names the first such method.
func newScriptException(def *webidl.MergedDef, typeName string, methods *ifaceMethodSet, tm typemap.Mapper) (decl *scriptExceptionDecl, unanswered string) {
	decl = &scriptExceptionDecl{typeName: typeName}
	answered := map[string]bool{}
	for _, a := range []struct {
		attr string
		ok   func(goType string) bool
	}{{"name", isGoString}, {"message", isGoString}, {"code", isGoNumber}} {
		getter, goType := attrGetterOf(def.AllMembers(), a.attr, tm, a.ok)
		if getter == "" {
			continue
		}
		// The field is named as the attribute is. The code is kept as Web
		// IDL's unsigned short, and answered as the type the interface has.
		value := "e." + a.attr
		if goType != "string" && goType != scriptExceptionCode {
			value = goType + "(" + value + ")"
		}
		method := methods.method(getter)
		answered[method] = true
		decl.answers = append(decl.answers, exceptionAnswer{method, goType, value})
	}
	for _, method := range slices.Sorted(maps.Keys(methods.goNames)) {
		if !answered[method] {
			return nil, method
		}
	}
	return decl, ""
}

func (d *scriptExceptionDecl) declName() string { return scriptExceptionType }

func (d *scriptExceptionDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s is a %s that no engine object was made into: what the engine is\n// given for one a script made, or one the runtime raised.\n", scriptExceptionType, d.typeName)
	fmt.Fprintf(&sb, "type %s struct {\n\tname, message string\n\tcode %s\n}\n\n", scriptExceptionType, scriptExceptionCode)
	// The object is of the interface, or the generated package does not
	// compile: Adopt hands it over as nothing in particular.
	fmt.Fprintf(&sb, "var _ %s = (*%s)(nil)\n\n", d.typeName, scriptExceptionType)
	for _, a := range d.answers {
		fmt.Fprintf(&sb, "func (e *%s) %s() %s { return %s }\n", scriptExceptionType, a.method, a.goType, a.value)
	}
	return sb.String()
}

// newManifestEntry is the registry's entry for the interface def.
func newManifestEntry(entry exposedEntry, def *webidl.MergedDef) manifestEntry {
	e := manifestEntry{exposedEntry: entry}
	if def.Parent != nil {
		e.parent = def.Parent.Primary.(*webidl.Interface).Name
	}
	// newBindingDeclsFor has already recorded any warnings about these.
	e.globals = manifestGlobals(ParseExtAttrs(def.Primary.(*webidl.Interface).ExtAttrs, NewDiagnostics()).ExposedScopes)
	return e
}

// inheritsBinding reports whether an interface that def inherits from, at any
// remove, has a binding: is one of exposed, the Go type names of those that
// have.
func inheritsBinding(def *webidl.MergedDef, exposed map[string]bool) bool {
	for p := def.Parent; p != nil; p = p.Parent {
		if exposed[goTypeName(p)] {
			return true
		}
	}
	return false
}

// manifestDecl emits the exposure registry, the ExposedBindings slice: for
// each interface what it inherits from and, where it has a binding, its Go type
// and Define, the function that defines it (CATH-176), or for DOMException
// New, which makes the runtime's exception from an engine object (CATH-119)
// of it or of an interface under it (CATH-180),
// and Adopt, which makes the engine's object for an exception the engine did
// not make (CATH-143). The runtime makes the interfaces from it and wraps an
// engine object by it (rt.Ctx.Expose, rt.WrapAs).
type manifestDecl struct {
	name    string // the variable's name: ExposedBindings, unless a definition has that
	entries []manifestEntry
}

func (d *manifestDecl) declName() string { return d.name }

func (d *manifestDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "var %s = []rt.ExposedBinding{\n", d.name)
	for _, e := range d.entries {
		globs := make([]string, len(e.globals))
		for i, g := range e.globals {
			globs[i] = fmt.Sprintf("%q", g)
		}
		fmt.Fprintf(&sb, "\t{Name: %q, ", e.idlName)
		if e.parent != "" {
			fmt.Fprintf(&sb, "Parent: %q, ", e.parent)
		}
		if e.indexed {
			sb.WriteString("Indexed: true, ")
		}
		if e.callback {
			sb.WriteString("Callback: true, ")
		}
		fmt.Fprintf(&sb, "Globals: []string{%s}", strings.Join(globs, ", "))
		switch {
		case e.callback:
			fmt.Fprintf(&sb, ", Define: %s", e.define)
		case e.define != "":
			fmt.Fprintf(&sb, ", Type: reflect.TypeFor[%s](), Define: %s", e.typeName, e.define)
		case e.wrap != "":
			fmt.Fprintf(&sb, ", Type: reflect.TypeFor[%s](), New: func(ctx *rt.Ctx, impl any) goja.Value { return %s }", e.typeName, e.wrap)
		}
		if e.adopt != "" {
			fmt.Fprintf(&sb, ", Adopt: func(name, message string, code %s) any { return &%s{name, message, code} }", scriptExceptionCode, e.adopt)
		}
		sb.WriteString("},\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}
