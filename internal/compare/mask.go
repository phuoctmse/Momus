package compare

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	masked            = "***"
	shortestMaskedLen = 4
)

var sensitiveName = regexp.MustCompile(
	`(?i)pass|secret|token|key|cred|auth|dsn|conn|url|uri|pwd|salt|cert|private`)

func newMasker(env []string) func(string) string {
	hidden := map[string]bool{}

	for _, variable := range env {
		name, value, ok := strings.Cut(variable, "=")
		if !ok || value == "" || (harmless(value) && !sensitiveName.MatchString(name)) {
			continue
		}

		hidden[value] = true
		if password := urlPassword(value); password != "" {
			hidden[password] = true
			hidden[url.QueryEscape(password)] = true
		}
	}

	longestFirst := make([]string, 0, len(hidden))
	for value := range hidden {
		longestFirst = append(longestFirst, value)
	}

	slices.SortFunc(longestFirst, func(a, b string) int { return len(b) - len(a) })

	return func(text string) string {
		for _, value := range longestFirst {
			text = strings.ReplaceAll(text, value, masked)
		}

		return text
	}
}

func urlPassword(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || parsed.User == nil {
		return ""
	}

	password, _ := parsed.User.Password()

	return password
}

func harmless(value string) bool {
	if len(value) < shortestMaskedLen {
		return true
	}

	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return true
	}

	_, err := strconv.ParseBool(value)

	return err == nil
}
