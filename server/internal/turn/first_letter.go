package turn

import "unicode/utf8"

// withFirstLetter changes the first letter of s, also one of several bytes, with unicode.ToUpper or unicode.ToLower.
func withFirstLetter(s string, to func(rune) rune) string {
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(to(first)) + s[size:]
}
