package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// PartRecord tracks one uploaded resumable part (up to PartSize = 16 MB).
type PartRecord struct {
	Index   int    `json:"index"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	BlobKey string `json:"blobKey"`
}

// UploadResumeKey identifies an in-progress upload that can be resumed after a disconnect.
type UploadResumeKey struct {
	WorkspaceID  string
	ProjectID    string
	FolderKey    string
	UserID       string
	Kind         string
	ManifestHash string
	TotalBytes   int64
	PartSize     int64
}

// UploadSession is the persisted state of one chunked upload.
type UploadSession struct {
	ID            string       `json:"id"`
	WorkspaceID   string       `json:"workspaceId"`
	ProjectID     string       `json:"projectId,omitempty"`
	ThreadID      string       `json:"threadId,omitempty"`
	UserID        string       `json:"userId,omitempty"`
	Kind          string       `json:"kind"`
	FolderKey     string       `json:"folderKey,omitempty"`
	ManifestHash  string       `json:"manifestHash,omitempty"`
	PartSize      int64        `json:"partSize"`
	TotalBytes    int64        `json:"totalBytes"`
	PartCount     int          `json:"partCount"`
	Parts         []PartRecord `json:"parts"`
	Status        string       `json:"status"` // uploading | complete | failed
	BlobKey       string       `json:"blobKey,omitempty"`
	ArchiveSHA256 string       `json:"archiveSha256,omitempty"`
	Summary       Summary      `json:"summary"`
	CreatedAt     time.Time    `json:"createdAt"`
	UpdatedAt     time.Time    `json:"updatedAt"`
	ExpiresAt     time.Time    `json:"expiresAt"`
}

// HasPart reports whether part index idx is already recorded with its expected size.
func (s UploadSession) HasPart(idx int) (PartRecord, bool) {
	for _, p := range s.Parts {
		if p.Index == idx {
			return p, true
		}
	}
	return PartRecord{}, false
}

// UploadStore persists resumable upload sessions (implemented by *db.DB and MemoryUploadStore).
type UploadStore interface {
	FindActiveUpload(ctx context.Context, key UploadResumeKey) (*UploadSession, error)
	CreateUpload(ctx context.Context, s UploadSession) (UploadSession, error)
	GetUpload(ctx context.Context, id string) (UploadSession, error)
	RecordUploadPart(ctx context.Context, uploadID string, part PartRecord) (UploadSession, error)
	CompleteUpload(ctx context.Context, uploadID, blobKey, archiveSHA256 string) (UploadSession, error)
	FailUpload(ctx context.Context, uploadID string) error
}

// Uploader manages resumable 16 MB chunked uploads into a blobstore.Store.
type Uploader struct {
	Blobs    blobstore.Store
	Store    UploadStore
	PartSize int64
	TTL      time.Duration
	Now      func() time.Time
}

func (u *Uploader) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now().UTC()
}

func (u *Uploader) partSize() int64 {
	if u.PartSize > 0 {
		return u.PartSize
	}
	return PartSize
}

func (u *Uploader) ttl() time.Duration {
	if u.TTL > 0 {
		return u.TTL
	}
	return 24 * time.Hour
}

// StartUploadInput describes a new or resumed chunked upload.
type StartUploadInput struct {
	WorkspaceID  string
	ProjectID    string
	ThreadID     string
	UserID       string
	Kind         string
	FolderKey    string
	ManifestHash string
	TotalBytes   int64
	Limits       Limits
	Summary      Summary
}

// Start resumes an existing incomplete upload for the same content/scope, or creates a new one.
func (u *Uploader) Start(ctx context.Context, in StartUploadInput) (UploadSession, bool, error) {
	if u.Blobs == nil || u.Store == nil {
		return UploadSession{}, false, errors.New("chunked uploader is not configured")
	}
	lim := in.Limits.Normalized()
	if in.TotalBytes < 0 || in.TotalBytes > lim.WireLimit() {
		return UploadSession{}, false, errors.New("archive exceeds transfer limit")
	}
	ps := u.partSize()
	partCount := int((in.TotalBytes + ps - 1) / ps)
	if partCount == 0 {
		partCount = 1
	}
	if in.ManifestHash != "" {
		existing, err := u.Store.FindActiveUpload(ctx, UploadResumeKey{
			WorkspaceID:  in.WorkspaceID,
			ProjectID:    in.ProjectID,
			FolderKey:    in.FolderKey,
			UserID:       in.UserID,
			Kind:         in.Kind,
			ManifestHash: in.ManifestHash,
			TotalBytes:   in.TotalBytes,
			PartSize:     ps,
		})
		if err != nil {
			return UploadSession{}, false, err
		}
		if existing != nil && existing.Status == "uploading" && existing.ExpiresAt.After(u.now()) {
			// Verify each recorded part blob still exists in the blob store.
			var valid []PartRecord
			for _, p := range existing.Parts {
				if ok, err := u.Blobs.Exists(ctx, p.BlobKey); err == nil && ok {
					valid = append(valid, p)
				}
			}
			existing.Parts = valid
			return *existing, true, nil
		}
	}
	now := u.now()
	uploadID := "csu_" + uuid.NewString()
	// Pre-assign the final blob key on the upload row so a concurrent retention sweep protects
	// finalKey in ActiveCloudSyncBlobKeys before the first byte of assembly is written.
	finalKey := fmt.Sprintf("cloud-sync/archives/%s/%s-%s", safeKeySeg(in.WorkspaceID), in.Kind, uploadID)
	sess := UploadSession{
		ID:           uploadID,
		WorkspaceID:  in.WorkspaceID,
		ProjectID:    in.ProjectID,
		ThreadID:     in.ThreadID,
		UserID:       in.UserID,
		Kind:         in.Kind,
		FolderKey:    in.FolderKey,
		ManifestHash: in.ManifestHash,
		PartSize:     ps,
		TotalBytes:   in.TotalBytes,
		PartCount:    partCount,
		Parts:        []PartRecord{},
		Status:       "uploading",
		BlobKey:      finalKey,
		Summary:      in.Summary,
		CreatedAt:    now,
		UpdatedAt:    now,
		ExpiresAt:    now.Add(u.ttl()),
	}
	created, err := u.Store.CreateUpload(ctx, sess)
	return created, false, err
}

// ExpectedPartSize returns the exact byte length required for part index idx.
func (s UploadSession) ExpectedPartSize(idx int) int64 {
	if idx < 0 || idx >= s.PartCount {
		return -1
	}
	start := int64(idx) * s.PartSize
	rem := s.TotalBytes - start
	if rem < 0 {
		return 0
	}
	if rem > s.PartSize {
		return s.PartSize
	}
	return rem
}

// PutPart stores one part (<= PartSize) in the blob store and records its checksum.
func (u *Uploader) PutPart(ctx context.Context, uploadID string, idx int, r io.Reader) (PartRecord, error) {
	sess, err := u.Store.GetUpload(ctx, uploadID)
	if err != nil {
		return PartRecord{}, err
	}
	if sess.Status != "uploading" {
		return PartRecord{}, fmt.Errorf("upload %s is %s", uploadID, sess.Status)
	}
	wantSize := sess.ExpectedPartSize(idx)
	if wantSize < 0 {
		return PartRecord{}, fmt.Errorf("part index %d out of range [0,%d)", idx, sess.PartCount)
	}
	partKey := fmt.Sprintf("cloud-sync/uploads/%s/part-%05d", uploadID, idx)
	h := sha256.New()
	limited := io.LimitReader(r, wantSize+1)
	written, err := u.Blobs.Put(ctx, partKey, io.TeeReader(limited, h))
	if err != nil {
		return PartRecord{}, err
	}
	if written != wantSize {
		_ = u.Blobs.Delete(ctx, partKey)
		return PartRecord{}, fmt.Errorf("part %d size %d != expected %d", idx, written, wantSize)
	}
	rec := PartRecord{
		Index:   idx,
		Size:    written,
		SHA256:  hex.EncodeToString(h.Sum(nil)),
		BlobKey: partKey,
	}
	if _, err := u.Store.RecordUploadPart(ctx, uploadID, rec); err != nil {
		return PartRecord{}, err
	}
	return rec, nil
}

// Complete verifies every part is present, streams them sequentially into finalKey, verifies
// the assembled sha256 (when expectedSHA256 != ""), marks the upload complete, and deletes
// temporary part blobs.
func (u *Uploader) Complete(ctx context.Context, uploadID, finalKey, expectedSHA256 string) (UploadSession, error) {
	sess, err := u.Store.GetUpload(ctx, uploadID)
	if err != nil {
		return UploadSession{}, err
	}
	if sess.Status == "complete" {
		return sess, nil
	}
	if sess.Status != "uploading" {
		return UploadSession{}, fmt.Errorf("upload %s is %s", uploadID, sess.Status)
	}
	byIdx := make(map[int]PartRecord, len(sess.Parts))
	for _, p := range sess.Parts {
		byIdx[p.Index] = p
	}
	ordered := make([]PartRecord, sess.PartCount)
	for i := 0; i < sess.PartCount; i++ {
		p, ok := byIdx[i]
		if !ok {
			return UploadSession{}, fmt.Errorf("missing upload part %d of %d", i, sess.PartCount)
		}
		ordered[i] = p
	}

	// Stream parts sequentially through a pipe so only one part is open at a time.
	if finalKey == "" {
		finalKey = sess.BlobKey
	}
	if finalKey == "" {
		finalKey = fmt.Sprintf("cloud-sync/archives/%s/%s-%s", safeKeySeg(sess.WorkspaceID), sess.Kind, sess.ID)
	}
	pr, pw := io.Pipe()
	totalHash := sha256.New()
	writeErrCh := make(chan error, 1)
	go func() {
		var werr error
		defer func() {
			if werr != nil {
				_ = pw.CloseWithError(werr)
			} else {
				_ = pw.Close()
			}
			writeErrCh <- werr
		}()
		for _, p := range ordered {
			rc, err := u.Blobs.Get(ctx, p.BlobKey)
			if err != nil {
				werr = fmt.Errorf("read part %d: %w", p.Index, err)
				return
			}
			partHash := sha256.New()
			n, cerr := io.Copy(io.MultiWriter(pw, totalHash, partHash), rc)
			_ = rc.Close()
			if cerr != nil {
				werr = fmt.Errorf("stream part %d: %w", p.Index, cerr)
				return
			}
			if n != p.Size || hex.EncodeToString(partHash.Sum(nil)) != p.SHA256 {
				werr = fmt.Errorf("part %d corrupted", p.Index)
				return
			}
		}
	}()

	written, putErr := u.Blobs.Put(ctx, finalKey, pr)
	_ = pr.Close()
	writeErr := <-writeErrCh
	if putErr != nil {
		_ = u.Blobs.Delete(ctx, finalKey)
		if writeErr != nil {
			return UploadSession{}, writeErr
		}
		return UploadSession{}, putErr
	}
	if writeErr != nil {
		_ = u.Blobs.Delete(ctx, finalKey)
		return UploadSession{}, writeErr
	}
	gotSHA := hex.EncodeToString(totalHash.Sum(nil))
	if written != sess.TotalBytes {
		_ = u.Blobs.Delete(ctx, finalKey)
		return UploadSession{}, fmt.Errorf("assembled size %d != expected %d", written, sess.TotalBytes)
	}
	if expectedSHA256 != "" && gotSHA != expectedSHA256 {
		_ = u.Blobs.Delete(ctx, finalKey)
		return UploadSession{}, fmt.Errorf("archive sha256 mismatch")
	}

	done, err := u.Store.CompleteUpload(ctx, uploadID, finalKey, gotSHA)
	if err != nil {
		_ = u.Blobs.Delete(ctx, finalKey)
		return UploadSession{}, err
	}
	// Clean up part blobs best-effort now that the assembled archive is stored.
	for _, p := range ordered {
		_ = u.Blobs.Delete(ctx, p.BlobKey)
	}
	return done, nil
}

// PullRequest asks the server to pull an archive from a connected node via resumable parts.
type PullRequest struct {
	WorkspaceID string
	ProjectID   string
	ThreadID    string
	UserID      string
	FolderKey   string
	FinalKey    string // blob key for the assembled archive (auto-generated if empty)
	NodeReq     Request
	// ReuseExisting, when set, checks if an identical manifestHash already exists in the blob
	// store; returning a non-empty blobKey skips transferring any parts over the wire.
	ReuseExisting func(manifestHash string) (blobKey, sha256 string, ok bool)
	// OnProgress reports percentage (0-100) while parts are transferred.
	OnProgress func(pct int)
}

// PullResult is the outcome of PullFromNode.
type PullResult struct {
	BlobKey       string
	ArchiveSHA256 string
	ArchiveBytes  int64
	Summary       Summary
	OverCap       bool
	Empty         bool
	Reused        bool
	ResumedParts  int
	UploadedParts int
}

// PullFromNode runs pack on a node and streams its archive into the blob store in resumable
// PartSize (16 MB) parts. If the transfer is interrupted after some parts are saved, a follow-up
// call for the same manifest resumes from the first missing part without re-transferring saved ones.
func PullFromNode(ctx context.Context, call Call, uploader *Uploader, req PullRequest) (*PullResult, error) {
	packReq := req.NodeReq
	packReq.Action = "pack"
	packReq.Limits = packReq.Limits.Normalized()

	resp, err := call(ctx, packReq)
	if err != nil {
		return nil, err
	}
	if resp.Summary.Over != "" {
		return &PullResult{Summary: resp.Summary, OverCap: true}, nil
	}
	if resp.ID == "" {
		return &PullResult{Summary: resp.Summary, Empty: true}, nil
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = call(cctx, Request{Action: "close", ID: resp.ID})
		cancel()
	}()

	if req.ReuseExisting != nil && resp.Summary.ManifestHash != "" {
		if existingKey, existingSHA, ok := req.ReuseExisting(resp.Summary.ManifestHash); ok && existingKey != "" {
			return &PullResult{
				BlobKey:       existingKey,
				ArchiveSHA256: existingSHA,
				ArchiveBytes:  resp.Size,
				Summary:       resp.Summary,
				Reused:        true,
			}, nil
		}
	}

	sess, _, err := uploader.Start(ctx, StartUploadInput{
		WorkspaceID:  req.WorkspaceID,
		ProjectID:    req.ProjectID,
		ThreadID:     req.ThreadID,
		UserID:       req.UserID,
		Kind:         packReq.Kind,
		FolderKey:    req.FolderKey,
		ManifestHash: resp.Summary.ManifestHash,
		TotalBytes:   resp.Size,
		Limits:       packReq.Limits,
		Summary:      resp.Summary,
	})
	if err != nil {
		return nil, err
	}

	res := &PullResult{
		ArchiveBytes: resp.Size,
		Summary:      resp.Summary,
	}
	var transferred int64
	for partIdx := 0; partIdx < sess.PartCount; partIdx++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		wantLen := sess.ExpectedPartSize(partIdx)
		if existing, ok := sess.HasPart(partIdx); ok && existing.Size == wantLen {
			res.ResumedParts++
			transferred += wantLen
			if req.OnProgress != nil && resp.Size > 0 {
				req.OnProgress(min(99, int(transferred*100/resp.Size)))
			}
			continue
		}
		// Spool this <= 16 MB part to a temp file so large transfers keep heap usage flat.
		partFile, err := os.CreateTemp("", "cloud-part-*")
		if err != nil {
			return nil, err
		}
		startOff := int64(partIdx) * sess.PartSize
		endOff := startOff + wantLen
		var copyErr error
		for pos := startOff; pos < endOff; {
			chunkResp, rerr := call(ctx, Request{Action: "read", ID: resp.ID, Offset: pos})
			if rerr != nil {
				copyErr = rerr
				break
			}
			data := chunkResp.Data
			if int64(len(data)) > endOff-pos {
				data = data[:endOff-pos]
			}
			if len(data) == 0 {
				copyErr = io.ErrUnexpectedEOF
				break
			}
			if _, werr := partFile.Write(data); werr != nil {
				copyErr = werr
				break
			}
			pos += int64(len(data))
			transferred += int64(len(data))
			if req.OnProgress != nil && resp.Size > 0 {
				req.OnProgress(min(99, int(transferred*100/resp.Size)))
			}
		}
		if copyErr != nil {
			_ = partFile.Close()
			_ = os.Remove(partFile.Name())
			return nil, copyErr
		}
		if _, serr := partFile.Seek(0, io.SeekStart); serr != nil {
			_ = partFile.Close()
			_ = os.Remove(partFile.Name())
			return nil, serr
		}
		_, perr := uploader.PutPart(ctx, sess.ID, partIdx, partFile)
		_ = partFile.Close()
		_ = os.Remove(partFile.Name())
		if perr != nil {
			return nil, perr
		}
		res.UploadedParts++
	}

	finalKey := req.FinalKey
	if finalKey == "" {
		finalKey = sess.BlobKey
	}
	done, err := uploader.Complete(ctx, sess.ID, finalKey, resp.ArchiveSHA256)
	if err != nil {
		return nil, err
	}
	if req.OnProgress != nil {
		req.OnProgress(100)
	}
	res.BlobKey = done.BlobKey
	res.ArchiveSHA256 = done.ArchiveSHA256
	return res, nil
}

// PushToNode streams primaryKey (and optional secondaryKey with Original=true) from blobs
// to a connected node and runs finish (restore, overlay, or apply).
func PushToNode(ctx context.Context, call Call, blobs blobstore.Store, primaryKey, secondaryKey string, req Request) (Response, error) {
	req.Action = "receive"
	req.Limits = req.Limits.Normalized()
	start, err := call(ctx, req)
	if err != nil {
		return Response{}, err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = call(cctx, Request{Action: "close", ID: start.ID})
		cancel()
	}()
	streamBlob := func(key string, secondary bool) error {
		rc, err := blobs.Get(ctx, key)
		if err != nil {
			return err
		}
		defer rc.Close()
		buf := make([]byte, FrameSize)
		var off int64
		for {
			n, rerr := rc.Read(buf)
			if n > 0 {
				if _, werr := call(ctx, Request{
					Action:   "write",
					ID:       start.ID,
					Offset:   off,
					Original: secondary,
					Data:     append([]byte(nil), buf[:n]...),
				}); werr != nil {
					return werr
				}
				off += int64(n)
			}
			if rerr == io.EOF {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	}
	if err := streamBlob(primaryKey, false); err != nil {
		return Response{}, err
	}
	if secondaryKey != "" {
		if err := streamBlob(secondaryKey, true); err != nil {
			return Response{}, err
		}
	}
	return call(ctx, Request{Action: "finish", ID: start.ID})
}

func safeKeySeg(s string) string {
	if s == "" {
		return "default"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

// MemoryUploadStore is an in-memory UploadStore for unit tests and memStore coordinators.
type MemoryUploadStore struct {
	mu      sync.Mutex
	uploads map[string]UploadSession
}

func NewMemoryUploadStore() *MemoryUploadStore {
	return &MemoryUploadStore{uploads: map[string]UploadSession{}}
}

func (m *MemoryUploadStore) FindActiveUpload(_ context.Context, key UploadResumeKey) (*UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.uploads {
		if s.Status == "uploading" &&
			s.WorkspaceID == key.WorkspaceID &&
			s.ProjectID == key.ProjectID &&
			s.FolderKey == key.FolderKey &&
			s.UserID == key.UserID &&
			s.Kind == key.Kind &&
			s.ManifestHash == key.ManifestHash &&
			s.TotalBytes == key.TotalBytes &&
			s.PartSize == key.PartSize {
			cp := s
			cp.Parts = append([]PartRecord(nil), s.Parts...)
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryUploadStore) CreateUpload(_ context.Context, s UploadSession) (UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := s
	cp.Parts = append([]PartRecord(nil), s.Parts...)
	m.uploads[s.ID] = cp
	return cp, nil
}

func (m *MemoryUploadStore) GetUpload(_ context.Context, id string) (UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.uploads[id]
	if !ok {
		return UploadSession{}, errors.New("upload not found")
	}
	cp := s
	cp.Parts = append([]PartRecord(nil), s.Parts...)
	return cp, nil
}

func (m *MemoryUploadStore) RecordUploadPart(_ context.Context, uploadID string, part PartRecord) (UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.uploads[uploadID]
	if !ok {
		return UploadSession{}, errors.New("upload not found")
	}
	found := false
	for i := range s.Parts {
		if s.Parts[i].Index == part.Index {
			s.Parts[i] = part
			found = true
			break
		}
	}
	if !found {
		s.Parts = append(s.Parts, part)
		sort.Slice(s.Parts, func(i, j int) bool { return s.Parts[i].Index < s.Parts[j].Index })
	}
	s.UpdatedAt = time.Now().UTC()
	m.uploads[uploadID] = s
	cp := s
	cp.Parts = append([]PartRecord(nil), s.Parts...)
	return cp, nil
}

func (m *MemoryUploadStore) CompleteUpload(_ context.Context, uploadID, blobKey, sha string) (UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.uploads[uploadID]
	if !ok {
		return UploadSession{}, errors.New("upload not found")
	}
	s.Status = "complete"
	s.BlobKey = blobKey
	s.ArchiveSHA256 = sha
	s.UpdatedAt = time.Now().UTC()
	m.uploads[uploadID] = s
	return s, nil
}

func (m *MemoryUploadStore) FailUpload(_ context.Context, uploadID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.uploads[uploadID]; ok {
		s.Status = "failed"
		s.UpdatedAt = time.Now().UTC()
		m.uploads[uploadID] = s
	}
	return nil
}
