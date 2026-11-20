package transcript

import (
	"regexp"
	"strings"
)

// RedactedMark stands in for a masked string.
const RedactedMark = "[redacted]"

// Secret-looking strings, docs/implementation-plan.md §14.3. Each pattern
// either is the secret as a whole or keeps a prefix in group 1 and masks the
// rest, so that the reader still sees what kind of value was
// there.
var (
	// Whole-match secrets. A private key block whose end was cut off by a
	// truncation still runs to the end of the text.
	wholeSecrets = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----(?s:.*?)(?:-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|\z)`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9][A-Za-z0-9_\-]{15,}`),
		regexp.MustCompile(`\bgh[po]_[A-Za-z0-9]{16,}`),
		regexp.MustCompile(`\bxox[a-z]-[A-Za-z0-9\-]{8,}`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	}
	// user:password@ inside a URL; the scheme is kept.
	urlCredentials = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)[^\s/:@]+:[^\s/@]+@`)
	// password=..., "api_key": "...", Authorization: Bearer ... The key may
	// carry a prefix such as db_password or access_token; "tokens: 5" does
	// not match because the separator must follow the key word directly.
	keyValue = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api_key|apikey|authorization)["']?\s*[:=]\s*["']?)((?:(?:bearer|basic|token)\s+)?[^\s"',;&]+)`)
)

// Redact masks secret-looking strings and returns the text and how many were
// masked.
func Redact(s string) (string, int) {
	n := 0
	for _, re := range wholeSecrets {
		s = re.ReplaceAllStringFunc(s, func(string) string {
			n++
			return RedactedMark
		})
	}
	s = urlCredentials.ReplaceAllStringFunc(s, func(m string) string {
		n++
		return urlCredentials.ReplaceAllString(m, "${1}"+RedactedMark+"@")
	})
	s = keyValue.ReplaceAllStringFunc(s, func(m string) string {
		sub := keyValue.FindStringSubmatch(m)
		// Already masked by a pattern above.
		if strings.Contains(sub[2], RedactedMark) {
			return m
		}
		n++
		return sub[1] + RedactedMark
	})
	return s, n
}
