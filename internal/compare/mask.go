package compare

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var sensitive = regexp.MustCompile(`(?i)pass|secret|token|key|cred|auth|dsn|conn|url|uri|pwd|salt|cert|private`)

const masked = "***"

// newMasker hides environment values in everything momus prints. Plain
// numbers, booleans and values under four characters stay visible unless the
// variable's name looks sensitive.
func newMasker(env []string) func(string) string {
	set := map[string]bool{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		if !sensitive.MatchString(k) && harmless(v) {
			continue
		}
		set[v] = true
		if u, err := url.Parse(v); err == nil && u.User != nil {
			if p, ok := u.User.Password(); ok && p != "" {
				set[p] = true
				set[url.QueryEscape(p)] = true
			}
		}
	}
	vals := make([]string, 0, len(set))
	for v := range set {
		vals = append(vals, v)
	}
	// Longest first, so a value that contains another is hidden whole.
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	return func(s string) string {
		for _, v := range vals {
			s = strings.ReplaceAll(s, v, masked)
		}
		return s
	}
}

func harmless(v string) bool {
	if len(v) < 4 {
		return true
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return true
	}
	_, err := strconv.ParseBool(v)
	return err == nil
}
