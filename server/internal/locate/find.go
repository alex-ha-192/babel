package locate

import "slices"

// maxMatches bounds the work a short, common quote can cause.
const maxMatches = 1000

// matches returns where needle occurs in the chapter.
func (c *Chapter) matches(needle []rune) []int {
	var out []int
	if len(needle) == 0 || len(needle) > len(c.canon) {
		return nil
	}
	// Knuth-Morris-Pratt, so a repetitive book can't make this slow.
	fail := make([]int, len(needle))
	for i, k := 1, 0; i < len(needle); i++ {
		for k > 0 && needle[i] != needle[k] {
			k = fail[k-1]
		}
		if needle[i] == needle[k] {
			k++
		}
		fail[i] = k
	}
	for i, k := 0, 0; i < len(c.canon) && len(out) < maxMatches; i++ {
		for k > 0 && c.canon[i] != needle[k] {
			k = fail[k-1]
		}
		if c.canon[i] == needle[k] {
			k++
		}
		if k == len(needle) {
			out = append(out, i+1-k)
			k = fail[k-1]
		}
	}
	return out
}

// Has reports whether text stands at pos.
func (c *Chapter) Has(pos int, text []rune) bool {
	return len(text) > 0 && pos >= 0 && pos+len(text) <= len(c.canon) && slices.Equal(c.canon[pos:pos+len(text)], text)
}

func closest(at []int, hint int) int {
	best := at[0]
	for _, p := range at {
		if abs(p-hint) < abs(best-hint) {
			best = p
		}
	}
	return best
}

func abs(n int) int { return max(n, -n) }

// Find looks for a quote. hint is where it is expected, as an index into the
// text. sure is true only if the quote leaves no doubt which place is meant.
func (c *Chapter) Find(before, exact, after string, hint int) (start int, sure, ok bool) {
	b, e, a := Canon(before), Canon(exact), Canon(after)
	if len(e) == 0 {
		return 0, false, false
	}
	whole := slices.Concat(b, e, a)
	if at := c.matches(whole); len(at) > 0 {
		return closest(at, hint-len(b)) + len(b), len(at) == 1 && len(at) < maxMatches, true
	}
	if at := c.matches(e); len(at) > 0 {
		return closest(at, hint), len(at) == 1, true
	}
	return 0, false, false
}
