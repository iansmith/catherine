// Package codegen provides the shared infrastructure for generating valid,
// gofmt-canonical Go source files from WebIDL definitions.
package codegen

import (
	"fmt"
	"os"
	"strings"
)

// Diagnostic is a single structured message from the code-generation pipeline.
type Diagnostic struct {
	Severity string // "error" or "warning"
	Message  string
}

// Diagnostics collects structured messages during code generation. Errors make
// the pipeline dirty; warnings are informational and do not.
type Diagnostics struct {
	entries []Diagnostic
}

// NewDiagnostics returns a clean, empty Diagnostics collector.
func NewDiagnostics() *Diagnostics {
	return &Diagnostics{}
}

// Add records a diagnostic message. severity should be "error" or "warning".
func (d *Diagnostics) Add(severity, message string) {
	d.entries = append(d.entries, Diagnostic{Severity: severity, Message: message})
}

// IsClean reports whether no error-severity diagnostics have been recorded.
// Warnings do not affect cleanliness.
func (d *Diagnostics) IsClean() bool {
	for _, e := range d.entries {
		if e.Severity == "error" {
			return false
		}
	}
	return true
}

// Errors returns all error-severity diagnostics in insertion order.
func (d *Diagnostics) Errors() []Diagnostic {
	var out []Diagnostic
	for _, e := range d.entries {
		if e.Severity == "error" {
			out = append(out, e)
		}
	}
	return out
}

// settle decides what a generator does with what it recorded: an error stops
// it, and warnings alone are printed to stderr under the heading given. who
// names the generator in the error.
func (d *Diagnostics) settle(who, heading string) error {
	if !d.IsClean() {
		return fmt.Errorf("%s: type-mapping errors:\n%s", who, d.Format())
	}
	if ws := d.Format(); ws != "" {
		fmt.Fprintf(os.Stderr, "%s:\n%s", heading, ws)
	}
	return nil
}

// Format returns a human-readable summary of all diagnostics, or "" if there
// are none.
func (d *Diagnostics) Format() string {
	if len(d.entries) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, e := range d.entries {
		sb.WriteString(e.Severity)
		sb.WriteString(": ")
		sb.WriteString(e.Message)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ImportTracker collects import paths and renders a grouped, sorted import
// block. Stdlib imports appear before external imports; duplicates are
// deduplicated automatically.
type ImportTracker struct {
	paths   map[string]struct{}
	aliases map[string]string // path → import alias (e.g. "rt")
}

// NewImportTracker returns an empty ImportTracker.
func NewImportTracker() *ImportTracker {
	return &ImportTracker{paths: make(map[string]struct{}), aliases: make(map[string]string)}
}

// Add registers an import path. Calling Add with the same path more than once
// is a no-op.
func (t *ImportTracker) Add(path string) {
	t.paths[path] = struct{}{}
}

// AddAlias registers an import path under an explicit alias (e.g.
// AddAlias("rt", "github.com/iansmith/catherine/jsbinding") → `rt "…/jsbinding"`).
func (t *ImportTracker) AddAlias(alias, path string) {
	t.paths[path] = struct{}{}
	t.aliases[path] = alias
}

// Render returns a formatted import block, or "" if no imports have been
// registered.
func (t *ImportTracker) Render() string {
	// Implemented in imports.go
	return renderImports(t.paths, t.aliases)
}

// Decl is implemented by all declaration node types (ConstGroup, TypeAlias,
// Struct, Interface, etc.). Concrete Decl types are added in later tickets.
type Decl interface {
	declSource() string
	// declName returns the primary Go identifier declared by this node (e.g.
	// the type name for an EnumDecl). File.Render uses it to detect duplicate
	// declarations before passing source to go/format.
	declName() string
}

// File is the root of the CodeNode tree. It holds a package name, an optional
// set of imports, and an ordered list of declarations.
type File struct {
	pkgName string
	imports *ImportTracker
	decls   []Decl
}

// NewFile returns a File for the given package name. pkgName must be a valid
// Go identifier; Render returns an error if it is empty.
func NewFile(pkgName string) *File {
	return &File{pkgName: pkgName}
}

// SetImports attaches an ImportTracker to the file. A second call replaces the
// first; imports are never accumulated across multiple SetImports calls.
func (f *File) SetImports(tr *ImportTracker) {
	f.imports = tr
}

// AddDecl appends a declaration node to the file's ordered list.
func (f *File) AddDecl(d Decl) {
	f.decls = append(f.decls, d)
}

// DedupeDecls returns a copy of decls with duplicate declName values removed,
// keeping the first occurrence of each name. Use this when collecting Decls
// from multiple NewInterfaceDecls calls before building a File: singleton Decls
// such as EntryTypeDecl may appear in more than one returned slice, and
// File.Render rejects duplicate declNames.
func DedupeDecls(decls []Decl) []Decl {
	seen := make(map[string]bool, len(decls))
	out := make([]Decl, 0, len(decls))
	for _, d := range decls {
		if name := d.declName(); !seen[name] {
			seen[name] = true
			out = append(out, d)
		}
	}
	return out
}

// Render assembles the file's source, which starts with the line that says it
// is generated, and returns gofmt-canonical bytes.
// Returns an error if the package name is empty or if gofmt rejects the
// assembled source.
func (f *File) Render() ([]byte, error) {
	// Implemented in file.go
	return renderFile(f)
}
