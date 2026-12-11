// Package verrange checks a mod version against the version ranges mod
// loaders let a mod declare for its dependencies.
//
// It understands Fabric/Quilt predicates ("*", ">=0.9", "0.9.x", "~1.2",
// "^1.2.3", space-separated AND, and " || " OR, which is how modmeta joins a
// predicate array) and Forge/NeoForge
// Maven ranges ("[1.0,2.0)", "[1.0,)", "(,2.0]", several joined by commas).
//
// Anything it cannot parse is reported as unknown, never as a mismatch:
// a false "incompatible" is worse than no check.
package verrange

import (
	"strconv"
	"strings"
)

// Satisfies reports whether version matches spec. known is false when either
// side could not be understood; ok is then true so callers can ignore it.
func Satisfies(version, spec string) (ok, known bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "*" {
		return true, true
	}
	v, vok := parse(version)
	if !vok {
		return true, false
	}
	if strings.HasPrefix(spec, "[") || strings.HasPrefix(spec, "(") {
		return maven(v, spec)
	}
	anyKnown := false
	for _, alt := range strings.Split(spec, "||") {
		alt = strings.TrimSpace(alt)
		if alt == "" {
			continue
		}
		m, k := allOf(v, alt)
		if !k {
			return true, false
		}
		anyKnown = true
		if m {
			return true, true
		}
	}
	if !anyKnown {
		return true, false
	}
	return false, true
}

// ver is a parsed version: numeric components and an optional pre-release.
type ver struct {
	nums []int
	pre  string
}

// parse reads "1.2.3", "v1.2", "0.8.9+mc26.1.1" or "1.0.0-beta.2". Leading
// non-numeric text is not a version.
func parse(s string) (ver, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "v"))
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v ver
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		s = s[:i]
	}
	if s == "" {
		return v, false
	}
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.nums = append(v.nums, n)
	}
	return v, true
}

func (a ver) at(i int) int {
	if i < len(a.nums) {
		return a.nums[i]
	}
	return 0
}

// cmp compares two versions; a pre-release sorts before its release.
func cmp(a, b ver) int {
	n := max(len(a.nums), len(b.nums))
	for i := 0; i < n; i++ {
		if x, y := a.at(i), b.at(i); x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	case a.pre < b.pre:
		return -1
	default:
		return 1
	}
}

// allOf checks space-separated predicates, all of which must hold.
func allOf(v ver, spec string) (ok, known bool) {
	ok = true
	for _, p := range strings.Fields(spec) {
		m, k := one(v, p)
		if !k {
			return true, false
		}
		ok = ok && m
	}
	return ok, true
}

// one checks a single predicate such as ">=1.2", "~1.2", "1.2.x" or "1.2.3".
func one(v ver, p string) (ok, known bool) {
	if p == "*" {
		return true, true
	}
	op := ""
	for _, o := range []string{">=", "<=", ">", "<", "=", "~", "^"} {
		if strings.HasPrefix(p, o) {
			op, p = o, strings.TrimSpace(p[len(o):])
			break
		}
	}
	// X-range: 1.2.x / 1.x / 1.2.* matches that prefix.
	if parts := strings.Split(p, "."); len(parts) > 1 && (parts[len(parts)-1] == "x" || parts[len(parts)-1] == "X" || parts[len(parts)-1] == "*") {
		if op != "" && op != "=" {
			return true, false
		}
		base, k := parse(strings.Join(parts[:len(parts)-1], "."))
		if !k {
			return true, false
		}
		for i, n := range base.nums {
			if v.at(i) != n {
				return false, true
			}
		}
		return true, true
	}
	t, k := parse(p)
	if !k {
		return true, false
	}
	c := cmp(v, t)
	switch op {
	case "", "=":
		return c == 0, true
	case ">=":
		return c >= 0, true
	case "<=":
		return c <= 0, true
	case ">":
		return c > 0, true
	case "<":
		return c < 0, true
	case "~": // same major.minor, at least t
		return c >= 0 && v.at(0) == t.at(0) && v.at(1) == t.at(1), true
	case "^": // same major, at least t
		return c >= 0 && v.at(0) == t.at(0), true
	}
	return true, false
}

// maven checks Maven range syntax; several ranges are alternatives.
func maven(v ver, spec string) (ok, known bool) {
	rest := spec
	anyRange := false
	for rest != "" {
		rest = strings.TrimLeft(rest, ", ")
		if rest == "" {
			break
		}
		if rest[0] != '[' && rest[0] != '(' {
			return true, false
		}
		end := strings.IndexAny(rest, "])")
		if end < 0 {
			return true, false
		}
		m, k := mavenOne(v, rest[:end+1])
		if !k {
			return true, false
		}
		anyRange = true
		if m {
			return true, true
		}
		rest = rest[end+1:]
	}
	if !anyRange {
		return true, false
	}
	return false, true
}

func mavenOne(v ver, r string) (ok, known bool) {
	lowIncl, highIncl := r[0] == '[', r[len(r)-1] == ']'
	body := r[1 : len(r)-1]
	lo, hi, isRange := strings.Cut(body, ",")
	lo, hi = strings.TrimSpace(lo), strings.TrimSpace(hi)
	if !isRange { // [1.0] means exactly 1.0
		t, k := parse(lo)
		if !k {
			return true, false
		}
		return cmp(v, t) == 0, true
	}
	if lo != "" {
		t, k := parse(lo)
		if !k {
			return true, false
		}
		c := cmp(v, t)
		if c < 0 || (c == 0 && !lowIncl) {
			return false, true
		}
	}
	if hi != "" {
		t, k := parse(hi)
		if !k {
			return true, false
		}
		c := cmp(v, t)
		if c > 0 || (c == 0 && !highIncl) {
			return false, true
		}
	}
	return true, true
}
