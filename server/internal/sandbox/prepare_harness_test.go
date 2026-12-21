package sandbox

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

type stubHarnessDriver struct {
	Driver
	calls []ExecSpec
	exec  func(spec ExecSpec) (ExecResult, error)
}

func (d *stubHarnessDriver) Capabilities() Capabilities {
	return Capabilities{Isolation: IsolationMicroVM}
}

func (d *stubHarnessDriver) Exec(_ context.Context, _ CallMeta, _ Conn, spec ExecSpec) (ExecResult, error) {
	d.calls = append(d.calls, spec)
	return d.exec(spec)
}

func newHarnessTestService(drv Driver) (*Service, *Started) {
	svc := &Service{
		services: map[string]*svcEntry{
			"svc-1": {driver: drv},
		},
	}
	st := &Started{
		Row: db.CloudSandboxRow{
			ID:        "sbx_test",
			ServiceID: "svc-1",
			RequestID: "req_test",
		},
		Conn: Conn{Ref: "sbx_test"},
	}
	return svc, st
}

func TestEnsureHarnessUsesDaemonExecutionIdentityL2(t *testing.T) {
	t.Run("present under daemon user skips root entirely", func(t *testing.T) {
		drv := &stubHarnessDriver{
			exec: func(spec ExecSpec) (ExecResult, error) {
				if spec.User != "" {
					t.Fatalf("expected daemon default execution identity (User=\"\"), got %q", spec.User)
				}
				return ExecResult{ExitCode: 0, Stdout: "present\n"}, nil
			},
		}
		svc, st := newHarnessTestService(drv)
		res, err := svc.EnsureHarness(context.Background(), st, "claude-code")
		if err != nil {
			t.Fatalf("EnsureHarness: %v", err)
		}
		if res.Installed || res.Binary != "claude" || len(drv.calls) != 1 || drv.calls[0].User != "" {
			t.Fatalf("unexpected result/calls: res=%+v calls=%+v", res, drv.calls)
		}
	})

	t.Run("missing under daemon user installs as root then re-verifies as daemon user", func(t *testing.T) {
		agentChecks := 0
		drv := &stubHarnessDriver{
			exec: func(spec ExecSpec) (ExecResult, error) {
				if spec.User == "" {
					agentChecks++
					if agentChecks == 1 {
						return ExecResult{ExitCode: 1}, nil
					}
					return ExecResult{ExitCode: 0, Stdout: "present\n"}, nil
				}
				if spec.User == "root" {
					return ExecResult{ExitCode: 0, Stdout: "installed\n"}, nil
				}
				t.Fatalf("unexpected user %q", spec.User)
				return ExecResult{}, nil
			},
		}
		svc, st := newHarnessTestService(drv)
		res, err := svc.EnsureHarness(context.Background(), st, "claude-code")
		if err != nil {
			t.Fatalf("EnsureHarness: %v", err)
		}
		if !res.Installed || len(drv.calls) != 3 || drv.calls[0].User != "" || drv.calls[1].User != "root" || drv.calls[2].User != "" {
			t.Fatalf("expected [daemon-check, root-install, daemon-verify], got res=%+v calls=%+v", res, drv.calls)
		}
	})

	t.Run("root install succeeded but daemon user cannot execute fails closed", func(t *testing.T) {
		drv := &stubHarnessDriver{
			exec: func(spec ExecSpec) (ExecResult, error) {
				if spec.User == "root" {
					return ExecResult{ExitCode: 0, Stdout: "installed\n"}, nil
				}
				return ExecResult{ExitCode: 127, Stderr: "claude: command not found\n"}, nil
			},
		}
		svc, st := newHarnessTestService(drv)
		if _, err := svc.EnsureHarness(context.Background(), st, "claude-code"); err == nil || !strings.Contains(err.Error(), "not runnable under sandbox agent execution user") {
			t.Fatalf("L2: expected failure when daemon identity cannot execute binary, got %v", err)
		}
	})
}
