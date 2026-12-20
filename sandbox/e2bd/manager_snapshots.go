package main

import (
	"context"
	"log"
	"sort"
	"strings"
	"time"
)

type resolved struct {
	TemplateID string // what we report back
	Alias      string
	Image      string
	CPU, Mem   int
	Disk       int
	SnapKey    string // non-empty when the source is a snapshot
}

// parseName splits "[ns/]name[:tag]".
func parseName(s string) (ns, name, tag string) {
	s = strings.ToLower(strings.TrimSpace(s))
	ident, t, hasTag := strings.Cut(s, ":")
	if hasTag {
		tag = t
	} else {
		tag = "default"
	}
	if i := strings.LastIndex(ident, "/"); i >= 0 {
		ns, name = ident[:i], ident[i+1:]
	} else {
		name = ident
	}
	return
}

func validIdent(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func validTag(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func snapKey(templateID, tag string) string { return templateID + ":" + tag }

// findSnapshotLocked finds a snapshot build by "[ns/]name[:tag]" or "templateID[:tag]".
func (m *Manager) findSnapshotLocked(ref string) (*Snapshot, string) {
	ns, name, tag := parseName(ref)
	if ns != "" && ns != teamSlug {
		return nil, ""
	}
	for k, sn := range m.store.data.Snapshots {
		if sn.Tag != tag {
			continue
		}
		if sn.TemplateID == name || (sn.Name != "" && sn.Name == name) {
			return sn, k
		}
	}
	return nil, ""
}

func (m *Manager) resolve(templateID string) (*resolved, *APIError) {
	tmpls, err := m.cfg.Templates()
	if err != nil {
		return nil, apiErr(500, "templates unavailable")
	}
	ref := strings.TrimSpace(templateID)
	if ref == "" {
		ref = "base"
	}
	_, name, tag := parseName(ref)
	if t, ok := tmpls[name]; ok && (tag == "default" || tag == "latest") {
		r := &resolved{TemplateID: name, Alias: name, Image: t.Image, CPU: t.CPU, Mem: t.MemMB, Disk: t.DiskMB}
		return r, nil
	}
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	sn, key := m.findSnapshotLocked(ref)
	if sn == nil {
		return nil, apiErr(404, "template '%s' not found", templateID)
	}
	sn.LastUsedAt = time.Now()
	_ = m.store.saveLocked()
	alias := sn.Name
	return &resolved{TemplateID: sn.TemplateID, Alias: alias, Image: sn.Image, CPU: sn.CPU, Mem: sn.MemMB, Disk: sn.DiskMB, SnapKey: key}, nil
}

func (m *Manager) Snapshot(ctx context.Context, id, name string) (*Snapshot, *APIError) {
	var tmplID, sname, tag string
	tag = "default"
	if name != "" {
		ns, n, t := parseName(name)
		if ns != "" && ns != teamSlug {
			return nil, apiErr(400, "Invalid name: namespace must be '%s'", teamSlug)
		}
		if !validIdent(n) {
			return nil, apiErr(400, "Invalid name: %s (use lowercase letters, digits, '-' and '_')", name)
		}
		if !validTag(t) {
			return nil, apiErr(400, "Invalid tag: %s (use lowercase letters, digits, '-', '_' and '.')", t)
		}
		sname, tag = n, t
	}
	unlock := m.lock(id)
	defer unlock()
	m.store.mu.Lock()
	s, ok := m.store.data.Sandboxes[id]
	if ok && sname != "" {
		for _, sn := range m.store.data.Snapshots {
			if sn.Name == sname {
				tmplID = sn.TemplateID
				break
			}
		}
	}
	m.store.mu.Unlock()
	if !ok {
		return nil, apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id)
	}
	if s.State != "running" {
		return nil, apiErr(409, "sandbox \"%s\" is not running", id)
	}
	if tmplID == "" {
		tmplID = randID()
	}
	buildID := randID()
	repo := "e2b-snap/" + tmplID
	start := time.Now()
	imgID, err := m.docker.Commit(ctx, s.ContainerID, repo, buildID, map[string]string{labelSnapshot: tmplID, labelManaged: "1"})
	if err != nil {
		log.Printf("sandbox=%s snapshot commit: %v", id, err)
		return nil, apiErr(500, "failed to snapshot sandbox")
	}
	size, _ := m.docker.SizeRw(ctx, s.ContainerID)
	sn := &Snapshot{
		TemplateID: tmplID, Name: sname, Tag: tag, BuildID: buildID,
		Image: repo + ":" + buildID, ImageID: imgID, SourceID: id,
		CPU: s.CPU, MemMB: s.MemMB, DiskMB: s.DiskMB, SizeBytes: size,
		CreatedAt: time.Now().UTC(), LastUsedAt: time.Now().UTC(),
	}
	key := snapKey(tmplID, tag)
	m.store.mu.Lock()
	old := m.store.data.Snapshots[key]
	m.store.data.Snapshots[key] = sn
	delete(m.store.data.Evicted, key)
	_ = m.store.saveLocked()
	m.store.mu.Unlock()
	if old != nil {
		m.releaseImage(ctx, old.Image)
	}
	log.Printf("sandbox=%s snapshot=%s image=%s size=%dMiB took=%s replaced=%v", id, key, sn.Image, size>>20, time.Since(start).Round(time.Millisecond), old != nil)
	go m.enforceSnapshotCap(context.Background())
	return sn, nil
}

func (sn *Snapshot) Info() map[string]any {
	names := []string{}
	id := snapKey(sn.TemplateID, sn.Tag)
	if sn.Name != "" {
		full := teamSlug + "/" + sn.Name
		names = append(names, full)
		id = full + ":" + sn.Tag
	}
	return map[string]any{"snapshotID": id, "names": names}
}

// releaseImage removes a snapshot image now, or later if a sandbox still uses it.
func (m *Manager) releaseImage(ctx context.Context, image string) {
	m.store.mu.Lock()
	inUse := false
	for _, s := range m.store.data.Sandboxes {
		if s.Image == image {
			inUse = true
			break
		}
	}
	m.store.mu.Unlock()
	if inUse {
		m.pendingGC.Store(image, struct{}{})
		log.Printf("image=%s still used by a sandbox; removal deferred", image)
		return
	}
	if err := m.docker.RemoveImage(ctx, image); err != nil {
		m.pendingGC.Store(image, struct{}{})
		log.Printf("image=%s remove deferred: %v", image, err)
		return
	}
	m.pendingGC.Delete(image)
	log.Printf("image=%s removed", image)
}

func (m *Manager) ListSnapshots(sandboxID, name string) []*Snapshot {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	var out []*Snapshot
	var fns, fname, ftag string
	hasTag := strings.Contains(name, ":")
	if name != "" {
		fns, fname, ftag = parseName(name)
	}
	for _, sn := range m.store.data.Snapshots {
		if sandboxID != "" && sn.SourceID != sandboxID {
			continue
		}
		if name != "" {
			if fns != "" && fns != teamSlug {
				continue
			}
			if sn.Name != fname && sn.TemplateID != fname {
				continue
			}
			if hasTag && sn.Tag != ftag {
				continue
			}
		}
		cp := *sn
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// DeleteTemplate deletes every tag of a snapshot template (E2B semantics:
// DELETE /templates/{id} ignores the tag). Returns false when nothing matched.
func (m *Manager) DeleteTemplate(ctx context.Context, ref string) (bool, *APIError) {
	ns, name, _ := parseName(ref)
	if ns != "" && ns != teamSlug {
		return false, nil
	}
	tmpls, _ := m.cfg.Templates()
	if _, ok := tmpls[name]; ok {
		return false, apiErr(400, "template '%s' is a base template and cannot be deleted through the API", name)
	}
	return m.deleteSnapshots(ctx, func(sn *Snapshot) bool { return sn.TemplateID == name || (sn.Name != "" && sn.Name == name) }, "delete")
}

// DeleteTags deletes the given tags of a snapshot template.
func (m *Manager) DeleteTags(ctx context.Context, ref string, tags []string) (bool, *APIError) {
	ns, name, _ := parseName(ref)
	if ns != "" && ns != teamSlug {
		return false, nil
	}
	want := map[string]bool{}
	for _, t := range tags {
		want[strings.ToLower(strings.TrimSpace(t))] = true
	}
	return m.deleteSnapshots(ctx, func(sn *Snapshot) bool {
		return (sn.TemplateID == name || (sn.Name != "" && sn.Name == name)) && want[sn.Tag]
	}, "delete-tag")
}

func (m *Manager) deleteSnapshots(ctx context.Context, match func(*Snapshot) bool, why string) (bool, *APIError) {
	m.store.mu.Lock()
	var images []string
	for k, sn := range m.store.data.Snapshots {
		if match(sn) {
			images = append(images, sn.Image)
			delete(m.store.data.Snapshots, k)
			log.Printf("snapshot=%s removed reason=%s", k, why)
		}
	}
	if len(images) > 0 {
		_ = m.store.saveLocked()
	}
	m.store.mu.Unlock()
	for _, img := range images {
		m.releaseImage(ctx, img)
	}
	return len(images) > 0, nil
}

// enforceSnapshotCap evicts least recently used snapshot builds until the total
// is under the cap, and expires builds unused for SnapshotUnusedTTL.
func (m *Manager) enforceSnapshotCap(ctx context.Context) {
	unlock := m.lock("snapshot-cap")
	defer unlock()
	m.store.mu.Lock()
	type kv struct {
		k  string
		sn *Snapshot
	}
	var all []kv
	var total int64
	for k, sn := range m.store.data.Snapshots {
		all = append(all, kv{k, sn})
		total += sn.SizeBytes
	}
	sort.Slice(all, func(i, j int) bool { return all[i].sn.LastUsedAt.Before(all[j].sn.LastUsedAt) })
	var evict []kv
	now := time.Now()
	for _, e := range all {
		expired := m.cfg.SnapshotUnusedTTL > 0 && now.Sub(e.sn.LastUsedAt) > m.cfg.SnapshotUnusedTTL
		over := total > m.cfg.SnapshotCapBytes
		if !expired && !over {
			continue
		}
		evict = append(evict, e)
		total -= e.sn.SizeBytes
		delete(m.store.data.Snapshots, e.k)
		m.store.data.Evicted[e.k] = now
		reason := "lru-cap"
		if expired {
			reason = "unused-ttl"
		}
		log.Printf("snapshot=%s evicted reason=%s lastUsed=%s size=%dMiB", e.k, reason, e.sn.LastUsedAt.Format(time.RFC3339), e.sn.SizeBytes>>20)
	}
	if len(evict) > 0 {
		_ = m.store.saveLocked()
	}
	m.store.mu.Unlock()
	for _, e := range evict {
		m.releaseImage(ctx, e.sn.Image)
	}
}
