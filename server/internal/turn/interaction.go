package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var (
	// ErrPendingNotFound is returned when resolving an approval or question ID that is not currently waiting.
	ErrPendingNotFound = errors.New("pending interaction not found")
)

// ApprovalResolution holds a resolved approval decision.
type ApprovalResolution struct {
	Decision protocol.ApprovalDecision
}

// QuestionResolution holds resolved question answers or skip status.
type QuestionResolution struct {
	Answers map[string][]string
	Raw     protocol.QuestionAnswers
	Skipped bool
}

type pendingApproval struct {
	threadID string
	turnID   string
	callID   string
	toolName string
	ch       chan ApprovalResolution
}

type pendingQuestion struct {
	threadID string
	turnID   string
	ch       chan QuestionResolution
}

// InteractionBroker synchronizes blocking harness approval/question callbacks with
// asynchronous HTTP POST or WebSocket user decisions.
type InteractionBroker struct {
	mu        sync.Mutex
	approvals map[string]*pendingApproval
	questions map[string]*pendingQuestion
}

// NewInteractionBroker constructs an InteractionBroker.
func NewInteractionBroker() *InteractionBroker {
	return &InteractionBroker{
		approvals: make(map[string]*pendingApproval),
		questions: make(map[string]*pendingQuestion),
	}
}

// WaitApproval registers approvalID and blocks until ResolveApproval is called or ctx is cancelled.
func (b *InteractionBroker) WaitApproval(
	ctx context.Context,
	threadID, turnID, approvalID, callID, toolName string,
) (ApprovalResolution, error) {
	ch := make(chan ApprovalResolution, 1)
	b.mu.Lock()
	b.approvals[approvalID] = &pendingApproval{
		threadID: threadID,
		turnID:   turnID,
		callID:   callID,
		toolName: toolName,
		ch:       ch,
	}
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.approvals, approvalID)
		b.mu.Unlock()
	}()

	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return ApprovalResolution{}, ctx.Err()
	}
}

// ResolveApproval unblocks a waiting approval request and returns its metadata.
func (b *InteractionBroker) ResolveApproval(
	threadID, approvalID string,
	decision protocol.ApprovalDecision,
) (turnID, callID string, err error) {
	b.mu.Lock()
	p, ok := b.approvals[approvalID]
	if !ok || (threadID != "" && p.threadID != threadID) {
		b.mu.Unlock()
		return "", "", fmt.Errorf("%w: approval %s", ErrPendingNotFound, approvalID)
	}
	delete(b.approvals, approvalID)
	b.mu.Unlock()

	select {
	case p.ch <- ApprovalResolution{Decision: decision}:
	default:
	}
	return p.turnID, p.callID, nil
}

// WaitQuestion registers questionID and blocks until ResolveQuestion is called or ctx is cancelled.
func (b *InteractionBroker) WaitQuestion(
	ctx context.Context,
	threadID, turnID, questionID string,
) (QuestionResolution, error) {
	ch := make(chan QuestionResolution, 1)
	b.mu.Lock()
	b.questions[questionID] = &pendingQuestion{
		threadID: threadID,
		turnID:   turnID,
		ch:       ch,
	}
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.questions, questionID)
		b.mu.Unlock()
	}()

	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return QuestionResolution{}, ctx.Err()
	}
}

// ResolveQuestion unblocks a waiting question prompt and returns its turn ID.
func (b *InteractionBroker) ResolveQuestion(
	threadID, questionID string,
	rawAnswers protocol.QuestionAnswers,
	skipped bool,
) (turnID string, err error) {
	b.mu.Lock()
	p, ok := b.questions[questionID]
	if !ok || (threadID != "" && p.threadID != threadID) {
		b.mu.Unlock()
		return "", fmt.Errorf("%w: question %s", ErrPendingNotFound, questionID)
	}
	delete(b.questions, questionID)
	b.mu.Unlock()

	res := QuestionResolution{
		Answers: normalizeQuestionAnswers(rawAnswers),
		Raw:     rawAnswers,
		Skipped: skipped,
	}
	select {
	case p.ch <- res:
	default:
	}
	return p.turnID, nil
}

// ApprovalTurn is the turn that waits for this decision.
func (b *InteractionBroker) ApprovalTurn(threadID, approvalID string) (turnID string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p, ok := b.approvals[approvalID]; ok && (threadID == "" || p.threadID == threadID) {
		return p.turnID, nil
	}
	return "", fmt.Errorf("%w: approval %s", ErrPendingNotFound, approvalID)
}

// QuestionTurn is the turn that waits for this answer.
func (b *InteractionBroker) QuestionTurn(threadID, questionID string) (turnID string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p, ok := b.questions[questionID]; ok && (threadID == "" || p.threadID == threadID) {
		return p.turnID, nil
	}
	return "", fmt.Errorf("%w: question %s", ErrPendingNotFound, questionID)
}

// HasPendingForThread reports whether any approval or question is currently awaiting user input.
func (b *InteractionBroker) HasPendingForThread(threadID string) (hasApproval, hasQuestion bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range b.approvals {
		if p.threadID == threadID {
			hasApproval = true
			break
		}
	}
	for _, q := range b.questions {
		if q.threadID == threadID {
			hasQuestion = true
			break
		}
	}
	return hasApproval, hasQuestion
}

// normalizeQuestionAnswers converts protocol.QuestionAnswers (Record<string, string | string[]>)
// into map[string][]string expected by harness callbacks.
func normalizeQuestionAnswers(raw protocol.QuestionAnswers) map[string][]string {
	out := make(map[string][]string, len(raw))
	for k, v := range raw {
		switch typed := v.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				out[k] = []string{typed}
			}
		case []string:
			out[k] = append([]string(nil), typed...)
		case []any:
			arr := make([]string, 0, len(typed))
			for _, item := range typed {
				if s, ok := item.(string); ok {
					arr = append(arr, s)
				} else if item != nil {
					arr = append(arr, fmt.Sprint(item))
				}
			}
			out[k] = arr
		default:
			if v != nil {
				out[k] = []string{fmt.Sprint(v)}
			}
		}
	}
	return out
}
