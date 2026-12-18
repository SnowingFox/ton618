package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Hooks for the service-level smoke against a real endpoint (smoke_test.go,
// scripts/cloud-smoke.sh). They drive the same driver calls prebuilds and starts use.

// SmokeSnapshot takes a named filesystem snapshot of a running sandbox and returns its ref.
func (s *Service) SmokeSnapshot(ctx context.Context, st *Started, name string) (string, error) {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return "", errors.New(s.serviceProblem(e))
	}
	sn, ok := e.driver.(Snapshotter)
	if !ok {
		return "", errors.New("this service can't take snapshots")
	}
	ref, _, err := sn.CreateSnapshot(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, SnapshotSpec{Name: name})
	return ref.Ref, err
}

// SmokeDeleteSnapshot deletes a snapshot taken by SmokeSnapshot.
func (s *Service) SmokeDeleteSnapshot(ctx context.Context, st *Started, ref string) error {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return nil
	}
	if sn, ok := e.driver.(Snapshotter); ok {
		return sn.DeleteSnapshot(ctx, CallMeta{RequestID: NewRequestID()}, ref)
	}
	return nil
}

// SmokeStartFrom starts a sandbox from a snapshot ref on the first service.
func (s *Service) SmokeStartFrom(ctx context.Context, req StartRequest, ref string) (*Started, error) {
	entries := s.entries()
	if len(entries) == 0 || entries[0] == nil {
		return nil, ErrNoService
	}
	now := s.now()
	req.snapshot = &db.CloudSnapshotRow{ID: "smoke", ServiceID: entries[0].row.ID, SnapshotRef: ref, Branch: "main", LastUsedAt: &now}
	return s.create(ctx, req)
}

// SmokeListScope lists provider sandboxes still alive in this server's scope.
func (s *Service) SmokeListScope(ctx context.Context) ([]string, error) {
	var out []string
	for _, e := range s.entries() {
		if e == nil || e.driver == nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		infos, err := e.driver.List(cctx, CallMeta{RequestID: NewRequestID()}, s.scope)
		cancel()
		if err != nil {
			return nil, err
		}
		for _, i := range infos {
			if i.State != ProviderGone {
				out = append(out, i.Ref)
			}
		}
	}
	return out, nil
}
