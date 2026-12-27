// Package textcut cuts text to a number of bytes and keeps its characters whole. Half a character shows as "�", the database
// refuses it, and a test for valid text takes it for a binary file (TON-566).
package textcut

import "unicode/utf8"

// Start is the beginning of s, at most n bytes.
func Start[T ~string | ~[]byte](s T, n int) T {
	if len(s) <= n {
		return s
	}
	return Whole(s[:max(n, 0)])
}

// End is the end of s, at most n bytes.
func End[T ~string | ~[]byte](s T, n int) T {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-max(n, 0):]
	for i := range utf8.UTFMax {
		if i == len(s) || utf8.RuneStart(s[i]) {
			return s[i:]
		}
	}
	return s
}

// Whole is b, which was cut somewhere, without the unfinished character at its end. All other bytes stay, also those that
// are no text.
func Whole[T ~string | ~[]byte](b T) T {
	for i := len(b) - 1; i >= max(0, len(b)-utf8.UTFMax+1); i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRuneInString(string(b[i:])) {
				return b[:i]
			}
			break
		}
	}
	return b
}
