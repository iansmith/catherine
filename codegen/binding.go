package codegen

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// This file is the goja JS-binding backend (CATH-64, under CATH-62). For each
// regular interface it emits a Go type implementing goja's DynamicObject
// interface (Get/Set/Has/Delete/Keys) whose cases coerce JS values and dispatch
// into the already-generated layer-1 Go interface (see iface.go). The binding
// is the "second backend": it is emitted to its own output (GenerateBindings →
// bindings.go), not mixed into the layer-1 generated.go.
//
// Shape (interface I with parent P):
//
//	type IBinding struct {
//		ctx    *rt.Ctx    // runtime context (vm, identity cache) — jsbinding pkg
//		impl   I          // the engine object satisfying the layer-1 interface
//		parent *PBinding  // present only when P has a binding; inherited keys delegate here
//	}
//
//	func newIBinding(ctx *rt.Ctx, impl I) *IBinding  // makes one, with its parent's
//	func (b *IBinding) InterfaceName() string        // "I": what a wrapper made from it is
//
// Inheritance is embed-and-delegate: IBinding handles its own members, and
// Get/Set/Has/Delete/Keys fall through to b.parent for everything else.
//
// # Runtime shim
//
// The generated bodies call into the hand-written runtime shim — the jsbinding
// package (CATH-66), imported under the alias `rt` (configurable via
// Options.RuntimeImportPath). That package defines Ctx, Coerce[T], the Web IDL
// conversions (ToInteger[T] and its Clamp and EnforceRange forms, ToFloat[T],
// ToUnrestrictedFloat[T], ToDOMString[T], ToDOMStringNullEmpty[T],
// ToByteString[T], ToEnum[T] and EnumValue[T], ToInterface[T], ToNumeric,
// Sequence, Record, DictionaryObject with Member, MemberOr, MemberOrEmpty and
// RequiredMember, ToCallback and ToCallbackOrNull with the Callback that the
// generated type of a callback function embeds (its Ctx, Invoke and
// TryInvoke) and TryCallAs, ToBuffer[T] with WrapBufferAs for a buffer source,
// Nullable, Nilable, Optional, OptionalOr, ConvertArgs,
// Infinity[T], NaN[T], NegativeZero[T]),
// WrapAs[T], WrapNullable[T], AsArrayIndex, IsArrayIndex, IndexKeys, HasName,
// MergeKeys, (Ctx)
// Expose/Wrap/WrapAny/Unwrap/RequireArgs/WrapSeq/Callback/SameObject/
// ReflectGet|Set*, what overload resolution asks of a value (the Kind enum and
// (Ctx) ArgKind, Implements[T], (Ctx) IsPlatformObject/IsBufferSource,
// IsCallable, IsIterable), ExposedBinding (with its Adopt field, which the
// entry of DOMException sets), ThrowType, NewDOMException, and the
// Env/AttrStore interfaces the engine
// supplies. goja is a real dependency (the shim compiles against it); the
// generated bindings + the manifest's Register entrypoint compile against both.

// NewBindingDecls emits the DynamicObject accessor decls for the interface in
// def. Returns nil for a nil def, a non-interface primary, or a mixin/callback
// interface (only regular interfaces get a binding accessor).
func NewBindingDecls(def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	// Standalone callers target the default global; GenerateBindings overrides it
	// from Options.ExposureGlobal. exposed=nil → no parent-exposure filtering
	// (the caller, not this function, decides which bindings are emitted).
	return newBindingDeclsFor(def, newMethodSets(tm, nil), diag, "Window", nil)
}

// newBindingDeclsFor is NewBindingDecls parameterized by the target [Exposed]
// global and the set of exposed Go type names (for parent-delegation filtering;
// nil disables it). An interface not exposed to global gets no binding (CATH-65 D4).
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

	b := &bindingBuilder{
		typeName:  IdentSanitize(iface.Name),
		idlName:   iface.Name,
		name:      ms.names.declare(def, bindingGoName(IdentSanitize(iface.Name)), diag),
		tm:        tm,
		ms:        ms,
		exposed:   exposed,
		diag:      diag,
		goSeen:    make(map[string]bool),
		jsSeen:    make(map[string]bool),
		aliases:   resolveAttrAliases(def.Members, tm, diag, iface.Name),
		aliasKeys: make(map[string]bool),

		inheritedAttrs: make(map[string]bool),
		setKeys:        make(map[string]bool),
	}
	if parent := parentTypeName(def); parent != "" {
		// Only delegate to the parent's binding when that binding is actually
		// emitted. With [Exposed] filtering a child can be exposed while its parent
		// is not (reachable only under spec-invalid IDL — GenerateBindings does not
		// re-validate the exposure-subset rule); referencing an unemitted
		// *ParentBinding would produce non-compiling output. exposed == nil
		// (standalone NewBindingDecls) keeps the unconditional behavior.
		if exposed == nil || exposed[parent] {
			b.parentBinding = ms.names.bindingType(def.Parent)
		} else {
			diag.Add("warning", fmt.Sprintf("interface %q: parent %q is not exposed to %q; emitting %q without parent delegation", iface.Name, iface.Inheritance, global, b.typeName))
		}
	}

	// Overloaded operations (same name, >1 signature) are emitted once as a
	// single arg-shape dispatcher rather than dropped first-wins; detect them up
	// front so the member walk skips the duplicates.
	for _, mem := range def.InheritedMembers {
		if a, ok := mem.(*webidl.Attribute); ok && a.Special != "static" {
			b.inheritedAttrs[a.Name] = true
		}
	}
	b.overloads = groupOverloads(def.Members)
	b.declared = declaredOperations(def.Members)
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
	b.refuseShadowedSets()
	d := b.toDecl()
	if d.indexed.get != "" {
		d.lengthAttr = lengthGetter(def, tm)
		if d.lengthAttr == "" {
			diag.Add("warning", fmt.Sprintf("interface %q: no \"length\" attribute counts its indexed properties — the getter is asked for every index", iface.Name))
		}
	}
	if d.parentBinding != "" {
		d.inherited = inheritedNamedOps(def, tm, exposed)
	}
	d.calls = ms.of(def).calls()
	return []Decl{d}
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
//   - jsSeen: the JS keys used as `case` labels across Get/Set/Has. This is the
//     binding's own constraint — every member kind shares one switch, so a key
//     may appear at most once or the emitted Go has a duplicate `case` label.
type bindingBuilder struct {
	typeName      string
	name          string // the binding type
	parentBinding string // the parent's binding type; "" if no parent's binding is delegated to
	idlName       string
	tm            typemap.Mapper
	ms            *methodSets
	exposed       map[string]bool // the types that have a binding; nil: all of them
	diag          *Diagnostics
	goSeen        map[string]bool // Go method names (mirrors iface.go)
	aliases       attrAliases     // the attributes that are further names for another's property
	aliasKeys     map[string]bool // the further names that are keys of their property's cases
	jsSeen        map[string]bool // JS switch keys (binding-specific)

	getCases []string // rendered `case "x": ...` blocks for Get
	setCases []string // rendered `case "x": ...` blocks for Set
	keyNames []string // JS-visible enumerable names, in declaration order

	stringifier bool
	indexed     keyedProps                     // what the interface's own indexed special operations give: key variable i
	named       keyedProps                     // and its named ones: key variable key
	overloads   map[string][]*webidl.Operation // the identifiers more than one operation has (groupOverloads)
	declared    map[string][]*webidl.Operation // the interface's own operations, by identifier (declaredOperations)

	inheritedAttrs map[string]bool // the names of the attributes the interface inherits
	setKeys        map[string]bool // the keys that have a Set case
}

// keyedProps is what an interface's special operations of one kind, indexed or
// named, let JavaScript do with a property key.
type keyedProps struct {
	get string // the statements that answer a get, given the key; "" when there is no getter
	// setter is how the value a setter takes is made of what is assigned
	// (specialOp.assigned); "" when there is no setter.
	setter conversion
	del    bool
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
// the rest). The property access itself has no JS switch key, so only the
// Go-name namespace is claimed. A collision with an already-claimed member
// (e.g. an operation `delete` → Delete) drops the special op, first-wins, exactly
// as iface.go's addSpecialMethod does. Without this the two backends could
// disagree and the binding would dispatch into a method the interface lacks.
func (b *bindingBuilder) claimGoName(goName string) bool {
	return b.claim("", goName, "error", specialOpAlreadyDefined(b.idlName, goName))
}

// claimConstKey reserves a constant's JS key. The constant's Go name is already
// deduped by resolveConstants (its own namespace); this only guards the switch
// key against a method of the same name. Non-fatal (skip with a warning).
func (b *bindingBuilder) claimConstKey(jsName string) bool {
	return b.claim(jsName, "", "warning", fmt.Sprintf("interface %q: binding constant %q skipped — collides with an existing member", b.idlName, jsName))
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
		return
	}
	// A further name for an earlier attribute's property is a label on that
	// attribute's cases, below. It is a key of the object where it is declared.
	if b.aliases.skip[a] {
		if b.aliasKeys[a.Name] {
			b.keyNames = append(b.keyNames, a.Name)
		}
		return
	}

	// [Reflect] (CATH-65 D1/D3): read/write the content attribute directly via
	// the CATH-66 reflect shim, bypassing layer-1. iface.go trims the layer-1
	// method for the same attrs (gated on the shared reflectedAttr predicate), so
	// there is no Go method name to claim — only the JS switch key.
	//
	// This MUST run before the stringifier flag below: iface.go reflect-trims the
	// attr before its own stringifier branch, so a reflected `stringifier
	// attribute` has no layer-1 String(). Were we to set b.stringifier here, the
	// binding would emit a toString dispatching into a b.impl.String() the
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
	// keys of the same cases.
	names := []string{a.Name}
	for _, alias := range b.aliases.names[a] {
		if b.claimMethod(alias, "") {
			names = append(names, alias)
			b.aliasKeys[alias] = true
		}
	}

	// Getter — wrapped in the identity cache for [SameObject] (CATH-65 D7), which
	// is only meaningful on a readonly object-typed attribute; otherwise the
	// directive is dropped with a diagnostic.
	objGet := b.returnExpr(fmt.Sprintf("b.impl.%s()", getter), a.IDLType)
	getExpr := objGet
	if set.SameObject {
		if a.Readonly && isObjectType(a.IDLType, b.tm) {
			getExpr = fmt.Sprintf("b.ctx.SameObject(b.impl, %q, func() goja.Value { return %s })", a.Name, objGet)
		} else {
			b.diag.Add("warning", fmt.Sprintf("interface %q: [SameObject] on attribute %q ignored — requires a readonly object-typed attribute", b.idlName, a.Name))
		}
	}
	b.getCases = append(b.getCases, fmt.Sprintf("\tcase %s:%s\n\t\treturn %s", quotedList(names), noopMarker(set), getExpr))
	b.keyNames = append(b.keyNames, a.Name)

	if a.Readonly {
		// [PutForwards=x] (CATH-65 D8): assignment forwards to attribute x of
		// the object the attribute returns. Where there is no such attribute
		// to write, the attribute is the read-only one it is declared as.
		if set.PutForwards != "" {
			if stmts, why := b.forwardedSet(a); why == "" {
				b.addSetCase(stmts+"\n\t\treturn true", names...)
			} else {
				b.ignorePutForwards(a, why)
			}
		}
		// [Replaceable] (CATH-65 D8): deferred — own-data-property-on-assign needs
		// the CATH-66 runtime (a replaceProperty shim). Diagnostic marker only.
		if set.Replaceable {
			b.diag.Add("warning", fmt.Sprintf("interface %q: [Replaceable] on attribute %q not implemented — deferred (see CATH-65)", b.idlName, a.Name))
		}
		return
	}
	b.ignorePutForwards(a, "the attribute is not read-only")
	b.addSetCase(b.setterCall("b.impl", attrSetterName(a.Name), a)+"\n\t\treturn true", names...)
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
	if u, nullable := b.tm.NonNull(a.IDLType); !nullable && b.tm.Enum(u) {
		return fmt.Sprintf("if v, ok := rt.EnumValue[%s](b.ctx, val); ok {\n\t\t\t%s.%s(v)\n\t\t}", goTypeOf(u, b.tm), obj, method)
	}
	return fmt.Sprintf("%s.%s(%s)", obj, method, b.assigned(a))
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
			return fmt.Sprintf("rt.ToCallbackOrNull[%s, %s](b.ctx, val)", held, callbackAdapter(held))
		}
	}
	return conversionOf(a.IDLType, a.ExtAttrs, b.tm).of("b.ctx", "val")
}

// reflectedSet is the statement that assigns val to the content attribute
// domName of obj, for a, an attribute that is reflected and has no setter. The
// content attribute is written as a's own Go type (reflectedAttr), so the
// value is converted as a's type has it.
func (b *bindingBuilder) reflectedSet(obj, domName string, kind reflectKind, a *webidl.Attribute) string {
	return fmt.Sprintf("b.ctx.ReflectSet%s(%s, %q, %s)", kind.shimSuffix(), obj, domName, b.assigned(a))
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
	// A call on b.impl is written under the usual name (callOwnMethods). One
	// on another interface's value is written under the name the interface
	// that declares the member has for it.
	obj := "b.impl." + attrGetterName(a.Name) + "()"
	through := []*webidl.Attribute{a}
	for from, itsType := a, "its type"; ; {
		name := ParseExtAttrs(from.ExtAttrs, nil).PutForwards
		target, nullable := b.tm.Interface(from.IDLType)
		if target == nil {
			return "", itsType + " is not an interface"
		}
		if nullable {
			v := fmt.Sprintf("fwd%d", len(through))
			stmts += fmt.Sprintf("%s := %s\n\t\tif %s == nil {\n\t\t\trt.ThrowType(b.ctx.VM(), %q)\n\t\t}\n\t\t",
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
	methods := resolveIterMethods(it, b.tm, b.ms.names, NewDiagnostics(), "", declaredOperations(def.Members))
	i := slices.IndexFunc(methods, func(m iterMethod) bool { return m.jsName == name })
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
// setter. exposed is the types that have a binding (nil: all of them): the
// chain of bindings ends at the first ancestor without one (inheritedNamedOps),
// and a setter beyond it is not carried out.
func namedSetter(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) (declaring *webidl.MergedDef, val conversion) {
	for d := def; d != nil; d = d.Parent {
		if d != def && exposed != nil && !exposed[goTypeName(d)] {
			break
		}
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
	return fmt.Sprintf("%s.%s(%s, %s)", obj, method, key, val.of("b.ctx", "val"))
}

// addReflectedAttr emits a Get (and, for writable attrs, Set) case that routes
// through the CATH-66 reflect shim instead of any layer-1 method.
func (b *bindingBuilder) addReflectedAttr(a *webidl.Attribute, domName string, kind reflectKind) {
	if !b.claim(a.Name, "", "error", b.collision("reflected attribute", a.Name)) {
		return
	}
	b.addGetCase(a.Name, "", fmt.Sprintf("b.ctx.VM().ToValue(b.ctx.ReflectGet%s(b.impl, %q))", kind.shimSuffix(), domName))
	if !a.Readonly {
		b.addSetCase(b.reflectedSet("b.impl", domName, kind, a)+"\n\t\treturn true", a.Name)
	}
}

// addGetCase adds the Get case for the key jsName, a member of the interface
// that Keys then lists: value is the expression for what the property is.
// marker is an optional line comment after the case label.
func (b *bindingBuilder) addGetCase(jsName, marker, value string) {
	b.getCases = append(b.getCases, fmt.Sprintf("\tcase %q:%s\n\t\treturn %s", jsName, marker, value))
	b.keyNames = append(b.keyNames, jsName)
}

// addSetCase adds the Set case for the keys names: body is its statements.
func (b *bindingBuilder) addSetCase(body string, names ...string) {
	b.setCases = append(b.setCases, fmt.Sprintf("\tcase %s:\n\t\t%s", quotedList(names), body))
	for _, name := range names {
		b.setKeys[name] = true
	}
}

// quotedList writes names quoted, with commas between, as the keys of one
// switch case are written: "fontFamily", "font-family".
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	return strings.Join(quoted, ", ")
}

// refuseShadowedSets makes assignment fail, in this binding, for each key of
// the interface that is also an attribute it inherits and that it does nothing
// with on assignment: a read-only attribute, a constant, an operation. Without
// that the key would pass to the parent's binding and reach the setter of the
// attribute this member is declared in place of.
func (b *bindingBuilder) refuseShadowedSets() {
	for _, name := range b.keyNames {
		if b.inheritedAttrs[name] && !b.setKeys[name] {
			b.addSetCase("return false", name)
		}
	}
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
	b.emitCallable(op.Name, body, void, marker, requiredCount(op.Arguments))
}

// returnExpr renders the goja.Value expression for a non-void return of IDL
// type ret: wrapResult, for the Go type ret maps to.
func (b *bindingBuilder) returnExpr(call string, ret *webidl.IDLType) string {
	return wrapResult("b.ctx", call, goTypeOf(ret, b.tm), resultAsOf(ret, b.tm))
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
// go through VM().ToValue. Everything else goes through rt.WrapAs, which keeps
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
	refuse := func(msg string) string {
		return fmt.Sprintf("rt.ThrowType(b.ctx.VM(), %q)\nreturn goja.Undefined()\n", msg)
	}
	body := overloadSwitch(b.idlName+"."+name, "b.ctx", cases, rest, overloadBranch, refuse)

	closure := fmt.Sprintf("func(call goja.FunctionCall) goja.Value {\n%s}", body)
	marker := noopMarker(ParseExtAttrs(ops[0].ExtAttrs, b.diag))
	b.addGetCase(name, marker, "b.ctx.VM().ToValue("+closure+")")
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
	args := callArgs("b.ctx", params)
	if n := len(params); n > 0 && params[n-1].variadic {
		args[n-1] += "..."
	}
	return fmt.Sprintf("b.impl.%s(%s)", goName, strings.Join(args, ", "))
}

// overloadBranch renders the coercion + dispatch (+ return) for one overload.
func overloadBranch(s overloadSig) string {
	call := methodCall(s.goName, s.params)
	if s.returnType == "" {
		return fmt.Sprintf("%s\nreturn goja.Undefined()\n", call)
	}
	return "return " + wrapResult("b.ctx", call, s.returnType, s.as) + "\n"
}

// addSpecialOp records a special operation (static/stringifier/getter/setter/
// deleter). A getter, setter or deleter claims its Go name through the shared
// dedup so it mirrors iface.go's drop decisions; static ops are skipped
// (handled by the static decls) and stringifiers surface a toString key.
func (b *bindingBuilder) addSpecialOp(op *webidl.Operation) {
	switch op.Special {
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
			if sp.named && !b.claimGoName(supportedNamesGoName) {
				return
			}
			call := fmt.Sprintf("b.impl.%s(%s)", sp.goName, key)
			if sp.returnType == "" {
				// The getter has no result: call it, then give the no-value result.
				props.get = call + "\n\t\treturn goja.Undefined()"
			} else {
				props.get = "return " + b.returnExpr(call, op.ReturnType)
			}
		case "setter":
			props.setter = sp.assigned()
		case "deleter":
			props.del = true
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
			b.emitCallable(op.Name, body, void, marker, requiredCount(op.Arguments))
		}
	}
	// "static": instance binding skips static members.
}

// addIterable routes the JS-visible iteration members of an iterable/maplike/
// setlike declaration into the layer-1 methods iface.go emits for it. Each is an
// INJECTED member (claimInjected): if its Go name was already claimed by a
// declared member, it is dropped with a warning — exactly as iface.go does.
func (b *bindingBuilder) addIterable(it *webidl.IterableLike) {
	// Async iteration (Symbol.asyncIterator) is deferred (CATH-66+); the layer-1
	// interface still gets AsyncValues/etc., but the binding has no JS surface
	// for it yet.
	if it.Kind == webidl.IterAsyncIterable {
		return
	}
	// resolveIterMethods (members.go) is the shared source of truth for the
	// method set / readonly gating / arity; here we only render each into a Get
	// case and dispatch into the matching layer-1 method.
	for _, m := range resolveIterMethods(it, b.tm, b.ms.names, b.diag, b.idlName, b.declared) {
		if m.render == renderAttr {
			// size is read as an attribute is: the property is the value,
			// not a function that gives it. Nothing assigns to it.
			if b.claimInjected(m.jsName, m.goName) {
				b.addGetCase(m.jsName, "", iterCallBody(m))
			}
			continue
		}
		// Each takes what its method does, and requires all of it.
		b.addInjected(m.jsName, m.goName, iterCallBody(m), iterMethodVoid(m), len(m.params))
	}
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
			wraps[i] = wrapResult("b.ctx", a.goName, a.goType, resultAs{})
		}
		if len(m.cbArgs) == 0 {
			panic("iterCallBody: renderForEach requires non-empty cbArgs")
		}
		return fmt.Sprintf(
			"_cb := b.ctx.Callback(call.Argument(0))\n\tif _cb == nil {\n\t\trt.ThrowType(b.ctx.VM(), \"forEach argument 1 is not a function\")\n\t\treturn goja.Undefined()\n\t}\n\tb.impl.ForEach(func(%s) {\n\t\tb.ctx.Invoke(_cb, call.Argument(1), %s, call.This)\n\t})",
			strings.Join(parts, ", "),
			strings.Join(wraps, ", "),
		)
	}
	call := methodCall(m.goName, m.params)
	switch m.render {
	case renderSeq:
		return fmt.Sprintf("b.ctx.WrapSeq(%s)", call)
	case renderVoid:
		return call
	default: // renderScalar, renderAttr
		// What an iterable, a maplike or a setlike holds is inside it, as an
		// element is inside a sequence: a nil one is empty, here as in what
		// values() and forEach give.
		return wrapResult("b.ctx", call, m.returnType, resultAs{})
	}
}

// iterMethodVoid reports whether the rendered closure body is a statement (void)
// rather than an expression returning a goja.Value.
func iterMethodVoid(m iterMethod) bool {
	return m.render == renderForEach || m.render == renderVoid
}

// addInjected claims an injected member by (jsName, goName) and, if it survives
// the collision check, renders its Get case.
func (b *bindingBuilder) addInjected(jsName, goName, body string, void bool, required int) {
	if !b.claimInjected(jsName, goName) {
		return
	}
	b.emitCallable(jsName, body, void, "", required)
}

// emitCallable renders a Get case returning a goja-callable closure. body is
// either an expression returning a goja.Value (void=false) or a statement
// (void=true), in which case the closure returns goja.Undefined(). marker is an
// optional trailing line-comment for the case (recognized no-op ext-attrs).
// required is how many arguments a call has to give: one with fewer throws a
// TypeError before anything is converted or called. It does NOT claim — the
// caller has already reserved the name.
func (b *bindingBuilder) emitCallable(jsName, body string, void bool, marker string, required int) {
	inner := ""
	if check := requireArgs("b.ctx", required, b.idlName+"."+jsName); check != "" {
		inner = "\t\t" + check
	}
	if void {
		inner += fmt.Sprintf("\t\t%s\n\t\treturn goja.Undefined()", body)
	} else {
		inner += fmt.Sprintf("\t\treturn %s", body)
	}
	cl := fmt.Sprintf("func(call goja.FunctionCall) goja.Value {\n%s\n\t}", inner)
	b.addGetCase(jsName, marker, "b.ctx.VM().ToValue("+cl+")")
}

// addConstants emits a Get case per constant the interface exposes, using the
// shared resolver so the binding references exactly the consts the layer-1 const
// block declares (same Go-name dedup + type-mappability gate).
func (b *bindingBuilder) addConstants(members []webidl.Member) {
	for _, rc := range resolveConstants(b.typeName, members, b.tm, b.ms.names, b.diag, b.idlName) {
		if !b.claimConstKey(rc.jsName) {
			continue
		}
		value := rc.goName
		if rc.goType == "" && rc.value != nil && rc.value.Kind == webidl.CVNumber {
			// A constant declared without a type is an untyped Go constant,
			// which would be taken for an int. A JS number is a float64.
			value = "float64(" + value + ")"
		}
		b.addGetCase(rc.jsName, "", "b.ctx.VM().ToValue("+value+")")
	}
}

// lengthGetter is the layer-1 getter that counts an interface's indexed
// properties: that of its `length` attribute, the nearest one if it is
// declared more than once on the way up. "" when there is none or it does not
// give a count: its type is not a number (which may be a typedef of one), or
// it is reflected and so has no layer-1 getter. The indices are then not
// listed as keys, and the getter is asked for every index.
func lengthGetter(def *webidl.MergedDef, tm typemap.Mapper) string {
	getter, _ := attrGetterOf(def, "length", tm, isGoNumber)
	return getter
}

// attrGetterOf is the usual name of the layer-1 method that reads the
// attribute name of an object of def's interface, and the Go type of the
// attribute, where that is one that ok accepts: "" where the interface has no
// such attribute, the nearest declaration of it is of another type, or it is
// reflected and so has no method. A static attribute is not the object's.
func attrGetterOf(def *webidl.MergedDef, name string, tm typemap.Mapper, ok func(goType string) bool) (getter, goType string) {
	for _, mem := range def.AllMembers() {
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

// namedOps says which named special operations there are, and whether there
// is an indexed getter, which has a say in what a name is: to read, ask for or
// delete, an index is never one. indexedSet and indexedDel are whether there
// is an indexed setter and an indexed deleter, which have a say in what
// assigning to an index and deleting one do.
type namedOps struct{ get, set, del, indexed, indexedSet, indexedDel bool }

// inheritedNamedOps is the named special operations def's ancestors declare,
// and whether one declares an indexed getter, setter or deleter. The parent's
// binding carries them out, and knows nothing of the members def adds: the
// binding for def has to keep those apart from the names itself.
// exposed is the types that have a binding (nil: all of them). The chain of
// bindings ends at the first ancestor without one, and so does this.
func inheritedNamedOps(def *webidl.MergedDef, tm typemap.Mapper, exposed map[string]bool) (n namedOps) {
	for p := def.Parent; p != nil && (exposed == nil || exposed[goTypeName(p)]); p = p.Parent {
		own, _ := ownNamedOps(p, tm)
		n.get, n.set, n.del = n.get || own.get, n.set || own.set, n.del || own.del
		n.indexed = n.indexed || own.indexed
		n.indexedSet = n.indexedSet || own.indexedSet
		n.indexedDel = n.indexedDel || own.indexedDel
	}
	return n
}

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

func (b *bindingBuilder) toDecl() *bindingDecl {
	if b.stringifier {
		b.addInjected("toString", "String", "b.ctx.VM().ToValue(b.impl.String())", false, 0)
	}
	return &bindingDecl{
		name:          b.name,
		idlName:       b.idlName,
		typeName:      b.typeName,
		parentBinding: b.parentBinding,
		getCases:      b.getCases,
		setCases:      b.setCases,
		keyNames:      b.keyNames,
		indexed:       b.indexed,
		named:         b.named,
	}
}

// bindingDecl is one generated DynamicObject accessor type.
type bindingDecl struct {
	name          string // the binding type
	idlName       string // the IDL interface it is the binding of
	typeName      string // the layer-1 interface it binds
	parentBinding string // the parent's binding type; "" when no parent's binding is delegated to
	getCases      []string
	setCases      []string
	keyNames      []string
	indexed       keyedProps
	named         keyedProps
	lengthAttr    string   // the layer-1 getter that counts the indexed properties; "" when nothing does
	inherited     namedOps // the special operations the parent's binding carries out
	// calls is the layer-1 methods that are not under their usual name on a
	// value of this interface, because it or an ancestor declares an inherited
	// member again with another type (ifaceMethodSet.calls).
	calls map[string]string
}

func (d *bindingDecl) declName() string { return d.name }

func (d *bindingDecl) recv() string { return "b *" + d.name }

func (d *bindingDecl) declSource() string {
	var sb strings.Builder

	// struct
	fmt.Fprintf(&sb, "type %s struct {\n", d.name)
	sb.WriteString("\tctx *rt.Ctx\n")
	fmt.Fprintf(&sb, "\timpl %s\n", d.typeName)
	parent := ""
	if d.parentBinding != "" {
		fmt.Fprintf(&sb, "\tparent *%s\n", d.parentBinding)
		parent = fmt.Sprintf(", parent: %s(ctx, impl)", bindingMaker(d.parentBinding))
	}
	sb.WriteString("}\n\n")

	// The one place a binding is made: with its parent's, which the keys it
	// does not know go to.
	fmt.Fprintf(&sb, "func %s(ctx *rt.Ctx, impl %s) *%s {\n\treturn &%s{ctx: ctx, impl: impl%s}\n}\n\n",
		bindingMaker(d.name), d.typeName, d.name, d.name, parent)

	// What the wrapper made from the binding is an object of, to the runtime
	// (rt.Implements): the Go type of impl does not say, since an object of
	// another interface can have every method this one asks for.
	fmt.Fprintf(&sb, "func (%s) InterfaceName() string { return %q }\n\n", d.recv(), d.idlName)

	d.writeGet(&sb)
	d.writeSet(&sb)
	d.writeHas(&sb)
	d.writeDelete(&sb)
	d.writeKeys(&sb)
	if d.named.get != "" || d.inherited.get {
		d.writeNameHelpers(&sb)
	}
	return d.callOwnMethods(sb.String())
}

// callOwnMethods rewrites the calls in src, the binding's methods, that are to
// a layer-1 method a value of this interface has under another name (calls).
// Everything that writes a call on b.impl writes it as `b.impl.Method(`, under
// the member's usual name, and means the method this interface has for that
// member: its own, or the nearest ancestor's. So putting the names right here
// covers every such call there is, and any written later. A call on a value of
// another interface (forwardedSet) is not one of them: it is written under the
// name the interface that declares the member has for it
// (ifaceMethodSet.method).
func (d *bindingDecl) callOwnMethods(src string) string {
	pairs := make([]string, 0, 2*len(d.calls))
	for usual, own := range d.calls {
		pairs = append(pairs, "b.impl."+usual+"(", "b.impl."+own+"(")
	}
	return strings.NewReplacer(pairs...).Replace(src)
}

// The five methods below give a property key its meaning, in the order Web IDL
// gives a legacy platform object: a member of the interface, then an index,
// then an inherited member, then a name the object has. hidesName holds what
// comes before a name, for the methods that deal in names.

func (d *bindingDecl) writeGet(sb *strings.Builder) {
	fmt.Fprintf(sb, "func (%s) Get(key string) goja.Value {\n", d.recv())
	if len(d.getCases) > 0 {
		sb.WriteString("\tswitch key {\n")
		sb.WriteString(strings.Join(d.getCases, "\n"))
		sb.WriteString("\n\t}\n")
	}
	if d.indexed.get != "" {
		get := "\t\t" + d.indexed.get + "\n"
		if d.lengthAttr != "" {
			// An index the object does not have is not a property, and is not
			// a name or an inherited member either: nothing below is asked.
			get = fmt.Sprintf("\t\tif i >= %s {\n\t\t\treturn goja.Undefined()\n\t\t}\n", d.indexCount()) + get
		}
		sb.WriteString(ifIndex(get))
	}
	if d.named.get != "" {
		fmt.Fprintf(sb, "\tif b.hasName(key) {\n\t\t%s\n\t}\n", d.named.get)
	}
	if d.parentBinding != "" {
		sb.WriteString("\treturn b.parent.Get(key)\n}\n\n")
	} else {
		sb.WriteString("\treturn goja.Undefined()\n}\n\n")
	}
}

func (d *bindingDecl) writeSet(sb *strings.Builder) {
	fmt.Fprintf(sb, "func (%s) Set(key string, val goja.Value) bool {\n", d.recv())
	// An index goes to an indexed setter before any named one (Web IDL's
	// [[Set]] for a legacy platform object, step 1.1).
	switch {
	case d.indexed.setter != "":
		sb.WriteString(ifIndex(fmt.Sprintf("\t\tb.impl.%s(i, %s)\n\t\treturn true\n", idxSetterGoName, d.indexed.setter.of("b.ctx", "val"))))
	case d.inherited.indexedSet && d.named.setter != "":
		// One the interface inherits is the parent's binding's: the named
		// setter below would take the index first.
		sb.WriteString(returnIfIndex("b.parent.Set(key, val)"))
	}
	if d.named.setter != "" {
		// Every other key goes to the named setter (step 1.2), the name of a
		// member included: assigning to a legacy platform object never reaches
		// an attribute's setter when the interface has a named one. So does an
		// index where there is no indexed setter: it is a string like any
		// other.
		fmt.Fprintf(sb, "\t%s\n\treturn true\n}\n\n", namedSet("b.impl", namedSetterGoName, "key", d.named.setter))
		return
	}
	// An inherited named setter takes every key in the same way, this
	// interface's attributes included: the parent's Set is where it is.
	if len(d.setCases) > 0 && !d.inherited.set {
		sb.WriteString("\tswitch key {\n")
		sb.WriteString(strings.Join(d.setCases, "\n"))
		sb.WriteString("\n\t}\n")
	}
	if d.parentBinding != "" {
		sb.WriteString("\treturn b.parent.Set(key, val)\n}\n\n")
	} else {
		sb.WriteString("\treturn false\n}\n\n")
	}
}

// memberConds is one condition per JS-visible member of the interface: key is
// its name. Membership is by equality, not case labels, so a name that is in
// keyNames twice is still valid Go.
func (d *bindingDecl) memberConds() []string {
	conds := make([]string, 0, len(d.keyNames)+3)
	for _, n := range d.keyNames {
		conds = append(conds, fmt.Sprintf("key == %q", n))
	}
	return conds
}

// withParent adds to conds the question to ask the parent's binding, where
// there is one.
func (d *bindingDecl) withParent(conds []string, parentCond string) []string {
	if d.parentBinding != "" {
		conds = append(conds, parentCond)
	}
	return conds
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

// hasIndexedGetter reports whether the interface has an indexed property
// getter, its own or one a binding above it carries out.
func (d *bindingDecl) hasIndexedGetter() bool {
	return d.indexed.get != "" || d.inherited.indexed
}

// indexCount is the Go expression for the number of indices the object has
// now: its indices are 0 to one less. Only where lengthAttr is set.
func (d *bindingDecl) indexCount() string {
	return "uint32(b.impl." + d.lengthAttr + "())"
}

// orConds renders conds as one Go expression that holds when any of them does.
func orConds(conds []string) string {
	if len(conds) == 0 {
		return "false"
	}
	return strings.Join(conds, " ||\n\t\t")
}

func (d *bindingDecl) writeHas(sb *strings.Builder) {
	fmt.Fprintf(sb, "func (%s) Has(key string) bool {\n", d.recv())
	conds := d.memberConds()
	// An index is a property or is not, whatever the names are.
	switch {
	case d.lengthAttr != "":
		sb.WriteString(ifIndex("\t\treturn i < " + d.indexCount() + "\n"))
	case d.indexed.get != "":
		// Nothing counts them: every index is one.
		conds = append(conds, "rt.IsArrayIndex(key)")
	case d.inherited.indexed && d.named.get != "":
		// The parent's binding, where the getter is, knows which it has.
		sb.WriteString(returnIfIndex("b.parent.Has(key)"))
	}
	conds = d.withParent(conds, "b.parent.Has(key)")
	if d.named.get != "" {
		// Nothing before it held, so nothing hides the name.
		conds = append(conds, fmt.Sprintf("rt.HasName(b.impl.%s(), key)", supportedNamesGoName))
	}
	fmt.Fprintf(sb, "\treturn %s\n}\n\n", orConds(conds))
}

func (d *bindingDecl) writeDelete(sb *strings.Builder) {
	fmt.Fprintf(sb, "func (%s) Delete(key string) bool {\n", d.recv())
	// The interface's own indexed deleter takes every index.
	if d.indexed.del {
		sb.WriteString(ifIndex(fmt.Sprintf("\t\tb.impl.%s(i)\n\t\treturn true\n", idxDeleterGoName)))
	}
	// Only a name the object has reaches the deleter of names. An index is
	// never one where something is read by index (hidesName), and is one like
	// any other where nothing is.
	if d.named.del && d.named.get != "" {
		fmt.Fprintf(sb, "\tif b.hasName(key) {\n\t\tb.impl.%s(key)\n\t\treturn true\n\t}\n", namedDeleterGoName)
	}
	// An index that the parent's binding is to be given, or is not to be.
	// Each case is the whole answer for an index. Any other index is a key
	// like the rest, below: one the object has (Has knows the count) cannot
	// be deleted, and one it does not have is not there.
	switch {
	case d.indexed.del:
		// Taken, above.
	case d.inherited.indexedDel:
		// An indexed deleter the interface inherits is the parent's binding's,
		// whatever a getter of its own has at the index.
		sb.WriteString(returnIfIndex("b.parent.Delete(key)"))
	case d.indexed.get != "" && d.inherited.del:
		// The parent's binding, where the named deleter is, knows nothing of
		// this interface's indices and would take one for a name.
		sb.WriteString(returnIfIndex("!b.Has(key)"))
	}
	if d.inherited.del {
		// A named deleter the interface inherits is in the parent's binding,
		// which would take the name of one of this interface's members for a
		// name the object has.
		if len(d.keyNames) > 0 {
			fmt.Fprintf(sb, "\tif %s {\n\t\treturn false\n\t}\n", orConds(d.memberConds()))
		}
		sb.WriteString("\treturn b.parent.Delete(key)\n}\n\n")
		return
	}
	// What is left no deleter takes. A property the object has cannot be
	// deleted: a member, a name, an index, its own or one it inherits. One it
	// does not have is deleted already, and that is not a refusal (Web IDL's
	// [[Delete]], and an ordinary object's).
	sb.WriteString("\treturn !b.Has(key)\n}\n\n")
}

// writeKeys lists the indices, then the names no member hides, then the
// members. An interface that only inherits its getters lists its own members
// first: the parent's Keys supplies the rest.
func (d *bindingDecl) writeKeys(sb *strings.Builder) {
	fmt.Fprintf(sb, "func (%s) Keys() []string {\n", d.recv())
	lits := make([]string, 0, len(d.keyNames))
	for _, n := range d.keyNames {
		lits = append(lits, fmt.Sprintf("%q", n))
	}
	own := "[]string{" + strings.Join(lits, ", ") + "}"
	if indices := d.lengthAttr != ""; indices || d.named.get != "" {
		sb.WriteString("\tvar keys []string\n")
		if indices {
			fmt.Fprintf(sb, "\tkeys = append(keys, rt.IndexKeys(%s)...)\n", d.indexCount())
		}
		if d.named.get != "" {
			fmt.Fprintf(sb, "\tfor _, name := range b.impl.%s() {\n\t\tif !b.hidesName(name) {\n\t\t\tkeys = append(keys, name)\n\t\t}\n\t}\n", supportedNamesGoName)
		}
		own = "append(keys, " + strings.Join(lits, ", ") + ")"
		if len(lits) == 0 {
			own = "keys"
		}
	}
	if d.parentBinding != "" {
		// What an ancestor lists and this interface has listed is listed once:
		// a member declared again, or a name the parent cannot tell a member of
		// this interface hides.
		fmt.Fprintf(sb, "\treturn rt.MergeKeys(%s, b.parent.Keys())\n}\n", own)
	} else {
		fmt.Fprintf(sb, "\treturn %s\n}\n", own)
	}
}

// writeNameHelpers writes the methods that say what a named property is.
// hidesName is whether the key means something else first: it is a member of
// the interface, an index (where the object has indices at all, its own getter
// or an inherited one, and whether or not it has this index), or what the
// parent says. An interface that inherits a named getter has it too, for an
// interface below that declares the getter again: there the parent's Has would
// answer for the names as well, so the question passed up is hidesName.
// hasName, for an interface with a named getter of its own, is whether the
// object has the name now and nothing hides it.
func (d *bindingDecl) writeNameHelpers(sb *strings.Builder) {
	parentCond := "b.parent.Has(key)"
	if d.inherited.get {
		parentCond = "b.parent.hidesName(key)"
	}
	conds := d.memberConds()
	if d.hasIndexedGetter() {
		conds = append(conds, "rt.IsArrayIndex(key)")
	}
	fmt.Fprintf(sb, "\nfunc (%s) hidesName(key string) bool {\n\treturn %s\n}\n", d.recv(), orConds(d.withParent(conds, parentCond)))
	if d.named.get != "" {
		fmt.Fprintf(sb, "\nfunc (%s) hasName(key string) bool {\n\treturn !b.hidesName(key) && rt.HasName(b.impl.%s(), key)\n}\n", d.recv(), supportedNamesGoName)
	}
}

// exposedTypeNames returns the sanitized Go type names of the regular interfaces
// exposed to global, so a child binding never delegates to an unexposed (and thus
// unemitted) parent's binding type. Uses a throwaway Diagnostics — the real emit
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
// it emits a DynamicObject accessor and writes them all to bindings.go in
// opts.OutputDir. It is independent of Generate (which emits the layer-1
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
	var register []registerEntry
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
		if p, ok := def.Primary.(*webidl.CallbackFunction); ok {
			all = append(all, newCallbackAdapter(p, tm))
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
		all = append(all, decls...)
		// Non-empty decls ⇒ def.Primary is a regular, exposed interface.
		iface := def.Primary.(*webidl.Interface)
		entry := exposedEntry{
			idlName:  iface.Name,
			typeName: IdentSanitize(iface.Name),
			binding:  names.bindingType(def),
		}
		listed := newManifestEntry(entry, def)
		listed.indexed = slices.ContainsFunc(decls, func(d Decl) bool {
			binding, ok := d.(*bindingDecl)
			return ok && binding.hasIndexedGetter()
		})
		if iface.Name == runtimeDOMException {
			// The exceptions engine code raises are the runtime's objects, so
			// the interface object has to be the one they were made by, and
			// an exception the engine returns has to be made by it too.
			diag.Add("warning", fmt.Sprintf("interface %q: the runtime provides its interface object (rt.ThrowDOM) — no constructor is registered", iface.Name))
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
			register = append(register, newRegisterEntry(entry, def.Members, tm, diag))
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
		usesGoja := slices.ContainsFunc(all, func(d Decl) bool { return strings.Contains(d.declSource(), "goja.") })
		if usesGoja {
			tr.Add("github.com/dop251/goja")
		}
		tr.AddAlias("rt", opts.runtimeImportPathOrDefault())
		// The list of bindings names the Go type of each interface that has
		// one. Where there is no list (the conversion of a dictionary or of a
		// callback function is declared though nothing is exposed) nothing
		// uses the package.
		if len(manifest) > 0 {
			tr.Add("reflect")
		}
		f.SetImports(tr)
	}
	// No DedupeDecls: binding decls are one-per-interface with no shared
	// singletons, so a repeated declName means two interfaces collided under
	// IdentSanitize — let File.Render surface that as a hard error rather than
	// silently dropping a binding.
	for _, d := range all {
		f.AddDecl(d)
	}
	// The [Exposed] registry (CATH-65 D4/D5) + the generated Register entrypoint
	// (CATH-66): emitted only when there is at least one exposed binding, so an
	// IR with none carries neither. Register is there though it installs
	// nothing: it is what makes the context.
	if len(manifest) > 0 {
		// In this order: it is the order the two are named in.
		registerName := names.declare(registerFunc, registerFunc, diag)
		manifestName := names.declare(manifestVar, manifestVar, diag)
		f.AddDecl(&registerDecl{name: registerName, manifest: manifestName, entries: register})
		f.AddDecl(&manifestDecl{name: manifestName, entries: manifest})
	}
	return f, diag
}

// exposedEntry is an exposed interface, as Register and the list of exposed
// bindings both know it. The list also has interfaces with no binding
// (manifestEntry): of those only idlName is set.
type exposedEntry struct {
	idlName  string // JS global name (the IDL interface name)
	typeName string // sanitized Go type name
	binding  string // the binding type
}

// make is the Go expression for a new binding of the interface, for impl, the
// engine object held as any.
func (e exposedEntry) make() string {
	return fmt.Sprintf("%s(ctx, impl.(%s))", bindingMaker(e.binding), e.typeName)
}

// registerEntry is one exposed interface in the generated Register entrypoint.
type registerEntry struct {
	exposedEntry
	// construct is the statements that have the engine build impl, the object
	// a call of the constructor is for. "" → non-constructible (throws
	// "Illegal constructor").
	construct string
}

// newRegisterEntry is entry as Register installs it, for the interface whose
// members are given. An interface with one constructor has the engine build
// its impl by env.Construct; one with several by ctx.Construct for the
// constructor the call matches, as a call matches an operation's overloads, or
// throws a TypeError where it matches none (CATH-94). Constructors that Web
// IDL does not tell apart are reported to diag.
func newRegisterEntry(entry exposedEntry, members []webidl.Member, tm typemap.Mapper, diag *Diagnostics) registerEntry {
	e := registerEntry{exposedEntry: entry}
	ctors := constructorsOf(members)
	// The arguments the engine is given for the constructor c: each one it
	// declares, converted as an operation's is (callArgs). A variadic one is
	// one slice among them. What cannot be mapped is layer 1's to report.
	args := func(c *webidl.Constructor) string {
		params := buildParams(c.Arguments, tm, NewDiagnostics(), entry.idlName)
		return "[]any{" + strings.Join(callArgs("ctx", params), ", ") + "}"
	}
	switch len(ctors) {
	case 0:
	case 1:
		// One with fewer arguments than it requires is refused; with several
		// constructors, that is a count none of them accepts.
		e.construct = requireArgs("ctx", requiredCount(ctors[0].Arguments), entry.idlName+" constructor") +
			fmt.Sprintf("impl := env.Construct(%q, %s)\n", entry.idlName, args(ctors[0]))
	default:
		// An overload's decl is its place in ctors, and the number the engine is told.
		cases, rest := dispatchOverloads("constructor", constructorSigs(ctors, tm), diag, ownerInterface, entry.idlName)
		reach := func(s overloadSig) string {
			return fmt.Sprintf("impl = ctx.ConstructOverload(%q, %d, %s)\n", entry.idlName, s.decl, args(ctors[s.decl]))
		}
		refuse := func(msg string) string { return fmt.Sprintf("rt.ThrowType(vm, %q)\nreturn nil\n", msg) }
		e.construct = "var impl any\n" + overloadSwitch(entry.idlName+" constructor", "ctx", cases, rest, reach, refuse)
	}
	return e
}

// registerDecl emits the generated Register(vm, env) entrypoint (CATH-66 D4): it
// makes the context, tells it of the list of exposed bindings, and installs
// each exposed interface's interface object. A constructible interface
// has the engine build its impl from the converted arguments (newRegisterEntry)
// and wraps it. A non-constructible one throws an illegal-constructor TypeError.
type registerDecl struct {
	name     string // the function's name: Register, unless a definition has that
	manifest string // the list of exposed bindings, which the context is told of
	entries  []registerEntry
}

func (d *registerDecl) declName() string { return d.name }

func (d *registerDecl) declSource() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s(vm *goja.Runtime, env rt.Env) *rt.Ctx {\n", d.name)
	fmt.Fprintf(&sb, "\tctx := rt.NewCtx(vm, env)\n\tctx.Expose(%s)\n", d.manifest)
	for _, e := range d.entries {
		if e.construct == "" {
			fmt.Fprintf(&sb, "\tvm.Set(%q, func(call goja.ConstructorCall) *goja.Object {\n\t\trt.ThrowType(vm, \"Illegal constructor\")\n\t\treturn nil\n\t})\n", e.idlName)
			continue
		}
		fmt.Fprintf(&sb, "\tvm.Set(%q, func(call goja.ConstructorCall) *goja.Object {\n", e.idlName)
		sb.WriteString(e.construct)
		fmt.Fprintf(&sb, "\t\treturn ctx.Wrap(impl, func() goja.DynamicObject { return %s }).ToObject(vm)\n", e.make())
		sb.WriteString("\t})\n")
	}
	sb.WriteString("\treturn ctx\n}\n")
	return sb.String()
}

// manifestEntry is one interface in the [Exposed] registry: an exposed one, or
// one with no binding (its binding field is empty) that inherits from one.
type manifestEntry struct {
	exposedEntry
	parent  string   // the IDL name of the interface it inherits from, if any
	indexed bool     // it has an indexed property getter, its own or inherited
	globals []string // normalized exposure scopes (["*"] for absent/star)
	// wrap is the Go expression for the JavaScript object of impl, the engine
	// object held as any: what New returns. "" where there is no binding.
	wrap string
	// adopt is the Go type of the engine's object for an exception no engine
	// object was made into (scriptExceptionDecl): what Adopt makes. "" for
	// every interface but DOMException, and for that one where it has none.
	adopt string
}

// runtimeException is the Go expression for the runtime's exception made from
// impl, an engine object of the interface DOMException, which def declares
// and typeName is the Go type of. The exception has the name and the message
// the object gives, each where the interface has it as a string attribute,
// and otherwise what the constructor gives an exception that is told neither.
// Its code is the one Web IDL gives the name: the object is not asked for one.
func runtimeException(def *webidl.MergedDef, typeName string, methods *ifaceMethodSet, tm typemap.Mapper) string {
	said := func(attr, otherwise string) string {
		getter, _ := attrGetterOf(def, attr, tm, isGoString)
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
		getter, goType := attrGetterOf(def, a.attr, tm, a.ok)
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
	if entry.binding != "" {
		e.wrap = "ctx.VM().NewDynamicObject(" + entry.make() + ")"
	}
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
// and the New factory that wraps a layer-1 impl into its DynamicObject binding
// (CATH-65 D5), or for DOMException makes the runtime's exception from it
// (CATH-119), and Adopt, which makes the engine's object for an exception the
// engine did not make (CATH-143). The runtime wraps an engine object by it
// (rt.WrapAs).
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
		fmt.Fprintf(&sb, "Globals: []string{%s}", strings.Join(globs, ", "))
		if e.wrap != "" {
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
