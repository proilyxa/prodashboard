package update

import (
	"strconv"
	"strings"
)

func parse(v string) (out [3]int, ok bool) {
	rest, found := strings.CutPrefix(v, "v")
	parts := strings.Split(rest, ".")
	if !found || len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strconv.Itoa(n) != p {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func IsRelease(v string) bool {
	_, ok := parse(v)
	return ok
}

func Newer(candidate, current string) bool {
	a, ok1 := parse(candidate)
	b, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
