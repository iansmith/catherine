package jsbinding

import "github.com/dop251/goja"

// Engine code raises a JavaScript exception from inside any layer-1 method by
// calling ThrowDOM, ThrowType or ThrowRange. Each panics with the JavaScript
// value, which goja turns into an exception a script can catch, so no
// generated signature has to say that a method may throw. A panic with any
// other value is not an exception: it comes out of the runtime as the Go
// panic it is.

// domExceptionSource makes the interface object DOMException. It is the object
// Web IDL describes: its prototype inherits from Error.prototype, and name,
// message and code are accessors of the prototype that read what the
// constructor kept, so an exception has none of them as a property of its own.
//
// The built-ins it is made with are taken once, here, before any script runs
// (NewCtx). Making or reading an exception afterwards looks none of them up
// again: not a global, not a method of a prototype, not the constructor's own
// prototype. So nothing a script replaces is called when engine code raises
// an exception, and what is raised is this constructor's object.
const domExceptionSource = `(function () {
	"use strict";
	const construct = Reflect.construct, apply = Reflect.apply;
	const BaseError = Error, IllegalInvocation = TypeError;
	const getKept = WeakMap.prototype.get, setKept = WeakMap.prototype.set;
	// The legacy code of each name that has one, from the table "DOMException
	// names" in the Web IDL spec. A name that is not here has the code 0. No
	// prototype: a name is looked up among these and nowhere else.
	const names = {
		__proto__: null,
		IndexSizeError: 1,
		HierarchyRequestError: 3,
		WrongDocumentError: 4,
		InvalidCharacterError: 5,
		NoModificationAllowedError: 7,
		NotFoundError: 8,
		NotSupportedError: 9,
		InUseAttributeError: 10,
		InvalidStateError: 11,
		SyntaxError: 12,
		InvalidModificationError: 13,
		NamespaceError: 14,
		InvalidAccessError: 15,
		TypeMismatchError: 17,
		SecurityError: 18,
		NetworkError: 19,
		AbortError: 20,
		URLMismatchError: 21,
		QuotaExceededError: 22,
		TimeoutError: 23,
		InvalidNodeTypeError: 24,
		DataCloneError: 25,
	};
	// The constants of the interface. Three of them are the code of no name.
	const constants = {
		INDEX_SIZE_ERR: 1,
		DOMSTRING_SIZE_ERR: 2,
		HIERARCHY_REQUEST_ERR: 3,
		WRONG_DOCUMENT_ERR: 4,
		INVALID_CHARACTER_ERR: 5,
		NO_DATA_ALLOWED_ERR: 6,
		NO_MODIFICATION_ALLOWED_ERR: 7,
		NOT_FOUND_ERR: 8,
		NOT_SUPPORTED_ERR: 9,
		INUSE_ATTRIBUTE_ERR: 10,
		INVALID_STATE_ERR: 11,
		SYNTAX_ERR: 12,
		INVALID_MODIFICATION_ERR: 13,
		NAMESPACE_ERR: 14,
		INVALID_ACCESS_ERR: 15,
		VALIDATION_ERR: 16,
		TYPE_MISMATCH_ERR: 17,
		SECURITY_ERR: 18,
		NETWORK_ERR: 19,
		ABORT_ERR: 20,
		URL_MISMATCH_ERR: 21,
		QUOTA_EXCEEDED_ERR: 22,
		TIMEOUT_ERR: 23,
		INVALID_NODE_TYPE_ERR: 24,
		DATA_CLONE_ERR: 25,
	};
	const kept = new WeakMap();
	function of(e) {
		const k = apply(getKept, kept, [e]);
		if (k === undefined) {
			throw new IllegalInvocation("Illegal invocation");
		}
		return k;
	}
	class DOMException extends Error {
		constructor(message = "", name = "Error") {
			// A template converts as a DOMString argument is converted: a
			// Symbol is a TypeError. No prototype on what is kept, so that
			// reading it finds what was put there and nothing else.
			const k = { __proto__: null, message: ` + "`${message}`" + `, name: ` + "`${name}`" + ` };
			// Not super(): that calls whatever the constructor's prototype is
			// by now.
			const e = construct(BaseError, [], new.target);
			apply(setKept, kept, [e, k]);
			return e;
		}
		get name() { return of(this).name; }
		get message() { return of(this).message; }
		get code() { return names[of(this).name] || 0; }
	}
	// Loops by index, so that a Ctx made after a script replaced the array
	// iterator is still made. That is as far as it goes: a script that ran
	// before this did can have replaced any of the built-ins above.
	const proto = DOMException.prototype;
	const accessors = ["name", "message", "code"];
	for (let i = 0; i < accessors.length; i++) {
		const d = Object.getOwnPropertyDescriptor(proto, accessors[i]);
		d.enumerable = true;
		Object.defineProperty(proto, accessors[i], d);
	}
	const keys = Object.keys(constants);
	for (let i = 0; i < keys.length; i++) {
		const d = { value: constants[keys[i]], enumerable: true, writable: false, configurable: false };
		Object.defineProperty(DOMException, keys[i], d);
		Object.defineProperty(proto, keys[i], d);
	}
	Object.defineProperty(proto, Symbol.toStringTag, { value: "DOMException", configurable: true });
	return DOMException;
})()`

var domExceptionProgram = goja.MustCompile("domexception.js", domExceptionSource, true)

// DOMExceptionName is the name of the interface object the runtime provides.
const DOMExceptionName = "DOMException"

// intrinsicsKey is where a runtime's global object keeps the constructors the
// raise functions use, so that a script that assigns to DOMException or
// RangeError does not change what engine code raises.
var intrinsicsKey = goja.NewSymbol("catherine.intrinsics")

// intrinsics returns the constructors of vm that the raise functions use,
// making them the first time: NewCtx asks before any script runs. Making them
// sets the global DOMException.
func intrinsics(vm *goja.Runtime) *goja.Object {
	global := vm.GlobalObject()
	if kept, ok := global.GetSymbol(intrinsicsKey).(*goja.Object); ok {
		return kept
	}
	domException, err := vm.RunProgram(domExceptionProgram)
	must(err)

	// Nothing here can be assigned to: a script can find the symbol among
	// the global's own.
	kept := vm.NewObject()
	must(kept.DefineDataProperty(DOMExceptionName, domException, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE))
	must(kept.DefineDataProperty("RangeError", global.Get("RangeError"), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE))
	must(global.DefineDataPropertySymbol(intrinsicsKey, kept, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE))
	// Writable and configurable but not enumerable, as an interface object is.
	must(global.DefineDataProperty(DOMExceptionName, domException, goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE))
	return kept
}

// must panics on an error from the runtime. Making an exception gives none,
// whatever a script has done since the context was made. Setup gives one only
// where a script ran first and left the runtime without what the constructor
// is made with: NewCtx then panics with that script's exception.
func must(err error) {
	if err != nil {
		panic(err)
	}
}

// construct makes an object with the kept constructor name.
func construct(vm *goja.Runtime, name string, args ...goja.Value) *goja.Object {
	obj, err := vm.New(intrinsics(vm).Get(name), args...)
	must(err)
	return obj
}

// NewDOMException returns a new DOMException with the name and message given,
// for engine code that has to hand one over without raising it (a promise it
// rejects). Its legacy code is the one Web IDL gives the name, or 0.
func NewDOMException(vm *goja.Runtime, name, message string) *goja.Object {
	return construct(vm, DOMExceptionName, vm.ToValue(message), vm.ToValue(name))
}

// ThrowDOM panics with a new DOMException: see NewDOMException. Called from
// inside a goja call, as engine code reached from a script is, it is an
// exception the script can catch.
func ThrowDOM(vm *goja.Runtime, name, message string) {
	panic(NewDOMException(vm, name, message))
}

// ThrowRange panics with a JS RangeError, as ThrowType does with a TypeError.
func ThrowRange(vm *goja.Runtime, msg string) {
	panic(construct(vm, "RangeError", vm.ToValue(msg)))
}
