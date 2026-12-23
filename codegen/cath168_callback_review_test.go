package codegen_test

import "testing"

// CATH-168, review of PR #170.

// A method names its parameters, where a func type did not: two arguments
// whose names are one name in Go are told apart, in a callback's method as in
// an operation's.
func TestCATH168_ArgumentsWithOneGoName(t *testing.T) {
	const idl = `
callback K = undefined (DOMString a_b, DOMString aB, long AB);
callback L = long (DOMString call, long Call);
[Exposed=Window] interface Doc {
  undefined f(DOMString a_b, DOMString aB);
  undefined k(K k, L l);
};`
	out, diags := both(t, idl)
	wantMessages(t, "layer 1", diags["layer 1"])
	wantMessages(t, "bindings", diags["bindings"])
	wantSource(t, out,
		"Call(AB string, AB_ string, AB__ int32)\n",
		"Call(Call string, Call_ int32) int32\n",
		"F(AB string, AB_ string)\n",
	)
	generateAndBuild(t, mustIR(t, idl))
}
