# catherine

A [Web IDL](https://webidl.spec.whatwg.org/) toolchain in Go: a parser, a
semantic validator, a resolver, and a code generator that turns browser-spec
IDL into Go types and into JavaScript bindings for the
[goja](https://github.com/dop251/goja) engine.

```
.idl files ─▶ Parse ─▶ Merge ─▶ typemap ─▶ codegen ─┬─▶ generated.go  (Go types)
              webidl/   webidl/   typemap/  codegen/  └─▶ bindings.go   (goja glue)
                 │                                          │ calls into
                 ▼                                          ▼
              Validate (optional pass)                 jsbinding/  (runtime shim)
```

| Package | What it holds |
|---|---|
| `webidl` | Tokenizer, parser, AST, validator, merge pass, trivia-preserving printer |
| `typemap` | IDL type expressions → Go type expressions |
| `codegen` | The two generators: Go types (layer 1) and goja bindings (layer 2) |
| `jsbinding` | Hand-written runtime the generated bindings call into |
| `cmd/webidl` | Command-line front end |

## Status

- **68 / 68** webidl2.js syntax-corpus tests pass (AST structurally matches the baseline).
- **102 / 102** invalid-corpus tests pass (0 skipped).
- **332 / 334** webref shipping-spec IDL files parse cleanly. The two failures
  (`DOM-Style.idl`, `svg-paths.idl`) are also rejected by webidl2.js with the
  same errors — they predate modern Web IDL syntax.
- Both generators run over every webref spec that parses, merged into one
  package, and the Go they write compiles. What they report they cannot do is
  counted in the [corpus ratchet](#corpus-ratchet)'s baseline.
- web-platform-tests' `idlharness.js` runs on the bindings generated from
  webref's `dom.idl` ([idlharness](#idlharness)); what passes is counted in
  [its baseline](codegen/testdata/idlharness_baseline.txt).
- End-to-end tests generate bindings from focused IDL fixtures, compile them,
  and drive them from JavaScript.

## Parse

```go
import "github.com/iansmith/catherine/webidl"

defs, err := webidl.Parse(src)
if err != nil {
    log.Fatal(err)
}
for _, d := range defs {
    switch x := d.(type) {
    case *webidl.Interface:
        fmt.Println(x.Name, len(x.Members))
    }
}
```

`Parse` stops at the first syntax error. `ParseAll` recovers at definition
boundaries and returns every definition it could parse alongside every error.
Definitions and members carry a `Span`: the line and byte offset of their
first token.

The parser is hand-written recursive descent, ported from the parsing layer of
[w3c/webidl2.js](https://github.com/w3c/webidl2.js), the reference parser used
by web-platform-tests. The AST is Go-native; `webidl.ToJSONShape(defs)` emits
the webidl2.js JSON shape so results can be diffed against the reference test
baselines.

`webidl.PrintIDL(src, defs)` writes IDL back out. For an unmodified AST the
result is byte-for-byte the original source. When a name-like field (`Name`,
`Inheritance`, …) has been edited, the new value replaces that token and the
surrounding whitespace and comments are kept.

## Validate

A separate pass checks the rules the grammar cannot express. Nothing runs it
implicitly: `Merge`, the generators and the `codegen` subcommand do not call
it.

```go
for _, e := range webidl.Validate(defs) {
    fmt.Println(e)
}
```

| Rule | What it checks |
|---|---|
| `no-duplicate` | No two definitions share a name |
| `no-cross-overload` | Operation overloads must not mix regular and static |
| `constructor-member` | Flags the legacy `[Constructor]` extended attribute; use a `constructor()` operation |
| `incomplete-op` | Operations must declare a return type |
| `attr-invalid-type` | Attributes may not use `sequence<>`, `record<>`, `async_sequence<>` or a dictionary type; readonly attributes may not use `[EnforceRange]` |
| `no-nullable-union-dict` | A nullable union type must not include a dictionary member |
| `async-sequence-idl-to-js` | `async_sequence<T>` is not a valid IDL-to-JS return/argument type |
| `dict-arg-default` | Dictionary-typed arguments must carry a default value |
| `dict-arg-optional` | Dictionary-typed arguments must be marked `optional` |
| `no-nullable-dict-arg` | Dictionary-typed arguments must not be nullable |
| `require-exposed` | Non-partial interfaces and namespaces must carry `[Exposed]` |
| `no-constructible-global` | `[Global]` interfaces may not declare constructors or `[LegacyFactoryFunction]` |
| `renamed-legacy` | Flags renamed extended attributes (e.g. `TreatUndefinedAs` → `LegacyTreatUndefinedAs`) |
| `migrate-allowshared` | `[AllowShared] BufferSource` → `AllowSharedBufferSource` |
| `replace-void` | `void` return type → `undefined` |
| `obsolete-async-iterable-syntax` | Async iterable must not use the legacy space-separated form |

Overload distinguishability (spec §3.2.11) is checked as well.

## Merge

Specs are written in pieces: partial interfaces, mixins, and inheritance that
crosses files. `Merge` folds them into a resolved IR, which is what the code
generator reads.

```go
ir, errs := webidl.Merge(defs)          // one file
ir, errs := webidl.MergeFiles(perFile)  // several files, cross-file resolution

el := ir.Lookup("Element")              // *webidl.MergedDef: partials folded in, mixins applied
for _, def := range ir.All() { ... }
```

A set of specs is rarely complete or consistent (`dom.idl` alone leaves
`partial interface Window` dangling), so `Merge` returns a usable IR together
with its errors, which come in a fixed order:

| Problem | What the IR holds |
|---|---|
| A name defined a second time, not as a partial, as the same kind of thing or another | The first definition; nothing of the later one |
| A partial with no primary definition | Nothing for that name |
| An `includes` whose target or mixin is missing, or whose mixin is not a mixin | Nothing added to the target |
| Inheritance from a name nothing defines | The definition, with no parent |
| Inheritance from a definition of another kind (an interface from a dictionary) | The definition, with no parent |
| An inheritance cycle | Each definition on the cycle, with no parent |

`MergedDef.Parent` is the resolved parent, and is what the generators read. It
is `nil` in the three no-parent cases above, so generated Go never names a type
that is not generated and never embeds a type in itself.

A later level of a spec refines an earlier one by declaring a member again in a
partial: `cssom-view` makes `MouseEvent.screenX` a `double` where `uievents` has
a `long`. `MergedDef.Members` holds one declaration of each attribute, constant
and dictionary field, by kind and name:

- a partial's declaration replaces the primary's, wherever the partial is written
- of two partials, the later in input order replaces the earlier
- of a member written twice in one definition, the first is kept
- a mixin's declaration is left out of an interface that has the member already,
  by itself or from an earlier mixin

A partial is written against the definition it extends, so it is a refinement;
a repeat in one body or a second mixin is not. Operations are left alone, since
several of one name are overloads. A static attribute and a regular one of the
same name are two members.

Each case is reported as a `*webidl.MergeWarning` among the errors (`errors.As`
tells them apart) that says which declaration was kept and how the two differ.
The `codegen` subcommand prints it as a warning under `-strict` too. Input
order is the order of the definitions passed to `Merge`, or of the files passed
to `MergeFiles`, so the same files in the same order give the same IR.

## Type mapping

`typemap.Mapper` turns an IDL type into a Go type expression. All generators
go through it instead of building type strings themselves.

| IDL | Go |
|---|---|
| `long`, `unsigned short`, `double`, `boolean`, … | `int32`, `uint16`, `float64`, `bool`, … |
| `DOMString`, `USVString`, `ByteString` | `string` |
| `sequence<T>`, `FrozenArray<T>`, `ObservableArray<T>` | `[]T` |
| `record<K, V>` | `map[string]V` |
| `Promise<T>` | `any` (a deliberate punt) |
| `T?` | `*T` for value types; reference types are already nil-able |
| `(A or B)` | `any`; `Mapper.UnionMembers` gives the binding generator the member types |
| a name the IR defines: interface, callback interface, enum, dictionary, typedef, callback | the Go type generated for it (see below) |
| `ArrayBuffer`, `DataView`, a typed array, and a union of nothing but them (`ArrayBufferView`, `BufferSource`) | the one Go type `Mapper.WithBuffer` names for them, a value type (so `*T` where nullable); for a mapper that was given none, `any`, flagged `Unresolved`, and the union `any` |
| `bigint`, `symbol`; a name nothing defines; a mixin or namespace name | `any`, flagged `Unresolved` |
| `[Clamp]`, `[EnforceRange]`, `[AllowShared]` | carried as an annotation on the mapped type |

`typemap.For(ir, goName)` gives a mapper that knows the names an IR defines;
the zero `Mapper{}` knows only Web IDL's own types. An interface, a callback
and a typedef of either are already nil-able, so `Element?` is `Element`; an
enum and a dictionary are values, so `Mode?` is `*Mode`.

`Unresolved` marks a type with no Go type, as opposed to one that is `any` on
purpose. The layer-1 generator warns about each one wherever it is used
(attribute, argument, return type, constant, dictionary field, typedef,
callback), naming it:
`"Document" attribute "defaultView": type "WindowProxy" has no Go type`.
The binding generator repeats the warning only where it maps a type itself.
A constant whose type is not a boolean, a number or a string (under whatever
typedef names) is declared without a type. A typedef defined in terms of
itself is an error.

`Mapper.CallbackFunctionSignature` and `CallbackInterfaceSignature` expose
callback signatures to the binding generator.

## Code generation

There are two backends. Both read the IR; they write separate files. Each
starts with the line Go tools know generated code by (`// Code generated … DO
NOT EDIT.`).

**Layer 1, `codegen.Generate` → `generated.go`.** Go declarations with no
JavaScript in them:

| IDL | Go |
|---|---|
| `interface` | A Go interface. Attribute `id` becomes `IdAttr()`, plus `SetIdAttr(...)` when writable; operations become methods |
| `dictionary` | A struct with JSON tags, embedding its parent; optional fields are pointers |
| `enum` | A typed string with constants, a parser (`ParseMode`) and `Valid()`, which says whether a value is one of the enumeration's |
| `typedef` | A type alias |
| `callback` | An interface with one method, `Call`, which takes the callback's arguments and returns its result |
| `ArrayBuffer`, `DataView`, a typed array | The struct `Buffer`: `Bytes []byte` and `Kind BufferKind`, a typed string with a constant for each type (`BufferKindUint8Array`). Declared once, and only where the IDL names a buffer source type, however deep inside another (`(ArrayBuffer or DOMString)` is `any` and declares it) |
| `namespace` | A singleton value with one stub method per operation |

Mixins are folded into the interfaces that include them and emit nothing on
their own. A callback interface is an interface under its own name with its
one operation as the method (`EventListener` has `HandleEvent(Event Event)`).
Web IDL wants exactly one: one that declares several is given a Go interface
with each all the same, though no argument of that type is converted, and one
that declares none is refused by both generators with the same error.

An overloaded operation has a Go method for each overload, named for its
argument count and, where several overloads take the same number, for the type
of one argument: `Add1String`, `Add1Node`, `DrawImage3`. That argument is the
first whose kind (string, number, boolean, object) tells every one of them
apart. Where no argument's does, it is the first at which their types have the
most names among them (`Disconnect1AudioNode`, `Disconnect1AudioParam`,
`Disconnect1Uint32`). A nullable string, boolean or number is a pointer in Go,
which is of the object kind and not of the kind of what it may hold, and is
named by its IDL type: `long?` is `Long` where `long` is `Int32`. A getter,
setter or deleter that shares the name has its own method (`SetNamed`) and is
not counted: one operation beside it is named for its count alone (`Put2`)
unless a kind tells the two apart. Where no one argument has a type name for each overload, two would
have one name: the first declared has the method, the other is dropped, and a
warning says so. `DOMString` and `USVString` are both `String`, and two
sequences both `Sequence`. Web IDL has one argument tell such overloads apart,
so what is dropped is an overload the name is too coarse for, or one of IDL
that is not valid. An interface's static operations
(`SubtleCryptoSupports3Unsignedlong`) and a namespace's (`Supports1`, `Supports2` on
`CSS`) are named the same way.

**Layer 2, `codegen.GenerateBindings` → `bindings.go`.** For each regular
interface exposed to the target global, a function `<name>Interface(ctx, i)`
that defines the interface as Web IDL has one: each attribute is an accessor
on the interface's prototype object (`rt.Attribute`), each operation a
function on it (`rt.Operation`), and a constructor is the interface object's
(`i.Constructor`). Each coerces the JavaScript value and calls the layer-1
interface, so the engine only has to implement that interface on its own node
type. A constant is a property of the interface object and of the prototype
(`i.Constant`), and a static attribute or operation is one of the interface
object (`i.StaticAttribute`, `i.StaticOperation`), which asks the engine
itself (`rt.StaticEnv`, below):

```
JS  ──▶  Element.prototype (made from elementInterface, generated)  ──▶  Element interface (generated)  ──▶  the engine's node type (hand-written)
```

A member marked `[LegacyUnforgeable]` (`Event.isTrusted`, every member of
`Location`) is on no prototype. It is a property of each object, made with it
(`rt.UnforgeableAttribute`, `rt.UnforgeableOperation`), that a script can list
and can neither delete nor define again, nor write where it is an operation;
its accessor, or its function, is one for all the objects. On an object with
indexed or named properties (below), which can have no accessor of its own in
goja, it reads as a data property whose value is what the attribute is at the
time: it cannot be deleted, an assignment is the attribute's setter's or is
refused, no named property hides it, no named setter is given its name (where
Web IDL gives a named setter every name that is assigned, though not one that is
defined), and `Object.defineProperty` with a value is taken for an assignment.
A list of the object's keys has its unforgeable members in the order they are
declared (a stringifier's `toString` last), those of the interfaces its own
inherits from first, where Web IDL has its own first, and the operations of
each interface before its attributes.

An object of the interface is otherwise an ordinary object with that prototype
and no property of its own: `el instanceof Element`, `Object.keys(el)` is empty,
and `el.getAttribute === Element.prototype.getAttribute`. Inheritance is the
prototype chain. Nothing generated for an interface repeats what it inherits:
`ExposedBindings` says what each inherits from, and the runtime makes a
parent's prototype before its children's whatever order they are declared in.
An interface that is not exposed to the global has no prototype, and one
below it inherits from the nearest above it that has (which the old bindings
did not do: they stopped at the parent).
An accessor or an operation called on an object that is not of its interface,
or of one that inherits from it, throws `TypeError`, as does `Element.prototype.id`.

Only an interface whose objects have indexed or named properties (it declares
a getter, setter or deleter, or inherits from one that does) also has a
`<Name>Binding` type implementing goja's `DynamicObject`
(`Get`/`Set`/`Has`/`Delete`/`Keys`). An object of such an interface is a
dynamic object over the interface's prototype: the type answers for the
indices, the names and the properties a script gives the object, and the
prototype has the members. One type answers for an object, as Web IDL has one
answer for a legacy platform object: it has the getter, setter and deleter of
each kind that its interface has, its own or the nearest it inherits,
wherever each is declared, and asks no other type. An operation it inherits is
called on the object as the ancestor's that declares it
(`Bag(impl).SetNamed(key, …)` in the type of an interface that inherits from
`Bag`), so a member the interface has under the name of that method has no
say.

The backend honors `[Exposed]`, `[Reflect]`, `[SameObject]`, overloads,
variadic arguments, and `iterable` / `maplike` / `setlike` declarations. It
also emits a `Register(vm, env)` entrypoint, which makes the context and has
it make the exposed interfaces on a goja runtime (`ctx.Expose(ExposedBindings)`).

A constant is a data property of the interface object and of the prototype
(`Node.ELEMENT_NODE`, `Node.prototype.ELEMENT_NODE`, and through the prototype
`el.ELEMENT_NODE`): listed, and neither written nor defined again. An
interface's prototype has a `Symbol.toStringTag`, the interface's name, so
`Object.prototype.toString.call(el)` is `[object Element]`: it is not written
and not listed, and a script can define it again. A callback interface that
declares constants and is exposed to the global (`NodeFilter`) has an object
of its name there that holds them: a function that throws `TypeError` however
it is called, with no `prototype`. Layer 1 declares no Go constant for a
callback interface, so those are written into the bindings as the IDL gives
them (`uint32(0xFFFFFFFF)`).

A static attribute is an accessor on the interface object and a static
operation a function on it (`Notification.permission`, `AbortSignal.timeout(5)`,
`URL.canParse(u)`). Neither looks at its `this` value. Several static
operations of one name are one function, and a call reaches the one Web IDL's
overload resolution says. An interface inherits its parent's, since its
interface object inherits from its parent's. A static member may be called
`name` or `length`, and is then the interface object's property of that name.
Web IDL keeps `prototype` from a static member, and `name`, `length` and
`prototype` from a constant; `webidl.Merge` accepts a member so named, and the
bindings leave it out with a warning, so that the interface object keeps its
own property.

`Register` also limits how deep a script's calls may nest, to
`rt.MaxCallStackSize`: 10,000. That is about what V8 allows a small function,
and no more: Node 22 stops one near 7,900 deep before it has optimised it and
near 13,000 after, and near 3,200 where each call re-enters through `forEach`.
A script that calls deeper than 10,000 is stopped here though a browser might
run it. goja sets no limit of its own, and without one a
script that re-enters the engine without end (a getter that calls the
operation reading it, a `toString` that does,
`function g() { [1].forEach(g) }`) runs the Go program out of stack, which no
`recover` catches. At the limit the call throws a `RangeError`, "Maximum call
stack size exceeded", as in a browser. A script can catch it. Where it does
not, the host gets it as it gets anything a script throws: as the error of
`RunString`, of a callback's `TryInvoke` and of `rt.TryCallAs`, and as a panic
from a callback's `Invoke` where no script is running to throw it to. A script
that catches it can go on, so the limit does not bound how long a script runs:
`vm.Interrupt` does, in the middle of a regular expression too, though from
thousands of nested callbacks or generators it takes seconds (CATH-238).

That takes a fork of goja, which this module's `go.mod` puts in goja's place
until goja has the fixes (CATH-231, CATH-236, CATH-239, CATH-241, CATH-243). Go
heeds a `replace` only in the module that is built, so a host repeats the line
in its own `go.mod`. One that does not has the limit as goja has it: the run
ends with a `*goja.StackOverflowError`, no `catch` or `finally` of the script
runs, the promise jobs the run had queued are dropped, and a script that
re-enters through `forEach` or a getter takes seconds to stop. A regular
expression that backtracks without end and a loop of promise jobs that runs no
script are then not stopped at all, and a generator that delegates to itself
(`function* g() { yield* g() }`) or any other of the ways below runs the program
out of stack.

goja does not say what limit a runtime has, so `Register` and `rt.NewCtx` each
set this one whatever was set before: a host that wants another calls
`vm.SetMaxCallStackSize` after the last of them.

The limit counts more than the calls of a script's functions: those of a
built-in that goja itself calls (`a.join = Array.prototype.toString;
a.toString()`), `yield*`, what is done to a proxy, a class's default
constructor, each level of what `flat`, `JSON.stringify` and a `JSON.parse`
reviver go through, and one in 32 `bind`s of a chain. A script can still run the
program out of stack where goja recurses and counts nothing: compiling a regular
expression or an expression nested or chained about a million times, and going
along a prototype chain of millions of objects, or of a thousand that a proxy
leads around again and again (CATH-233 has the list). The limit does not make a
host safe from a script it does not trust, and nothing here limits memory.

`[PutForwards=x]` on a read-only attribute makes an assignment to it an
assignment to attribute `x` of the object it returns, written as the binding
of the interface the attribute is declared with writes it: the layer-1 setter
of `x`, or that interface's named setter where it has one. What the object
returned is has no say, where Web IDL assigns to that object: one of an
interface under the declared type that has a named setter of its own has its
attribute set, and its named setter is not given the name (CATH-199). If the
attribute may be null and is, the
assignment throws `TypeError`. Where there is nothing to assign to (the type is
not an interface the IDL defines, the interface has no attribute `x` or
declares an operation or a constant of that name in its place, or `x` is
read-only and forwards nowhere) the attribute stays read-only, and a warning
says why. So does one where `[PutForwards]` is on an attribute that is static,
reflected or not read-only.

A call of an overloaded operation reaches an overload that accepts the number
of arguments it was given: any number from those the overload requires to those
it declares, and any number more if its last argument is variadic. Arguments
past the most any overload declares are ignored. Where several overloads accept
the count, the one called is the one Web IDL's overload resolution algorithm
picks, by the value of the argument that tells them apart:

- `undefined` goes to an overload that makes the argument optional, and `null`
  or `undefined` to one whose type there is nullable or a dictionary.
- An engine object goes to an overload that takes an interface it implements:
  the one it says it is (`InterfaceName`) and those that one inherits from. An
  object that says nothing is of the interface its wrapper was made as (see
  the runtime shim). What its Go type satisfies decides nothing: every wrapper
  is made as an interface the context was told of.
- An `ArrayBuffer`, a `DataView` and a typed array each go to an overload that
  takes that type. An `ArrayBuffer` goes to one that takes `SharedArrayBuffer`
  too where no overload names `ArrayBuffer`, as Web IDL sends it, and that
  overload's conversion then refuses it: goja has no shared buffer of its own.
- A function goes to one that takes a callback function, an object that can be
  iterated to one that takes a sequence, and any other object to one that takes
  a dictionary, a record or a callback interface.
- A boolean, a number and a BigInt each go to an overload of that type.
- Any other value is converted: to a string where an overload takes one, then
  to a number, a boolean, a BigInt.

Which overload is called does not depend on the order they are declared in.
Where the algorithm finds none (a number passed where the overloads take two
different interfaces) the call throws `TypeError` and the engine is not called.
So does a count no overload accepts, and a call of an operation that is not
overloaded with fewer arguments than it requires.

What an operation or a constructor requires is every argument up to the last
that is neither `optional` nor variadic: an optional argument can be left out
only where every argument after it can, so one that a required argument
follows (`constructor(optional DOMString message = "", Init options)`) is
counted, and is left out by passing `undefined` in its place. That count is
the function's `length`, and the interface object's, as Web IDL has it: the
length of the shortest entry of the effective overload set. And `undefined`
goes to the overload that declares the argument `optional`, whether or not a
call may leave it out.

Overloads that accept one count and that Web IDL does not tell apart at any
argument (two that take a number, an interface and one that inherits from it,
`object` and a dictionary) are not valid IDL. They are generated all the same,
and a warning names them: a value both take reaches whichever the algorithm
comes to first, and of two the same step would pick, the first declared. An
`async_sequence` argument is not told from anything.

What a script passes for an argument, or assigns to an attribute, is converted
by the rule Web IDL has for the IDL type, which the Go type alone does not
say:

- An integer is `ToNumber`, then wrapped to the width of the type:
  `el.tabIndex = 4294967297` stores 1, and `NaN` and the infinities are 0. With
  `[Clamp]` it is saturated at the type's bounds instead, and with
  `[EnforceRange]` a value outside them, or one that is not finite, throws
  `TypeError`.
- `float` and `double` throw `TypeError` for `NaN` and the infinities, and for
  a number too large for the type. `unrestricted float` and
  `unrestricted double` take them.
- A string is `ToString`, so `null` is `"null"`, or `""` where the type has
  `[LegacyNullToEmptyString]`.
- A `DOMString` keeps a surrogate that is not half of a pair, which UTF-8 has
  no bytes for: the Go string has the three bytes UTF-8 would give its number
  (generalized UTF-8, WTF-8), and `Ctx.WrapString`, which every string a
  binding returns goes through, gives the script the surrogate again. Any other
  string is plain UTF-8. An engine that needs valid UTF-8 calls
  `jsbinding.USVString`, and one that compares a string of its own with a
  `DOMString` converts its own the same way (`ToDOMString`).
- A `USVString` has U+FFFD in place of each such surrogate. So has the name
  that a named getter, setter or deleter is given, whatever type it is declared:
  goja gives the key of a property that way. What `SupportedNames` returns, and
  what an engine compares with such a name, goes through `jsbinding.USVString`
  if it comes from a `DOMString`.
- A `ByteString` is `ToString` as well, and throws `TypeError` if a character
  of it is above U+00FF. The Go string holds the characters, as a
  `DOMString`'s does, and not the bytes they stand for.
- An enum is `ToString` too, and throws `TypeError` unless the string is one
  of the enumeration's values, exactly as written. What is assigned to an
  attribute whose type is an enum is the exception Web IDL makes: a string
  that is no value is ignored, with nothing thrown and the engine's setter not
  called. A nullable enum attribute is converted as an argument is, so it
  throws.
- A nullable number, string or enum is `nil` for `null` and for `undefined`.
- An interface is the engine object behind an object of that interface or of
  one that inherits from it, by the rule overloads are told apart by (above).
  Anything else throws `TypeError` and the engine is not called: an object of
  another interface, whatever its Go type could do, a plain object, a
  primitive, and `null` or `undefined` unless the type is nullable, for which
  they are `nil`. A `DOMException` is one too, the engine's or a script's
  (below).
- A `sequence<T>`, and what is assigned to a `FrozenArray<T>` or an
  `ObservableArray<T>` attribute, is what the value's iterator yields, each
  converted as a `T` is by these rules, with the extended attributes `T` has:
  `sequence<[Clamp] octet>` clamps each element, and a hole in an array is
  converted as `undefined` is. A value that is not an object, or has no
  `Symbol.iterator` method, throws `TypeError`; so an array-like that cannot
  be iterated is not a sequence, and neither is a string. An object of an
  interface with an indexed property getter can be (see below), so a
  `NodeList` is a `sequence<Node>`. The iterator is run to its end before the
  first element is converted.
- A `record<K, V>` has an entry for each own enumerable property of the value,
  the key converted as a `K` and what the property holds as a `V`. The
  properties are taken one at a time, in the object's order: is it still
  there and enumerable, its key converted, it read, what it holds converted.
  Of two keys that convert to the same string, the later is the entry. A
  value that is not an object throws `TypeError`, and so does one with an
  enumerable property whose key is a Symbol.
- A nullable sequence or record is `nil` for `null` and for `undefined`. One
  that is not nullable and is given a value is never `nil`: an empty array is
  an empty slice.
- A union is `any` in Go, and holds the Go value of the member the value is
  converted as: an `int32` for `(long or DOMString)` given a number, a
  `string` given anything else. Which member that is, is asked of the value
  in the order overloads are told apart by (above): `null` and `undefined`
  (`nil` for a nullable union or one with a nullable member, the dictionary
  for one with a dictionary member), an object of a member interface, a
  buffer of a member buffer type, a function, an object that can be iterated,
  any other object, a boolean, a number, a BigInt; and what is left is the
  string member, else the numeric one, else the boolean one, else `bigint`.
  The member is converted by its own rule, with its own extended attributes.
  A value no member is the type of throws `TypeError`, and the engine is not
  called. A typedef of a union is that union, and a union in a union is its
  members. Two things are a union's own, where overloads are told apart
  otherwise. To a union an `ArrayBuffer` is not a `SharedArrayBuffer`, where
  to overloads the two are one question. And where a union has a numeric type
  and `bigint` and no string type, what is left is made a Number or a BigInt
  first (`rt.ToNumeric`), so an object whose value is a BigInt is the
  `bigint`. An `object` member is the script's object (below), and one with
  no Go type, because nothing defines it, is what goja makes of the value. A
  buffer source member is the struct of one
  (below), whichever of the union's buffer source types the value is of. A
  dictionary
  member is converted as a dictionary is anywhere (below), and is its Go
  struct.
- A dictionary is converted member by member. `null` and `undefined` are the
  dictionary with nothing given, any other value that is no object throws
  `TypeError`, and any object will do (an array, a function, a platform
  object). Each member is read from the object once, by the name IDL gives
  it, an inherited dictionary's members first and then the dictionary's own
  in the order of their names; a member that is not there, or is
  `undefined`, is its default, or unset (a `nil` pointer) where it declares
  none, and throws `TypeError` where it is `required`. A member that is
  there is converted as an argument of its type is, with its extended
  attributes, so a member that is a dictionary, a sequence of them, an enum,
  an interface or a union follows the rules here. What a getter throws while
  a member is read is thrown on to the script, and the members after it are
  not read. Nothing else of the object is read. A default of `[]` is an
  empty slice and of `{}` an empty map, or for a member that is a
  dictionary, that dictionary with nothing given, its own members' defaults
  with it. The bindings file has a function for each dictionary that is the
  conversion to it (`optsFromJS` for `Opts`): a function of the package and
  no method of the struct, which stays an object with no method for a
  script to find. A default the generator has no expression for is reported
  and the member left unset: in the specifications as they are, `null` for a
  type that is not nullable (four members in three specifications) and a
  number for a `bigint`. A fifth such `null`, of a union the engine holds as
  `any`, is `nil` and is not reported. A default `{}` whose dictionary has
  the member's own dictionary for a default `{}` in turn, which IDL does not
  allow, is reported and the member left unset, since its conversion would
  have no end. A script's object can have no end either: a dictionary that
  can hold another of itself (`dictionary Cond { Cond not; }`) is converted
  up to a thousand members deep, and past that, as for one that holds itself
  (`c.not = c`) or whose getter gives a new object each time, the conversion
  throws `RangeError`. A dictionary the engine returned is a plain object of
  its members (below), so a script can hand it back: it arrives as it left.
- A buffer source type takes only an object of that type: `ArrayBuffer` an
  `ArrayBuffer`, `Uint8Array` a `Uint8Array` (no other typed array, and no
  array), `DataView` a `DataView`, `ArrayBufferView` any view, `BufferSource`
  any of them. Anything else throws `TypeError`. The engine is given the
  struct `Buffer`: `Kind` says which type the object is of, and `Bytes` is
  the bytes it stands for, which are the script's memory and no copy, so what
  the engine writes there the script reads from its buffer. For a view they
  are the part of its buffer the view is over (its `byteOffset` and
  `byteLength`), and the slice ends there, so what the engine appends goes
  elsewhere. The elements of an array that is not of bytes are the engine's
  to decode. What an object is, and where its bytes are, is asked of the
  object itself, by what the context took from the language when it was
  made: nothing a script has put on the object, its prototype or the globals
  is read. A nullable one is a pointer, `nil` for `null` and `undefined`,
  and an optional one that is not given is the zero `Buffer`, whose `Kind`
  is empty. A union of nothing but buffer source types is the struct and no
  union to Go, so `ArrayBufferView` and `BufferSource` are aliases of
  `Buffer`. Nothing is a `SharedArrayBuffer`, goja having none, so an
  argument of that type alone refuses every value; `[AllowShared]` is read
  and changes nothing. goja has no resizable buffer, and a buffer the engine
  detached (only Go code can) has no bytes, nor has a view of it.
- A value of type `any` is not converted. The engine is given the script's own
  value, a `goja.Value` in a Go `any` (layer 1 does not import goja), as Blink
  is given a `ScriptValue`: `null` and `undefined` are the values of goja, an
  object is that object, and what the engine keeps and returns later is `===`
  what it was given. A wrapper is not unwrapped: `ctx.Unwrap` gives the engine
  object behind it. So it is for an element of a sequence, a value of a
  record, a member of a dictionary, and what a callback returns. A default of
  `null` is `goja.Null()`. `object` is the same for an object, and throws
  `TypeError` for anything else; a nullable one is `nil` for `null` and for
  `undefined`. goja's values are not to be compared, or made the keys of a
  map, as Go's are: `SameAs` and `StrictEquals` compare them.
- An optional argument that is not given, or is given as `undefined`, is not
  converted. One that declares no default is a pointer in Go, `nil` where it is
  not given, so that the engine can tell `toggle("x")` from `toggle("x",
  false)`, as Chrome's can: `optional boolean force` is a `*bool`. The pointer
  is to what the argument would be if it were not optional, so a nullable one
  is a pointer to that: for `optional long? n`, a `**int32`, `nil` is not given
  and a pointer to `nil` is `null`. There is no pointer where the Go type has a
  value for it already: an interface, a callback, a sequence, a record or a
  union that is not nullable is `nil`, and a buffer is the zero `Buffer`, as
  above. An argument that declares a default is that default, or the zero value
  of its Go type where it declares `null`, `[]` or `{}` (the `null` of `any` is
  `goja.Null()`, and any other default of an `any` is reported and not
  applied). A union's default is a
  value of the member it is written as (`5` an `int32`, `"x"` a `string` or the
  enum member's type), and there `[]` and `{}` are an empty slice and an empty
  map (a record member), since `nil` is what `null` is. An argument whose
  default is `{}` and whose type is a dictionary, or a union with one as a
  member, is converted whether it is given or not: `undefined` is the
  dictionary with nothing given. A numeric default that is not a
  value of the argument's numeric type (`optional octet a = 256`) is reported
  and not applied.
- A variadic argument is every argument from its position on, each converted.
- A callback function (`callback Done = undefined (DOMString what)`) takes a
  value that can be called; anything else throws `TypeError`, `null` and
  `undefined` too unless the type is nullable, where they are `nil`. The
  callback's Go type is an interface with one method (`Done` has
  `Call(What string)`), and the engine is given a value of it that calls
  the function, with no `this` value, each argument converted as a result of
  its type is (an interface is the wrapper the object has anywhere else),
  and what the function returns converted as an argument of the callback's
  return type is. A result that cannot be converted, and what the function
  throws, are thrown from the engine's call by a Go panic, which is an
  exception to the script while the engine is inside a call from JavaScript
  and the engine's to recover when it calls the callback later. The panic's
  value is whatever goja throws by: a `*goja.Exception` for what the
  function threw, and for a result that cannot be converted the `TypeError`
  object or goja's own value for one. `ctx.VM().Try` runs a func and gives
  back any of them as a `*goja.Exception`. A callback whose method returns
  an `error` (`[RaisesException]`) returns both as the error and panics for
  neither. A callback declared `[LegacyTreatNonObjectAsNull]`
  (`EventHandlerNonNull`) refuses nothing where it is assigned to an
  attribute whose type is the callback, nullable (`attribute EventHandler
  onclick`): what is no object is `nil`, and an object that cannot be called
  is a callback that calls nothing (`rt.ToCallbackOrNull`). Anywhere else,
  as an argument, an element or an attribute that is not nullable, it takes
  only a function.
- The same function is the same callback. Converted twice to one callback
  type, in any position (an argument, an element of a sequence, a member of
  a dictionary, an attribute), a function gives the engine two values that
  are `==`, so the engine can keep callbacks as the keys of a map and find
  the one it was given before (`removeEventListener`). It holds as long as
  the engine holds the first value: the runtime keeps neither the callback
  nor the function alive, and one the engine dropped is made again. A
  function converted to two callback types is a value of each, and the two
  are not equal. A callback the engine gives back to a script (a result, an
  attribute such as `onclick`) is the function it was made from, so
  `el.onclick === f` after `el.onclick = f`. The engine can write a
  callback of its own, any Go type with the method; a script that is given
  one sees whatever goja makes of that value, not a function. The bindings
  file has, for each callback function, the type that is the callback of a
  script's function (`doneCallback`, which embeds `rt.Callback`), and
  `rt.ToCallback` is the conversion.
- A callback interface with one operation
  (`callback interface EventListener { undefined handleEvent(Event event); }`)
  takes any object, and what is no object throws `TypeError`; `null` and
  `undefined` are `nil` where the type is nullable (`EventListener?`).
  Nothing of the object is read when it is converted. The Go type is an
  interface with the operation as its method (`EventListener` has
  `HandleEvent(Event Event)`). Calling the method calls the object where the
  object can be called, with no `this` value, whatever property it has.
  Of any other object it reads the property a script names the operation by
  (`handleEvent`), each time the method is called, and calls that with the
  object as `this`: a method a script replaces between two calls is the one
  called, and a property that cannot be called is a `TypeError` then, not
  when the object was given. Arguments, the result, what is thrown and
  `[RaisesException]` (written on the operation) are as for a callback
  function, the `TypeError` and what reading the property throws included.
  So is identity: the same object is the same value each time, a map's key,
  and the object again when the engine gives it back to a script; one object
  as two callback interfaces, or as one and a callback function, is a value
  of each. The bindings' type is `eventListenerCallback`, and
  `rt.ToCallbackInterface` is the conversion. An operation whose Go name
  that type already has from `rt.Callback` (`Callback`, `Ctx`, `Invoke`,
  `TryInvoke`) has an underscore after it (`Invoke_`) in both files, and a
  warning says so; a script names it as IDL does. An argument whose type is
  a callback interface with more than one operation is not converted: it is
  what goja makes of the value. Three things are not as Web IDL has them.
  The engine cannot say what `this` is for an object that can be called: it
  is always undefined, where DOM calls a listener that is a function with
  the event's current target. The arguments the engine passes are converted
  before the property is read, where Web IDL reads it first: a script can
  tell only when converting an argument throws. And a value of the engine's
  own (any Go type with the method) that a script is given is what `rt.WrapAs`
  makes of the Go value, which is no callback, and given back to the engine it
  is never the engine's value again; what it is then goes by the Go value. A
  nil pointer is `null`. A value that says it is an object of an interface
  (`InterfaceName`) is wrapped as that, whatever Go kind it is, like any other
  object: given back, it is called where the interface has an operation
  `handleEvent`; where the context has no binding for the interface, nor for
  one it inherits from, wrapping it is a `TypeError`. A value that says nothing, and
  that this context has wrapped as an object of an interface before, is that
  wrapper again, where it is a value Go finds equal to itself (a pointer is; a
  slice, a map, a func, a struct that holds one and a value that holds a NaN
  are not, and the context finds no wrapper of them again).
  Of a value that is no object of an interface so: a
  slice, or a map with string keys, is the array or the plain object of a
  sequence or a record, with neither `HandleEvent` nor `handleEvent`: given
  back it is a new value, and calling that is a `TypeError`. (A map's entries
  are the object's properties, so a map with an entry `handleEvent` that is a
  func is called: the entry, not the Go method.) A Go func type with the
  method is a function to the script, which goja calls with each argument
  converted to the func's parameter type: given back it is a new value that
  calls the func where the arguments convert, and is a `TypeError` that calls
  nothing where one does not. A nil func is a function too, and calling it is
  a Go panic (CATH-204). A Go type declared from an integer other than
  `uintptr`, a float, a string or a boolean is that primitive to the script
  (`rt.WrapAs` gives it; goja alone would make an object), which is refused
  where it is converted, with a `TypeError`, and is never called. A pointer to
  what is no struct is what it points to. Anything else (a struct or a pointer
  to one, an array, a chan, a map with other keys, a `uintptr`) is goja's
  object of the Go value, with `HandleEvent` and no `handleEvent`: given back
  it is a new value, and calling that is a `TypeError`. (The names are goja's
  for a Go value's methods, as they are when the object is made: a runtime
  that has a field name mapper of the engine's then has them under the
  mapper's, and where that makes the method `handleEvent`, it is called.)

The extended attributes count wherever they are written: on the argument, on
the type, or on a typedef the type goes through (`typedef [Clamp] octet
Channel`). The same rules convert the value a setter or a maplike's `set` is
given, and a getter's key when the getter is called by its name. One thing
differs, for a type with no Go type (a promise, a name nothing defines): the
value assigned through a setter, and an argument of the members `maplike` and
`setlike` add, stays what goja makes of it (a string is a string), and as an
operation's argument such a value is unwrapped to the engine object behind it,
and is `nil` for anything else (CATH-89).

A boolean still crosses by its Go type (see the runtime shim), as an element
of a sequence, a value of a record or a member of a dictionary too.

An interface's constructors are chosen between in the same way. Layer 1
declares a function for each: `NewFoo` where there is one, and `NewFoo0`,
`NewFoo1` and so on, in the order they are declared, where there are several.
`new Foo(...)` asks the engine to build the object, giving it the arguments
converted for the constructor the call matched, as an operation's are (a
variadic argument is one slice among them): through `Env.Construct` where
the interface declares one constructor, and where it declares several through
`OverloadEnv.ConstructOverload`, which is also given that constructor's number,
if the engine's `Env` has that method. An engine whose `Env` does not is asked
through `Env.Construct` and has to tell the constructors apart by the
arguments. Where there are several constructors, a call none of them accepts
throws `TypeError` and the engine is not asked, and so does a call of an
interface's one constructor with fewer arguments than it requires.

A static member asks the engine in the same way, and not through the function
layer 1 declares for it (`FooBar`, `FooGetBaz`, `FooSetBaz`), which is a
function of the generated package and not something an engine can supply. The
engine's `Env` is asked, where it is also an `rt.StaticEnv`:
`CallStatic(iface, name, overload, args)` for an operation, with the arguments
converted as a constructor's are and the overload's place among the static
operations of that name as they are declared (0 where there is one);
`GetStatic(iface, name)` for an attribute; and `SetStatic(iface, name, value)`
for one that is not read-only, with the value converted. What it answers is
held as `any`, and has to be a value of the Go type layer 1 gives the member
(`rt.StaticResult`): nil is that type's zero value, and a value of another
type is a `TypeError` that names the member. Where the `Env` is no
`StaticEnv`, a static member is there, with its `name` and `length`, and
using it throws a `TypeError` that names it. A call with fewer arguments than
the operation requires, or that no overload accepts, throws `TypeError` and
the engine is not asked.

**Names the generators make up.** Both files are one package, and besides a Go
type for each definition they declare names made by adding to IDL names: the
binding type `FooBinding` (declared where the interface's objects have
indexed or named properties, and kept for it where they have not), the
constructor `NewFoo` (or `NewFoo0`, `NewFoo1`
for several), a static function
`FooBar`, a constant `FooKIND`, an enum's values `ColorRed` and its parser
`ParseColor`, and `Register`, `ExposedBindings` and `Entry`. A definition may
have one of those names (a dictionary `FooBinding`, beside an interface `Foo`
that has a named getter). The definition keeps its name. The made-up one has
an underscore after it (`FooBinding_`), and a warning says so. Two made-up
names that are the same are settled the same way, the first keeping the name,
in an order that does not change between runs or between the two files. Two
definitions that have one Go name between them (`Foo` and `foo`) are an error:
neither is made up, so neither gives way. The names the bindings declare are
kept for them even when layer 1 is generated alone, so that a file generated
then agrees with bindings generated later: an interface `Foo` with a static
operation `binding` has the function `FooBinding_` either way.

An interface may declare an inherited member again with another type
(`SVGElement.className` is an `SVGAnimatedString`, `Element.className` a
string). A Go interface that embeds its parent cannot declare a method of the
same name with another signature, so the child's method has the child's name
in front: `SVGElementClassNameAttr`, beside the `ClassNameAttr` it inherits.
An implementation of the child has both, and is still an implementation of the
parent. From JavaScript the property on a child object is the child's. A member
declared again with the same type adds no method.

CSS descriptor interfaces declare each property under two names, `fontFamily`
and `font-family`. Both make the Go name `FontFamily`, so the interface has one
`FontFamilyAttr` / `SetFontFamilyAttr` pair and JavaScript reaches it under
either name. Two attributes that make one Go name but differ in type, in being
read-only or in being a stringifier are an error.

`maplike` and `setlike` add `set`, `add`, `delete` and `clear` to a read-write
interface unless the interface declares an operation of that name itself
(`FontFaceSet.add` returns the set). The declared operation is then the only
one, with its own signature, wherever in the interface it is written.

`keys()`, `values()` and `entries()` of a `maplike`, a `setlike` and an
`iterable<K, V>` each return an iterator, and the object is itself iterable:
`Symbol.iterator` of the prototype is the function `entries` is (`values`, of
a `setlike`, whose `keys` is that function too). What an iterator gives is
what layer 1 gives, each converted as a result of its type is: `entries()` is
of `[key, value]` pairs, `[value, value]` for a `setlike`. Of a `maplike` and a
`setlike` that is what the layer-1 method of the name yields
(`Keys() iter.Seq[K]`, `Values() iter.Seq[V]`, `Entries() iter.Seq2[K, V]`),
but that a `setlike` has a `Keys` only where the interface declares a `values`
of its own, which leaves `keys` nothing to be the same function as. An
`iterable<K, V>` has one method for all three, `EntryAt(Index int) (K, V,
bool)`: the pair at an index, from 0, in the order the pairs are iterated in,
and `false` where there is none. An operation the IDL calls `entryAt` takes that
name, as one called `index` takes an indexed getter's: declared before the
iterable it leaves the interface no iterators, with a warning, and declared
after it is an error.

- An `iterable<K, V>`'s iterators are default iterator objects, as Web IDL
  has them. Their prototype is the interface's iterator prototype object,
  which inherits from `%Iterator.prototype%`, has `next`, and says what it is
  (`Object.prototype.toString` gives `[object URLSearchParams Iterator]`).
  Each `next` calls `EntryAt` once, with the iterator's own index, so an
  iterator follows the object as it changes, and one that was done gives more
  if the object comes to have more. As Web IDL has it, a pair is skipped where
  one before the index is taken away while a script iterates, and comes up
  again where one is put in before it. Iterating n pairs is n+1 calls, so an
  engine should reach an index without walking to it: one whose pairs are
  iterated in another order than it holds them (`Headers`, which is iterated
  sorted and combined) should keep the list it answers from, and make it again
  when the pairs change.
- A `maplike`'s are Map iterators and a `setlike`'s Set iterators, the
  language's own (`[object Map Iterator]`), over what the layer-1 method gave
  when `entries`, `keys` or `values` was called. They do not follow the object
  after, where Web IDL's do (CATH-196).
- An `iterable<V>` is of the object's indexed properties, and its `entries`,
  `keys`, `values` and `forEach` are `Array.prototype`'s, the same functions,
  which read `length` and each index from the object. Layer 1 has no methods
  of their own for them. An `iterable<V>` on an interface with no indexed
  property getter has nothing to iterate: it is given no methods, and reported. One on an interface whose getter is an ancestor's
  has the methods, and is reported too: Web IDL asks for the declaration on
  an interface that "defines" the getter.

`size` of a `maplike` or `setlike` is a number (the layer-1 `Size() int`),
read as an attribute is. `forEach` of a `maplike`, a `setlike` and an
`iterable<K, V>` is the engine's (`ForEach(fn)`).

An `iterable<K, V>`, a `maplike` or a `setlike` on an interface with an
indexed property getter, its own or inherited, is reported: an object of it
is iterated by its entries (its values, of a `setlike`) all the same, and not
by its indices, except where the interface declares a member `entries`
(`values`) itself: that member is no iterator, and the object is iterated by
its indices. Web IDL does not allow the declaration, and the report says so,
but for an `iterable<K, V>` whose getter is only inherited: the standard bars
a pair iterator from an interface that "defines" an indexed getter, and bars
a `maplike` or a `setlike` from its inherited interfaces having one. What the
bindings make of an `iterable<K, V>` on an interface with a getter of its own
is not what the standard's steps would ("define the iteration methods" asks
for the indexed getter first, and so would make `Symbol.iterator`
`Array.prototype.values` and define no `entries`, `keys`, `values` or
`forEach`): the bindings define the four the declaration asks for, and
iterate by `entries`.

An object of an interface with an indexed property getter, its own or
inherited, is otherwise iterable by its indices: its `Symbol.iterator` is
`Array.prototype.values`, as Web IDL has it, which reads `length` and then
each index from the object as it is at that moment. So `for (const e of list)`
and `[...list]` work, and the object is a sequence wherever one is taken. The method is on the prototype of
the interface the getter is first on. An object with neither an indexed getter
nor an `iterable`, `maplike` or `setlike` declaration is not iterable.

A getter, setter or deleter is keyed by what its first argument is, through
any typedefs. An `unsigned long` makes it indexed (`Index`, `SetIndex`,
`Delete` in the layer-1 interface) and a string makes it named (`Named`,
`SetNamed`, `DeleteNamed`).
An interface with a named getter also has `SupportedNames() []string`: the
binding asks the getter only for a name in that list, so `c.nope` is
`undefined`. A property key is looked up as an index, then as a property a
script gave the object, then as a member (the prototypes have those), then as
a name: a name is hidden by a property of the object's own and by whatever
the object's prototypes have now, a member of the interface, the prototype's
`constructor`, what `Object.prototype` has and what a script put on any of
them alike (Web IDL's named property visibility algorithm). On an interface
that is `[LegacyOverrideBuiltIns]`, or inherits from one that is, a name comes
before what the prototypes have. If the operation has an
identifier (`getter Element? item(unsigned long index)`), `c.item(0)` calls the
same method; if an ordinary operation has that identifier too, the two are
overloads of it. The method takes the key, and a setter's the value as well,
and only a getter's returns anything, whatever the operation is declared with.
`Object.keys` lists the indices (counted by a `length` attribute), then the
names that nothing hides, then the unforgeable members, then the properties a
script gave the object, in the order it made them, wherever on the inheritance
each getter is declared. The other members are the prototype's and are not
listed. Where there is an indexed
getter a name that reads as an array index is no name: it is not listed, not
read and not deleted as one, whether or not the object has that index.
The same `length` says which indices the object has: one at or beyond it reads
as `undefined`, is not `in` the object, is no property of it
(`Object.getOwnPropertyDescriptor` gives `undefined`), deletes as what is not
there does, and the getter is not called for it. It is never looked up as a
name either.
Assigning to an index reaches an indexed setter, the interface's own or an
inherited one, whatever the index is, before any named setter. Where there is
no indexed setter a named setter is given the index as the string it is, which
is what Web IDL's `[[Set]]` says, though where there is an indexed getter, to
read, test or delete an index is never a name. With neither setter the
assignment to an index fails, where there is an indexed getter: it does
nothing, and throws `TypeError` in strict mode. Assigning to any other key,
where there is no named setter, is an ordinary assignment: a setter the
prototypes have under the key is called, an attribute's as a script's own,
and that holds where the interface is `[LegacyOverrideBuiltIns]` and the key
is a name the object has, which is then what is read (`form.action = url`
sets the attribute of a form with a control named `action`); a name the
object has cannot be written otherwise; and anything else becomes a property
of the object's own, which hides a name the object comes to have later and is
deleted as an ordinary property is. `Object.defineProperty` with a value
makes or refuses the property of the object's own as the assignment does, and
calls no setter of the prototypes: under an attribute's name it makes a
property of the object's own, which hides the attribute (but under a name
the object has, on an interface that is `[LegacyOverrideBuiltIns]`, it is
taken for the assignment and calls the setter, CATH-193). With no value
(`Object.defineProperty(o, k, {})`, or a descriptor of flags alone) it calls
no setter of any kind: it is refused where a setter would have taken the key,
a property the object has keeps its value, and one it is given is `undefined`.
An
array index is a whole number up to 4294967294 written the canonical way;
`"4294967295"`, like `"01"`, is a name. The `length` that counts is a numeric
attribute with a layer-1 getter, the interface's own or an inherited one, so
not a static or a reflected one: an interface whose indexed getter has none is
reported: its getter is asked for every index, and none of them can be
deleted. An indexed deleter, which Web IDL has none of, is told to delete
whatever index it is given, the interface's own or an inherited one alike;
where the interface has no indexed getter a name the object has that reads as
an index is the named deleter's first, and a property a script gave the
object under an index is deleted as any property of the object's own is.

`delete` of a key the object has nothing under answers true, as it does for any
JavaScript object: what is not there is deleted already. A member of the
interface that is not unforgeable is such a key, the prototype's and not the
object's. It is refused, and throws `TypeError` in strict mode, only for what
the object has and no deleter takes: an index within the count, a supported
name where there is no named deleter, or an unforgeable member. A named deleter
is asked only about a name the object has that nothing hides, and is the one
the interface has, its own or an inherited one: a child's deleter over its
parent's getter is called. `delete` is true once it is: the method returns
nothing, whatever the operation is declared with (CATH-194).

What a dynamic object cannot say stays wrong (CATH-193): every property is
reported as one a script can write, list and define again, so an index with no
indexed setter and a name with no named setter look writable, and
`[LegacyUnenumerableNamedProperties]` is ignored; the object has no property
under a symbol; `Object.getOwnPropertyDescriptor` of an unforgeable attribute
calls its getter, and throws what that throws; and `Object.defineProperty` with
a getter, or with a flag that is false, throws `TypeError`. And an object a
script makes with one as its prototype (`Object.create(list)`) is given a
property of its own where it is assigned an index the list has (which Web IDL
refuses, nothing writing the index), or the name of an unforgeable member
(which Web IDL hands to the attribute's setter, which refuses the object, and
refuses for an operation), or, where the interface is
`[LegacyOverrideBuiltIns]`, an attribute's name that is also a name the object
has (which Web IDL hands to the attribute's setter, which refuses the object).
A `Proxy` around an object of such an interface, assigned the same name, sets
the attribute, or gives the name to the named setter where there is one, where
Web IDL throws `TypeError`. `Object.defineProperty` with a value at an index,
where there is an indexed getter, no indexed setter and a named setter, gives
the index to the named setter, where Web IDL refuses it; and with `writable`
and no value it calls no setter, where Web IDL calls the one that takes the key
with `undefined`. And a key reaches the object from goja, with U+FFFD in place
of a surrogate that is not half of a pair: names that differ only in one are one
name.

An object with a named setter gives it every name it is assigned but that of an
unforgeable member, an attribute's among them: `storage.length = 5` stores an
item named `length`, as Web IDL's `[[Set]]` has it. goja asks the prototype
about a name before the object, so it is the attribute's accessor that hands
the name to the setter: the setter of an attribute asks whether the object it
is called on has a named setter, its own interface's or an inherited one
(`rt.NamedSetter`), and gives that the name where it has, setting the attribute
only where it has not. So an attribute an object inherits from an ancestor that
has no named setter itself reaches the object's setter too, and still sets the
attribute of an object that has none. On an interface with a named setter, its
own or an inherited one, every attribute has a setter that does so, a read-only
one included (`Object.getOwnPropertyDescriptor(Storage.prototype,
"length").set` is a function, where Web IDL has `undefined`). A read-only
attribute of an ancestor that has no named setter itself has no setter to hand
the name on with, so assigning to it does nothing (and throws `TypeError` in
strict mode), where Web IDL gives the name to the setter (CATH-193). Nor is a
constant's name given to the setter: the prototype has a property of that name
that nothing writes, and goja asks no further, so the assignment does nothing
(and throws `TypeError` in strict mode). The webref corpus has no interface
with a named setter and either of those (CATH-193). The same holds of anything
else a prototype has under a name that is an accessor or cannot be written, and
these the corpus's `Storage` and `DOMStringMap` do have: `storage.__proto__ =
null` changes the object's prototype and stores nothing, a setter a script
gives `Storage.prototype` takes the assignment, and a name `Object.prototype`
has that cannot be written swallows it, where Web IDL gives the named setter
each of those names (CATH-193). And since it is the accessor that gives the
name, it gives it however it was reached: an attribute's setter function called
on such an object directly (`Object.getOwnPropertyDescriptor(proto,
"label").set.call(o, v)`), or through an assignment to another object that the
object is only the receiver of (`Reflect.set(other, "label", v, o)`), gives the
named setter the name, where Web IDL has each set the attribute (CATH-193).

```go
ir, _ := webidl.Merge(defs)
opts := codegen.Options{OutputDir: "gen", PackageName: "dom"}
if err := codegen.Generate(ir, opts); err != nil { ... }
if err := codegen.GenerateBindings(ir, opts); err != nil { ... }
```

`Options.ExposureGlobal` picks the global to generate for (default `Window`).
`Options.RuntimeImportPath` points the generated code at a runtime shim other
than the one in this repository.

## Runtime shim

Generated bindings import `github.com/iansmith/catherine/jsbinding` as `rt`.
It owns everything that touches goja directly: the per-runtime context, the
identity cache that keeps one JavaScript object per engine object, argument
coercion, overload argument classification, the `[Reflect]` bridge to content
attributes, and the JavaScript error helpers.

An engine type whose objects are to be collected embeds `rt.WrapperCache`:

```go
type Element struct {
	rt.WrapperCache
	// ...
}
```

The object then keeps its own wrapper, as a DOM object does in Gecko and
Blink. While the engine or a script holds either of the two, both live, with
what a script put on the wrapper and with the object's `[SameObject]` results;
when nothing does, they are collected together. The type's objects must be
pointers, and it must have the `WrapperCache` itself or in a struct it embeds:
one behind an embedded pointer is the other object's. An object of a type that
has none works the same, but its context keeps it, and its wrapper, for as long
as the context lives, so a page that makes and drops such objects grows without
bound.

- An engine object that outlives a context it was wrapped in keeps that
  context too, and one object is not to be given to two runtimes that run at
  the same time.
- A copy of the struct (`c := *n`) is another object. Until it is wrapped it
  keeps the original alive, so set `c.WrapperCache = rt.WrapperCache{}` in it.
  Assigning to a whole struct (`*n = ...`) loses the wrapper it had.
- Where a script is given the Go value itself and not a wrapper (a result of
  type `any` that names no interface), `WrapperCache` is one of the properties
  it sees, as any exported field is.

A number, a string, an enum, an interface, a sequence, a record, a union or a
dictionary a script passes is converted by Web IDL's rule for its type
(`rt.ToInteger`, `rt.ToFloat`, `rt.ToDOMString`, `rt.ToEnum`,
`rt.ToInterface`, `rt.Sequence`, `rt.Record` and the rest; a union's is
generated from its members', and a dictionary's members are read by a
function generated for it: see layer 2 above). One of type `any` or `object`
is the script's own value (`rt.ToAny`, `rt.ToObject`). Every other value,
and every result, crosses by its Go type. A string, boolean or number
converts directly, and so does a type declared from one (a generated enum is
a string).
A nullable one (`*T`) is the value or `null` in JavaScript, and a pointer or
`nil` in Go. A sequence (`[]T`) is a new JavaScript array on the way out.
Where one crosses by its Go type on the way in (`rt.Coerce` of a slice type,
which no generated binding asks for any more), it is any array or iterable, converted element by element, and `null`,
`undefined` and a hole in an array all arrive as the element's zero value. An
interface object is the one wrapper the identity cache holds for it, so a
sequence of objects carries the same wrappers `===` as everywhere else.

A record (`map[string]V`) the engine returns is a new plain JavaScript object
with a property for each entry, each value converted as a result of type `V`
is: an interface object is its wrapper, a sequence an array, a record inside
it another object. A Go map has no order, so the properties are made in the
order of the keys' bytes; a script sees them in that order, after any whose
keys are array indices, which JavaScript lists first.

A dictionary the engine returns is a new plain JavaScript object too, with an
own data property for each member that is set, named as IDL names the member
(`name`, not the Go field's `Name`). A member that is not set, a `nil` pointer
field, has no property; a required member always has one. The members of the
dictionary it inherits from come first, and each dictionary's own in the order
of their names. Each value is converted as a result of the member's type is,
so an interface member is the wrapper the object has anywhere else and a
dictionary inside it is another plain object. It is the same for a nullable
dictionary (a pointer, `null` where it is `nil`), one in a sequence or a
record, and one held as `any`. The runtime reads the struct itself: a struct
is a dictionary's when it has no exported methods and every field of it is
exported and either has a `json` tag naming the member or is the embedded
struct of another dictionary, which is what layer 1 generates. Any other
struct is left to goja as before, and that includes a generated dictionary's
struct an engine has given a method to. So a struct an engine wrote by hand
with no methods and every field tagged, or with no fields at all, is taken
for a dictionary wherever it reaches JavaScript as nothing in particular.

A dictionary's members are read by the same names on the way in, so one the
engine returned and a script hands back (`doc.take(doc.give())`) arrives as
it left.

A buffer source the engine returns is an object of the type the operation or
attribute declares, over the bytes of the `Buffer` returned, which are the
engine's memory and no copy: an `ArrayBuffer` for `ArrayBuffer`, a
`Uint8Array` for `Uint8Array`, whatever `Kind` the value has. Bytes that are
not a whole number of the type's elements throw `RangeError`. Where the
declared type is more than one type (`ArrayBufferView`, `BufferSource`), and
where nothing declares the type to the runtime (an element of a sequence, a
value of a record, of a maplike, of a setlike or of an iterable as `values()`,
`entries()` and `forEach` give it, what a `Promise` resolves with, a member of
a dictionary or of a union, an `any`), the object is of the type `Kind` says,
and an `ArrayBuffer` where it says none; so an engine that returns a
`sequence<Uint8Array>` sets each `Kind`. `Kind` is not checked against a
declared type of more than one type: an `ArrayBufferView` whose `Kind` is
empty is an `ArrayBuffer`, which is no view. A buffer a script gave and the
engine gives back (`getRandomValues`) is a new object of the same type over
the same memory, not the script's object. The runtime knows the struct by its
shape, having no name for a type of the generated package: `Bytes`, a
`[]byte`, then `Kind`, a string type, no other field, no tag on either and no
exported method. A struct an engine wrote by hand with that shape is taken for
one. A dictionary with members `bytes` and `kind` is not: its fields have
tags.

A value reached again from inside itself has no end and no JavaScript value,
and throws `TypeError` where it comes round again: a dictionary through the
pointer an optional member is or through a sequence it holds, and a sequence
or a record held as `any` that holds itself. A part of a sequence held inside
the sequence (`s[:1]` in `s[1]`) is not the sequence, and is converted.

A sequence and a record have the same Go type whether or not the IDL type is
nullable (`sequence<T>?` is `[]T`, `record<K, V>?` is `map[string]V`), and Go's
`nil` is the only null either has. So what `nil` means is the IDL type's to
say, and the binding says it in the call it makes:

- Where the result's type is nullable (`FrozenArray<Element>?
  ariaControlsElements`), a `nil` slice or map is `null`, and an empty one that
  is not `nil` is `[]` or `{}`. The call is `rt.WrapNullable`. An engine that
  returned `nil` for "no elements" from such a member now returns `null`: it
  has to return `[]T{}` for an empty array.
- Where it is not, `nil` is the empty array or the object with no properties
  (`rt.WrapAs`), since the type has no null.

That holds for an attribute, an operation (each overload by its own result)
and a getter. Inside another value there is nothing to say it, and `nil` is
empty: an element of a sequence, a value of a record, what a union or `any`
holds, and what a maplike, a setlike or an iterable holds, through `get`,
`forEach` and `values()` alike.

An engine object the context has not seen is wrapped the first time it reaches
JavaScript, by `rt.WrapAs`, as one of three things:

1. **The interface it says it is.** An object that has an
   `InterfaceName() string` method (`rt.ScriptWrappable`) names its most
   derived IDL interface: `"HTMLImageElement"` for an `<img>`, though
   `firstChild` is declared a `Node`. An engine with one Go type for every
   node answers from the node. The runtime finds the binding in
   `ExposedBindings`, which `Register` hands to the context. Where that
   interface has no binding here (it is not exposed to this global), the
   nearest interface it inherits from that has one is used; if there is none,
   or the list has no such interface, the read throws a `TypeError` naming it.
2. **The type it is declared as**, where the object says nothing (it has no
   such method, or answers `""`): what the attribute or operation returns, or
   the element type of a sequence, if that is an interface with a binding.
3. **The Go value itself**, as goja shows one, where neither says: a result
   declared `any`, `object` or a union, say, or as an interface with no
   binding here. A struct that is a dictionary's, above, is the exception: it
   is a plain object of its members.

An object that says nothing is whichever interface JavaScript first sees it as,
from then on: returned first as a `Node`, it does not gain what an `Element`
has when a later attribute returns it as one, and returned first through an
`any` it is a raw Go value, which is not remembered. An engine whose objects are
of more than one interface has each say which. An object that says it is an
interface whose Go interface it does not implement is a `TypeError`. Because
the method is the runtime's, an IDL operation named `interfaceName` is
`InterfaceName_` in Go, with a warning.

`ExposedBindings` has an entry for each interface with a binding (`Name`,
`Parent`, `Globals`, its Go `Type`, `Define`, the function that defines it,
and `Indexed` where it has an indexed property getter, which makes its
prototype iterable), and one with no `Define` for each interface that has no
binding but inherits from one that has. The entry of `DOMException` has `New`
in place of `Define`: the runtime makes that object (below), and an
interface whose `Parent` leads to it inherits from the runtime's
`DOMException`. A callback
interface that declares constants has an entry too, with `Callback` set, no
`Type`, and a `Define` that gives its object the constants: it has no
prototype, and no object is wrapped as one.

An entry with `Define` is
made, when the context is told of the list, an interface object (a function,
the global of the interface's name) and an interface prototype object, each
inheriting from its parent's whatever order the list has them in. `Define`
gives the interface its members: `rt.Attribute` (an accessor on the
prototype), `rt.Operation` (one function on the prototype),
`rt.UnforgeableAttribute` and `rt.UnforgeableOperation` (the same, on each
object and not on the prototype), `Constant` (a property of the interface object
and of the prototype), `StaticAttribute` and `StaticOperation` (the interface
object's), `Constructor` and `rt.Instances`. The prototype is given its `Symbol.toStringTag` before
`Define` is called. An object of the interface is then an ordinary object
with that prototype and nothing of its own but the unforgeable members, so
`el instanceof Element` holds and
`el.getAttribute === Element.prototype.getAttribute`. Each accessor and
operation is given the engine object of its `this` value, and throws
`TypeError` for a `this` that is no object of the interface or of one that
inherits from it, whatever its prototype is. A constructor's object has the
prototype of `new.target`, so a script's class can extend the interface
(unless the engine made an object that has a wrapper already: the result is
that wrapper as it is), and the interface object throws `TypeError` when
called without `new` or where there is no constructor. With `rt.Instances`
an object of the interface, and of each that inherits from it, is a dynamic
object over its interface's prototype: it answers for its indices and names
and the prototype for everything else. What answers is given the object's
`rt.OwnProperties`: where a script's own properties are kept (`Get`, `Set`,
`Has`, `Delete`, `Keys`), which a dynamic object has nowhere for, and what
says whether an object it inherits from has a property (`Inherited`), which
hides a name, and calls a setter one of them has (`SetInherited`). With
`rt.NamedSetter` the interface has a named property setter, which the setter
of an attribute gives the attribute's name where it is called on an object of
the interface or of one that inherits it. The interface object is a class of a
script's kind, so `Function.prototype.toString` shows a line of source for
it, not `[native code]`. Such a list is exposed before any script runs: where
a script declared a `var` or a function of an interface's name, `Expose`
panics; where it declared a `let`, a `const` or a class, the interface is a
property of the global object and the name alone is the script's own still.

A context is made (`Register`, `rt.NewCtx`) before any script runs in the
runtime. It notes the built-ins the bindings work with as they are then, so
what a script does to them afterwards changes nothing. One made later is not
supported: it takes what a script put in a built-in's place for the built-in,
and where a script took away one that it cannot do without, `NewCtx` panics
with an error that says which.

The engine supplies two things: an `Env` (the root object behind the global,
and a constructor hook, with an optional second one that is told which of
several constructors was called, and optionally `StaticEnv`, which answers
for the interfaces' static members), and objects that satisfy the layer-1
interfaces and, as above, may say which interface each is. An object with
reflected attributes also satisfies `AttrStore`
(`GetAttribute` / `SetAttribute` / `RemoveAttribute` / `HasAttribute`).

Engine code raises a JavaScript exception from inside any layer-1 method by
calling `rt.ThrowDOM(vm, name, message)`, `rt.ThrowType(vm, message)` or
`rt.ThrowRange(vm, message)`. Each panics with the JavaScript value, which a
script catches as an exception, so no generated signature says that a method
may throw; a panic with any other value is not an exception and comes out of
the runtime as the Go panic it is. `rt.NewDOMException` makes the object
without raising it, for a promise the engine rejects.

An exception the engine returns is that kind of object too. The layer-1
interface `DOMException` is still generated, and an engine object that
satisfies it can be the result of an attribute or an operation whose IDL type
is `DOMException` (`IDBRequest.error`), an element of a sequence of them, a
value of a record of them, or the result of one typed `any` if the object
says it is a `DOMException`. The
entry of `DOMException` in `ExposedBindings` makes the runtime's exception
from the name and the message the object gives when it is first handed over:
they are not read again, so an engine that changes the object afterwards does
not change what a script sees. A script has an object that is
`instanceof DOMException` and `instanceof Error`, the same one each time for
the same engine object, and an operation it is passed back to is given the
engine's object. Its `code` is the one Web IDL gives the name: the engine's is
not asked for.

An interface that inherits from `DOMException`, at any remove
(`RTCError`, `QuotaExceededError`), is a `DOMException` too. Its prototype
inherits from the runtime's `DOMException.prototype` and its interface object
from the runtime's `DOMException`, so `name`, `message`, `code` and the
constants are `DOMException`'s own and are not defined on it again: its
prototype has the members the interface declares. An object of it, one the
engine returns or one a script constructs (`new RTCError(init, message)`, or
a class of a script's that extends it), is the exception the entry of
`DOMException` makes of the engine object, with the name and the message
that object gives then, given the prototype of its own interface: it is
`instanceof` its interface, each one it inherits from, `DOMException` and
`Error`, `Object.prototype.toString` says its interface's name, and the
engine is given its own object where a script passes it back, as a
`DOMException` or as its interface. The members of its interface know only an
object of that interface: something `Reflect.construct(DOMException, [],
RTCError)` made is a `DOMException` with `RTCError`'s prototype and no
`RTCError`. The engine raises one by panicking with its wrapper
(`panic(rt.WrapAs[RTCError](ctx, e))`), and a script catches that object;
one a callback throws is the object thrown, and where the callback's method
returns an error, the error's value is that object and `ctx.Unwrap` gives the
engine's own. What the IDL declaration of `DOMException` has that the
runtime's has not (another attribute or constant, an operation, a static
member, a constant of another value, a setter, indexed or named properties)
is no one's, an interface's under it included: nothing generated defines that
interface, and the generator reports each. The type of `name`, `message` and
`code` is not compared, and what the declaration inherits, which is no one's
either, is not reported. An interface under
`DOMException` whose objects have indexed or named properties is reported:
such an object is a dynamic object, which answers for those and is no
exception (its `name` throws `TypeError`); the webref corpus has none. An
object of an interface under `DOMException` is to be of `DOMException`'s Go
type too, as a generated one is: one in a list written by hand that is not is
a `TypeError` where it is wrapped or constructed, where the entry of
`DOMException` says that type (`Type`), as one with `New` is to.

In the other direction, a `DOMException` the engine returned is the engine's
own object again where a script passes it back. One that was not made from an
engine object (a script's `new DOMException("m", "AbortError")`, or one raised
with `rt.ThrowDOM` or made with `rt.NewDOMException`) is a platform object all
the same, and the engine is given an object for it: a value of the layer-1
interface `DOMException` whose name, message and code are the exception's, of
a type the generated package declares (`scriptDOMException`) and the entry of
`DOMException` in `ExposedBindings` makes (`Adopt`). It is the one object for
that exception each time, and returned to a script it is the exception the
script passed. That holds wherever a value's engine object is asked for: an
argument of the type or of a union that has it, an element of a sequence, the
value of an `any` the engine gives `ctx.Unwrap`. Something that only looks like one (a plain object with a
`name`, an object made with `Object.create(DOMException.prototype)`, an
`Error`) is no `DOMException`, and throws `TypeError` where one is required.

The generated object answers for `name`, `message` and `code` and nothing
else. A declaration of `DOMException` whose Go interface has any other method
(another member, one of the three as something other than a read-only string
or number, an inherited interface's) gets no such object, with a warning that
names the method: a script's exception is then refused with `TypeError`, and
the engine's own are converted as before.

The interface object
`DOMException` is the runtime's own, set when the context is made:
nothing generated defines an IDL declaration of that interface, and
the generator says so in a warning. A runtime shim used in place of this one
(`-rt`) has to provide it too, with everything else generated code calls: the
comment at the top of `codegen/binding.go` lists it.

## CLI

```
go run ./cmd/webidl path/to/spec.idl          # JSON AST to stdout
go run ./cmd/webidl -tree path/to/spec.idl    # human-readable summary
cat spec.idl | go run ./cmd/webidl            # read from stdin

go run ./cmd/webidl codegen -pkg dom -o gen a.idl b.idl             # generated.go
go run ./cmd/webidl codegen -pkg dom -o gen -bindings a.idl b.idl   # plus bindings.go
```

| `codegen` flag | Meaning |
|---|---|
| `-pkg name` | Go package name for the generated files (required) |
| `-o dir` | Output directory, which must exist (default `.`) |
| `-bindings` | Also emit the goja bindings |
| `-exposed global` | Exposure global for the bindings (default `Window`) |
| `-rt import/path` | Runtime shim import path (default: this repository's `jsbinding`) |
| `-strict` | Fail if the files do not merge cleanly |

All files named on the command line are merged into one IR before generating.
Merge problems are printed as warnings and generation goes on from what did
resolve; with `-strict` they are errors and nothing is written.

## Testing

The parser tests read the webidl2.js and webref corpora, and the idlharness
test three files of web-platform-tests. The setup script clones them into the
repository root:

```
./script/setup
go test ./...
```

The clones are gitignored. The script also drops a stub `go.mod` into each
one, so the Go tool treats them as separate modules and `./...` covers only
this project. It checks webref out at the revision in `script/webref.rev`.

### Corpus ratchet

`TestCorpusRatchet` in `codegen/` runs the whole pipeline over every webref
spec: parse, merge, both generators, then a Go compile of what they produced.
It counts what goes wrong at each stage, by category, and compares the counts
with `codegen/testdata/corpus_baseline.txt`. A count above the baseline is a
regression. A count below it also fails, until the baseline is lowered:

```
go test ./codegen/ -run TestCorpusRatchet -update-corpus-baseline
```

That rewrites the baseline with whatever was measured. If any count went up,
the run writes the file and then fails, listing each one, so a raised count
cannot go in unseen; the next run passes. Add `-v` to see the counts that
went down too.

The baseline file is the list of what still stands between the generators and
the real specs. `-short` leaves out the compile stage.

### idlharness

`TestIdlharness` in `codegen/` runs web-platform-tests' `idlharness.js`, the
reference check of what Web IDL requires of a binding's shape, against the
bindings generated from webref's `dom.idl`. It generates layer 1 and the
bindings into a temporary module, with a stub engine whose every method
returns a zero value, and runs `testharness.js` and `idlharness.js` under goja
there, with `html.idl` as the IDL that `dom.idl` depends on. The objects whose
instances it checks are those a constructor makes (there is no `document`).

What it reports is compared, subtest by subtest, with
`codegen/testdata/idlharness_baseline.txt`, which also counts, per interface,
the subtests that pass and those that do not. A subtest that passed and no
longer does is a regression. One that now passes, is new, or is gone fails too,
until the baseline is written again:

```
go test ./codegen/ -run 'TestIdlharness$' -update-idlharness-baseline
```

As with the corpus ratchet, a rewrite that records a regression writes the
file and then fails, listing it. Add `-v` to see each failing subtest's
message.

`script/setup` checks out the three files of web-platform-tests it reads, and
no others, at the revision in `script/wpt.rev`. The test skips when that
checkout or webref is not there.

## Design notes

- The Web IDL grammar (§13 of the spec) is LL(1) by design, so the parser
  needs no backtracking and no parser generator.
- File layout in `webidl/` loosely mirrors `webidl2.js/lib/productions/`: one
  Go file per major concern (tokenizer, parser core, productions, AST, JSON
  shape).
- Parse errors propagate via `panic` / `recover` at the top of `Parse()`, as
  in `text/template` and `go/parser`.
- The generator layering follows Blink's V8 bindings: generated glue over a
  small hand-written runtime, with behavior left to the engine.
