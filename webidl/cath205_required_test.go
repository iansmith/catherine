package webidl

import (
	"strings"
	"testing"
)

// CATH-205: an optional argument that a required one follows cannot be left
// out, so an operation that has one has no entry in the effective overload
// set of fewer arguments, and is told from an overload that takes fewer.
func TestCATH205_AnOverloadIsNoShorterThanItsLastRequiredArgument(t *testing.T) {
	const rule = "overload-not-distinguishable"
	for ops, reported := range map[string]bool{
		"undefined f(optional long a = 1, long b); undefined f(long a);":            false,
		"undefined f(long a, long b); undefined f(long a);":                         false,
		"undefined f(optional long a = 1, long b); undefined f(long a, long b);":    true,
		"undefined f(long a, optional long b = 1); undefined f(long a);":            true,
		"undefined f(optional long a = 1, long b, long... c); undefined f(long a);": false,
		"undefined f(optional long a = 1, long... b); undefined f(long a);":         true,
	} {
		defs, err := Parse("interface I { " + ops + " };")
		if err != nil {
			t.Fatalf("%s: %v", ops, err)
		}
		got := false
		for _, e := range Validate(defs) {
			got = got || strings.Contains(e.Error(), rule)
		}
		if got != reported {
			t.Errorf("%s\n\treported as %s: %v, want %v", ops, rule, got, reported)
		}
	}
}
