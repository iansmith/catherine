package codegen

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iansmith/catherine/typemap"
	"github.com/iansmith/catherine/webidl"
)

// Options controls what Generate produces.
type Options struct {
	// OutputDir is the directory where generated .go files are written.
	// It must already exist.
	OutputDir string

	// PackageName is the Go package declaration for generated files.
	PackageName string

	// ExposureGlobal is the JS global the binding backend targets when honoring
	// [Exposed] (CATH-65). An interface not exposed to this global gets no
	// binding and no registry entry. Empty means "Window". Ignored by the
	// layer-1 generator (Generate) — exposure is a binding-only concern.
	ExposureGlobal string

	// RuntimeImportPath is the import path of the jsbinding runtime shim the
	// generated bindings call into (CATH-66), aliased `rt`. Empty means the
	// default. Ignored by the layer-1 generator.
	RuntimeImportPath string
}

const defaultRuntimeImportPath = "github.com/iansmith/catherine/jsbinding"

// runtimeDOMException is the interface whose interface object the runtime shim
// provides (jsbinding.DOMExceptionName; a test holds the two together). The
// generator does not import the shim for it: that would link the JavaScript
// engine into the generator, and the shim generated code runs against need not
// be this repository's.
const runtimeDOMException = "DOMException"

// runtimeDOMExceptionMembers is the members the runtime's DOMException has,
// on its prototype and, the constants, on its interface object too (a test
// holds the list to the runtime's): the attributes, which none can assign,
// and then the constants in the order of their values, from 1. What the IDL
// declares of DOMException besides is in no binding, and the generator says
// so (notTheRuntimes).
var runtimeDOMExceptionMembers = []string{
	"name", "message", "code",
	"INDEX_SIZE_ERR", "DOMSTRING_SIZE_ERR", "HIERARCHY_REQUEST_ERR", "WRONG_DOCUMENT_ERR",
	"INVALID_CHARACTER_ERR", "NO_DATA_ALLOWED_ERR", "NO_MODIFICATION_ALLOWED_ERR", "NOT_FOUND_ERR",
	"NOT_SUPPORTED_ERR", "INUSE_ATTRIBUTE_ERR", "INVALID_STATE_ERR", "SYNTAX_ERR",
	"INVALID_MODIFICATION_ERR", "NAMESPACE_ERR", "INVALID_ACCESS_ERR", "VALIDATION_ERR",
	"TYPE_MISMATCH_ERR", "SECURITY_ERR", "NETWORK_ERR", "ABORT_ERR", "URL_MISMATCH_ERR",
	"QUOTA_EXCEEDED_ERR", "TIMEOUT_ERR", "INVALID_NODE_TYPE_ERR", "DATA_CLONE_ERR",
}

// runtimeDOMExceptionAttributes is how many of runtimeDOMExceptionMembers are
// attributes.
const runtimeDOMExceptionAttributes = 3

// runtimeImportPathOrDefault returns the configured runtime shim import path,
// defaulting to the in-repo jsbinding package.
func (o Options) runtimeImportPathOrDefault() string {
	if o.RuntimeImportPath == "" {
		return defaultRuntimeImportPath
	}
	return o.RuntimeImportPath
}

// exposureGlobalOrDefault returns the configured exposure global, defaulting to
// "Window" when unset.
func (o Options) exposureGlobalOrDefault() string {
	if o.ExposureGlobal == "" {
		return "Window"
	}
	return o.ExposureGlobal
}

// Generate runs the full codegen pipeline: it iterates all definitions in ir,
// dispatches each to the appropriate sub-generator, deduplicates shared
// declarations (e.g. EntryTypeDecl), and writes a single generated.go file to
// opts.OutputDir.
//
// Mixin-only interfaces are silently skipped. Definitions whose kind has no
// sub-generator emit a diagnostic warning and are omitted from output.
//
// Returns an error if ir is nil, opts.PackageName is empty, opts.OutputDir
// does not exist, or the rendered source cannot be written.
func Generate(ir *webidl.IR, opts Options) error {
	if ir == nil {
		return errors.New("codegen.Generate: ir is nil")
	}
	if opts.PackageName == "" {
		return errors.New("codegen.Generate: Options.PackageName is required")
	}
	if fi, err := os.Stat(opts.OutputDir); err != nil {
		return fmt.Errorf("codegen.Generate: OutputDir %q: %w", opts.OutputDir, err)
	} else if !fi.IsDir() {
		return fmt.Errorf("codegen.Generate: OutputDir %q: not a directory", opts.OutputDir)
	}

	f, diag := buildGenerated(ir, opts)

	if err := diag.settle("codegen.Generate", "codegen: warnings"); err != nil {
		return err
	}

	src, err := f.Render()
	if err != nil {
		return fmt.Errorf("codegen.Generate: render: %w", err)
	}
	outPath := filepath.Join(opts.OutputDir, "generated.go")
	if err := os.WriteFile(outPath, src, 0o644); err != nil {
		return fmt.Errorf("codegen.Generate: write %q: %w", outPath, err)
	}
	return nil
}

// buildGenerated builds the layer-1 file for ir and the diagnostics raised while
// building it. It writes nothing and does not stop on an error diagnostic:
// Generate decides what an error means.
func buildGenerated(ir *webidl.IR, opts Options) (*File, *Diagnostics) {
	names := newPackageNames(ir)
	ms := newMethodSets(names.mapper(ir), names)
	diag := NewDiagnostics()
	f := NewFile(opts.PackageName)

	names.reportClashes(diag)
	var allDecls []Decl
	for _, def := range ir.All() {
		allDecls = append(allDecls, dispatchDef(def, ms, diag)...)
	}
	// The struct of a buffer source is declared where the IDL names a buffer
	// source type, and comes first.
	if names.buffers {
		allDecls = append(bufferDecls(names, diag), allDecls...)
	}
	needsIter := false
	needsContext := false
	entry := false
	for _, d := range allDecls {
		// Every interface with a pair async iterable asks for the Entry type,
		// which is declared once. Nothing else is declared twice: a name
		// two things have is an error, or one of them has been renamed.
		if e, ok := d.(*EntryTypeDecl); ok {
			if entry {
				continue
			}
			entry = true
			e.name = names.declare(entryType, entryType, diag)
		}
		f.AddDecl(d)
		if id, ok := d.(*InterfaceDecl); ok {
			needsIter = needsIter || id.uses("iter")
			needsContext = needsContext || id.uses("context")
		}
	}
	if needsIter || needsContext {
		tr := NewImportTracker()
		if needsIter {
			tr.Add("iter")
		}
		if needsContext {
			tr.Add("context")
		}
		f.SetImports(tr)
	}
	return f, diag
}

// dispatchDef maps a single MergedDef to zero or more Decls by switching on
// the concrete type of def.Primary.
func dispatchDef(def *webidl.MergedDef, ms *methodSets, diag *Diagnostics) []Decl {
	tm := ms.tm
	switch p := def.Primary.(type) {
	case *webidl.Enum:
		return []Decl{newEnumDecl(p.Name, p.Values, ms.names, diag)}
	case *webidl.Dictionary:
		return dispatchDict(p, def, tm, diag)
	case *webidl.Interface:
		if p.Variant == webidl.IfaceMixin {
			return nil
		}
		return newInterfaceDecls(def, ms, diag)
	case *webidl.Typedef:
		if typedefNamesItself(p, tm, diag) {
			return nil
		}
		goType, ok := mapType(p.IDLType, tm, diag, fmt.Sprintf("%q", p.Name))
		if !ok {
			return nil
		}
		return []Decl{NewTypedefDecl(p.Name, goType, true, diag)}
	case *webidl.CallbackFunction:
		return dispatchCallback(p, def, tm, diag)
	case *webidl.Namespace:
		return []Decl{NewNamespaceDecl(p.Name, buildNsMethods(def.Members, tm, diag, p.Name), diag)}
	default:
		diag.Add("warning", fmt.Sprintf("unhandled definition kind %T — skipped", def.Primary))
		return nil
	}
}

func dispatchDict(p *webidl.Dictionary, def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	return []Decl{newDictDeclFor(p, def, tm, diag)}
}

// newDictDeclFor is the struct of the dictionary p, which def declares: a
// field for each member whose type has a Go type.
func newDictDeclFor(p *webidl.Dictionary, def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) *DictDecl {
	fields := make([]DictField, 0, len(def.Members))
	for _, m := range def.Members {
		f, ok := m.(*webidl.Field)
		if !ok {
			continue
		}
		goType, ok := mapType(f.IDLType, tm, diag, fmt.Sprintf("%q field %q", p.Name, f.Name))
		if !ok {
			continue
		}
		fields = append(fields, DictField{IDLName: f.Name, GoType: goType, Optional: !f.Required})
	}
	return NewDictDecl(p.Name, parentTypeName(def), fields, diag)
}

// parentTypeName is the Go type name of the definition def inherits from, or ""
// when it has no parent. The parent comes from the IR, which leaves it out when
// the name written in the IDL is not defined or names a definition of another
// kind, so generated Go never refers to a type that is not generated.
func parentTypeName(def *webidl.MergedDef) string {
	if def.Parent == nil {
		return ""
	}
	return goTypeName(def.Parent)
}

func dispatchCallback(p *webidl.CallbackFunction, def *webidl.MergedDef, tm typemap.Mapper, diag *Diagnostics) []Decl {
	raisesException := ParseExtAttrs(p.ExtAttrs, nil).RaisesException
	return []Decl{NewCallbackFuncDecl(
		p.Name,
		buildCallbackParams(p.Arguments, tm, diag, p.Name),
		buildReturnType(p.ReturnType, tm, diag, operationUser(p.Name, "")),
		raisesException,
		diag,
	)}
}

func buildCallbackParams(args []*webidl.Argument, tm typemap.Mapper, diag *Diagnostics, ctx string) []callbackParam {
	out := make([]callbackParam, 0, len(args))
	names := argNames(args)
	for i, a := range args {
		goType, ok := mapType(a.IDLType, tm, diag, fmt.Sprintf("%q argument %q", ctx, a.Name))
		if !ok {
			continue
		}
		out = append(out, callbackParam{ifaceParam: ifaceParam{goName: names[i], goType: goType, variadic: a.Variadic}, as: resultAsOf(a.IDLType, tm)})
	}
	return out
}

func buildNsMethods(members []webidl.Member, tm typemap.Mapper, diag *Diagnostics, ctx string) []nsMethod {
	var out []nsMethod
	seen := map[string]bool{}
	named := func(op *webidl.Operation) bool { return op.Name != "" }
	byName := operationsByName(members, named)
	for _, m := range members {
		op, ok := m.(*webidl.Operation)
		if !ok || !named(op) {
			continue
		}
		for _, s := range operationSigs(op, byName[op.Name], tm, diag, ownerNamespace, ctx) {
			if seen[s.goName] {
				what := fmt.Sprintf("operation %q", op.Name)
				if len(byName[op.Name]) > 1 {
					what = fmt.Sprintf("overloaded operation %q → method %q", op.Name, s.goName)
				}
				diag.Add("error", fmt.Sprintf("namespace %q: %s dropped — name collision (first wins)", ctx, what))
				continue
			}
			seen[s.goName] = true
			out = append(out, nsMethod{goName: s.goName, params: s.params, returnType: s.returnType})
		}
	}
	return out
}
