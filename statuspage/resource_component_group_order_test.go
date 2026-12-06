package statuspage

import (
	"testing"
)

func TestOrderedPrefixLen(t *testing.T) {
	cases := []struct {
		name    string
		current []string
		want    []string
		keep    int
	}{
		{"already ordered", []string{"a", "b", "c"}, []string{"a", "b", "c"}, 3},
		{"swap last two", []string{"a", "b", "c"}, []string{"a", "c", "b"}, 2},
		{"reverse", []string{"a", "b", "c"}, []string{"c", "b", "a"}, 1},
		{"first moved to end", []string{"a", "b", "c"}, []string{"b", "c", "a"}, 2},
		{"last moved to front", []string{"a", "b", "c"}, []string{"c", "a", "b"}, 1},
		{"missing component", []string{"a", "c"}, []string{"a", "b", "c"}, 1},
		{"first missing", []string{"b"}, []string{"a", "b"}, 0},
		{"empty", nil, nil, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := orderedPrefixLen(tc.current, tc.want); got != tc.keep {
				t.Errorf("orderedPrefixLen(%v, %v) = %d, want %d", tc.current, tc.want, got, tc.keep)
			}
		})
	}
}

// fakeGroup mimics how Statuspage handles an update of a group's components:
// components already in the group keep their order, whatever the order sent,
// and new ones are appended at the end in the order sent.
func fakeGroup(current, sent []string) []string {
	inSent := make(map[string]bool, len(sent))
	for _, id := range sent {
		inSent[id] = true
	}

	var out []string
	kept := make(map[string]bool)
	for _, id := range current {
		if inSent[id] {
			out = append(out, id)
			kept[id] = true
		}
	}
	for _, id := range sent {
		if !kept[id] {
			out = append(out, id)
		}
	}
	return out
}

// TestReorderSequence replays the requests reorderComponentGroup sends against
// fakeGroup and checks that the group ends up in the wanted order.
func TestReorderSequence(t *testing.T) {
	cases := [][2][]string{
		{{"a", "b", "c", "d"}, {"d", "c", "b", "a"}},
		{{"a", "b", "c", "d"}, {"b", "a", "d", "c"}},
		{{"a", "b", "c", "d"}, {"a", "b", "d", "c"}},
		{{"a", "b"}, {"b", "a"}},
		{{"a"}, {"a"}},
	}

	for _, tc := range cases {
		current, want := tc[0], tc[1]

		start := orderedPrefixLen(current, want)
		if start < 1 {
			start = 1
		}
		group := current
		requests := 0
		for n := start; n <= len(want); n++ {
			group = fakeGroup(group, want[:n])
			requests++
		}

		if !equalStrings(group, want) {
			t.Errorf("reorder %v -> %v: got %v", current, want, group)
		}
		t.Logf("reorder %v -> %v in %d request(s)", current, want, requests)
	}
}

func TestSameMembers(t *testing.T) {
	if !sameMembers([]string{"a", "b"}, []string{"b", "a"}) {
		t.Error("same members in another order should match")
	}
	if sameMembers([]string{"a", "b"}, []string{"a", "c"}) {
		t.Error("different members should not match")
	}
	if sameMembers([]string{"a", "a"}, []string{"a", "b"}) {
		t.Error("duplicates should be counted")
	}
}
