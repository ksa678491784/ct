package ct

import (
	"unicode/utf8"
)

func uniq[I any, K comparable](l []I, key func(I) K) []I {
	set := make(map[K]struct{})
	result := []I{}
	for _, item := range l {
		k := key(item)
		if _, ok := set[k]; ok {
			continue
		}
		set[k] = struct{}{}
		result = append(result, item)
	}
	return result
}

func last[I any](l []I) *I {
	length := len(l)
	if length == 0 {
		return nil
	}
	return &l[length-1]
}

func unpackArray[S ~[]E, E any](s S) []any {
	r := make([]any, len(s))
	for i, e := range s {
		r[i] = e
	}
	return r
}

func truncate(s string) string {
	const max = 120
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}
