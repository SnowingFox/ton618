package turn

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// BuildCaptainSystemBrief generates a concise cross-session supervision brief
// with a live FleetSummary snapshot and `galaxia` CLI commands for inspecting workspace status
// and coordinating crew/workspace threads across any harness.
func BuildCaptainSystemBrief(captain protocol.Thread, summary *protocol.FleetSummary, apiURL string) string {
	var sb strings.Builder

	sb.WriteString("## Galaxia Captain Coordinator Brief\n")
	sb.WriteString(fmt.Sprintf("You are Captain %q (ID: `%s`).", captain.Title, captain.ID))
	if desc := strings.TrimSpace(captain.CaptainDescription); desc != "" {
		sb.WriteString(" Role: " + desc)
	}
	sb.WriteString("\nYou supervise and coordinate sessions across this Galaxia workspace. ")
	sb.WriteString("Environment variables `$GALAXIA_API_URL` (`")
	sb.WriteString(apiURL)
	sb.WriteString("`) and `$GALAXIA_CAPTAIN_ID` (`")
	sb.WriteString(captain.ID)
	sb.WriteString("`) are exported in your shell.\n\n")

	sb.WriteString(ChatImageHint + "\n\n")

	sb.WriteString("### Primary Interface: `galaxia` CLI\n")
	sb.WriteString("Use the `galaxia` CLI (pass `--ai` for plain non-interactive output or `--json` for structured JSON; thread codes (`TH-n`) and short thread ID prefixes work everywhere) instead of ad-hoc `curl`, direct PostgreSQL (`psql`) queries, OS process sampling, or reading Galaxia internal source code (only inspect server internals if the user explicitly asks you to debug Galaxia itself):\n")
	sb.WriteString("- Fleet & workspace overview: `galaxia fleet` (or `galaxia status`, `galaxia fleet --attention`, `galaxia fleet --json`)\n")
	sb.WriteString("- What a thread is doing now (status, last prompt and reply, last steps, todos, issue, PR): `galaxia threads peek <id|TH-n>`; its related threads: `galaxia threads related <id|TH-n>`\n")
	sb.WriteString("- Inspect a thread (turns, recent messages, pending approvals/questions/plans, tasks, liveActive): `galaxia threads show <id>` (add `--tail 20` or `--full`)\n")
	sb.WriteString("- List / filter threads: `galaxia threads list [--status running] [--captain me] [--project <id>]`\n")
	sb.WriteString("- Spawn a crew thread assigned to you: `galaxia threads create --crew --title \"...\" --message \"...\" [--project <id>] [--harness claude-code|codex|opencode]`\n")
	sb.WriteString("- Message another thread as yourself (shown as from you, not the owner): `galaxia threads tell <id|TH-n> \"...\"`; use it to reply to your captain or another crew thread.\n")
	sb.WriteString("- Control threads: `galaxia threads send <id> \"...\"`, `galaxia threads steer <id> \"...\"`, `galaxia threads cancel <id>`, `galaxia threads watch <id>`\n")
	sb.WriteString("- Unblock interactive gates (host targets only; inside a container or machine a human decides): `galaxia threads approve <id> <approvalId> approve|deny`, `galaxia threads answer <id> <questionId> --answer <qid>=<val>`, `galaxia threads plan <id> <planId> approve|request_changes`\n")
	sb.WriteString("- Background tasks & jobs: `galaxia tasks list [--thread <id>]`, `galaxia tasks stop <threadId> <taskId>`, `galaxia jobs`\n")
	sb.WriteString("- Captains & crew: `galaxia captains list`, `galaxia captains crew`, `galaxia captains recruit <threadId>`, `galaxia captains release <threadId>`\n")
	sb.WriteString("- Infrastructure & telemetry: `galaxia targets list`, `galaxia targets git <id> --cwd <path>`, `galaxia projects list`, `galaxia nodes`, `galaxia gateway`, `galaxia quotas`, `galaxia usage --range 7d`, `galaxia models`\n")
	sb.WriteString("- Cloud machines (sleep when idle; a turn wakes its machine): `galaxia devices list|show <id>`, `galaxia devices keep-awake <id> [--hours N]` (your own machine; alias `galaxia machines`), project environment `galaxia env show`, credits `galaxia billing` / `galaxia billing usage --group-by machine`\n")
	sb.WriteString("- Full CLI reference: `galaxia help` or `galaxia help <command>` (if `galaxia` is unavailable on a remote container, fall back to `curl -H \"Authorization: Bearer $GALAXIA_TOKEN\" $GALAXIA_API_URL/api/fleet/summary` or `.../api/threads/<id>`).\n")

	if summary != nil {
		sb.WriteString("\n### Live Fleet Snapshot\n")
		sb.WriteString(fmt.Sprintf(
			"Totals: %d threads | %d working | %d waiting | %d needs-attention | %d idle | %d active tasks\n",
			summary.TotalThreads,
			summary.WorkingCount,
			summary.WaitingCount,
			summary.NeedsAttentionCount,
			summary.IdleCount,
			len(summary.ActiveTasks),
		))

		const maxListedThreads = 20
		if len(summary.Threads) > 0 {
			sb.WriteString("Threads:\n")
			listed := 0
			for _, t := range summary.Threads {
				if listed >= maxListedThreads {
					sb.WriteString(fmt.Sprintf("- ... and %d more threads (run `galaxia fleet` for full list)\n", len(summary.Threads)-listed))
					break
				}
				listed++
				tags := []string{string(t.Status), string(t.Harness)}
				if code := strings.TrimSpace(t.Code); code != "" {
					tags = append(tags, "code:"+code)
				}
				if t.Status == protocol.ThreadStatusRunning && !t.LiveActive {
					tags = append(tags, "STALE_NO_ACTIVE_TURN")
				}
				if t.Branch != "" {
					tags = append(tags, "branch:"+t.Branch)
				}
				if t.TargetName != "" {
					tags = append(tags, "target:"+t.TargetName)
				}
				if t.CaptainID == captain.ID {
					tags = append(tags, "crew:yours")
				} else if t.CaptainID != "" {
					tags = append(tags, "captain:"+t.CaptainID)
				}
				if t.ActiveTasksCount > 0 {
					tags = append(tags, fmt.Sprintf("tasks:%d", t.ActiveTasksCount))
				}
				if t.NeedsAttention {
					tags = append(tags, "NEEDS_ATTENTION")
				}
				line := fmt.Sprintf("- `%s` %q [%s]", t.ThreadID, t.Title, strings.Join(tags, ", "))
				if preview := collapseCaptainPreview(t.LastPreview, 90); preview != "" {
					line += " — " + preview
				}
				sb.WriteString(line + "\n")
			}
		}

		if len(summary.ActiveTasks) > 0 {
			sb.WriteString("Active subagents/monitors:\n")
			for i, task := range summary.ActiveTasks {
				if i >= 10 {
					sb.WriteString(fmt.Sprintf("- ... and %d more active tasks\n", len(summary.ActiveTasks)-i))
					break
				}
				act := strings.TrimSpace(task.LiveActivity)
				if act == "" {
					act = string(task.Status)
				}
				sb.WriteString(fmt.Sprintf("- [%s] %q on thread `%s` (%s)\n", task.Kind, task.Title, task.ThreadID, act))
			}
		}
	}

	return strings.TrimSpace(sb.String())
}

// ChatImageHint tells agents the chat renders local images written as Markdown image links.
const ChatImageHint = "- Show images in chat: write `![alt](/abs/path.png)` (or a path relative to your cwd) in your reply and Galaxia renders the file inline (png/jpg/gif/webp/svg, up to 20 MB); no upload needed."

// CommitCoAuthorTrailer is the co-author trailer every agent commit made through Galaxia carries,
// so commits from Galaxia runs are identifiable in any repository.
const CommitCoAuthorTrailer = "Co-Authored-By: Galaxia <noreply@ton618.dev>"

// CommitAttributionNote is appended to every agent turn's system instructions.
const CommitAttributionNote = "## Commit attribution\nWhen you create a git commit, end the message with this trailer line (keep any other trailers you already add):\n`" + CommitCoAuthorTrailer + "`"

// WorkspaceBriefOptions customizes the workspace CLI brief injected into non-Captain threads.
type WorkspaceBriefOptions struct {
	// Stacked adds stacked-branch instructions when the crew thread's branch actually has a
	// recorded parent or child layer.
	Stacked bool
}

// BuildWorkspaceCLIBrief generates a concise (<=10 lines) Galaxia workspace, worktree, machine,
// and `galaxia` CLI brief injected into non-Captain threads so any session can manage branches,
// worktrees, and workspace state without bloating normal coding prompts.
func BuildWorkspaceCLIBrief(thread protocol.Thread, apiURL string) string {
	return BuildWorkspaceCLIBriefWithOptions(thread, apiURL, WorkspaceBriefOptions{})
}

// BuildWorkspaceCLIBriefWithOptions is BuildWorkspaceCLIBrief with conditional guidance (such
// as stacked-branch hints when the thread actually sits in a stack).
func BuildWorkspaceCLIBriefWithOptions(thread protocol.Thread, apiURL string, opts WorkspaceBriefOptions) string {
	var sb strings.Builder

	sb.WriteString("## Galaxia Workspace CLI\n")
	if code := strings.TrimSpace(thread.Code); code != "" {
		sb.WriteString(fmt.Sprintf("You are running inside Galaxia thread `%s` (`%s`, `$GALAXIA_THREAD_ID`, `$GALAXIA_THREAD_CODE`); `$GALAXIA_API_URL` (`%s`) is exported in your shell.\n", thread.ID, code, apiURL))
	} else {
		sb.WriteString(fmt.Sprintf("You are running inside Galaxia thread `%s` (`$GALAXIA_THREAD_ID`); `$GALAXIA_API_URL` (`%s`) is exported in your shell.\n", thread.ID, apiURL))
	}
	sb.WriteString("- Git & worktrees: plain `git` works (UI updates live); `galaxia worktree list|current|create --branch <b> [--new]|switch <b>|rm <path>` (`create` moves this thread into the new worktree, so `cd` there); `galaxia threads whoami`.\n")
	sb.WriteString("- Fleet & peers (`--ai` or `--json`): `galaxia fleet` / `galaxia status`, `galaxia threads list`, `galaxia threads show <id>`, `galaxia threads create|tell|send|steer|cancel`. Before starting work or editing files another agent may touch, run `galaxia threads related` (your captain, fellow crew, threads on your issue or branch) and `galaxia threads peek TH-n` (what one is doing now); coordinate with `galaxia threads tell TH-n \"...\"` instead of duplicating work.\n")
	sb.WriteString("- Issues (galaxia's own tracker, not GitHub Issues) & PRs: `galaxia issues list|show|children|create [--parent <code>]|update|status|assign|link|unlink|comment|events`, `galaxia prs list|create|stack|restack|land` (`galaxia prs create` links the PR to `$GALAXIA_ISSUE_CODE` and moves that issue to `in_review`); `galaxia tasks list`, `galaxia projects list`, `galaxia targets list`, `galaxia help`.\n")
	sb.WriteString("- Devices & browser: `galaxia devices list|show <id>|wake <id>|keep-awake <id>` (cloud machines and paired devices; alias `galaxia machines`), `galaxia env show`, `galaxia billing`; desktop browser: `galaxia browser open|snapshot|click|fill|read|eval|screenshot|tabs|close` (`--tab <id>`).\n")
	sb.WriteString("- If `galaxia` is not installed: `curl -H \"Authorization: Bearer $GALAXIA_TOKEN\" $GALAXIA_API_URL/api/fleet/summary` (or `/api/threads`).\n")
	sb.WriteString(ChatImageHint + " Rich chat blocks: fenced ```svg``` (diagrams), ```chart``` (JSON KPI/line/bar), and ```files``` (workspace file list) render inline.\n")
	if botID := strings.TrimSpace(thread.CaptainID); botID != "" && !thread.IsCaptain {
		line := "- You are crew of bot `" + botID + "`, which wakes when your turn ends. For code changes, commit on your branch and open a PR with `galaxia prs create` when appropriate (unless told otherwise), and include your result or PR URL in your final message."
		if opts.Stacked {
			line += " " + CrewStackLine
		}
		sb.WriteString(line + "\n")
	}
	if strings.TrimSpace(thread.WorktreePath) != "" {
		sb.WriteString("- You are in an isolated worktree on branch `" + thread.Branch + "`; other agents may work in sibling worktrees of the same repo.\n")
	}

	return strings.TrimSpace(sb.String())
}

// CrewFlowBrief tells a crew thread where it sits in its captain's flow(s): its step, what it
// waits on and what waits on it, and how to reshape the plan when the work changes.
func CrewFlowBrief(refs []db.FlowStepRef) string {
	if len(refs) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Flow")
	for i, r := range refs {
		if i >= 3 {
			sb.WriteString(fmt.Sprintf("\n- ... and %d more flow steps", len(refs)-i))
			break
		}
		line := fmt.Sprintf("\n- You are step `%s` (%s) of `%s` %s.", r.StepKey, collapseCaptainPreview(r.StepTitle, 80), r.FlowCode, collapseCaptainPreview(r.FlowTitle, 80))
		if len(r.After) > 0 {
			line += " After: " + strings.Join(r.After, ", ") + "."
		}
		if len(r.Next) > 0 {
			line += " Waiting on you: " + strings.Join(r.Next, ", ") + "."
		}
		sb.WriteString(line)
	}
	sb.WriteString("\nYour step's status follows your issue and this thread. Only your captain changes the plan: if it should change (a new piece of work, a split, a step no longer needed), propose it with `galaxia flows propose " + refs[0].FlowCode + " '<what>' --detail '<why>'`. Note progress on your own step with `galaxia flows step note " + refs[0].FlowCode + " " + refs[0].StepKey + " '...'`. " + CrewFlowStepOutcomeLine)
	return sb.String()
}

// CrewFlowStepOutcomeLine asks crew to leave their step true before they finish (TON-205): the
// captain moves the step from that note, so a crew that stops without finishing says why.
const CrewFlowStepOutcomeLine = "Before you finish, note the outcome on your step; if you stopped without finishing, say why in the step note so your captain can move it."

// CrewIssueWorkflow tells a crew thread how to keep its assigned issue (exported as
// $GALAXIA_ISSUE_CODE) current with the `galaxia` CLI. Empty when there is no issue code.
func CrewIssueWorkflow(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("`" + code + "` (`$GALAXIA_ISSUE_CODE`) is your native galaxia issue (not GitHub):\n")
	sb.WriteString("- Keep status and progress current (`galaxia issues update $GALAXIA_ISSUE_CODE --status in_progress`, `galaxia issues comment $GALAXIA_ISSUE_CODE '...'`).\n")
	sb.WriteString("- Blocked on owner input: set `--status needs_you` and comment what you need; resume `in_progress` once answered.\n")
	sb.WriteString("- On `[issue comment]` wakes, act on the feedback and reply via `galaxia issues comment $GALAXIA_ISSUE_CODE '...'`.\n")
	sb.WriteString("- Opening a PR with `galaxia prs create` links it to `$GALAXIA_ISSUE_CODE` and moves the issue to `in_review`.")
	return sb.String()
}

// CrewStackLine is injected into a crew thread's brief only when its branch actually participates
// in a recorded stack (has a parent layer or children).
const CrewStackLine = "Stacked branch: run `galaxia prs stack` to see parent/children, `galaxia prs restack [--push]` after the parent moves, `galaxia prs create --base <parent>` for a stacked PR, or `galaxia prs land` to merge into a batch branch."

// CrewPRDraftNote is added to a crew thread's instructions when its bot opens PRs as drafts
// (botConfig.prDefaultDraft).
const CrewPRDraftNote = "## Pull requests\n\nYour bot opens pull requests as drafts: use `galaxia prs create --draft`."

// ResolveWorkspaceAPIURL returns a reachable GALAXIA_API_URL for the execution target kind.
func ResolveWorkspaceAPIURL(serverAPIURL string, targetKind protocol.TargetKind) string {
	base := strings.TrimRight(strings.TrimSpace(serverAPIURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8618"
	}
	if targetKind != protocol.TargetKindDocker {
		return base
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	host := strings.ToLower(u.Hostname())
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		if port := u.Port(); port != "" {
			u.Host = "host.docker.internal:" + port
		} else {
			u.Host = "host.docker.internal"
		}
		return u.String()
	}
	return base
}

// ResolveCaptainAPIURL returns a reachable GALAXIA_API_URL for the execution target kind.
// Kept exported for backward compatibility; delegates to ResolveWorkspaceAPIURL.
func ResolveCaptainAPIURL(serverAPIURL string, targetKind protocol.TargetKind) string {
	return ResolveWorkspaceAPIURL(serverAPIURL, targetKind)
}

func collapseCaptainPreview(s string, maxLen int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return strings.TrimSpace(string(runes[:maxLen])) + "..."
}
