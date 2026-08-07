package providers

import (
	"html"
	"regexp"
	"strings"
)

var (
	brRe         = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)
	htmlTagRe    = regexp.MustCompile(`<[^>]*>`)
	multiSpaceRe = regexp.MustCompile(`[ \t]+`)
	multiBlankRe = regexp.MustCompile(`\n{3,}`)
)

// stripHTML removes HTML tags from provider descriptions (AniList returns
// simple HTML in its `description` field), turning line-break tags into
// actual newlines and inline tags (<b>, <i>, ...) into nothing, then
// unescapes entities and collapses the whitespace left behind.
func stripHTML(s string) string {
	s = brRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(multiSpaceRe.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	s = multiBlankRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// looksLikeUUID reports whether s has the canonical 8-4-4-4-12 hex UUID
// shape MangaDex uses for every ID.
func looksLikeUUID(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
