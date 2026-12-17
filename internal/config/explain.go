package config

import (
	"errors"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

var unknownField = regexp.MustCompile(`unknown field "([^"]+)"`)

// explainParseError turns the decoder's account of a bad file into one a
// person can act on. The decoder goes through JSON, so a mistyped option
// arrives as `error unmarshaling JSON: while decoding JSON: json: unknown
// field "thme"` — true, and about a format the user never wrote.
func explainParseError(err error) error {
	m := unknownField.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	msg := "unknown option \"" + m[1] + "\""
	if near := nearestOption(m[1]); near != "" {
		msg += "; did you mean \"" + near + "\"?"
	}
	return errors.New(msg)
}

// Options lists every option name the file may contain, at any depth, sorted.
func Options() []string {
	seen := map[string]bool{}
	collectOptions(reflect.TypeOf(Config{}), seen)
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func collectOptions(t reflect.Type, seen map[string]bool) {
	for t.Kind() == reflect.Slice || t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		seen[name] = true
		collectOptions(f.Type, seen)
	}
}

// nearestOption suggests the option a typo was most likely meant to be, and
// nothing when no option is close: a wrong guess is worse than none.
func nearestOption(typed string) string {
	best, bestDistance := "", 3
	for _, option := range Options() {
		if d := editDistance(strings.ToLower(typed), strings.ToLower(option)); d < bestDistance {
			best, bestDistance = option, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
