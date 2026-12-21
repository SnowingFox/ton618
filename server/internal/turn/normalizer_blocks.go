package turn

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (n *Normalizer) applyEventToBlocks(rec protocol.ThreadEventRecord) []protocol.ChatBlock {
	n.mu.Lock()
	defer n.mu.Unlock()

	ev := rec.Event
	ts := rec.TS
	seq := rec.Seq
	var flush []protocol.ChatBlock

	switch ev.Type {
	case "text_delta":
		flush = append(flush, n.closeStreamingLocked(false, true, ts)...)
		n.finalText.WriteString(ev.Delta)
		id := ev.BlockID
		if n.activeTextBlockID != "" && n.activeTextBlockID != id {
			flush = append(flush, n.closeStreamingLocked(true, false, ts)...)
		}
		blk, exists := n.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  n.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindText,
				Seq:       seq,
				Content:   ev.Delta,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			n.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		n.activeTextBlockID = id
		n.dirty[id] = true

	case "thinking_delta":
		flush = append(flush, n.closeStreamingLocked(true, false, ts)...)
		id := ev.BlockID
		if n.activeThinkingBlockID != "" && n.activeThinkingBlockID != id {
			flush = append(flush, n.closeStreamingLocked(false, true, ts)...)
		}
		blk, exists := n.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  n.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindThinking,
				Seq:       seq,
				Content:   ev.Delta,
				Title:     ev.Title,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			n.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		n.activeThinkingBlockID = id
		n.dirty[id] = true

	case "thinking_done":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			if ev.DurationMS != nil {
				blk.DurationMS = ev.DurationMS
			}
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
			delete(n.dirty, id)
		}
		if n.activeThinkingBlockID == id {
			n.activeThinkingBlockID = ""
		}

	case "tool_call_started":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		cat := ev.Category
		if cat == "" {
			cat = harness.NormalizeToolCategory(ev.ToolName)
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
			ThreadID:  n.threadID,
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
		n.blocks[id] = blk
		n.toolBlockByCallID[ev.CallID] = id
		flush = append(flush, *blk)

	case "tool_call_delta":
		id := ev.BlockID
		blk, ok := n.blocks[id]
		if !ok {
			return flush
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
		n.dirty[id] = true

	case "tool_call_completed":
		id := ev.BlockID
		blk, ok := n.blocks[id]
		if !ok {
			return flush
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
		flush = append(flush, cloneChatBlock(blk))
		delete(n.dirty, id)

	case "task_started":
		flush = append(flush, n.applyTaskStartedLocked(ev, seq, ts)...)

	case "task_updated":
		flush = append(flush, n.applyTaskUpdatedLocked(ev, seq, ts)...)

	case "task_completed":
		flush = append(flush, n.applyTaskCompletedLocked(ev, seq, ts)...)

	case "diff_snapshot":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:             id,
			ThreadID:       n.threadID,
			TurnID:         ev.TurnID,
			Kind:           protocol.BlockKindDiff,
			Seq:            seq,
			Files:          ev.Files,
			TotalAdditions: ev.TotalAdditions,
			TotalDeletions: ev.TotalDeletions,
			CreatedAt:      ts,
			UpdatedAt:      ts,
		}
		n.blocks[id] = blk
		flush = append(flush, *blk)

	case "plan_proposed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		planStatus := string(protocol.PlanProposed)
		if ev.Status == string(protocol.PlanProceeding) {
			planStatus = ev.Status
		} else {
			n.planProposed = true
		}
		id := ev.BlockID
		overview := ev.Overview
		if overview == "" && ev.Markdown != "" {
			overview = harness.ExtractPlanOverview(ev.Markdown)
		}
		blk := &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindPlan,
			Seq:       seq,
			PlanID:    ev.PlanID,
			Title:     ev.Title,
			Overview:  overview,
			Markdown:  ev.Markdown,
			Status:    planStatus,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
		n.planBlockByPlanID[ev.PlanID] = id
		flush = append(flush, *blk)

	case "turn_steered":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		txt := strings.TrimSpace(ev.SteerText)
		if txt == "" {
			txt = strings.TrimSpace(ev.Text)
		}
		if txt != "" || len(ev.Attachments) > 0 {
			id := fmt.Sprintf("steer-%s-%d", ev.TurnID, seq)
			if strings.TrimSpace(ev.SteerID) != "" {
				id = "steer-" + strings.TrimSpace(ev.SteerID)
			}
			blk := &protocol.ChatBlock{
				ID:             id,
				ThreadID:       n.threadID,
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
				ReplyTo:        cloneTurnReplyRef(ev.ReplyTo),
				FromPerson:     ev.FromPerson && ev.Source == nil,
				CreatedAt:      ts,
				UpdatedAt:      ts,
			}
			n.blocks[id] = blk
			flush = append(flush, *blk)
		}

	case "approval_requested":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		input := ev.Input
		if input == nil {
			input = map[string]any{}
		}
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   n.threadID,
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
		n.blocks[id] = blk
		n.approvalBlockByID[ev.ApprovalID] = id
		flush = append(flush, *blk)

	case "approval_resolved":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			blk.Status = ev.Status
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
		}

	case "question_requested":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   n.threadID,
			TurnID:     ev.TurnID,
			Kind:       protocol.BlockKindQuestion,
			Seq:        seq,
			QuestionID: ev.QuestionID,
			Questions:  ev.Questions,
			Status:     string(protocol.QuestionPending),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		n.blocks[id] = blk
		n.questionBlockByID[ev.QuestionID] = id
		flush = append(flush, *blk)

	case "question_answered":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			if ev.Status != "" {
				blk.Status = ev.Status
			} else {
				blk.Status = string(protocol.QuestionAnswered)
			}
			if ev.Answers != nil {
				blk.Answers = ev.Answers
			}
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
		}

	case "turn_completed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCompleted)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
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
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			case protocol.BlockKindApproval:
				// A planning turn ended by its plan decision (TON-92) can leave a subagent's
				// approval request open; nothing can answer it any more.
				if ev.StopReason == planDecidedStopReason && blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			}
		}

	case "turn_failed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskError
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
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
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindError,
			Seq:       seq,
			Code:      errCode,
			Message:   ev.Message,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[errID] = errBlk
		flush = append(flush, cloneChatBlock(errBlk))

	case "turn_cancelled":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCancelled)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindApproval:
				if blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			}
		}
	}

	return flush
}
