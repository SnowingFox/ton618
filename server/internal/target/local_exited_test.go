//go:build unix

package target

import (
	"context"
	"testing"
)

func TestLocalExited(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		cancel bool
		want   bool
	}{
		"it ends":                        {`echo up`, false, true},
		"it fails":                       {`echo up; exit 3`, false, true},
		"it ends when asked to stop":     {`trap 'exit 143' TERM; echo up; while :; do sleep 0.05; done`, true, true},
		"a signal ends it":               {`echo up; kill -9 $$`, false, false},
		"it has to be killed when asked": {`echo up; exec sleep 60`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			proc, err := NewLocalTarget(t.TempDir(), t.TempDir(), nil).ExecStream(context.Background(), ExecRequest{Command: tc.script, Shell: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := proc.Stdout.Read(make([]byte, 3)); err != nil {
				t.Fatal(err)
			}
			if tc.cancel {
				_ = proc.Cancel()
			}
			if got := proc.Exited(); got != tc.want {
				t.Errorf("exited = %v, want %v", got, tc.want)
			}
		})
	}
}
