package main

import "testing"

// The API key and the agent's token go to this address.
func TestProviderAddress(t *testing.T) {
	for _, tc := range []struct {
		raw       string
		privateOK bool
		want      string
	}{
		{"https://sandboxes.example.com/v1/", false, "https://sandboxes.example.com"},
		{"http://sandboxes.example.com", false, ""},
		{"http://10.0.0.4:8700", true, "http://10.0.0.4:8700"},
		{"https://user:pw@example.com", true, ""},
		{"file:///etc/passwd", true, ""},
	} {
		got, err := checkProviderURL(tc.raw, tc.privateOK)
		if got != tc.want && err == nil || (err == nil) != (tc.want != "") {
			t.Errorf("%s (private %v): %q, %v", tc.raw, tc.privateOK, got, err)
		}
	}
}
