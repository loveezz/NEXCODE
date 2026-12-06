package codesim

import (
	"slices"
	"testing"
)

func TestWinnowingLocalMatchesAndTies(t *testing.T) {
	fragment := []string{"for", "NAME", "in", "NAME", "(", "NUMBER", ")", ":"}
	a := append(append([]string{"def"}, fragment...), "pass")
	b := append(append([]string{"if", "True", "COMMENT"}, fragment...), "return")
	left, right := fingerprint(a, 4, 4), fingerprint(b, 4, 4)
	if len(left) == 0 || len(right) == 0 || overlap(encode(left), encode(right)) == 0 {
		t.Fatalf("shared fragment does not produce a common hash: %v %v", left, right)
	}
	if got := fingerprint(fragment[:6], 4, 4); len(got) != 0 {
		t.Fatalf("short stream produced hashes: %v", got)
	}
	ties := fingerprint([]string{"NAME", "NAME", "NAME", "NAME", "NAME"}, 1, 2)
	if len(ties) != 1 || !slices.IsSorted(left) {
		t.Fatalf("duplicate minima or unsorted result: %v %v", ties, left)
	}
}
