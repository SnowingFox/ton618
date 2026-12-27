package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// takeProposedProof takes the measuring method out of a change of o when it has to be proposed: it is in the text of every check, so
// once the goal is approved it changes in the app only, like the plan of a running outcome (TON-565). The answer is nil when there is
// nothing to propose. Also the current method is taken out: stored late, it would undo a decision made meanwhile.
func (s *Server) takeProposedProof(r *http.Request, o protocol.Outcome, in *protocol.UpdateOutcomeRequest) *string {
	if in.Proof == nil || !o.Budget.Approved || !s.planChangeWaits(r) {
		return nil
	}
	proof := strings.TrimSpace(*in.Proof)
	in.Proof = nil
	if proof == o.Proof {
		return nil
	}
	return &proof
}

// proposeOutcomeProof stores a proposed measuring method, in place of an earlier one that still waits.
func (s *Server) proposeOutcomeProof(r *http.Request, o protocol.Outcome, captain protocol.Thread, proof string) error {
	threadID, turnID := s.outcomeCardPlacement(r, captain)
	_, err := s.db.CreateOutcomeRequestWithOptions(s.issueActorContext(r), o.ID, "proof", map[string]any{"proof": proof}, threadID, turnID,
		&db.OutcomeEventInput{Kind: "proof_change", Summary: proof}, db.CreateOutcomeRequestOptions{AllowedStatuses: protocol.OpenOutcomeStatuses})
	return err
}

// handleDecideOutcomeProof is POST /api/outcomes/{id}/proof/decide.
func (s *Server) handleDecideOutcomeProof(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok {
		return
	}
	var in protocol.DecideOutcomeProofRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if in.Approve && !s.requirePerson(w, r, appAction{"approve a new proof", "Approve it", outcomePage(o)}) {
		return
	}
	req := o.PendingProof
	if req == nil || req.ID != strings.TrimSpace(in.RequestID) {
		writeError(w, http.StatusConflict, "request_stale", "this change was already decided or replaced")
		return
	}
	u := db.OutcomeUpdate{AllowedStatuses: protocol.OpenOutcomeStatuses, Events: []db.OutcomeEventInput{{Kind: "proof_rejected"}}}
	wake := "The owner kept the proof method of " + o.Code + ". Go on measuring it the same way."
	if in.Approve {
		u.Proof, u.Events = &req.Proof, []db.OutcomeEventInput{{Kind: "proof_set", Summary: req.Proof}}
		wake = "The owner approved your new proof method for " + o.Code + ". Measure it that way from now on: " + req.Proof
	}
	if _, _, err := s.db.DecideOutcomeRequest(s.issueActorContext(r), o.ID, req.ID, "proof", in.Approve, nil, u, false); err != nil {
		writeOutcomeError(w, err, "request not found")
		return
	}
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		if in.Approve {
			s.syncOutcomeCheck(r.Context(), r, out, nil)
		}
		s.wakeCaptainForOutcome(r, out, wake)
	})
}
