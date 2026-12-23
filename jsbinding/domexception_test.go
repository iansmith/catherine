package jsbinding_test

// CATH-100: engine code raises a DOMException, a TypeError or a RangeError by
// panicking with the JavaScript value, which goja turns into an exception a
// script can catch. No generated signature says a method may throw.

import (
	"errors"
	"testing"

	"github.com/dop251/goja"
	"github.com/iansmith/catherine/jsbinding"
)

// legacyCodes is the names that have a legacy code, from the table "DOMException
// names" in the Web IDL spec (spec/index.bs).
var legacyCodes = map[string]int{
	"IndexSizeError": 1, "HierarchyRequestError": 3, "WrongDocumentError": 4,
	"InvalidCharacterError": 5, "NoModificationAllowedError": 7, "NotFoundError": 8,
	"NotSupportedError": 9, "InUseAttributeError": 10, "InvalidStateError": 11,
	"SyntaxError": 12, "InvalidModificationError": 13, "NamespaceError": 14,
	"InvalidAccessError": 15, "TypeMismatchError": 17, "SecurityError": 18,
	"NetworkError": 19, "AbortError": 20, "URLMismatchError": 21,
	"QuotaExceededError": 22, "TimeoutError": 23, "InvalidNodeTypeError": 24,
	"DataCloneError": 25,
}

// noLegacyCode is the names in the same table that have none.
var noLegacyCode = []string{
	"EncodingError", "NotReadableError", "UnknownError", "ConstraintError", "DataError",
	"TransactionInactiveError", "ReadOnlyError", "VersionError", "OperationError",
	"NotAllowedError", "OptOutError",
}

// legacyConstants is the constants of the DOMException interface (webidl.idl).
var legacyConstants = map[string]int{
	"INDEX_SIZE_ERR": 1, "DOMSTRING_SIZE_ERR": 2, "HIERARCHY_REQUEST_ERR": 3,
	"WRONG_DOCUMENT_ERR": 4, "INVALID_CHARACTER_ERR": 5, "NO_DATA_ALLOWED_ERR": 6,
	"NO_MODIFICATION_ALLOWED_ERR": 7, "NOT_FOUND_ERR": 8, "NOT_SUPPORTED_ERR": 9,
	"INUSE_ATTRIBUTE_ERR": 10, "INVALID_STATE_ERR": 11, "SYNTAX_ERR": 12,
	"INVALID_MODIFICATION_ERR": 13, "NAMESPACE_ERR": 14, "INVALID_ACCESS_ERR": 15,
	"VALIDATION_ERR": 16, "TYPE_MISMATCH_ERR": 17, "SECURITY_ERR": 18, "NETWORK_ERR": 19,
	"ABORT_ERR": 20, "URL_MISMATCH_ERR": 21, "QUOTA_EXCEEDED_ERR": 22, "TIMEOUT_ERR": 23,
	"INVALID_NODE_TYPE_ERR": 24, "DATA_CLONE_ERR": 25,
}

// engineVM is a runtime with a Ctx, and a function raise(name, message) that
// is engine code raising that DOMException.
func engineVM(t *testing.T) *goja.Runtime {
	t.Helper()
	vm := newCtx().VM()
	vm.Set("raise", func(name, message string) { jsbinding.ThrowDOM(vm, name, message) })
	return vm
}

// isTrue fails unless the JavaScript expression js is exactly true.
func isTrue(t *testing.T, vm *goja.Runtime, js string) {
	t.Helper()
	v, err := vm.RunString(js)
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	if v.Export() != true {
		t.Errorf("%s: got %v, want true", js, v)
	}
}

// caught is a JavaScript expression that calls call and gives the exception
// it throws to check, a function body with the exception as e. It is false if
// nothing is thrown.
func caught(call, check string) string {
	return "(function () { try { " + call + " } catch (e) { " + check + " } return false })()"
}

func TestThrowDOM_IsADOMException(t *testing.T) {
	vm := engineVM(t)
	isTrue(t, vm, caught(`raise("NotFoundError", "no such node")`, `
		return e instanceof DOMException && e instanceof Error &&
			e.name === "NotFoundError" && e.message === "no such node" && e.code === 8 &&
			Object.getPrototypeOf(e) === DOMException.prototype &&
			Object.getPrototypeOf(DOMException.prototype) === Error.prototype`))
}

func TestThrowDOM_LegacyCodes(t *testing.T) {
	vm := engineVM(t)
	for name, code := range legacyCodes {
		vm.Set("wantName", name)
		vm.Set("wantCode", code)
		isTrue(t, vm, caught(`raise(wantName, "m")`, `return e.name === wantName && e.code === wantCode`))
	}
	for _, name := range append(noLegacyCode, "NoSuchNameError", "toString", "__proto__") {
		vm.Set("wantName", name)
		isTrue(t, vm, caught(`raise(wantName, "m")`, `return e.name === wantName && e.code === 0`))
	}
}

// The interface object is there before any exception is raised, and makes the
// same kind of object.
func TestDOMException_InterfaceObject(t *testing.T) {
	vm := engineVM(t)
	for _, js := range []string{
		`typeof DOMException === "function"`,
		`(function () { var e = new DOMException("gone", "NotFoundError"); return e.name === "NotFoundError" && e.message === "gone" && e.code === 8 && e instanceof Error })()`,
		`(function () { var e = new DOMException(); return e.name === "Error" && e.message === "" && e.code === 0 })()`,
		`(function () { var e = new DOMException(undefined, undefined); return e.name === "Error" && e.message === "" })()`,
		`(function () { var e = new DOMException(404, null); return e.name === "null" && e.message === "404" })()`,
		// name, message and code are the prototype's accessors, not the object's own.
		`(function () { var e = new DOMException("m", "AbortError"); return !e.hasOwnProperty("name") && !e.hasOwnProperty("message") && !e.hasOwnProperty("code") })()`,
		`["name", "message", "code"].every(function (k) { var d = Object.getOwnPropertyDescriptor(DOMException.prototype, k); return typeof d.get === "function" && d.set === undefined && d.enumerable && d.configurable })`,
		`Object.prototype.toString.call(new DOMException()) === "[object DOMException]"`,
		`String(new DOMException("gone", "NotFoundError")) === "NotFoundError: gone"`,
		// A message or a name that cannot be a string is refused, as for any
		// DOMString argument.
		caught(`new DOMException(Symbol("s"))`, `return e instanceof TypeError`),
		caught(`new DOMException("m", Symbol("s"))`, `return e instanceof TypeError`),
		// It takes no argument it cannot do without, and can be extended.
		`DOMException.length === 0 && DOMException.name === "DOMException" && DOMException.prototype.constructor === DOMException`,
		`(function () { class Mine extends DOMException { constructor() { super("mine", "AbortError") } }; var e = new Mine(); return e instanceof Mine && e instanceof DOMException && e.name === "AbortError" && e.message === "mine" && e.code === 20 })()`,
		// What is made has the prototype of the constructor it was made for,
		// and the interface's own where that one has none that is an object.
		`(function () { function F() {}; F.prototype = { __proto__: DOMException.prototype, mine: true }; var e = Reflect.construct(DOMException, ["m", "AbortError"], F); return e.mine === true && e.name === "AbortError" && e.code === 20 })()`,
		`[null, undefined, 1, "p"].every(function (p) { function F() {}; F.prototype = p; var e = Reflect.construct(DOMException, ["m", "AbortError"], F); return Object.getPrototypeOf(e) === DOMException.prototype && e.name === "AbortError" })`,
		// A function is an object, and may be the prototype.
		`(function () { function F() {}; F.prototype = function () {}; var e = Reflect.construct(DOMException, ["m", "AbortError"], F); return Object.getPrototypeOf(e) === F.prototype })()`,
		// The arguments are converted, message first, before the prototype
		// is read from the constructor new was given.
		`(function () { var log = [];
			var said = function (what) { return { toString: function () { log.push(what); return what } } };
			var target = new Proxy(function () {}, { get: function (t, k) { if (k === "prototype") { log.push("prototype") } return t[k] } });
			Reflect.construct(DOMException, [said("message"), said("name")], target);
			return log.join() === "message,name,prototype" })()`,
		// No built-in function is under the constructor when the object is
		// made, so none is in the stack it records.
		`new DOMException("m").stack.indexOf("(native)") < 0`,
		// It is called with new, and its accessors are for its own objects.
		caught(`DOMException("m")`, `return e instanceof TypeError`),
		caught(`Object.getOwnPropertyDescriptor(DOMException.prototype, "name").get.call({})`, `return e instanceof TypeError`),
	} {
		isTrue(t, vm, js)
	}
	for name, code := range legacyConstants {
		vm.Set("k", name)
		vm.Set("v", code)
		isTrue(t, vm, `[DOMException, DOMException.prototype].every(function (o) { var d = Object.getOwnPropertyDescriptor(o, k); return d.value === v && d.enumerable && !d.writable && !d.configurable })`)
	}
}

// What is raised does not depend on what a script has done to the global.
func TestThrowDOM_AfterAScriptReplacedTheGlobal(t *testing.T) {
	vm := engineVM(t)
	isTrue(t, vm, `var Original = DOMException; DOMException = function () { throw new Error("replaced") }; true`)
	isTrue(t, vm, caught(`raise("AbortError", "stop")`, `return e instanceof Original && e.name === "AbortError" && e.code === 20`))
}

// Nor on what a script has done to the built-ins the constructor and its
// accessors were made with: none of them is looked up again when an exception
// is raised or read, so no function of the script's runs.
func TestThrowDOM_AfterAScriptReplacedTheBuiltIns(t *testing.T) {
	for _, hostile := range []string{
		`String = function () { ran = true; return "forged" }`,
		`WeakMap.prototype.set = function () { ran = true }`,
		`WeakMap.prototype.get = function () { ran = true; return { name: "Forged", message: "forged" } }`,
		`delete WeakMap.prototype.set; delete WeakMap.prototype.get`,
		`WeakMap = function () { ran = true }`,
		`Object.setPrototypeOf(DOMException, function () { ran = true; return { forged: true } })`,
		`Reflect.construct = Reflect.apply = function () { ran = true; return {} }`,
		`Error = TypeError = function () { ran = true }`,
		`Function.prototype.call = Function.prototype.apply = function () { ran = true }`,
		`Array.prototype[Symbol.iterator] = function () { ran = true; return { next: function () { return { done: true } } } }`,
		`["name", "message"].forEach(function (k) { Object.defineProperty(Object.prototype, k, { get: function () { ran = true; return "forged" }, set: function () { ran = true }, configurable: true }) })`,
		`Object.setPrototypeOf = Reflect.setPrototypeOf = function () { ran = true; return {} }`,
		`Object.defineProperty(Object.prototype, "__proto__", { get: function () { ran = true; return null }, set: function () { ran = true }, configurable: true })`,
		// The runtime reads the name of every built-in function that is being
		// called when an Error is made, to record the stack.
		`[Reflect.construct, Reflect.apply, WeakMap, WeakMap.prototype.get, WeakMap.prototype.set, Error, TypeError, String,
			Object.setPrototypeOf, Object.getPrototypeOf, Object.defineProperty, Function.prototype.call, Function.prototype.apply, Function.prototype.bind,
		].forEach(function (f) { Object.defineProperty(f, "name", { get: function () { ran = true; return "forged" }, configurable: true }) })`,
	} {
		vm := engineVM(t)
		isTrue(t, vm, `var ran = false, Original = DOMException, OriginalTypeError = TypeError,
			nameOfAnother = Object.getOwnPropertyDescriptor(DOMException.prototype, "name").get.bind({}); true`)
		if _, err := vm.RunString(hostile); err != nil {
			t.Fatalf("%s: %v", hostile, err)
		}
		if !isTrueQuietly(vm, caught(`raise("AbortError", "stop")`, `return !ran && e instanceof Original && e.name === "AbortError" && e.message === "stop" && e.code === 20 && !ran`)) {
			t.Errorf("after %s: raising AbortError did not give the runtime's own exception, untouched", hostile)
		}
		// The same where a script makes one, and where the engine makes one
		// outside any call.
		vm.Set("ran", false)
		if !isTrueQuietly(vm, `(function () { var e = new Original("stop", "AbortError"); return !ran && e.name === "AbortError" && e.message === "stop" && !ran })()`) {
			t.Errorf("after %s: a script that made an AbortError did not get the runtime's own exception, untouched", hostile)
		}
		vm.Set("ran", false)
		vm.Set("made", jsbinding.NewDOMException(vm, "AbortError", "stop"))
		if !isTrueQuietly(vm, `!ran && made instanceof Original && made.name === "AbortError" && made.message === "stop" && !ran`) {
			t.Errorf("after %s: NewDOMException did not give the runtime's own exception, untouched", hostile)
		}
		// An object that is not a DOMException is still refused by the accessors.
		vm.Set("ran", false)
		if !isTrueQuietly(vm, caught(`nameOfAnother()`, `return !ran && e instanceof OriginalTypeError`)) {
			t.Errorf("after %s: an accessor did not refuse an object that is not a DOMException, or a function of the script's ran", hostile)
		}
	}
}

// isTrueQuietly reports whether the JavaScript expression js is exactly true.
// One that throws is not.
func isTrueQuietly(vm *goja.Runtime, js string) bool {
	v, err := vm.RunString(js)
	return err == nil && v.Export() == true
}

// Nor on what a script has done to anything it can reach from the global.
func TestThrowDOM_AfterAScriptWentThroughTheGlobalsSymbols(t *testing.T) {
	vm := engineVM(t)
	isTrue(t, vm, `var Original = DOMException, OriginalRange = RangeError;
		var forged = function () { throw new Error("replaced") };
		Object.getOwnPropertySymbols(globalThis).forEach(function (s) {
			var o = globalThis[s];
			if (o === null || typeof o !== "object") { return; }
			// Every way of putting something else there, for every key the
			// object has, enumerable or not, and for the object itself.
			Reflect.ownKeys(o).forEach(function (k) {
				try { o[k] = forged; } catch (e) {}
				try { Object.defineProperty(o, k, { value: forged }); } catch (e) {}
				try { delete o[k]; } catch (e) {}
			});
			try { globalThis[s] = { DOMException: forged, RangeError: forged }; } catch (e) {}
			try { Object.defineProperty(globalThis, s, { value: { DOMException: forged, RangeError: forged } }); } catch (e) {}
			try { delete globalThis[s]; } catch (e) {}
		}); true`)
	isTrue(t, vm, caught(`raise("AbortError", "stop")`, `return e instanceof Original && e.code === 20`))
	vm.Set("far", func() { jsbinding.ThrowRange(vm, "out of range") })
	isTrue(t, vm, caught(`far()`, `return e instanceof OriginalRange`))
}

// A runtime no Ctx was made for still raises one.
func TestThrowDOM_WithoutACtx(t *testing.T) {
	vm := goja.New()
	vm.Set("raise", func(name, message string) { jsbinding.ThrowDOM(vm, name, message) })
	isTrue(t, vm, caught(`raise("AbortError", "stop")`, `return e instanceof DOMException && e instanceof Error && e.code === 20`))
}

// NewDOMException makes the object without raising it, for a promise the
// engine rejects.
func TestNewDOMException(t *testing.T) {
	vm := engineVM(t)
	vm.Set("made", jsbinding.NewDOMException(vm, "TimeoutError", "too slow"))
	isTrue(t, vm, `made instanceof DOMException && made.name === "TimeoutError" && made.message === "too slow" && made.code === 23`)
}

func TestThrowRange(t *testing.T) {
	vm := engineVM(t)
	vm.Set("far", func() { jsbinding.ThrowRange(vm, "out of range") })
	isTrue(t, vm, caught(`far()`, `return e instanceof RangeError && e.message === "out of range"`))
	// A script that replaced the global does not change what is raised.
	isTrue(t, vm, `var OriginalRange = RangeError; RangeError = function () {}; true`)
	isTrue(t, vm, caught(`far()`, `return e instanceof OriginalRange && e.message === "out of range"`))
}

func TestThrowType_IsCaught(t *testing.T) {
	vm := engineVM(t)
	vm.Set("bad", func() { jsbinding.ThrowType(vm, "not that") })
	isTrue(t, vm, caught(`bad()`, `return e instanceof TypeError && e.message === "not that"`))
}

// A panic that is none of these is not a JavaScript exception: no script
// catches it, and it comes out of the runtime as the Go panic it is.
func TestOtherPanicsPropagate(t *testing.T) {
	vm := engineVM(t)
	boom := errors.New("engine bug")
	vm.Set("broken", func() { panic(boom) })
	defer func() {
		if r := recover(); r != boom {
			t.Errorf("recovered %v, want the engine's own panic value", r)
		}
	}()
	v, err := vm.RunString(`(function () { try { broken() } catch (e) { return "caught" } return "returned" })()`)
	t.Errorf("the script ran on: value %v, error %v", v, err)
}
