module github.com/iansmith/catherine

go 1.26.0

require github.com/dop251/goja v0.0.0-20261227120842-3189570005ad

require (
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// Upstream and fixes: the call stack limit throws a RangeError a script can
// catch and counts most ways to recurse (CATH-231, CATH-236, CATH-241,
// CATH-243), Interrupt stops a regular expression and promise jobs, regular
// expressions match surrogates, have only ECMAScript's groups and escapes, and
// compile fast when they ignore case (CATH-236, CATH-239), and a WeakMap, which
// each wrapper is in, costs an eighth (CATH-245). To go once upstream has them.
// A replace holds only for the module that is built, so a host repeats this in
// its own go.mod.
replace github.com/dop251/goja => github.com/iansmith/goja v0.0.0-20261227180300-699f51bb651f
