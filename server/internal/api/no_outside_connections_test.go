package api

import (
	"log"
	"os"
	"testing"
)

// TestMain keeps the tests of this package on this computer. Work that a request starts in the background
// can outlive its test: the check for a new daemon release asks GitHub, and the clone of a project goes to
// ~/.ton618/workbench.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "ton618-api-test-home")
	if err != nil {
		log.Fatal(err)
	}
	for name, value := range map[string]string{
		"HOME":                        home,
		"TON618_RELEASE_API_BASE_URL": "http://127.0.0.1:1", // nobody listens there
		"GIT_ALLOW_PROTOCOL":          "file:http",          // git refuses https and ssh
	} {
		if err := os.Setenv(name, value); err != nil {
			log.Fatal(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
