package e2b

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// CreateSnapshot implements sandbox.Snapshotter (POST /sandboxes/{id}/snapshots). The API doesn't say how large a snapshot is: the
// answer has only an id and names, and diskSizeMB of its template is the disk that a sandbox gets. SizeBytes stays 0, unknown.
func (d *Driver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	var out struct {
		SnapshotID string   `json:"snapshotID"`
		Names      []string `json:"names"`
	}
	body := map[string]any{"memory": spec.Memory && d.Capabilities().MemorySnapshot}
	if spec.Name != "" {
		body["name"] = spec.Name
	}
	res, _, err := d.do(ctx, meta, "create snapshot", http.MethodPost, "/sandboxes/"+url.PathEscape(c.Ref)+"/snapshots", nil, body, "", &out)
	if err != nil {
		var pe *sandbox.ProviderError
		if errors.As(err, &pe) && (pe.Status == http.StatusNotImplemented || pe.Status == http.StatusMethodNotAllowed) {
			d.markUnsupported("snapshots")
		}
		return sandbox.SnapshotRef{}, res, err
	}
	ref := out.SnapshotID
	if ref == "" && len(out.Names) > 0 {
		ref = out.Names[0]
	}
	if ref == "" {
		return sandbox.SnapshotRef{}, res, &sandbox.ProviderError{Op: "create snapshot", Message: "response has no snapshotID"}
	}
	return sandbox.SnapshotRef{Ref: ref, CreatedAt: time.Now()}, res, nil
}

// DeleteSnapshot is the standalone, single-ref operation. Prefer removing only the named tag
// when the caller has no inventory of sibling tags.
func (d *Driver) DeleteSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	name, tag, _ := strings.Cut(ref, ":")
	name, tag = strings.TrimSpace(name), strings.TrimSpace(tag)
	if name == "" {
		return nil
	}
	if tag != "" && !strings.EqualFold(tag, "default") {
		err := d.deleteTag(ctx, meta, name, tag)
		if !errors.Is(err, sandbox.ErrUnsupported) && !isRouteMissing(err, name) {
			return err
		}
	}
	return d.deleteTemplate(ctx, meta, ref)
}

// DeleteReleasedSnapshot uses the reconciler's inventory. When a legacy sibling still uses
// this template, even an endpoint without tag deletion must never fall back to deleting it.
func (d *Driver) DeleteReleasedSnapshot(ctx context.Context, meta sandbox.CallMeta, ref string, shared bool) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	if !shared {
		return d.deleteTemplate(ctx, meta, ref)
	}
	name, tag, _ := strings.Cut(ref, ":")
	name, tag = strings.TrimSpace(name), strings.TrimSpace(tag)
	if name == "" {
		return nil
	}
	if tag == "" {
		tag = "default"
	}
	return d.deleteTag(ctx, meta, name, tag)
}

func (d *Driver) deleteTag(ctx context.Context, meta sandbox.CallMeta, name, tag string) error {
	_, _, err := d.do(ctx, meta, "delete snapshot tag", http.MethodDelete, "/templates/tags", nil,
		map[string]any{"name": name, "tags": []string{tag}}, "", nil)
	if errors.Is(err, sandbox.ErrNotFound) && !isRouteMissing(err, name) {
		return nil
	}
	return err
}

func (d *Driver) deleteTemplate(ctx context.Context, meta sandbox.CallMeta, ref string) error {
	// DELETE /templates/{templateID} takes the template id or alias without :tag.
	target := strings.TrimSpace(ref)
	if name, _, found := strings.Cut(target, ":"); found {
		target = strings.TrimSpace(name)
	}
	if target == "" {
		return nil
	}
	_, _, err := d.do(ctx, meta, "delete snapshot", http.MethodDelete, "/templates/"+url.PathEscape(target), nil, nil, "", nil)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}

// isRouteMissing reports a 404 for the route itself (an endpoint without it) rather than for
// the snapshot: E2B's not-found body names the template ("template '<name>' not found"), a
// missing route doesn't.
func isRouteMissing(err error, name string) bool {
	var pe *sandbox.ProviderError
	if !errors.As(err, &pe) || pe.Status != http.StatusNotFound {
		return false
	}
	bare := name
	if i := strings.LastIndex(bare, "/"); i >= 0 {
		bare = bare[i+1:]
	}
	return bare == "" || !strings.Contains(strings.ToLower(pe.Message), strings.ToLower(bare))
}

// Metrics implements sandbox.MetricsReader.
func (d *Driver) Metrics(ctx context.Context, meta sandbox.CallMeta, ref string, from, to time.Time) ([]sandbox.Metric, error) {
	var out []struct {
		TimestampUnix int64   `json:"timestampUnix"`
		CPUCount      int     `json:"cpuCount"`
		CPUUsedPct    float64 `json:"cpuUsedPct"`
		MemUsed       int64   `json:"memUsed"`
		MemTotal      int64   `json:"memTotal"`
		DiskUsed      int64   `json:"diskUsed"`
		DiskTotal     int64   `json:"diskTotal"`
	}
	q := url.Values{"start": {strconv.FormatInt(from.Unix(), 10)}, "end": {strconv.FormatInt(to.Unix(), 10)}}
	_, _, err := d.do(ctx, meta, "metrics", http.MethodGet, "/sandboxes/"+url.PathEscape(ref)+"/metrics", q, nil, "", &out)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnsupported) {
			d.markUnsupported("metrics")
		}
		return nil, err
	}
	res := make([]sandbox.Metric, 0, len(out))
	for _, m := range out {
		res = append(res, sandbox.Metric{At: time.Unix(m.TimestampUnix, 0).UTC(), CPUCount: m.CPUCount, CPUUsedPct: m.CPUUsedPct,
			MemUsed: m.MemUsed, MemTotal: m.MemTotal, DiskUsed: m.DiskUsed, DiskTotal: m.DiskTotal})
	}
	return res, nil
}

// Logs implements sandbox.LogReader.
func (d *Driver) Logs(ctx context.Context, meta sandbox.CallMeta, ref, cursor, level string, limit int) (sandbox.LogPage, error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if level != "" {
		q.Set("level", strings.ToLower(level))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out struct {
		Logs []struct {
			Timestamp time.Time `json:"timestamp"`
			Level     string    `json:"level"`
			Message   string    `json:"message"`
		} `json:"logs"`
	}
	_, _, err := d.do(ctx, meta, "logs", http.MethodGet, "/v2/sandboxes/"+url.PathEscape(ref)+"/logs", q, nil, "", &out)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnsupported) {
			d.markUnsupported("logs")
		}
		return sandbox.LogPage{}, err
	}
	page := sandbox.LogPage{}
	for _, l := range out.Logs {
		page.Lines = append(page.Lines, sandbox.LogLine{At: l.Timestamp, Level: l.Level, Message: l.Message})
	}
	if n := len(out.Logs); n > 0 && limit > 0 && n >= limit {
		page.Next = strconv.FormatInt(out.Logs[n-1].Timestamp.UnixMilli()+1, 10)
	}
	return page, nil
}

// PortTarget implements sandbox.PortRouter: resolves the URL and headers to reach an arbitrary
// port inside a sandbox, supporting both single-endpoint SandboxURL header routing
// (E2b-Sandbox-Id + E2b-Sandbox-Port) and host-based routing (<port>-<id>.<domain>).
// When the sandbox requires private traffic auth (allowPublicTraffic: false), it attaches
// e2b-traffic-access-token so the browser never sees or handles provider tokens.
func (d *Driver) PortTarget(c sandbox.Conn, meta sandbox.CallMeta, port int, path string, websocket bool) (sandbox.PortTarget, error) {
	if strings.TrimSpace(c.Ref) == "" {
		return sandbox.PortTarget{}, errors.New("port route: empty sandbox ref")
	}
	if port <= 0 || port > 65535 {
		return sandbox.PortTarget{}, fmt.Errorf("port route: invalid port %d", port)
	}
	if port == EnvdPort {
		return sandbox.PortTarget{}, fmt.Errorf("port route: %w", sandbox.ErrReservedPort)
	}
	if path == "" {
		path = "/"
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var base string
	if d.sandbox != "" {
		base = d.sandbox
	} else {
		domain := firstNonEmpty(c.Domain, d.domain)
		base = fmt.Sprintf("https://%d-%s.%s", port, c.Ref, domain)
	}
	if websocket {
		switch {
		case strings.HasPrefix(base, "https://"):
			base = "wss://" + strings.TrimPrefix(base, "https://")
		case strings.HasPrefix(base, "http://"):
			base = "ws://" + strings.TrimPrefix(base, "http://")
		}
	}
	hdr := http.Header{}
	hdr.Set("E2b-Sandbox-Id", c.Ref)
	hdr.Set("E2b-Sandbox-Port", strconv.Itoa(port))
	if c.TrafficAccessToken != "" {
		hdr.Set("e2b-traffic-access-token", c.TrafficAccessToken)
	}
	if meta.RequestID != "" {
		hdr.Set("X-Request-Id", meta.RequestID)
	}
	if d.cfg.UserAgent != "" {
		hdr.Set("User-Agent", d.cfg.UserAgent)
	}
	var tlsCfg *tls.Config
	if d.tlsConfig != nil {
		tlsCfg = d.tlsConfig.Clone()
	}
	return sandbox.PortTarget{
		URL:       strings.TrimRight(base, "/") + path,
		Headers:   hdr,
		TLSConfig: tlsCfg,
	}, nil
}
