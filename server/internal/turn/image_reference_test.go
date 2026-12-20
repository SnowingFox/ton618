package turn_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-87 regression tests: an uploaded image travels as a reference (blobId, or the compact
// /api/threads/{id}/attachments/{attId} URL the transcript stores) and must be hydrated from
// blobstore into inline bytes on every path that builds a turn, before any harness or older
// draining server sees it. None of them may hit "illegal base64 data at input byte 21".

var tinyPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

const imgThread = "187211d8-0368-4878-8c48-c4449ed9c2eb"

// blobMemStore adds the uploaded-attachment lookups the coordinator uses to memStore.
type blobMemStore struct {
	*memStore
	uploads map[string]protocol.UploadedAttachment
	// byThreadAttID maps "threadID/attID" to an uploaded blob id (what the transcript stored).
	byThreadAttID map[string]string
	// inlineByThreadAttID maps "threadID/attID" to an inline data URL an older turn kept.
	inlineByThreadAttID map[string]string
}

func (s *blobMemStore) GetUploadedAttachment(_ context.Context, id string) (protocol.UploadedAttachment, error) {
	if r, ok := s.uploads[id]; ok {
		return r, nil
	}
	return protocol.UploadedAttachment{}, errors.New("not found")
}

func (s *blobMemStore) GetThreadUploadedAttachment(_ context.Context, threadID, attID string) (protocol.UploadedAttachment, error) {
	if id, ok := s.byThreadAttID[threadID+"/"+attID]; ok {
		return s.uploads[id], nil
	}
	return protocol.UploadedAttachment{}, errors.New("not found")
}

func (s *blobMemStore) GetThreadAttachmentDataURL(_ context.Context, threadID, attID string) (string, string, error) {
	if d, ok := s.inlineByThreadAttID[threadID+"/"+attID]; ok {
		return d, "image/png", nil
	}
	return "", "", errors.New("not found")
}

// imageCaptureRunner records the attachments every turn and steer hands to the harness.
type imageCaptureRunner struct {
	mu      sync.Mutex
	starts  [][]protocol.TurnAttachment
	steers  [][]protocol.TurnAttachment
	release chan struct{}
	started chan struct{}
}

func (r *imageCaptureRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *imageCaptureRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	// What a real harness does first: turn every image into bytes.
	if _, err := harness.BuildClaudeUserContent(req.Prompt, req.Attachments); err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.starts = append(r.starts, req.Attachments)
	r.mu.Unlock()
	t := &imageCaptureTurn{r: r, done: make(chan struct{})}
	go func() {
		if r.release != nil {
			<-r.release
		}
		close(t.done)
	}()
	if r.started != nil {
		select {
		case r.started <- struct{}{}:
		default:
		}
	}
	return t, nil
}

type imageCaptureTurn struct {
	r    *imageCaptureRunner
	done chan struct{}
}

func (t *imageCaptureTurn) Steer(context.Context, string) error { return nil }
func (t *imageCaptureTurn) Cancel(context.Context) error        { return nil }
func (t *imageCaptureTurn) Wait() (*harness.TurnOutcome, error) {
	<-t.done
	return &harness.TurnOutcome{StopReason: "end_turn"}, nil
}
func (t *imageCaptureTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	if _, err := harness.BuildClaudeUserContent(in.Text, in.Attachments); err != nil {
		return harness.SteerReceipt{}, err
	}
	t.r.mu.Lock()
	t.r.steers = append(t.r.steers, in.Attachments)
	t.r.mu.Unlock()
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "queued"}, nil
}
func (t *imageCaptureTurn) CancelSteer(context.Context, string) error { return nil }

// drainingPeer stands in for an older server process still running the turn after a hot reload.
// Like a pre-TON-85 build, it base64-decodes every image it receives.
type drainingPeer struct {
	mu      sync.Mutex
	steered [][]protocol.TurnAttachment
	btw     [][]protocol.TurnAttachment
}

func (p *drainingPeer) ActiveTurnID(string) string { return "peer-turn" }
func (p *drainingPeer) DrainingTurnCount() int     { return 1 }
func (p *drainingPeer) SteerTurn(_ context.Context, _ string, _ string, atts []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	for _, a := range atts {
		if a.Kind == "image" && !strings.HasPrefix(a.DataURL, "data:") {
			return protocol.SteerReceipt{}, errors.New("old peer: invalid image attachment: invalid base64 image data: illegal base64 data at input byte 21")
		}
	}
	p.mu.Lock()
	p.steered = append(p.steered, atts)
	p.mu.Unlock()
	return protocol.SteerReceipt{SteerID: "peer-steer", TurnID: "peer-turn", Status: "queued"}, nil
}
func (p *drainingPeer) CancelSteer(context.Context, string, string) error { return nil }
func (p *drainingPeer) CancelTurn(context.Context, string) error          { return nil }
func (p *drainingPeer) DecideApproval(context.Context, string, string, protocol.ApprovalDecision) error {
	return nil
}
func (p *drainingPeer) AnswerQuestion(context.Context, string, string, protocol.QuestionAnswers, bool) error {
	return nil
}
func (p *drainingPeer) StopTask(context.Context, string, string) error { return nil }
func (p *drainingPeer) AskBtw(_ context.Context, _ string, q string, atts []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	for _, a := range atts {
		if a.Kind == "image" && !strings.HasPrefix(a.DataURL, "data:") {
			return protocol.BtwAnswer{}, errors.New("old peer: illegal base64 data at input byte 21")
		}
	}
	p.mu.Lock()
	p.btw = append(p.btw, atts)
	p.mu.Unlock()
	return protocol.BtwAnswer{Question: q, Answer: "a blue circle on red"}, nil
}
func (p *drainingPeer) GetContextUsage(context.Context, string) (*protocol.ThreadContextUsage, error) {
	return nil, errors.New("unsupported")
}

func newImageRefFixture(t *testing.T) (*blobMemStore, *turn.Coordinator, *imageCaptureRunner) {
	t.Helper()
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blobs.Put(ctx, "attachments/default/att-blob-1", bytes.NewReader(tinyPNG)); err != nil {
		t.Fatal(err)
	}
	store := &blobMemStore{
		memStore: newMemStore(),
		uploads: map[string]protocol.UploadedAttachment{
			"att-blob-1": {ID: "att-blob-1", WorkspaceID: "default", BlobKey: "attachments/default/att-blob-1", Filename: "image.png", MimeType: "image/png", SizeBytes: int64(len(tinyPNG)), ThreadID: imgThread},
		},
		byThreadAttID:       map[string]string{imgThread + "/att-client-1": "att-blob-1"},
		inlineByThreadAttID: map[string]string{imgThread + "/att-old-inline": "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG)},
	}
	store.threads[imgThread] = protocol.Thread{
		ID: imgThread, WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp",
		Title: "img", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	}
	runner := &imageCaptureRunner{started: make(chan struct{}, 4)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetBlobStore(blobs)
	return store, coord, runner
}

func compactRef() protocol.TurnAttachment {
	// What the transcript stores for an uploaded image, and what a client re-sending a stored
	// message (or one that lost blobId) sends back: no blobId, dataUrl = the compact URL.
	return protocol.TurnAttachment{
		ID: "att-client-1", Kind: "image", Name: "image.png", MimeType: "image/png",
		DataURL: "/api/threads/" + imgThread + "/attachments/att-client-1",
	}
}

func blobRef() protocol.TurnAttachment {
	sz := int64(len(tinyPNG))
	return protocol.TurnAttachment{
		ID: "att-client-2", Kind: "image", Name: "image.png", MimeType: "image/png", BlobID: "att-blob-1",
		DataURL: "/api/threads/" + imgThread + "/attachments/att-client-2", Size: &sz,
	}
}

func assertInline(t *testing.T, where string, atts []protocol.TurnAttachment) {
	t.Helper()
	if len(atts) == 0 {
		t.Fatalf("%s: no attachments reached the harness", where)
	}
	for _, a := range atts {
		if a.Kind != "image" {
			continue
		}
		if !strings.HasPrefix(a.DataURL, "data:image/png;base64,") {
			t.Fatalf("%s: image reached the harness without inline bytes: %q", where, a.DataURL)
		}
		img, err := harness.DecodeImageAttachment(a)
		if err != nil || !bytes.Equal(img.Bytes, tinyPNG) {
			t.Fatalf("%s: decoded image mismatch: err=%v", where, err)
		}
	}
}

func TestImageReferencesHydratedOnStartTurn(t *testing.T) {
	ctx := context.Background()
	store, coord, runner := newImageRefFixture(t)
	for _, tc := range []struct {
		name string
		atts []protocol.TurnAttachment
	}{
		{"blobId", []protocol.TurnAttachment{blobRef()}},
		{"compact URL without blobId", []protocol.TurnAttachment{compactRef()}},
		{"older inline image by id", []protocol.TurnAttachment{{ID: "att-old-inline", Kind: "image", Name: "old.png", MimeType: "image/png", DataURL: "/api/threads/" + imgThread + "/attachments/att-old-inline"}}},
	} {
		before := len(runner.starts)
		rec, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{Message: "describe", Attachments: tc.atts})
		if err != nil {
			t.Fatalf("%s: StartTurn: %v", tc.name, err)
		}
		if err := coord.WaitThreadIdle(ctx, imgThread); err != nil {
			t.Fatal(err)
		}
		if got, _ := store.GetTurn(ctx, rec.ID); got.Status == protocol.TurnStatusFailed {
			t.Fatalf("%s: turn failed: %s", tc.name, got.ErrorMessage)
		}
		runner.mu.Lock()
		if len(runner.starts) != before+1 {
			runner.mu.Unlock()
			t.Fatalf("%s: harness never started", tc.name)
		}
		got := runner.starts[len(runner.starts)-1]
		runner.mu.Unlock()
		assertInline(t, "StartTurn/"+tc.name, got)
		// The stored turn keeps the compact reference, never hydrated base64.
		stored, _ := store.GetTurn(ctx, rec.ID)
		for _, a := range stored.Attachments {
			if a.Kind == "image" && strings.HasPrefix(a.DataURL, "data:") && tc.name != "older inline image by id" {
				t.Fatalf("%s: hydrated bytes leaked into the stored turn", tc.name)
			}
		}
	}
}

func TestUnresolvableImageReferenceFailsClearly(t *testing.T) {
	ctx := context.Background()
	store, coord, _ := newImageRefFixture(t)
	missing := protocol.TurnAttachment{ID: "nope", Kind: "image", Name: "image.png", MimeType: "image/png", DataURL: "blob:http://127.0.0.1:5178/abc"}
	rec, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{Message: "describe", Attachments: []protocol.TurnAttachment{missing}})
	if err != nil {
		if strings.Contains(err.Error(), "base64") {
			t.Fatalf("StartTurn leaked a base64 error: %v", err)
		}
		return
	}
	_ = coord.WaitThreadIdle(ctx, imgThread)
	got, _ := store.GetTurn(ctx, rec.ID)
	if got.Status != protocol.TurnStatusFailed || !strings.Contains(got.ErrorMessage, "could not be loaded") || strings.Contains(got.ErrorMessage, "base64") {
		t.Fatalf("turn = %s %q, want a failed turn saying the image could not be loaded", got.Status, got.ErrorMessage)
	}
}

func TestImageReferencesHydratedOnSteerAndQueuedSend(t *testing.T) {
	ctx := context.Background()
	_, coord, runner := newImageRefFixture(t)
	runner.release = make(chan struct{})
	if _, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{Message: "long task"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never started")
	}

	// Steer with a blobId, then with a compact URL (no blobId).
	for _, att := range []protocol.TurnAttachment{blobRef(), compactRef()} {
		if _, err := coord.SteerTurnWithAttachments(ctx, imgThread, "look at this", []protocol.TurnAttachment{att}); err != nil {
			t.Fatalf("steer %s: %v", att.ID, err)
		}
	}
	// A send while the turn is live routes into it as a steer (queued send).
	res, err := coord.SendOrSteer(ctx, imgThread, turn.StartTurnInput{Message: "and this", Attachments: []protocol.TurnAttachment{compactRef()}})
	if err != nil || res.Steer == nil {
		t.Fatalf("SendOrSteer = %+v, %v; want a steer", res, err)
	}
	runner.mu.Lock()
	steers := append([][]protocol.TurnAttachment(nil), runner.steers...)
	runner.mu.Unlock()
	if len(steers) != 3 {
		t.Fatalf("steers reached the harness = %d, want 3", len(steers))
	}
	for i, s := range steers {
		assertInline(t, "steer", s)
		_ = i
	}
	close(runner.release)
	_ = coord.WaitThreadIdle(ctx, imgThread)
}

// The reported bug: after a hot reload the turn lives on a draining older server process, which
// base64-decodes every image. A steer (or /btw) forwarded to it must carry inline bytes.
func TestImageReferencesHydratedBeforeDrainingPeer(t *testing.T) {
	ctx := context.Background()
	_, coord, _ := newImageRefFixture(t)
	peer := &drainingPeer{}
	coord.SetPeerProxy(peer)

	if _, err := coord.SteerTurnWithAttachments(ctx, imgThread, "steer with image", []protocol.TurnAttachment{blobRef()}); err != nil {
		t.Fatalf("steer forwarded to draining peer: %v", err)
	}
	if _, err := coord.SteerTurnWithAttachments(ctx, imgThread, "steer with stored image", []protocol.TurnAttachment{compactRef()}); err != nil {
		t.Fatalf("steer (compact URL) forwarded to draining peer: %v", err)
	}
	res, err := coord.SendOrSteer(ctx, imgThread, turn.StartTurnInput{Message: "send while draining", Attachments: []protocol.TurnAttachment{blobRef()}})
	if err != nil || res.Steer == nil {
		t.Fatalf("SendOrSteer to draining peer = %+v, %v", res, err)
	}
	ans, err := coord.AskBtw(ctx, imgThread, "what is this?", []protocol.TurnAttachment{blobRef()})
	if err != nil || ans.Answer == "" {
		t.Fatalf("AskBtw via draining peer = %+v, %v", ans, err)
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	if len(peer.steered) != 3 || len(peer.btw) != 1 {
		t.Fatalf("peer received %d steers, %d btw; want 3 and 1", len(peer.steered), len(peer.btw))
	}
	for _, s := range peer.steered {
		assertInline(t, "draining peer steer", s)
	}
	assertInline(t, "draining peer btw", peer.btw[0])
}

func TestImageReferencesHydratedOnEdit(t *testing.T) {
	ctx := context.Background()
	store, coord, runner := newImageRefFixture(t)
	stored := blobRef()
	rec, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{Message: "first", Attachments: []protocol.TurnAttachment{stored}})
	if err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(ctx, imgThread)

	for _, kept := range []protocol.TurnAttachment{
		// The edit dialog's stub for a kept image (no bytes).
		{ID: stored.ID, Kind: "image", Name: stored.Name, MimeType: stored.MimeType},
		// An older client that re-sent the compact URL it displayed, without blobId.
		{ID: stored.ID, Kind: "image", Name: stored.Name, MimeType: stored.MimeType, DataURL: stored.DataURL},
	} {
		turns, _ := store.ListTurns(ctx, imgThread)
		target := turns[len(turns)-1]
		edited, err := coord.EditTurn(ctx, imgThread, target.ID, "edited", turn.StartTurnInput{
			Attachments: []protocol.TurnAttachment{kept}, AttachmentsProvided: true,
		})
		if err != nil {
			t.Fatalf("EditTurn: %v", err)
		}
		_ = coord.WaitThreadIdle(ctx, imgThread)
		if got, _ := store.GetTurn(ctx, edited.ID); got.Status == protocol.TurnStatusFailed {
			t.Fatalf("edited turn failed: %s", got.ErrorMessage)
		}
		runner.mu.Lock()
		last := runner.starts[len(runner.starts)-1]
		runner.mu.Unlock()
		assertInline(t, "EditTurn", last)
		if got, _ := store.GetTurn(ctx, edited.ID); len(got.Attachments) != 1 || got.Attachments[0].BlobID != "att-blob-1" {
			t.Fatalf("edited turn lost the blob reference: %+v", got.Attachments)
		}
	}
	_ = rec
}

func TestHydrationRefusesForeignThreadAndOtherUserDraftBlobs(t *testing.T) {
	ctx := context.Background()
	store, coord, runner := newImageRefFixture(t)

	// Add blobs: one bound to another thread, one unattached draft owned by bob, one draft owned by alice.
	store.uploads["att-other-thread"] = protocol.UploadedAttachment{
		ID: "att-other-thread", WorkspaceID: "default", UserID: "user-alice",
		BlobKey: "attachments/default/att-blob-1", Filename: "other.png", MimeType: "image/png",
		SizeBytes: int64(len(tinyPNG)), ThreadID: "thr-other",
	}
	store.uploads["att-bob-draft"] = protocol.UploadedAttachment{
		ID: "att-bob-draft", WorkspaceID: "default", UserID: "user-bob",
		BlobKey: "attachments/default/att-blob-1", Filename: "bob.png", MimeType: "image/png",
		SizeBytes: int64(len(tinyPNG)),
	}
	store.uploads["att-bob-file"] = protocol.UploadedAttachment{
		ID: "att-bob-file", WorkspaceID: "default", UserID: "user-bob",
		BlobKey: "attachments/default/att-blob-1", Filename: "secret.pdf", MimeType: "application/pdf",
		SizeBytes: int64(len(tinyPNG)),
	}
	store.uploads["att-alice-draft"] = protocol.UploadedAttachment{
		ID: "att-alice-draft", WorkspaceID: "default", UserID: "user-alice",
		BlobKey: "attachments/default/att-blob-1", Filename: "alice.png", MimeType: "image/png",
		SizeBytes: int64(len(tinyPNG)),
	}

	sz := int64(len(tinyPNG))
	denied := []struct {
		name string
		att  protocol.TurnAttachment
	}{
		{"other-thread image", protocol.TurnAttachment{ID: "a1", BlobID: "att-other-thread", Kind: "image", Name: "other.png", MimeType: "image/png", Size: &sz}},
		{"bob-draft image", protocol.TurnAttachment{ID: "a2", BlobID: "att-bob-draft", Kind: "image", Name: "bob.png", MimeType: "image/png", Size: &sz}},
		{"bob-draft file", protocol.TurnAttachment{ID: "a3", BlobID: "att-bob-file", Kind: "file", Name: "secret.pdf", MimeType: "application/pdf", Size: &sz}},
	}
	for _, tc := range denied {
		rec, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{
			Message: "leak?", UserID: "user-alice", Attachments: []protocol.TurnAttachment{tc.att},
		})
		if err != nil {
			t.Fatalf("%s StartTurn: %v", tc.name, err)
		}
		_ = coord.WaitThreadIdle(ctx, imgThread)
		got, _ := store.GetTurn(ctx, rec.ID)
		if got.Status != protocol.TurnStatusFailed || got.ErrorCode != "invalid_attachment" {
			t.Fatalf("%s: expected failed/invalid_attachment, got status=%s code=%q msg=%q", tc.name, got.Status, got.ErrorCode, got.ErrorMessage)
		}
	}
	runner.mu.Lock()
	if len(runner.starts) != 0 {
		t.Fatalf("denied blobs must never reach the harness, got %d starts", len(runner.starts))
	}
	runner.mu.Unlock()

	// Alice's own draft hydrates cleanly.
	okRec, err := coord.StartTurn(ctx, imgThread, turn.StartTurnInput{
		Message: "own draft", UserID: "user-alice",
		Attachments: []protocol.TurnAttachment{{ID: "a4", BlobID: "att-alice-draft", Kind: "image", Name: "alice.png", MimeType: "image/png", Size: &sz}},
	})
	if err != nil {
		t.Fatalf("alice own draft StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(ctx, imgThread)
	if got, _ := store.GetTurn(ctx, okRec.ID); got.Status == protocol.TurnStatusFailed {
		t.Fatalf("alice own draft should hydrate cleanly, failed: %s", got.ErrorMessage)
	}
	runner.mu.Lock()
	if len(runner.starts) != 1 {
		t.Fatalf("expected 1 hydrated harness start, got %d", len(runner.starts))
	}
	assertInline(t, "alice own draft", runner.starts[0])
	runner.mu.Unlock()
}
