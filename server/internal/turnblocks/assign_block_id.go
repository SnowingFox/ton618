package turnblocks

import (
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// AssignBlockID names the block an event belongs to, so stored blocks and the events clients apply
// always agree. Call it right before the event is appended.
func (s *State) AssignBlockID(ev protocol.StreamEvent) protocol.StreamEvent {
	switch ev.Type {
	case "text_delta":
		if ev.BlockID == "" {
			if s.activeTextBlockID != "" {
				ev.BlockID = s.activeTextBlockID
			} else {
				ev.BlockID = fmt.Sprintf("text-%s-%d", ev.TurnID, len(s.blocks)+1)
			}
		}
	case "thinking_delta":
		if ev.BlockID == "" {
			if s.activeThinkingBlockID != "" {
				ev.BlockID = s.activeThinkingBlockID
			} else {
				ev.BlockID = fmt.Sprintf("thinking-%s-%d", ev.TurnID, len(s.blocks)+1)
			}
		}
	case "thinking_done":
		if ev.BlockID == "" && s.activeThinkingBlockID != "" {
			ev.BlockID = s.activeThinkingBlockID
		}
	case "tool_call_started", "tool_call_delta", "tool_call_completed":
		protocol.StampToolEvent(&ev)
		if ev.BlockID == "" && ev.CallID != "" {
			if existing, ok := s.toolBlockByCallID[ev.CallID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "tool-" + ev.CallID
			}
		}
	case "task_started", "task_updated", "task_completed":
		taskID := strings.TrimSpace(ev.TaskID)
		if taskID == "" && ev.Task != nil {
			taskID = strings.TrimSpace(ev.Task.ID)
		}
		if taskID == "" {
			taskID = strings.TrimSpace(ev.CallID)
		}
		if taskID != "" && ev.TaskID == "" {
			ev.TaskID = taskID
		}
		if ev.Task != nil {
			if ev.Task.ID == "" {
				ev.Task.ID = taskID
			}
			if ev.Task.TaskID == "" {
				ev.Task.TaskID = ev.Task.ID
			}
			if ev.Kind == "" {
				ev.Kind = ev.Task.Kind
			}
			if ev.Title == "" {
				ev.Title = ev.Task.Title
			}
			if ev.Role == "" {
				ev.Role = ev.Task.Role
			}
			if ev.Model == "" {
				ev.Model = ev.Task.Model
			}
			if ev.Command == "" {
				ev.Command = ev.Task.Command
			}
			if ev.LiveActivity == "" {
				ev.LiveActivity = ev.Task.LiveActivity
			}
			if ev.StartedAt == "" {
				ev.StartedAt = ev.Task.StartedAt
			}
		}
		if ev.BlockID == "" && taskID != "" {
			if existing, ok := s.taskBlockByTaskID[taskID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "task-" + taskID
			}
		}
	case "plan_proposed", "plan_decided":
		if ev.BlockID == "" && ev.PlanID != "" {
			if existing, ok := s.planBlockByPlanID[ev.PlanID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "plan-" + ev.PlanID
			}
		}
	case "approval_requested", "approval_resolved":
		if ev.BlockID == "" && ev.ApprovalID != "" {
			if existing, ok := s.approvalBlockByID[ev.ApprovalID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "approval-" + ev.ApprovalID
			}
		}
	case "question_requested", "question_answered":
		if ev.BlockID == "" && ev.QuestionID != "" {
			if existing, ok := s.questionBlockByID[ev.QuestionID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "question-" + ev.QuestionID
			}
		}
	case "diff_snapshot":
		if ev.BlockID == "" {
			ev.BlockID = fmt.Sprintf("diff-%s-%d", ev.TurnID, len(s.blocks)+1)
		}
	}
	return ev
}
