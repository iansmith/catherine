package codegen

import (
	"fmt"

	"github.com/iansmith/catherine/webidl"
)

// BufferTypeDecl is a Decl that emits the struct every buffer source type of
// Web IDL is in Go (CATH-157): an ArrayBuffer, a DataView, each typed array,
// and a union of nothing but them (ArrayBufferView, BufferSource). It is
// declared once, and only where a type is one.
type BufferTypeDecl struct {
	name, kind string // the struct's name, and that of the type of its Kind
}

func (d *BufferTypeDecl) declName() string { return d.name }

func (d *BufferTypeDecl) declSource() string {
	return fmt.Sprintf(`// %[1]s is a buffer source of Web IDL: an ArrayBuffer, a DataView or a typed
// array. Bytes is the bytes the value stands for, the part of its buffer that
// a view is over, and Kind says which of the types it is.
//
// Given by a script, the bytes are the script's memory and no copy: what is
// written to them the script reads from its buffer. Returned to one, they
// are an object of the type the operation declares, or of the type Kind says
// where it declares more than one (an ArrayBuffer where Kind says none), over
// these bytes and no copy of them. The zero %[1]s is an argument that was not
// given.
type %[1]s struct {
	Bytes []byte
	Kind  %[2]s
}
`, d.name, d.kind)
}

// bufferDecls is the declarations of the struct of a buffer source, and of
// the kinds one can say it is: Web IDL's buffer source types, by their names.
func bufferDecls(names *packageNames, diag *Diagnostics) []Decl {
	kind := names.declare(bufferKindType, bufferKindType, diag)
	return []Decl{
		&BufferTypeDecl{name: names.declare(bufferType, bufferType, diag), kind: kind},
		newEnumDecl(kind, webidl.BufferSourceTypes, names, diag),
	}
}
