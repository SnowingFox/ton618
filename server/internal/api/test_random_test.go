package api

// randomHex is a test-only helper for generating unique fixture identifiers. Production code
// must call secureRandomHex and fail closed on entropy errors.
func randomHex(n int) string {
	s, err := secureRandomHex(n)
	if err != nil {
		panic("randomHex: " + err.Error())
	}
	return s
}
