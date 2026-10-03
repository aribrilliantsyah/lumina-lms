package assessment

import (
	"context"
	"sort"
	"strings"
	"unicode"
)

// tokenSortRatio is fuzzywuzzy fuzz.token_sort_ratio (python-Levenshtein backend).
func tokenSortRatio(a, b string) int {
	pa, pb := sortedTokens(a), sortedTokens(b)
	if pa == "" || pb == "" {
		return 0
	}
	return levenshteinRatio(pa, pb)
}

// sortedTokens is full_process + sorted token join.
func sortedTokens(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	toks := strings.Fields(b.String())
	sort.Strings(toks)
	return strings.Join(toks, " ")
}

// levenshteinRatio is Levenshtein.ratio scaled to 0..100 and rounded:
// (lensum - indel distance) / lensum, where a substitution costs 2.
func levenshteinRatio(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n, m := len(ra), len(rb)
	prev := make([]int, m+1)
	cur := make([]int, m+1)
	for j := 0; j <= m; j++ {
		prev[j] = j
	}
	for i := 1; i <= n; i++ {
		cur[0] = i
		for j := 1; j <= m; j++ {
			cost := 2
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	sum := n + m
	r := float64(sum-prev[m]) / float64(sum)
	return int(r*100 + 0.5)
}

// checkInputAnswers is lms_quiz.check_input_answers: 1 when any possibility
// matches the answer closely enough.
func (m *module) checkInputAnswers(ctx context.Context, question, answer string) int {
	q, err := m.p.Store.Get(ctx, m.p.Model.DB(ctx), dtQuestion, question)
	if err != nil {
		return 0
	}
	for i := 1; i <= 10; i++ {
		if p := q.Str(possibilityField(i)); p != "" && tokenSortRatio(p, answer) > 85 {
			return 1
		}
	}
	return 0
}
