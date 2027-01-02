package union

import (
	"encoding/json/jsontext"
	"slices"
)

// Pass is an attempt at choosing the alternatives of a union that has no discriminator.
type Pass struct {
	// Strict is whether to decode with members the specification does not know rejected.
	Strict bool
	// Try are the alternatives to try, by their place in the union.
	Try []bool
}

// Passes returns the attempts at choosing alternatives for raw, of which the first that finds any decides: strictly,
// with each, and then, unless strict, leniently, with those that leave the fewest members of raw undeclared first, as
// any object fits an alternative that requires nothing. Exact, see [Exact], only those are tried that leave undeclared
// what no other declares either, so that a member one refuses is not passed off as unknown to another. members are
// those each alternative declares, nil where it takes any value.
func Passes(raw jsontext.Value, strict, exact bool, members ...map[string]bool) []Pass {
	all := make([]bool, len(members))
	for i := range all {
		all[i] = true
	}

	passes := []Pass{{Strict: true, Try: all}}
	if strict {
		return passes
	}

	names, err := Members(raw)
	if err != nil { // no object, so there is no member to tell them apart by
		return append(passes, Pass{Try: all})
	}

	if exact {
		names = slices.DeleteFunc(names, func(n string) bool {
			return !slices.ContainsFunc(members, func(m map[string]bool) bool { return m[n] })
		})
	}

	undeclared := make([]int, len(members))
	for i, m := range members {
		for _, n := range names {
			if m != nil && !m[n] {
				undeclared[i]++
			}
		}
	}

	for _, n := range slices.Compact(slices.Sorted(slices.Values(undeclared))) {
		try := make([]bool, len(members))
		for i, u := range undeclared {
			try[i] = u == n
		}

		if exact && n > 0 {
			break
		}

		passes = append(passes, Pass{Try: try})
	}

	return passes
}
