package webidl

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// IR is the fully-resolved view of a set of Web IDL definitions produced by
// Merge. It is distinct from the raw []Definition slice returned by Parse,
// which leaves partials, mixins, and inheritance chains unresolved.
type IR struct {
	defs map[string]*MergedDef
}

// Len returns the number of named definitions in the IR.
func (ir *IR) Len() int {
	if ir == nil {
		return 0
	}
	return len(ir.defs)
}

// Lookup returns the MergedDef for the given name, or nil if not present.
// Note: mixin definitions (Primary.(*Interface).Variant == IfaceMixin) are
// present in the IR because their folded members are needed during mixin
// application. Callers that want only non-mixin definitions should check
// Primary.(*Interface).Variant != IfaceMixin before using the result.
func (ir *IR) Lookup(name string) *MergedDef {
	if ir == nil {
		return nil
	}
	return ir.defs[semanticName(name)]
}

// All returns every definition in the IR in a deterministic, name-sorted order.
// Mixin interfaces are included; callers that want only non-mixin definitions
// should filter by Primary.(*Interface).Variant != IfaceMixin.
// For a nil IR, All returns nil.
func (ir *IR) All() []*MergedDef {
	if ir == nil {
		return nil
	}
	keys := make([]string, 0, len(ir.defs))
	for k := range ir.defs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*MergedDef, 0, len(keys))
	for _, k := range keys {
		out = append(out, ir.defs[k])
	}
	return out
}

// MergedDef is the resolved representation of a single named definition in the
// IR. Members from the primary definition, its partials, and any included
// mixins are all accumulated into Members. Inherited members (those of Parent
// and of its ancestors) are kept separately in InheritedMembers, closest
// ancestor first.
//
// For Interface and Namespace primaries, Members holds *Attribute, *Operation,
// *Constant, *Constructor, and *IterableLike values. For Dictionary primaries,
// Members holds *Field values (which satisfy Member via the memberNode marker).
//
// After Merge returns, all fields are owned by the IR. Callers must not assign
// to or append to Members, InheritedMembers, ExtAttrs, or Parent; use
// AllMembers and LookupMember for read access.
type MergedDef struct {
	// Primary is the non-partial, canonical definition.
	Primary Definition

	// Members holds all own members: primary members followed by partial
	// members (in source order within each group), followed by mixin members
	// (in includes-statement order). It holds one declaration of each
	// attribute, static attribute, constant and dictionary field, by kind and
	// name: a later declaration is in the place of the one it replaces (see
	// Merge).
	Members []Member

	// ExtAttrs holds the accumulated extended attributes from the primary
	// definition followed by each partial's extended attributes in source order.
	// Extended attributes are not deduplicated.
	ExtAttrs []*ExtAttr

	// InheritedMembers holds the own members of every ancestor, closest
	// ancestor first. It is empty when Parent is nil.
	InheritedMembers []Member

	// Parent is the definition this one inherits from. It is nil when the
	// definition inherits from nothing, from a name the IR does not define,
	// from a definition of another kind (an interface from a dictionary, say),
	// or round a cycle; Merge reports the last three. Following Parent
	// therefore always ends. Generators take the parent from here, not from
	// the primary's Inheritance field, which only says what was written.
	Parent *MergedDef
}

// AllMembers returns own members (Members) followed by inherited members
// (InheritedMembers, closest ancestor first) as a single flat slice.
// The returned slice is a fresh allocation; elements are pointer-identical
// to those in Members and InheritedMembers. Callers must not mutate the
// returned elements; the pointers are shared with the MergedDef and
// mutation corrupts the IR for all subsequent operations.
func (m *MergedDef) AllMembers() []Member {
	if m == nil {
		return nil
	}
	out := make([]Member, 0, len(m.Members)+len(m.InheritedMembers))
	out = append(out, m.Members...)
	out = append(out, m.InheritedMembers...)
	return out
}

// LookupMember searches for a member by name, checking own members before
// inherited members (prototype-chain semantics: the most-derived definition
// wins). Returns (nil, false) for a nil receiver, an empty name, or when no
// member is found.
func (m *MergedDef) LookupMember(name string) (Member, bool) {
	if m == nil || name == "" {
		return nil, false
	}
	// Own members are searched before inherited so the most-derived
	// definition wins when a name is shadowed.
	for _, mem := range m.Members {
		if n, ok := namedMember(mem); ok && n == name {
			return mem, true
		}
	}
	for _, mem := range m.InheritedMembers {
		if n, ok := namedMember(mem); ok && n == name {
			return mem, true
		}
	}
	return nil, false
}

// Merge takes the flat definition list returned by Parse and produces a
// fully-resolved IR.  Non-fatal merge errors (a name defined more than once,
// unknown partial targets, missing mixin references, parents that are
// undefined or of another kind, inheritance cycles) are returned alongside a
// valid (possibly partial) IR, in the same order every time: stage by stage,
// and within a stage by definition name, except that includes statements are
// reported in the order they were written and inheritance cycles come after
// the other broken parents.
//
// An attribute, static attribute, constant or dictionary field declared more
// than once is kept once; two members of one name and different kinds are two
// members. A partial's declaration replaces the primary's, wherever the partial is
// written, and of two partials the later replaces the earlier: that is how a
// later level of a spec refines an earlier one. Nothing else replaces: of a
// member written twice in one definition the first is kept, and a mixin's
// declaration is left out of an interface that has the member, by itself or
// from an earlier mixin. Operations are left alone: several of one name are
// overloads. Each such case is a *MergeWarning among the errors, from the
// stage that met it.
//
// After groupDefinitions partitions the input into primaries and partials, the
// resolution stages run in order:
//  0. Report names defined more than once. The first definition is the one
//     the IR has: a later one is not merged into it, and is not in the IR.
//  1. Report orphan partials (partials with no matching primary).
//  2. Fold each primary together with its partials → MergedDef.Members.
//  3. Apply mixin includes → graft mixin members onto target interfaces.
//  4. Resolve inheritance → MergedDef.Parent and InheritedMembers (closest-first).
func Merge(defs []Definition) (*IR, []error) {
	ir := &IR{defs: make(map[string]*MergedDef)}
	if len(defs) == 0 {
		return ir, nil
	}

	grouped := groupDefinitions(defs)

	slots := make(memberSlots)
	var errs []error
	errs = append(errs, reportDuplicates(grouped)...)        // Stage 0
	errs = append(errs, reportOrphanPartials(grouped)...)    // Stage 1
	errs = append(errs, foldPartials(ir, grouped, slots)...) // Stage 2
	errs = append(errs, applyMixins(ir, defs, slots)...)     // Stage 3
	errs = append(errs, resolveInheritance(ir)...)           // Stage 4

	return ir, errs
}

// MergeFiles merges across multiple parsed IDL files. Each element of files is
// the []Definition slice returned by one Parse call. Cross-file partials, mixin
// includes, and inheritance chains are resolved exactly as within a single file.
func MergeFiles(files [][]Definition) (*IR, []error) {
	var all []Definition
	for _, f := range files {
		all = append(all, f...)
	}
	return Merge(all)
}

// A MergeWarning is something Merge settled by itself and reports all the same:
// a member declared more than once, of which it kept one. Merge returns its
// warnings among its errors; errors.As tells them apart.
type MergeWarning struct {
	Message string
}

func (w *MergeWarning) Error() string { return w.Message }

// ---------------------------------------------------------------------------
// Stage helpers
// ---------------------------------------------------------------------------

// reportDuplicates returns one error per definition of a name that an earlier
// definition, not a partial, already has: the earlier is kept and the later
// left out, whether or not they are of one kind. In name order, and for one
// name in the order written.
//
// Web IDL's rule that a name be defined once does not name interface mixins.
// One that shares its name with an interface is reported all the same: the IR
// has one definition for a name, and cannot hold both.
func reportDuplicates(grouped Definitions) []error {
	dups := slices.Clone(grouped.Duplicates)
	slices.SortStableFunc(dups, func(a, b Definition) int {
		return strings.Compare(defSemanticName(a), defSemanticName(b))
	})
	errs := make([]error, len(dups))
	for i, dup := range dups {
		name := defSemanticName(dup)
		first, again := defTypeName(grouped.Unique[name]), defTypeName(dup)
		as := ""
		if again != first {
			as = ", as " + withArticle(again)
		}
		errs[i] = fmt.Errorf("%s %q is defined again%s: the first definition is kept", first, name, as)
	}
	return errs
}

// reportOrphanPartials returns one error per partial definition that has no
// matching primary in grouped.Unique, in name order.
func reportOrphanPartials(grouped Definitions) []error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(grouped.Partials)) {
		if _, hasPrimary := grouped.Unique[name]; !hasPrimary {
			for range grouped.Partials[name] {
				errs = append(errs, fmt.Errorf("partial %q has no primary definition", name))
			}
		}
	}
	return errs
}

// foldPartials creates a MergedDef for each primary, accumulating the primary's
// own members followed by each partial's members (in source order) into
// MergedDef.Members, and its extended attributes into MergedDef.ExtAttrs. It
// returns a warning for each member declared again, in name order of the
// definitions.
func foldPartials(ir *IR, grouped Definitions, slots memberSlots) []error {
	var warnings []error
	for _, name := range slices.Sorted(maps.Keys(grouped.Unique)) {
		primary := grouped.Unique[name]
		md := &MergedDef{Primary: primary}
		for _, def := range append([]Definition{primary}, grouped.Partials[name]...) {
			for _, m := range membersOf(def) {
				if w := slots.add(md, m, def); w != nil {
					warnings = append(warnings, w)
				}
			}
			collectExtAttrs(md, def)
		}
		ir.defs[name] = md
	}
	return warnings
}

// memberSlots remembers, for each definition being merged, where in Members
// each of its attributes, constants and fields is and which definition declared
// it, so that one declared again is found.
type memberSlots map[*MergedDef]map[string]memberSlot

type memberSlot struct {
	index int
	from  Definition
}

// add puts m, which the definition from declares, among md's members. from is
// md's primary, one of its partials, or a mixin md includes.
//
// An attribute, constant or field that md has already is kept once, and which
// of the two depends on what the second declaration can be taken to mean. A
// partial is written against the definition it extends, so its declaration is a
// refinement and replaces the earlier one, where that one was. Nothing else is:
// a member written twice in one definition, or one a mixin brings to an
// interface that has it, by itself or from an earlier mixin, is left out. Each
// case returns a warning.
func (s memberSlots) add(md *MergedDef, m Member, from Definition) *MergeWarning {
	kind, name, _ := declaredOnce(m)
	if kind == "" {
		md.Members = append(md.Members, m)
		return nil
	}
	if s[md] == nil {
		s[md] = make(map[string]memberSlot)
	}
	key := kind + " " + name
	slot, found := s[md][key]
	if !found {
		s[md][key] = memberSlot{index: len(md.Members), from: from}
		md.Members = append(md.Members, m)
		return nil
	}
	earlier := md.Members[slot.index]
	member := fmt.Sprintf("%s %q: %s %q", defTypeName(md.Primary), defSemanticName(md.Primary), kind, name)
	switch {
	case defSemanticName(from) != defSemanticName(md.Primary):
		return &MergeWarning{fmt.Sprintf("%s of mixin %q is left out, the interface has it already: %s", member, defSemanticName(from), compareMembers(earlier, m))}
	case slot.from == from:
		return &MergeWarning{fmt.Sprintf("%s is declared twice in one definition and the first kept: %s", member, compareMembers(earlier, m))}
	}
	md.Members[slot.index] = m
	s[md][key] = memberSlot{index: slot.index, from: from}
	return &MergeWarning{fmt.Sprintf("%s is declared again and the later declaration kept: %s", member, compareMembers(m, earlier))}
}

// declaredOnce describes a member that a definition has one of by its name: an
// attribute, a constant or a dictionary field. kind is "" for any other member.
// A static attribute is a member apart from a regular one of the same name.
func declaredOnce(m Member) (kind, name string, t *IDLType) {
	switch v := m.(type) {
	case *Attribute:
		if v.Special == "static" {
			return "static attribute", v.Name, v.IDLType
		}
		return "attribute", v.Name, v.IDLType
	case *Constant:
		return "constant", v.Name, v.IDLType
	case *Field:
		return "field", v.Name, v.IDLType
	}
	return "", "", nil
}

// compareMembers says how two declarations of one member differ, for a
// warning: the one that was kept and the one that was dropped.
func compareMembers(kept, dropped Member) string {
	_, _, keptType := declaredOnce(kept)
	_, _, droppedType := declaredOnce(dropped)
	sameType := keptType.String() == droppedType.String()

	var differs []string
	note := func(differ bool, what string) {
		if differ {
			differs = append(differs, what)
		}
	}
	// A type's extended attributes are not in its text.
	extAttrs := sameType && !reflect.DeepEqual(keptType, droppedType)
	switch k := kept.(type) {
	case *Attribute:
		d := dropped.(*Attribute)
		note(k.Readonly != d.Readonly, "read-only")
		note(k.Special != d.Special, strings.TrimSpace(k.Special+" "+d.Special))
		extAttrs = extAttrs || !reflect.DeepEqual(k.ExtAttrs, d.ExtAttrs)
	case *Constant:
		d := dropped.(*Constant)
		note(!reflect.DeepEqual(k.Value, d.Value), "value")
		extAttrs = extAttrs || !reflect.DeepEqual(k.ExtAttrs, d.ExtAttrs)
	case *Field:
		d := dropped.(*Field)
		note(k.Required != d.Required, "required")
		note(!reflect.DeepEqual(k.Default, d.Default), "default")
		extAttrs = extAttrs || !reflect.DeepEqual(k.ExtAttrs, d.ExtAttrs)
	}
	note(extAttrs, "extended attributes")

	switch {
	case !sameType && len(differs) == 0:
		return fmt.Sprintf("type %q, not %q", keptType, droppedType)
	case !sameType:
		return fmt.Sprintf("type %q, not %q; differing also in %s", keptType, droppedType, strings.Join(differs, ", "))
	case len(differs) == 0:
		return fmt.Sprintf("the two are the same, of type %q", keptType)
	}
	return fmt.Sprintf("both of type %q, differing in %s", keptType, strings.Join(differs, ", "))
}

// applyMixins walks every Includes statement in defs and grafts the referenced
// mixin's members onto the target's MergedDef. Errors are returned for unknown
// targets, unknown mixins, and includes whose referenced name is not a mixin
// variant. The same target/mixin pair is never applied twice. A mixin's member
// that the target has already is left out, with a warning (see memberSlots.add).
func applyMixins(ir *IR, defs []Definition, slots memberSlots) []error {
	var errs []error
	applied := make(map[string]bool) // "target\x00mixin" dedup key

	for _, def := range defs {
		inc, ok := def.(*Includes)
		if !ok {
			continue
		}
		targetName := semanticName(inc.Target)
		mixinName := semanticName(inc.Includes)

		targetMD, targetOK := ir.defs[targetName]
		mixinMD, mixinOK := ir.defs[mixinName]

		if !targetOK {
			errs = append(errs, fmt.Errorf("includes target %q is not a defined interface", targetName))
		}
		if !mixinOK {
			errs = append(errs, fmt.Errorf("included mixin %q is not defined", mixinName))
		}
		if !targetOK || !mixinOK {
			continue
		}

		iface, isIface := mixinMD.Primary.(*Interface)
		if !isIface || iface.Variant != IfaceMixin {
			errs = append(errs, fmt.Errorf("included %q is not an interface mixin", mixinName))
			continue
		}

		key := targetName + "\x00" + mixinName
		if !applied[key] {
			applied[key] = true
			for _, m := range mixinMD.Members {
				if w := slots.add(targetMD, m, mixinMD.Primary); w != nil {
					errs = append(errs, w)
				}
			}
			targetMD.ExtAttrs = append(targetMD.ExtAttrs, mixinMD.ExtAttrs...)
		}
	}
	return errs
}

// resolveInheritance sets each Interface's and Dictionary's Parent, then walks
// the resolved chain accumulating ancestor own-members into InheritedMembers
// (closest ancestor first).
//
// A parent that is not defined, or is a definition of another kind, is an
// error against the definition that names it, and that definition gets no
// parent. Its own descendants are unaffected. Every definition on a cycle is an
// error and gets no parent either, so Parent links never form a loop; one that
// only inherits from a definition on a cycle keeps its parent. The errors are
// those for broken parents, in name order, then those for cycles, in name
// order.
func resolveInheritance(ir *IR) []error {
	var errs []error
	defs := ir.All()

	for _, md := range defs {
		name, parent := defSemanticName(md.Primary), inheritanceOf(md.Primary)
		if parent == "" {
			continue
		}
		parentMD, ok := ir.defs[parent]
		if !ok {
			errs = append(errs, fmt.Errorf("%q inherits from %q which is not defined", name, parent))
			continue
		}
		if kind, parentKind := defTypeName(md.Primary), defTypeName(parentMD.Primary); kind != parentKind {
			errs = append(errs, fmt.Errorf("%s %q inherits from %q, which is %s", kind, name, parent, withArticle(parentKind)))
			continue
		}
		md.Parent = parentMD
	}

	// Find every definition on a cycle before cutting any link: cutting one
	// would hide the cycle from the definitions further round it.
	var onCycle []*MergedDef
	for _, md := range defs {
		if inheritsFromItself(md) {
			onCycle = append(onCycle, md)
		}
	}
	for _, md := range onCycle {
		md.Parent = nil
		errs = append(errs, fmt.Errorf("%q is part of an inheritance cycle", defSemanticName(md.Primary)))
	}

	for _, md := range defs {
		for p := md.Parent; p != nil; p = p.Parent {
			md.InheritedMembers = append(md.InheritedMembers, p.Members...)
		}
	}
	return errs
}

// inheritsFromItself reports whether md's Parent chain leads back to md. A
// chain that runs into a cycle md is not on does not.
func inheritsFromItself(md *MergedDef) bool {
	seen := map[*MergedDef]bool{}
	for p := md.Parent; p != nil && !seen[p]; p = p.Parent {
		if p == md {
			return true
		}
		seen[p] = true
	}
	return false
}

// withArticle puts "a" or "an" before a definition kind.
func withArticle(kind string) string {
	if strings.ContainsRune("aeiou", rune(kind[0])) {
		return "an " + kind
	}
	return "a " + kind
}

// ---------------------------------------------------------------------------
// Low-level helpers
// ---------------------------------------------------------------------------

// collectExtAttrs appends the extended attributes of def into md.ExtAttrs.
//
// Only Interface, Dictionary, and Namespace are matched: those are the three
// definition types that can appear as partials. Enum, Typedef, Includes, and
// CallbackFunction also carry an ExtAttrs field but never participate in
// partial folding, so they are intentionally skipped.
//
// The per-type arms look duplicated but cannot be merged into a single
// `case *Interface, *Dictionary, *Namespace:` clause: Go would then bind d to
// the Definition interface, which has no ExtAttrs field. Collapsing via a
// Definition-level getter would also defeat the type filter above.
//
// Must stay in sync with membersOf, which switches over the same type set.
func collectExtAttrs(md *MergedDef, def Definition) {
	switch d := def.(type) {
	case *Interface:
		md.ExtAttrs = append(md.ExtAttrs, d.ExtAttrs...)
	case *Dictionary:
		md.ExtAttrs = append(md.ExtAttrs, d.ExtAttrs...)
	case *Namespace:
		md.ExtAttrs = append(md.ExtAttrs, d.ExtAttrs...)
	}
}

// membersOf returns the own members of def, one of the three definition types
// that can carry members: Interface, Namespace, and Dictionary.
func membersOf(def Definition) []Member {
	switch d := def.(type) {
	case *Interface:
		return d.Members
	case *Namespace:
		return d.Members
	case *Dictionary:
		// []*Field is not a []Member, though *Field implements Member: Go does
		// not convert a slice of pointers to a slice of interfaces.
		members := make([]Member, len(d.Members))
		for i, f := range d.Members {
			members[i] = f
		}
		return members
	}
	return nil
}

// namedMember returns the name of a member that carries a Name field, and true.
// Returns ("", false) for anonymous members (Constructor, IterableLike) and for
// named members whose Name happens to be empty (e.g. anonymous operations).
// Used by LookupMember to skip un-named members during name lookup.
func namedMember(m Member) (string, bool) {
	var name string
	switch v := m.(type) {
	case *Attribute:
		name = v.Name
	case *Operation:
		name = v.Name
	case *Constant:
		name = v.Name
	case *Field:
		name = v.Name
	default:
		return "", false
	}
	if name == "" {
		return "", false
	}
	return name, true
}

// inheritanceOf returns the semantic parent name for definitions that support
// inheritance (Interface, Dictionary), or "" if none / not applicable.
func inheritanceOf(def Definition) string {
	switch d := def.(type) {
	case *Interface:
		return semanticName(d.Inheritance)
	case *Dictionary:
		return semanticName(d.Inheritance)
	}
	return ""
}
