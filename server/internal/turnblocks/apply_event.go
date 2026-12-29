package turnblocks

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Apply adds one event, which must be the turn's next one, and reports whether the blocks should
// be stored now: a block began, ended or changed its status, rather than only growing.
func (s *State) Apply(rec protocol.ThreadEventRecord) bool {
	s.saveNow = false
	s.apply(rec.Event, rec.Seq, rec.TS)
	return s.saveNow
}

func (s *State) apply(ev protocol.StreamEvent, seq int64, ts string) {
	switch ev.Type {
	case "text_delta":
		id := ev.BlockID
		if id == "" {
			return // Not from a Normalizer, which names the block of every delta.
		}
		s.closeStreaming(false, true, ts)
		if s.activeTextBlockID != "" && s.activeTextBlockID != id {
			s.closeStreaming(true, false, ts)
		}
		blk, exists := s.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  s.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindText,
				Seq:       seq,
				Content:   ev.Delta,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			s.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		s.activeTextBlockID = id
		s.changed[id] = true

	case "thinking_delta":
		id := ev.BlockID
		if id == "" {
			return
		}
		s.closeStreaming(true, false, ts)
		if s.activeThinkingBlockID != "" && s.activeThinkingBlockID != id {
			s.closeStreaming(false, true, ts)
		}
		blk, exists := s.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  s.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindThinking,
				Seq:       seq,
				Content:   ev.Delta,
				Title:     ev.Title,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			s.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		s.activeThinkingBlockID = id
		s.changed[id] = true

	case "thinking_done":
		id := ev.BlockID
		if blk, ok := s.blocks[id]; ok {
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			if ev.DurationMS != nil {
				blk.DurationMS = ev.DurationMS
			}
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			s.save(blk)
		}
		if s.activeThinkingBlockID == id {
			s.activeThinkingBlockID = ""
		}

	case "tool_call_started":
		s.closeStreaming(true, true, ts)
		id := ev.BlockID
		cat := ev.Category
		if cat == "" {
			cat = protocol.DescribeTool(ev.ToolName).Category
		}
		input := ev.Input
		if input == nil {
			input = map[string]any{}
		}
		startedAt := ev.StartedAt
		if startedAt == "" {
			startedAt = ts
		}
		blk := &protocol.ChatBlock{
			ID:        id,
			ThreadID:  s.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindToolCall,
			Seq:       seq,
			CallID:    ev.CallID,
			ToolName:  ev.ToolName,
			Category:  cat,
			ToolKind:  ev.ToolKind,
			Display:   ev.Display,
			Status:    string(protocol.ToolCallRunning),
			Input:     input,
			StartedAt: startedAt,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		s.blocks[id] = blk
		s.toolBlockByCallID[ev.CallID] = id
		s.save(blk)

	case "tool_call_delta":
		id := ev.BlockID
		blk, ok := s.blocks[id]
		if !ok {
			return
		}
		if len(ev.Input) > 0 {
			if blk.Input == nil {
				blk.Input = map[string]any{}
			}
			for k, v := range ev.Input {
				blk.Input[k] = v
			}
		}
		if ev.InputDelta != "" {
			if blk.Input == nil {
				blk.Input = map[string]any{}
			}
			prev, _ := blk.Input["_partialInput"].(string)
			blk.Input["_partialInput"] = prev + ev.InputDelta
		}
		if ev.OutputDelta != "" {
			prev, _ := blk.Output.(string)
			blk.Output = prev + ev.OutputDelta
		}
		if ev.Status != "" {
			blk.Status = ev.Status
		}
		blk.UpdatedAt = ts
		s.changed[id] = true

	case "tool_call_completed":
		id := ev.BlockID
		blk, ok := s.blocks[id]
		if !ok {
			return
		}
		status := ev.Status
		if status == "" {
			if ev.Error != "" {
				status = string(protocol.ToolCallError)
			} else {
				status = string(protocol.ToolCallCompleted)
			}
		}
		blk.Status = status
		if ev.Output != nil {
			blk.Output = ev.Output
		}
		if ev.Error != "" {
			blk.Error = ev.Error
		}
		if ev.CompletedAt != "" {
			blk.CompletedAt = ev.CompletedAt
		} else {
			blk.CompletedAt = ts
		}
		if len(ev.Diff) > 0 {
			blk.Diff = append(json.RawMessage(nil), ev.Diff...)
		}
		blk.UpdatedAt = ts
		s.save(blk)

	case "task_started":
		s.applyTaskStarted(ev, seq, ts)

	case "task_updated":
		s.applyTaskUpdated(ev, seq, ts)

	case "task_completed":
		s.applyTaskCompleted(ev, seq, ts)

	case "diff_snapshot":
		s.closeStreaming(true, true, ts)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:             id,
			ThreadID:       s.threadID,
			TurnID:         ev.TurnID,
			Kind:           protocol.BlockKindDiff,
			Seq:            seq,
			Files:          ev.Files,
			TotalAdditions: ev.TotalAdditions,
			TotalDeletions: ev.TotalDeletions,
			CreatedAt:      ts,
			UpdatedAt:      ts,
		}
		s.blocks[id] = blk
		s.save(blk)

	case "plan_proposed":
		s.closeStreaming(true, true, ts)
		planStatus := string(protocol.PlanProposed)
		if ev.Status == string(protocol.PlanProceeding) {
			planStatus = ev.Status
		}
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:        id,
			ThreadID:  s.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindPlan,
			Seq:       seq,
			PlanID:    ev.PlanID,
			Title:     ev.Title,
			Overview:  ev.Overview,
			Markdown:  ev.Markdown,
			Status:    planStatus,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		s.blocks[id] = blk
		s.planBlockByPlanID[ev.PlanID] = id
		s.save(blk)

	case "plan_decided": // Written outside the turn's Normalizer, so only a replay sees it.
		if blk, ok := s.blocks[ev.BlockID]; ok {
			blk.Status = ev.Status
			if ev.Markdown != "" {
				blk.Markdown = ev.Markdown
			}
			if ev.Feedback != "" {
				blk.Feedback = ev.Feedback
			}
			blk.UpdatedAt = ts
			s.save(blk)
		}

	case "turn_steered":
		s.closeStreaming(true, true, ts)
		txt := strings.TrimSpace(ev.SteerText)
		if txt == "" {
			txt = strings.TrimSpace(ev.Text)
		}
		if txt != "" || len(ev.Attachments) > 0 {
			id := fmt.Sprintf("steer-%s-%d", ev.TurnID, seq)
			if strings.TrimSpace(ev.SteerID) != "" {
				id = "steer-" + strings.TrimSpace(ev.SteerID)
			}
			var replyTo *protocol.TurnReplyRef
			if ev.ReplyTo != nil && strings.TrimSpace(ev.ReplyTo.TurnID) != "" {
				cp := *ev.ReplyTo
				replyTo = &cp
			}
			blk := &protocol.ChatBlock{
				ID:             id,
				ThreadID:       s.threadID,
				TurnID:         ev.TurnID,
				Kind:           protocol.BlockKindSteer,
				Seq:            seq,
				SteerID:        strings.TrimSpace(ev.SteerID),
				MergedSteerIDs: ev.MergedSteerIDs,
				Text:           txt,
				SteerText:      txt,
				Attachments:    ev.Attachments,
				Source:         ev.Source,
				Intent:         ev.Intent,
				ReplyTo:        replyTo,
				FromPerson:     ev.FromPerson && ev.Source == nil,
				CreatedAt:      ts,
				UpdatedAt:      ts,
			}
			s.blocks[id] = blk
			s.save(blk)
		}

	case "approval_requested":
		s.closeStreaming(true, true, ts)
		id := ev.BlockID
		input := ev.Input
		if input == nil {
			input = map[string]any{}
		}
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   s.threadID,
			TurnID:     ev.TurnID,
			Kind:       protocol.BlockKindApproval,
			Seq:        seq,
			ApprovalID: ev.ApprovalID,
			CallID:     ev.CallID,
			ToolName:   ev.ToolName,
			Reason:     ev.Reason,
			Input:      input,
			Status:     string(protocol.ApprovalPending),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		s.blocks[id] = blk
		s.approvalBlockByID[ev.ApprovalID] = id
		s.save(blk)

	case "approval_resolved":
		id := ev.BlockID
		if blk, ok := s.blocks[id]; ok {
			blk.Status = ev.Status
			blk.UpdatedAt = ts
			s.save(blk)
		}

	case "question_requested":
		s.closeStreaming(true, true, ts)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   s.threadID,
			TurnID:     ev.TurnID,
			Kind:       protocol.BlockKindQuestion,
			Seq:        seq,
			QuestionID: ev.QuestionID,
			Questions:  ev.Questions,
			Status:     string(protocol.QuestionPending),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		s.blocks[id] = blk
		s.questionBlockByID[ev.QuestionID] = id
		s.save(blk)

	case "question_answered":
		id := ev.BlockID
		if blk, ok := s.blocks[id]; ok {
			if ev.Status != "" {
				blk.Status = ev.Status
			} else {
				blk.Status = string(protocol.QuestionAnswered)
			}
			if ev.Answers != nil {
				blk.Answers = ev.Answers
			}
			blk.UpdatedAt = ts
			s.save(blk)
		}

	case "turn_completed":
		s.closeStreaming(true, true, ts)
		for _, blk := range s.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCompleted)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					fl := false
					for i := range blk.Task.Steps {
						if blk.Task.Steps[i].Streaming != nil && *blk.Task.Steps[i].Streaming {
							blk.Task.Steps[i].Streaming = &fl
						}
					}
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindApproval:
				// A planning turn ended by its plan decision (TON-92) can leave a subagent's
				// approval request open; nothing can answer it any more.
				if ev.StopReason == PlanDecidedStopReason && blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					s.save(blk)
				}
			}
		}

	case "turn_failed":
		s.closeStreaming(true, true, ts)
		for _, blk := range s.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskError
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					s.save(blk)
				}
			}
		}
		errID := fmt.Sprintf("error-%s-%d", ev.TurnID, seq)
		errCode := strings.TrimSpace(ev.Code)
		if errCode == "" || strings.EqualFold(errCode, "success") {
			errCode = "turn_failed"
		}
		errBlk := &protocol.ChatBlock{
			ID:        errID,
			ThreadID:  s.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindError,
			Seq:       seq,
			Code:      errCode,
			Message:   ev.Message,
			ErrorKind: ev.ErrorKind,
			ResetsAt:  ev.ResetsAt,
			RaisedBy:  ev.RaisedBy,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		s.blocks[errID] = errBlk
		s.save(errBlk)

	case "turn_cancelled":
		s.closeStreaming(true, true, ts)
		for _, blk := range s.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCancelled)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindApproval:
				if blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					s.save(blk)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					s.save(blk)
				}
			}
		}
	}
}
