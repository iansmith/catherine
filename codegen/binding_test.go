package codegen_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iansmith/catherine/codegen"
	"github.com/iansmith/catherine/webidl"
)

// updateGolden regenerates the checked-in golden files from current generator
// output. It is a developer convenience — CI must NEVER pass it, or the golden
// stops being an independent oracle and silently rubber-stamps whatever the
// generator emits.
var updateGolden = flag.Bool("update-golden", false, "regenerate codegen golden files (never set in CI)")

// ===========================================================================
// CATH-64: goja DynamicObject binding accessor generator (red tests)
//
// These describe the expected emitted output of NewBindingDecls. They fail on
// the Phase-0 stub and turn green once the generator is implemented.
//
// Design, as CATH-176 left it:
//   - One generated function `<iface>Interface(ctx, i)` per regular interface,
//     which defines the interface for the runtime (rt.ExposedBinding.Define):
//     its members are properties of the interface's prototype.
//   - readonly attr → rt.Attribute with a nil setter; writable attr → with
//     both; operation → rt.Operation, a function calling impl.<Op>.
//   - Inheritance is the prototype chain, which the runtime builds from the
//     list's Parent: nothing generated for an interface repeats its parent's.
//   - Only an interface whose objects have indexed or named properties has a
//     type `<Iface>Binding`, implementing goja.DynamicObject
//     (Get/Set/Has/Delete/Keys) for those properties alone:
//     { ctx *rt.Ctx; impl <Iface>; i *rt.Interface; parent *<Parent>Binding
//     (where the parent has such a type) }.
//   - Method names dispatched into match layer-1: <Name>Attr / Set<Name>Attr /
//     <Op> (IdentSanitize), so the binding calls the generated interface.
//
// The generated source references goja and the CATH-66 runtime shim, so it is
// gofmt-valid (Render succeeds) but not fully compilable standalone yet.
// ===========================================================================

const gojaPkg = "github.com/dop251/goja"

// ---------------------------------------------------------------------------
// guards
// ---------------------------------------------------------------------------

func TestNewBindingDecls_NilMergedDef(t *testing.T) {
	t.Parallel()
	if decls := codegen.NewBindingDecls(nil, tm, codegen.NewDiagnostics()); len(decls) != 0 {
		t.Errorf("NewBindingDecls(nil) = %d decls, want 0", len(decls))
	}
}

func TestNewBindingDecls_MixinSkipped(t *testing.T) {
	t.Parallel()
	if decls := codegen.NewBindingDecls(mixinMergedDef("Foo"), tm, codegen.NewDiagnostics()); len(decls) != 0 {
		t.Errorf("NewBindingDecls(mixin) = %d decls, want 0 (mixins get no binding)", len(decls))
	}
}

// ---------------------------------------------------------------------------
// struct shape + DynamicObject method set
// ---------------------------------------------------------------------------

// An interface is a function that defines it: the prototype's members, and
// nothing an object carries (CATH-176). Only an interface whose objects have
// indexed or named properties has a type for what such an object answers.
func TestBinding_StructShape(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "", attr("nodeType", true, idlAttrType("unsigned short")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if !strings.Contains(src, "func nodeInterface(ctx *rt.Ctx, i *rt.Interface) {") {
		t.Errorf("an interface must have the function that defines it\n---\n%s", src)
	}
	for _, not := range []string{"NodeBinding", "struct"} {
		if strings.Contains(src, not) {
			t.Errorf("an interface with no indexed or named properties must have no %q\n---\n%s", not, src)
		}
	}

	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(keyedNodeList(), tm, codegen.NewDiagnostics())), gojaPkg)
	for _, want := range []string{
		"func nodeListInterface(ctx *rt.Ctx, i *rt.Interface) {",
		"type NodeListBinding struct",
		"impl NodeList",
		"ctx *rt.Ctx",
		// What a script gives the object, and what its prototypes have
		// (CATH-178): the interface is not asked for its members' names.
		"own *rt.OwnProperties",
		// The interface's objects are made of it.
		"rt.Instances(i, func(impl NodeList, own *rt.OwnProperties) goja.DynamicObject {",
		"return newNodeListBinding(ctx, impl, own)",
	} {
		if !strings.Contains(squashSpace(src), want) {
			t.Errorf("binding struct missing %q\n---\n%s", want, src)
		}
	}
}

func TestBinding_DynamicObjectMethodSet(t *testing.T) {
	t.Parallel()
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(keyedNodeList(), tm, codegen.NewDiagnostics())), gojaPkg)
	// The exact goja.DynamicObject interface.
	for _, want := range []string{
		"func (b *NodeListBinding) Get(key string) goja.Value",
		"func (b *NodeListBinding) Set(key string, val goja.Value) bool",
		"func (b *NodeListBinding) Has(key string) bool",
		"func (b *NodeListBinding) Delete(key string) bool",
		"func (b *NodeListBinding) Keys() []string",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("binding missing DynamicObject method %q\n---\n%s", want, src)
		}
	}

	// An object with no indexed or named properties is an ordinary object:
	// nothing answers for its keys but its prototype.
	def := regularMergedDef("Node", "", attr("nodeType", true, idlAttrType("unsigned short")))
	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, not := range []string{"(key string)", "Keys() []string", "rt.Instances("} {
		if strings.Contains(src, not) {
			t.Errorf("an ordinary interface must have no %q\n---\n%s", not, src)
		}
	}
}

// ---------------------------------------------------------------------------
// attribute cases
// ---------------------------------------------------------------------------

func TestBinding_ReadonlyAttribute_GetterOnly(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "", attr("nodeType", true, idlAttrType("unsigned short")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if !strings.Contains(src, `(i, "nodeType", `) {
		t.Errorf("the readonly attribute `nodeType` is not defined\n---\n%s", src)
	}
	if !strings.Contains(src, "impl.NodeTypeAttr()") {
		t.Errorf("the getter must dispatch into layer-1 getter impl.NodeTypeAttr()\n---\n%s", src)
	}
	// A readonly attribute must NOT produce a setter dispatch.
	if strings.Contains(src, "SetNodeTypeAttr") {
		t.Errorf("readonly attr produced a setter dispatch SetNodeTypeAttr — should be getter-only\n---\n%s", src)
	}
}

func TestBinding_WritableAttribute_GetterAndSetter(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Element", "", attr("className", false, idlAttrType("DOMString")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if !strings.Contains(src, "impl.ClassNameAttr()") {
		t.Errorf("Get must dispatch writable attr getter impl.ClassNameAttr()\n---\n%s", src)
	}
	if !strings.Contains(src, "impl.SetClassNameAttr(") {
		t.Errorf("Set must dispatch writable attr setter impl.SetClassNameAttr(...)\n---\n%s", src)
	}
}

// ---------------------------------------------------------------------------
// operation case
// ---------------------------------------------------------------------------

func TestBinding_Operation_ClosureCase(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		op("appendChild", idlType("any"), arg("node", "any")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// The function the prototype has, which says it takes its one argument.
	if !strings.Contains(src, `rt.Operation(i, "appendChild", 1, func(impl Node, call goja.FunctionCall) goja.Value {`) {
		t.Errorf("operation must be a function of the prototype's, called with the object and the call\n---\n%s", src)
	}
	if !strings.Contains(src, "impl.AppendChild") {
		t.Errorf("operation closure must call layer-1 method impl.AppendChild\n---\n%s", src)
	}
}

// ---------------------------------------------------------------------------
// members are named on the prototype
// ---------------------------------------------------------------------------

func TestBinding_MembersAreNamedOnThePrototype(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		attr("nodeType", true, idlAttrType("unsigned short")),
		op("appendChild", idlType("any"), arg("node", "any")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// Each member is the prototype's, by its JS name. An interface with no
	// indexed or named properties has no Keys to list anything: its objects
	// have no property of their own.
	for _, want := range []string{`rt.Attribute(i, "nodeType", `, `rt.Operation(i, "appendChild", `} {
		if !strings.Contains(src, want) {
			t.Errorf("the define function does not name the member: missing %s\n---\n%s", want, src)
		}
	}
	for _, not := range []string{"type NodeBinding struct", "rt.Instances(", "Keys() []string"} {
		if strings.Contains(src, not) {
			t.Errorf("an interface with no indexed or named properties has %s, want its define function alone\n---\n%s", not, src)
		}
	}
}

// ---------------------------------------------------------------------------
// inheritance: the prototype chain, and one type that answers for an object
// ---------------------------------------------------------------------------

func TestBinding_Inheritance_ThePrototypeChainInherits(t *testing.T) {
	t.Parallel()
	// What an interface inherits is its prototype's prototype: the list says
	// which interface that is, and nothing generated for the child repeats or
	// delegates to the parent's.
	dir := t.TempDir()
	ir := mustIR(t, `
		[Exposed=Window] interface Node { readonly attribute unsigned short nodeType; };
		[Exposed=Window] interface Element : Node { attribute DOMString className; };`)
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	src := readGenerated(t, dir, "bindings.go")
	if !strings.Contains(src, `{Name: "Element", Parent: "Node", `) {
		t.Errorf("the list must say Element inherits from Node\n---\n%s", src)
	}
	element := sliceBetween(src, "func elementInterface(", "\n}\n")
	if !strings.Contains(element, `rt.Attribute(i, "className", `) {
		t.Fatalf("Element must define its own member\n---\n%s", src)
	}
	if strings.Contains(element, "nodeType") {
		t.Errorf("Element must not define what Node's prototype has\n---\n%s", element)
	}
	if strings.Contains(src, "b.parent") || strings.Contains(src, "Binding struct") {
		t.Errorf("ordinary interfaces must delegate nothing: the prototype chain inherits\n---\n%s", src)
	}

	// Indexed and named properties are no members, and no prototype has them.
	// Those an interface inherits, its own type answers for (CATH-178: one
	// answer for the whole object), with the ancestor's getter, called on the
	// object as the ancestor's. It was the parent's type that was asked.
	def := regularMergedDef("LiveList", "NodeList", attr("label", false, idlAttrType("DOMString")))
	def.Parent = keyedNodeList()
	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if strings.Contains(src, "parent") {
		t.Errorf("an inheriting binding must ask no parent's\n---\n%s", src)
	}
	getBody := sliceBetween(src, "func (b *LiveListBinding) Get(key string) goja.Value", "\n}\n")
	if !strings.Contains(getBody, "NodeList(impl).Index(i)") {
		t.Errorf("Get must answer for an index with the getter the interface inherits\n---\n%s", src)
	}
	if !strings.HasSuffix(getBody, "\treturn b.own.Get(key)") {
		t.Errorf("Get must end with what a script gave the object\n---\n%s", src)
	}
}

func TestBinding_NoParent_DoesNotDelegate(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "", attr("nodeType", true, idlAttrType("unsigned short")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if strings.Contains(src, "b.parent") {
		t.Errorf("root interface (no parent) must not reference b.parent\n---\n%s", src)
	}

	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(keyedNodeList(), tm, codegen.NewDiagnostics())), gojaPkg)
	if strings.Contains(src, "parent") {
		t.Errorf("root interface (no parent) must not reference a parent\n---\n%s", src)
	}
	// A key the object has nothing under is the prototype's to answer: nil
	// has the runtime ask it, and it is what the object's own properties give
	// for a key a script gave it nothing under (rt.OwnProperties.Get, CATH-178).
	// goja.Undefined() would be the answer itself, and no member would be
	// reachable.
	getBody := sliceBetween(src, "func (b *NodeListBinding) Get(key string) goja.Value", "\n}\n")
	if !strings.HasSuffix(getBody, "\treturn b.own.Get(key)") {
		t.Errorf("root Get must end with the object's own properties, nil of which has the prototype asked\n---\n%s", getBody)
	}
}

// ---------------------------------------------------------------------------
// static members are the interface object's, and no member of the prototype
// ---------------------------------------------------------------------------

// Anchored with a real instance member so the "must not contain" checks aren't
// vacuously true on an empty/stub accessor.
func TestBinding_StaticMembersAreNotThePrototypes(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		attr("nodeType", true, idlAttrType("unsigned short")), // instance anchor
		staticAttr("version", true, idlAttrType("unsigned short")),
		staticOp("create", idlType("any")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// Positive anchor: the instance member MUST be generated.
	if !strings.Contains(src, `(i, "nodeType", `) {
		t.Fatalf("instance attr anchor `nodeType` missing — accessor not generated\n---\n%s", src)
	}
	if strings.Contains(src, `(i, "version", `) || strings.Contains(src, "VersionAttr") {
		t.Errorf("static attribute must not appear in the instance accessor\n---\n%s", src)
	}
	if strings.Contains(src, `(i, "create", `) || strings.Contains(src, "impl.Create") {
		t.Errorf("static operation must not appear in the instance accessor\n---\n%s", src)
	}
	// Each is the interface object's (CATH-177).
	for _, want := range []string{`i.StaticAttribute("version", `, `i.StaticOperation("create", `} {
		if !strings.Contains(src, want) {
			t.Errorf("static member missing %q\n---\n%s", want, src)
		}
	}
}

// ===========================================================================
// CATH-64: adversary gap tests
// ===========================================================================

// --- additional guards ------------------------------------------------------

func TestNewBindingDecls_CallbackSkipped(t *testing.T) {
	t.Parallel()
	def := callbackMergedDef("EventListener", op("handleEvent", idlType("undefined"), arg("event", "any")))
	if decls := codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics()); len(decls) != 0 {
		t.Errorf("NewBindingDecls(callback interface) = %d decls, want 0", len(decls))
	}
}

func TestNewBindingDecls_NonInterfacePrimary(t *testing.T) {
	t.Parallel()
	def := &webidl.MergedDef{Primary: &webidl.Dictionary{Name: "Options"}}
	if decls := codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics()); len(decls) != 0 {
		t.Errorf("NewBindingDecls(dictionary primary) = %d decls, want 0", len(decls))
	}
}

// --- empty interface boundary ----------------------------------------------

// An interface with no members is still an interface: it is defined, and the
// list can name its function.
func TestBinding_EmptyInterface_StillEmitsMethodSet(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("EventTarget", "")
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if !strings.Contains(src, "func eventTargetInterface(ctx *rt.Ctx, i *rt.Interface) {\n}\n") {
		t.Errorf("empty interface must have a function that defines it, which does nothing\n---\n%s", src)
	}
	// Its object is an ordinary one, whose own keys are none: nothing of the
	// generator's lists them.
	for _, not := range []string{"EventTargetBinding", "Keys()", "rt.Instances("} {
		if strings.Contains(src, not) {
			t.Errorf("empty interface must have no %q\n---\n%s", not, src)
		}
	}
}

// --- mixed members coexist in one accessor (headline) -----------------------

func TestBinding_MixedMembers_Coexist(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Element", "Node",
		attr("id", true, idlAttrType("DOMString")),
		attr("className", false, idlAttrType("DOMString")),
		op("getAttribute", idlType("DOMString"), arg("name", "DOMString")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// All three own members must appear together.
	for _, want := range []string{
		`rt.Attribute(i, "id", `, "impl.IdAttr()",
		`rt.Attribute(i, "className", `, "impl.ClassNameAttr()",
		`rt.Operation(i, "getAttribute", 1, `, "impl.GetAttribute",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("mixed members missing %q\n---\n%s", want, src)
		}
	}
	// Writable setter present; readonly attr gets NO setter.
	if !strings.Contains(src, "impl.SetClassNameAttr(") {
		t.Errorf("writable attr missing setter dispatch\n---\n%s", src)
	}
	if strings.Contains(src, "SetIdAttr") {
		t.Errorf("readonly attr `id` must not get a setter dispatch\n---\n%s", src)
	}
	id := sliceBetween(src, `rt.Attribute(i, "id", `, "\n\trt.")
	if !strings.HasSuffix(id, "}, nil)") {
		t.Errorf("readonly attr `id` must be given no setter (nil)\n---\n%s", id)
	}
	// The members are all in the one function that defines the interface;
	// what it inherits is no part of it (TestBinding_Inheritance_EmbedAndDelegate).
	if n := strings.Count(src, "\nfunc "); n != 1 {
		t.Errorf("an ordinary interface must be one function, got %d\n---\n%s", n, src)
	}
}

// --- operation closure must coerce args and wrap the return -----------------

func TestBinding_Operation_CoercesArgsAndWrapsReturn(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		op("appendChild", idlType("any"), arg("node", "any")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// The closure must actually read its argument from the call...
	if !strings.Contains(src, "call.Argument(0)") {
		t.Errorf("operation closure ignores its argument (no call.Argument(0))\n---\n%s", src)
	}
	// ...and wrap the Go return back into a goja.Value: what it returns is the
	// wrapped result of the call, an `any` here.
	if !strings.Contains(src, "return ctx.WrapAny(impl.AppendChild(") {
		t.Errorf("operation closure must return its result wrapped, via ctx.WrapAny(...)\n---\n%s", src)
	}
}

// --- name collision: a single case label (else duplicate-case = build error) -

func TestBinding_NameCollision_FirstWins(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Foo", "",
		attr("thing", true, idlAttrType("DOMString")),
		op("thing", idlType("any")))
	diag := codegen.NewDiagnostics()
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, diag)), gojaPkg)

	if n := strings.Count(src, `(i, "thing", `); n != 1 {
		t.Errorf("collision must yield exactly one property `thing`, got %d (a second would take the first one's place)\n---\n%s", n, src)
	}
}

// --- Has / Delete / Set bodies (not just signatures) ------------------------

func TestBinding_Has_AnswersForInheritedIndices(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("LiveList", "NodeList", attr("label", false, idlAttrType("DOMString")))
	def.Parent = keyedNodeList()
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// The interface's own member is the prototype's, and no key of the
	// object's own: Has does not answer for it.
	if !strings.Contains(src, `rt.Attribute(i, "label", `) {
		t.Errorf("the own member must be defined on the prototype\n---\n%s", src)
	}
	hasBody := sliceBetween(src, "func (b *LiveListBinding) Has(key string) bool", "\n}\n")
	if strings.Contains(hasBody, "label") {
		t.Errorf("Has must not say the object has a member as its own property\n---\n%s", hasBody)
	}
	// The indices the parent's getter gives are the object's own, and its
	// own type says so (CATH-178): nothing counts them here, so every index
	// is one.
	if !strings.Contains(hasBody, "if rt.IsArrayIndex(key) {\n\t\treturn true\n\t}") {
		t.Errorf("Has must answer for the indices the interface inherits\n---\n%s", src)
	}
	if strings.Contains(hasBody, "parent") {
		t.Errorf("Has must ask no parent's binding\n---\n%s", src)
	}
}

func TestBinding_Delete_RootRefusesWhatItHas(t *testing.T) {
	t.Parallel()
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(keyedNodeList(), tm, codegen.NewDiagnostics())), gojaPkg)

	// A property the object has cannot be deleted where no deleter takes it.
	// A key the object has nothing under is deleted already (CATH-139): this
	// was `return false` for both. A member is such a key: it is the
	// prototype's, and the object's Delete is not asked about that.
	// Web IDL's [[Delete]] (CATH-178): an index the object has is refused
	// (nothing counts them here, so every index), and what is left is an
	// ordinary delete, of a property a script gave the object or of nothing.
	deleteBody := sliceBetween(src, "func (b *NodeListBinding) Delete(key string) bool", "\n}")
	if !strings.Contains(deleteBody, "if rt.IsArrayIndex(key) {\n\t\treturn false\n\t}\n\treturn b.own.Delete(key)") {
		t.Errorf("root Delete must refuse only a key the object has\n---\n%s", src)
	}
}

func TestBinding_Set_UnknownKeyReturnsFalse(t *testing.T) {
	t.Parallel()
	def := keyedNodeList(attr("nodeType", true, idlAttrType("unsigned short")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	setBody := sliceBetween(src, "func (b *NodeListBinding) Set(key string, val goja.Value) bool", "\nfunc ")
	if setBody == "" {
		t.Fatalf("no Set\n---\n%s", src)
	}
	// readonly attr => no setter dispatch, and Set falls through to false.
	if strings.Contains(setBody, "nodeType") {
		t.Errorf("readonly attr must not appear in Set\n---\n%s", setBody)
	}
	if !strings.Contains(setBody, "return false") {
		t.Errorf("Set must return false for unknown/readonly keys\n---\n%s", setBody)
	}
	// Nor is it given a setter where it is defined.
	nodeType := sliceBetween(src, `rt.Attribute(i, "nodeType", `, "\n\trt.")
	if !strings.HasSuffix(nodeType, "}, nil)") {
		t.Errorf("readonly attr must be given no setter (nil)\n---\n%s", nodeType)
	}
}

// ===========================================================================
// CATH-64: broader-scope member kinds (special ops, stringifier, constants,
// iterables) — per the chosen first-cut scope.
// ===========================================================================

func TestBinding_SpecialIndexedOps(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("NodeList", "",
		specialOp("getter", idlType("any"), arg("index", "unsigned long")),
		specialOp("setter", idlType("undefined"), arg("index", "unsigned long"), arg("value", "any")),
		specialOp("deleter", idlType("undefined"), arg("index", "unsigned long")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	// Indexed access routes into the layer-1 Index/SetIndex/Delete(uint32).
	if !strings.Contains(src, "impl.Index(") {
		t.Errorf("indexed getter must dispatch impl.Index(...)\n---\n%s", src)
	}
	if !strings.Contains(src, "impl.SetIndex(") {
		t.Errorf("indexed setter must dispatch impl.SetIndex(...)\n---\n%s", src)
	}
	// The deleter routes the uint32 Delete; a string `index` key must not appear.
	if strings.Contains(src, `(i, "index", `) {
		t.Errorf("indexed special ops must not surface a member named `index`\n---\n%s", src)
	}
}

func TestBinding_Stringifier_ToString(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("URL", "",
		&webidl.Attribute{Name: "href", IDLType: idlAttrType("DOMString"), Special: "stringifier"})
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if !strings.Contains(src, `(i, "toString", `) {
		t.Errorf("stringifier must expose a `toString` key\n---\n%s", src)
	}
	if !strings.Contains(src, "impl.String()") {
		t.Errorf("toString must dispatch impl.String()\n---\n%s", src)
	}
}

func TestBinding_Constants_ExposedAsKeys(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		constMember("ELEMENT_NODE", idlConstType("unsigned short"), "1"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)

	if !strings.Contains(src, `i.Constant("ELEMENT_NODE", `) {
		t.Errorf("constant must be exposed as a readable key\n---\n%s", src)
	}
	// Dispatches the layer-1 const name: typeName + IdentSanitize(constName).
	if !strings.Contains(src, "NodeELEMENTNODE") {
		t.Errorf("constant case must reference the generated const NodeELEMENTNODE\n---\n%s", src)
	}
}

func TestBinding_Iterable_RoutesMethods(t *testing.T) {
	t.Parallel()
	// A pair iterable's iteration methods route into the layer-1 iterable
	// methods: entries, keys and values through the iterators the runtime
	// makes of what they give (CATH-179).
	def := regularMergedDef("Params", "", pairIterable("DOMString", "long"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, want := range []string{
		`rt.PairIterator(i, "values", func(impl Params) any { return impl.Values() })`,
		`rt.PairIterator(i, "keys", func(impl Params) any { return impl.Keys() })`,
		`rt.PairIterator(i, "entries", func(impl Params) any { return impl.Entries() })`,
		`i.IteratedBy("entries")`,
		`(i, "forEach", `, "impl.ForEach",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("iterable routing missing %q\n---\n%s", want, src)
		}
	}

	// A value iterable is of the object's indexed properties, and its
	// methods are Array.prototype's: none of the layer-1 methods is called.
	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(keyedNodeList(iterable("any")), tm, codegen.NewDiagnostics())), gojaPkg)
	if want := `i.ArrayIteration("values", "keys", "entries", "forEach")`; !strings.Contains(src, want) {
		t.Errorf("value iterable routing missing %q\n---\n%s", want, src)
	}
	for _, gone := range []string{"impl.Values()", "impl.Keys()", "impl.Entries()", "impl.ForEach"} {
		if strings.Contains(src, gone) {
			t.Errorf("a value iterable calls %s\n---\n%s", gone, src)
		}
	}

	// With no indexed property getter there is nothing to iterate, and it is
	// given no methods; the generator says so.
	diag := codegen.NewDiagnostics()
	src = sourceOf(t, firstDecl(t, codegen.NewBindingDecls(regularMergedDef("NodeList", "", iterable("any")), tm, diag)), gojaPkg)
	if strings.Contains(src, "ArrayIteration") || strings.Contains(src, `"values"`) {
		t.Errorf("a value iterable with no indexed getter is given iteration methods\n---\n%s", src)
	}
	if want := `interface "NodeList": a value iterable is of the indexed properties, and the interface has no indexed property getter — it is given no iteration methods`; !strings.Contains(diag.Format(), want) {
		t.Errorf("want the warning %q, got:\n%s", want, diag.Format())
	}
}

// ===========================================================================
// CATH-64: code-review fixes — the binding must mirror the layer-1 generator's
// member naming + drop decisions (shared source of truth), not re-derive them.
// ===========================================================================

// F1: an injected iteration method (maplike get/has/...) colliding with a
// same-named declared operation is benign (distinct Go names in layer-1) and
// must NOT record an error that aborts the whole GenerateBindings run.
func TestBinding_MaplikeMethodCollidesWithOp_NonFatal(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Headers", "",
		op("get", idlType("DOMString"), arg("name", "DOMString")),
		maplike("DOMString", "DOMString", false))
	diag := codegen.NewDiagnostics()
	decls := codegen.NewBindingDecls(def, tm, diag)
	if !diag.IsClean() {
		t.Errorf("benign maplike/op name collision must be a warning, not an error:\n%s", diag.Format())
	}
	src := sourceOf(t, firstDecl(t, decls), gojaPkg)
	if n := strings.Count(src, `(i, "get", `); n != 1 {
		t.Errorf("want exactly one property `get` (declared op wins), got %d\n%s", n, src)
	}
}

// F2: an operation and an iterable method whose JS names differ but sanitize to
// the SAME Go name (op `for_each` → ForEach ; iterable `forEach` → ForEach)
// collide in layer-1 (Go-name dedup drops the iterable's). The binding must
// make the same drop — not emit the iterable's forEach case (callbackFn form)
// dispatching into the op's ForEach with mismatched args.
func TestBinding_GoNameCollision_MirrorsLayer1Drop(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Thing", "",
		op("for_each", idlType("undefined"), arg("x", "any")),
		iterable("any"))
	diag := codegen.NewDiagnostics()
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, diag)), gojaPkg)
	if strings.Contains(src, "callbackFn") {
		t.Errorf("iterable forEach must be dropped — Go name ForEach already claimed by op for_each\n%s", src)
	}
	if !strings.Contains(src, `(i, "for_each", `) {
		t.Errorf("declared op for_each should still be emitted\n%s", src)
	}
	if !diag.IsClean() {
		t.Errorf("the dropped injected method must be a warning, not an error:\n%s", diag.Format())
	}
}

// F3: constants must pass through the same Go-name dedup the layer-1 const block
// applies. `a-b` and `a_b` both sanitize to Go const NodeAB; layer-1 drops the
// second, so the binding must reference NodeAB exactly once (not emit a case for
// a const the layer-1 backend never declared).
func TestBinding_Constants_GoNameCollision_MirrorsLayer1(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Node", "",
		constMember("a-b", idlConstType("unsigned short"), "1"),
		constMember("a_b", idlConstType("unsigned short"), "2"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if n := strings.Count(src, "NodeAB"); n != 1 {
		t.Errorf("Go-name-colliding consts: want one NodeAB reference (layer-1 drops the second), got %d\n%s", n, src)
	}
}

// F4: a void/undefined-returning indexed getter produces a layer-1 `Index(uint32)`
// with NO return; the binding must not wrap that no-value call in ToValue.
func TestBinding_VoidIndexGetter_NoToValueWrap(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Sink", "",
		specialOp("getter", idlType("undefined"), arg("index", "unsigned long")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if strings.Contains(src, "ToValue(impl.Index(i))") {
		t.Errorf("void index getter must not wrap impl.Index(i) in ToValue (Index has no return)\n%s", src)
	}
	if !strings.Contains(src, "impl.Index(i)") {
		t.Errorf("index getter must still dispatch impl.Index(i)\n%s", src)
	}
}

// ===========================================================================
// CATH-64: code-review pass 2 fixes
// ===========================================================================

// Special index ops must participate in the same Go-name dedup as named members
// (mirroring iface.go's addSpecialMethod, which claims Index/SetIndex/Delete).
// op `delete(DOMString)` (Go name Delete) declared before a deleter (also Delete)
// → layer-1 keeps one Delete; the binding must drop the deleter, not emit a
// Delete(uint32) index branch the interface never generated.
func TestBinding_NamedOpVsDeleter_NoDoubleDelete(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Bag", "",
		op("delete", idlType("undefined"), arg("key", "DOMString")),
		specialOp("deleter", idlType("undefined"), arg("index", "unsigned long")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if !strings.Contains(src, `(i, "delete", `) {
		t.Errorf("named op `delete` (declared first) should win\n%s", src)
	}
	if strings.Contains(src, "impl.Delete(i)") {
		t.Errorf("deleter must be dropped — op `delete` already claimed Go name Delete; "+
			"emitting impl.Delete(i) (uint32) dispatches into a method the interface lacks\n%s", src)
	}
}

// Symmetric ordering: a deleter declared before a named `delete` op → the index
// deleter wins, the named op is dropped (no string case dispatching Delete).
func TestBinding_DeleterVsNamedOp_NoDoubleDelete(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Bag", "",
		specialOp("deleter", idlType("undefined"), arg("index", "unsigned long")),
		op("delete", idlType("undefined"), arg("key", "DOMString")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if !strings.Contains(src, "impl.Delete(i)") {
		t.Errorf("deleter (declared first) should win → index Delete branch present\n%s", src)
	}
	if strings.Contains(src, `(i, "delete", `) {
		t.Errorf("named op `delete` must be dropped — deleter already claimed Go name Delete\n%s", src)
	}
}

// --- GenerateBindings pipeline (previously untested) ------------------------

func readGenerated(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func TestGenerateBindings_WritesBindingFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ir := mustIR(t, "interface Node { readonly attribute unsigned short nodeType; };")
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	src := readGenerated(t, dir, "bindings.go")
	for _, want := range []string{"package gen", "github.com/dop251/goja", "func nodeInterface(ctx *rt.Ctx, i *rt.Interface) {", `rt.Attribute(i, "nodeType", func(impl Node) goja.Value {`} {
		if !strings.Contains(src, want) {
			t.Errorf("bindings.go missing %q\n%s", want, src)
		}
	}
}

// An IR with no regular interfaces must not emit an unused goja import (which
// would make bindings.go fail to compile).
func TestGenerateBindings_EmptyIR_NoUnusedImport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ir := mustIR(t, "callback interface CB { undefined handleEvent(); };")
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err != nil {
		t.Fatalf("GenerateBindings: %v", err)
	}
	src := readGenerated(t, dir, "bindings.go")
	if strings.Contains(src, "dop251/goja") {
		t.Errorf("no regular interfaces → must not import goja (unused import won't compile)\n%s", src)
	}
}

// Two interfaces whose names collide under IdentSanitize must fail loudly, not
// silently drop a binding.
func TestGenerateBindings_NameCollision_FailsLoud(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ir := mustIR(t, "interface foo {}; interface Foo {};")
	if err := codegen.GenerateBindings(ir, codegen.Options{OutputDir: dir, PackageName: "gen"}); err == nil {
		t.Error("two interfaces sanitizing to the same Go name must error, not silently drop one binding")
	}
}

// --- broader-scope coverage the prior pass flagged as missing ---------------

func TestBinding_Setlike_RoutesMethods(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Tags", "", setlike("DOMString", false))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, want := range []string{
		`(i, "has", `, "impl.Has(",
		`(i, "values", `, "impl.Values()",
		`(i, "add", `, "impl.Add(",
		`(i, "clear", `, "impl.Clear()",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("setlike routing missing %q\n%s", want, src)
		}
	}
}

func TestBinding_ReadonlySetlike_NoMutators(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Tags", "", setlike("DOMString", true))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, mutator := range []string{`(i, "add", `, `(i, "delete", `, `(i, "clear", `} {
		if strings.Contains(src, mutator) {
			t.Errorf("readonly setlike must not expose %q\n%s", mutator, src)
		}
	}
}

// All member kinds coexisting in one interface (the real coexistence case).
func TestBinding_AllKinds_Coexist(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Mega", "Node",
		attr("id", true, idlAttrType("DOMString")),
		attr("name", false, idlAttrType("DOMString")),
		op("compute", idlType("DOMString"), arg("x", "DOMString")),
		constMember("MAX", idlConstType("unsigned short"), "9"),
		&webidl.Attribute{Name: "label", IDLType: idlAttrType("DOMString"), Special: "stringifier"},
		iterable("any"))
	// A parent whose objects have indexed properties: the one thing of a
	// parent's that an interface's own type answers for.
	def.Parent = regularMergedDef("Node", "",
		specialOp("getter", idlType("any"), arg("index", "unsigned long")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, want := range []string{
		`(i, "id", `, "impl.IdAttr()",
		`(i, "name", `, "impl.SetNameAttr(",
		`(i, "compute", `, "impl.Compute",
		`i.Constant("MAX", `, "MegaMAX",
		`(i, "toString", `, "impl.String()",
		// A value iterable's methods are Array.prototype's (CATH-179).
		`i.ArrayIteration("values", "keys", "entries", "forEach")`,
		// The getter it inherits is its own type's to call (CATH-178).
		"own *rt.OwnProperties", "Node(impl).Index(i)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("all-kinds coexistence missing %q\n%s", want, src)
		}
	}
}

// --- iteration coverage (refactor-safety for resolveIterMethods) ------------

func TestBinding_Maplike_RoutesMethods(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Map1", "", maplike("DOMString", "long", false))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	for _, want := range []string{
		`(i, "get", `, `(i, "has", `, `(i, "keys", `, `(i, "values", `,
		`(i, "entries", `, `(i, "size", `, `(i, "set", `, `(i, "delete", `, `(i, "clear", `,
		// wrap shapes — assert each render branch, not just method presence:
		// renderSeq: an iterator the runtime makes of the sequence, and
		// entries is what a map is iterated by
		`rt.MapIterator(i, "values", func(impl Map1) any { return impl.Values() })`,
		`rt.MapIterator(i, "entries", func(impl Map1) any { return impl.Entries() })`,
		`i.IteratedBy("entries")`,
		"ctx.VM().ToValue(impl.Get(", // renderScalar
		// renderAttr: the value, read through an accessor nothing assigns to,
		// where the others are functions
		"rt.Attribute(i, \"size\", func(impl Map1) goja.Value {\n\t\treturn ctx.VM().ToValue(impl.Size())\n\t}, nil)\n",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("maplike routing missing %q\n%s", want, src)
		}
	}
	if strings.Contains(src, `rt.Operation(i, "size", `) {
		t.Errorf("maplike `size` must be an attribute, not a function\n%s", src)
	}
	// renderVoid: the mutator must NOT be ToValue-wrapped (it's a statement
	// returning goja.Undefined()).
	if strings.Contains(src, "ToValue(impl.Set(") || !strings.Contains(src, "impl.Set(") {
		t.Errorf("maplike `set` must render as a void mutator, not a ToValue-wrapped expression\n%s", src)
	}
}

func TestBinding_ReadonlyMaplike_NoMutators(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Map1", "", maplike("DOMString", "long", true))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if !strings.Contains(src, `(i, "get", `) {
		t.Errorf("readonly maplike must still expose readers\n%s", src)
	}
	for _, mutator := range []string{`(i, "set", `, `(i, "delete", `, `(i, "clear", `} {
		if strings.Contains(src, mutator) {
			t.Errorf("readonly maplike must not expose %q\n%s", mutator, src)
		}
	}
}

// Async iteration is deferred (CATH-66+): an async iterable produces a valid
// interface with no iteration members, no panic, no spurious AsyncValues
// dispatch.
func TestBinding_AsyncIterable_Skipped(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Stream", "", asyncIterable("any"))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if strings.Contains(src, "AsyncValues") || strings.Contains(src, `(i, "values", `) {
		t.Errorf("async iterable must be skipped by the binding (deferred)\n%s", src)
	}
	if !strings.Contains(src, "func streamInterface(ctx *rt.Ctx, i *rt.Interface) {") {
		t.Errorf("async-iterable interface must still be defined\n%s", src)
	}
}

// A setter with fewer than 2 args falls back to rt.Coerce[any] for the value.
func TestBinding_IndexedSetter_OneArg_DefaultsAny(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Arr", "",
		specialOp("setter", idlType("undefined"), arg("index", "unsigned long")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	if !strings.Contains(src, "impl.SetIndex(i, rt.Coerce[any](") {
		t.Errorf("1-arg indexed setter must default the value coercion to any\n%s", src)
	}
}

// --- golden-file snapshot (explicit acceptance criterion) -------------------

func TestBinding_Golden_Element(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("Element", "Node",
		attr("id", true, idlAttrType("DOMString")),
		attr("className", false, idlAttrType("DOMString")),
		op("getAttribute", idlType("DOMString"), arg("name", "DOMString")))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	assertGolden(t, "element_binding.golden", src)
}

// Golden for a non-readonly maplike — pins the full iteration rendering (the
// wrap shapes: a Map iterator for keys/values/entries, ToValue for get/has, void
// mutators for set/delete/clear, and size as a value where the others are
// functions), which the Element golden does not cover.
func TestBinding_Golden_Maplike(t *testing.T) {
	t.Parallel()
	def := regularMergedDef("StringMap", "", maplike("DOMString", "DOMString", false))
	src := sourceOf(t, firstDecl(t, codegen.NewBindingDecls(def, tm, codegen.NewDiagnostics())), gojaPkg)
	assertGolden(t, "stringmap_binding.golden", src)
}

// ---------------------------------------------------------------------------
// test helpers
// ---------------------------------------------------------------------------

// assertGolden compares got against testdata/<name>, or rewrites it with
// -update-golden. A missing golden file is a failure (Phase-0 RED until the
// generator is implemented and the golden is captured).
func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatalf("mkdir testdata: %v", err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s missing (run with -update-golden after implementing): %v", path, err)
	}
	if string(want) != got {
		t.Errorf("golden %s mismatch\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

// sliceBetween returns the substring of s from the first occurrence of start up
// to the next occurrence of end after it (or end-of-string). Returns "" if
// start is absent.
func sliceBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	rest := s[i:]
	if j := strings.Index(rest[len(start):], end); j >= 0 {
		return rest[:len(start)+j]
	}
	return rest
}

// keyedNodeList is an interface whose objects have indexed properties: the
// getter, and whatever further members are given. Such an interface has a type
// for what its objects answer for themselves (CATH-176).
func keyedNodeList(members ...webidl.Member) *webidl.MergedDef {
	return regularMergedDef("NodeList", "", append([]webidl.Member{
		specialOp("getter", idlType("any"), arg("index", "unsigned long")),
	}, members...)...)
}

// squashSpace is s with every run of spaces and tabs as one space, so that an
// assertion on a struct's field does not depend on how gofmt aligned it.
func squashSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' }), " ")
}
