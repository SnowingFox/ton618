package auth

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestDevLogMailerRedactsOutsideLocalDev(t *testing.T) {
	for _, logContent := range []bool{false, true} {
		m, ok := NewMailer(config.EmailConfig{Provider: "dev_log", LogContent: logContent}).(*devLogMailer)
		if !ok {
			t.Fatal("dev_log must build the devLogMailer")
		}
		var lines []string
		m.logf = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
		if err := m.Send(context.Background(), BuildLoginCodeEmail("ada@example.com", "493817")); err != nil {
			t.Fatal(err)
		}
		out := strings.Join(lines, "\n")
		if strings.Contains(out, "493817") != logContent {
			t.Fatalf("logContent=%v: code in log = %v:\n%s", logContent, !logContent, out)
		}
		if !strings.Contains(out, "ada@example.com") {
			t.Fatalf("the log should still name the recipient: %s", out)
		}
	}
}
