package agent37

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A snapshot at Agent37 is a template of our workspace there, made from a sandbox's disk. It costs storage until it is
// deleted, and nothing deletes it but us. It has no environment, name or metadata of the sandbox.

// snapshotPrefix starts the name of each of our templates. Nothing else is ever deleted.
const snapshotPrefix = "ton618-"

type template struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // saving | ready | failed
	Revision  int    `json:"revision"`
	Revisions []struct {
		Revision  int    `json:"revision"`
		SizeBytes *int64 `json:"size_bytes"`
	} `json:"revisions"`
}

func (d *Driver) templateURL(name string) string { return d.api + "/templates/" + url.PathEscape(name) }

// SnapshotRefFor implements sandbox.SnapshotNamer: a name there has 2 to 63 characters of a-z, 0-9 and "-", and starts with a
// letter. The part behind ":" names a branch, which isn't needed: every build has a name of its own.
func (d *Driver) SnapshotRefFor(name string) string {
	name, _, _ = strings.Cut(strings.ToLower(name), ":")
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, name)
	if !strings.HasPrefix(name, snapshotPrefix) {
		name = snapshotPrefix + name
	}
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(name, "-")
}

// CreateSnapshot implements sandbox.Snapshotter. It returns when the snapshot is ready.
func (d *Driver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	const op = "create snapshot"
	name := d.SnapshotRefFor(spec.Name)
	if err := d.awake(ctx, meta, op, c.Ref); err != nil {
		return sandbox.SnapshotRef{}, sandbox.CallResult{}, err
	}
	body := map[string]any{"name": name, "mode": "filesystem"}
	if spec.Description != "" {
		body["description"] = spec.Description
	}
	var made template
	res, _, err := d.once(ctx, meta, call{op: op, method: http.MethodPost, url: d.url(c.Ref, "snapshot"), body: body, out: &made})
	for err != nil && passing(err) && ctx.Err() == nil {
		// It may have been made all the same, and the same name again would be saved, and paid for, a second time.
		there, sure := d.appears(ctx, meta, op, name)
		if there {
			err = nil
			break
		}
		if !sure { // whoever asked has written the name down, and has it deleted
			break
		}
		res, _, err = d.once(ctx, meta, call{op: op, method: http.MethodPost, url: d.url(c.Ref, "snapshot"), body: body, out: &made})
	}
	if err != nil {
		return sandbox.SnapshotRef{}, res, d.explain(op, res, err)
	}
	for {
		t, err := d.template(ctx, meta, op, name)
		switch {
		case err != nil && !errors.Is(err, sandbox.ErrRetryable):
			return sandbox.SnapshotRef{}, res, err
		case err == nil && t.Status == "ready":
			ref := sandbox.SnapshotRef{Ref: name, CreatedAt: time.Now()}
			for _, r := range t.Revisions { // each one is stored
				if r.SizeBytes != nil {
					ref.SizeBytes += *r.SizeBytes
				}
			}
			return ref, res, nil
		case err == nil && t.Status != "saving":
			return sandbox.SnapshotRef{}, res, &sandbox.ProviderError{Op: op, Message: "it could not be saved", ProviderRequestID: res.ProviderRequestID}
		}
		select {
		case <-ctx.Done():
			return sandbox.SnapshotRef{}, res, &sandbox.ProviderError{Op: op, Message: "it was not ready in time", ProviderRequestID: res.ProviderRequestID, Kind: sandbox.ErrRetryable}
		case <-time.After(2 * d.retryGap):
		}
	}
}

// appearLooks is how often a template is looked for that may have been made without an answer: about 40 seconds in all.
const appearLooks = 8

// appears waits for a template that may just have been made: their list can be behind. sure: Agent37 said to the end that there is
// none.
func (d *Driver) appears(ctx context.Context, meta sandbox.CallMeta, op, name string) (there, sure bool) {
	for look, wait := 1, d.retryGap; ; look, wait = look+1, min(2*wait, 8*time.Second) {
		_, err := d.template(ctx, meta, op, name)
		if err == nil {
			return true, true
		}
		if look == appearLooks {
			return false, errors.Is(err, sandbox.ErrNotFound)
		}
		select {
		case <-ctx.Done():
			return false, false
		case <-time.After(wait):
		}
	}
}

// template reads one of ours. ErrNotFound only when Agent37 itself says so.
func (d *Driver) template(ctx context.Context, meta sandbox.CallMeta, op, name string) (template, error) {
	var out template
	_, _, err := d.send(ctx, meta, call{op: op, method: http.MethodGet, url: d.templateURL(name), out: &out}, 3*d.retryGap)
	if err != nil {
		return out, templateGone(op, err)
	}
	if out.Name != name {
		return out, &sandbox.ProviderError{Op: op, Message: "the answer is about something else", Kind: sandbox.ErrRetryable}
	}
	return out, nil
}

func templateGone(op string, err error) error {
	var pe *sandbox.ProviderError
	if errors.As(err, &pe) && pe.Status == http.StatusNotFound && pe.Message == "not_found" {
		return &sandbox.ProviderError{Op: op, Status: pe.Status, Message: "the snapshot no longer exists", Kind: sandbox.ErrNotFound}
	}
	return err
}

// whySnapshotRefused: a snapshot that is gone and a disk that is too small get the same answer, so the template is asked for.
func (d *Driver) whySnapshotRefused(ctx context.Context, meta sandbox.CallMeta, name string, err error) error {
	var pe *sandbox.ProviderError
	if !errors.As(err, &pe) || pe.Status != http.StatusBadRequest && pe.Status != http.StatusNotFound {
		return err
	}
	t, terr := d.template(ctx, meta, pe.Op, name)
	if errors.Is(terr, sandbox.ErrNotFound) || terr == nil && t.Status == "failed" {
		return &sandbox.ProviderError{Op: pe.Op, Status: http.StatusNotFound, Message: "the snapshot no longer exists", ProviderRequestID: pe.ProviderRequestID, Kind: sandbox.ErrNotFound}
	}
	return &sandbox.ProviderError{Op: pe.Op, Status: pe.Status, Message: "this sandbox can't start from the snapshot", ProviderRequestID: pe.ProviderRequestID, Kind: sandbox.ErrSnapshot}
}

// DeleteSnapshot implements sandbox.Snapshotter. Sandboxes that started from it go on.
func (d *Driver) DeleteSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	const op = "delete snapshot"
	if ref = strings.TrimSpace(ref); ref == "" {
		return nil
	}
	if ref != d.SnapshotRefFor(ref) {
		return &sandbox.ProviderError{Op: op, Message: "that is no snapshot of this server"}
	}
	if err := d.checkKey(ctx, meta); err != nil { // with another workspace's key everything is "not found"
		return err
	}
	_, _, err := d.send(ctx, meta, call{op: op, method: http.MethodDelete, url: d.templateURL(ref)}, 10*d.retryGap)
	if err = templateGone(op, err); errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}
