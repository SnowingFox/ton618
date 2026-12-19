import * as React from "react";
import { ArrowUp } from "lucide-react";
import { useAddIssueComment, type Issue, type Thread } from "@ton618/core";
import {
  Textarea,
  Button, cn, toast, fieldFocusWithin } from "@ton618/ui";
import { getActiveMentionToken } from "../../composer/composer-logic";
import { BotAvatar, ThreadChip, type BotIdentity } from "../issue-primitives";

export interface MentionCandidate {
  id: string;
  kind: "captain" | "crew";
  label: string;
  insertToken: string;
  sublabel?: string;
  bot?: BotIdentity;
  threadCode?: string;
}

/** Build `@mention` candidates from workspace Captains and crew threads. */
export function buildCommentMentionCandidates(
  bots: readonly BotIdentity[],
  crew: readonly Thread[],
  query: string,
): MentionCandidate[] {
  const q = query.trim().toLowerCase();
  const botIds = new Set<string>();
  const out: MentionCandidate[] = [];

  for (const b of bots) {
    botIds.add(b.id);
    const label = b.name.trim() || "Captain";
    if (!q || label.toLowerCase().includes(q)) {
      out.push({
        id: `captain:${b.id}`,
        kind: "captain",
        label,
        insertToken: label,
        sublabel: "Captain",
        bot: b,
      });
    }
  }

  for (const t of crew) {
    if (botIds.has(t.id)) continue;
    const title = t.title?.trim() || "Untitled thread";
    const code = t.code?.trim();
    const hay = `${code ?? ""} ${title}`.toLowerCase();
    if (!q || hay.includes(q)) {
      out.push({
        id: `crew:${t.id}`,
        kind: "crew",
        label: title,
        insertToken: code || title,
        sublabel: code,
        threadCode: code,
      });
    }
  }

  return out.slice(0, 12);
}

/** Sticky "Leave a comment" composer at the bottom of an issue tab. ⌘/Ctrl+Enter posts. */
export function IssueCommentComposer({
  issue,
  bots = [],
  crew = [],
}: {
  issue: Issue;
  bots?: readonly BotIdentity[];
  crew?: readonly Thread[];
}): React.JSX.Element {
  const addComment = useAddIssueComment();
  const [draft, setDraft] = React.useState("");
  const [caretPos, setCaretPos] = React.useState(0);
  const [mentionIndex, setMentionIndex] = React.useState(0);
  const [mentionDismissed, setMentionDismissed] = React.useState(false);
  const ref = React.useRef<HTMLTextAreaElement>(null);

  React.useEffect(() => {
    setDraft("");
    setCaretPos(0);
    setMentionDismissed(false);
  }, [issue.id]);

  // Grow with the text up to ~8 lines.
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft]);

  const mentionToken = React.useMemo(
    () => (mentionDismissed ? null : getActiveMentionToken(draft, caretPos)),
    [draft, caretPos, mentionDismissed],
  );

  const mentionCandidates = React.useMemo(
    () =>
      mentionToken
        ? buildCommentMentionCandidates(bots, crew, mentionToken.query)
        : [],
    [mentionToken, bots, crew],
  );

  const mentionOpen = Boolean(mentionToken) && mentionCandidates.length > 0;

  React.useEffect(() => {
    setMentionIndex(0);
  }, [mentionToken?.query, mentionToken?.start]);

  const insertMention = (candidate: MentionCandidate) => {
    if (!mentionToken) return;
    const before = draft.slice(0, mentionToken.start);
    const after = draft.slice(caretPos);
    const inserted = `@${candidate.insertToken} `;
    const nextValue = `${before}${inserted}${after}`;
    const nextCaret = before.length + inserted.length;
    setDraft(nextValue);
    setCaretPos(nextCaret);
    setMentionDismissed(false);
    requestAnimationFrame(() => {
      const el = ref.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(nextCaret, nextCaret);
    });
  };

  const submit = () => {
    const body = draft.trim();
    if (!body || addComment.isPending) return;
    setDraft("");
    setCaretPos(0);
    setMentionDismissed(false);
    addComment.mutate(
      { issueId: issue.id, body },
      {
        onError: (err) => {
          setDraft(body);
          toast.error(err.message || "Couldn't post comment");
        },
      },
    );
  };

  const canSend = Boolean(draft.trim()) && !addComment.isPending;

  return (
    <div
      data-slot="issue-comment-composer"
      className="relative shrink-0 border-t-[0.5px] border-border-1 bg-panel px-4 pt-2 pb-3"
    >
      {mentionOpen && (
        <div
          role="listbox"
          aria-label="Mention captain or thread"
          data-slot="issue-mention-menu"
          className="ton-row-enter absolute right-4 bottom-full left-4 z-20 mb-1.5 max-h-56 overflow-y-auto rounded-lg border-[0.5px] border-border-2 bg-popover p-1"
        >
          {mentionCandidates.map((cand, idx) => (
            <Button variant="ghost"
              key={cand.id}
              type="button"
              role="option"
              aria-selected={idx === mentionIndex}
              onMouseDown={(e) => {
                e.preventDefault();
                insertMention(cand);
              }}
              onMouseEnter={() => setMentionIndex(idx)}
              className={cn(
                "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-caption transition-colors",
                idx === mentionIndex
                  ? "bg-popover-hover text-foreground"
                  : "text-foreground/85 hover:bg-popover-hover",
              )}
            >
              {cand.kind === "captain" && cand.bot ? (
                <BotAvatar bot={cand.bot} size={15} />
              ) : (
                <ThreadChip id={cand.id.startsWith("crew:") ? cand.id.slice(5) : undefined} code={cand.threadCode} title={cand.label} size={15} />
              )}
              {cand.kind === "crew" && cand.sublabel && (
                <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
                  {cand.sublabel}
                </span>
              )}
              <span className="min-w-0 flex-1 truncate">{cand.label}</span>
              {cand.kind === "captain" && (
                <span className="shrink-0 text-micro text-muted-foreground-3">Captain</span>
              )}
            </Button>
          ))}
        </div>
      )}

      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className={cn("flex items-end gap-1.5 rounded-lg border-[0.5px] border-border-2 bg-card px-2.5 py-1.5", fieldFocusWithin)}
      >
        <Textarea
          ref={ref}
          value={draft}
          onChange={(e) => {
            setDraft(e.target.value);
            setCaretPos(e.target.selectionStart ?? e.target.value.length);
            setMentionDismissed(false);
          }}
          onSelect={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? draft.length);
          }}
          rows={1}
          placeholder="Leave a comment… (@ to mention)"
          aria-label="Leave a comment"
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            if (mentionOpen) {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setMentionIndex((i) => (i + 1) % mentionCandidates.length);
                return;
              }
              if (e.key === "ArrowUp") {
                e.preventDefault();
                setMentionIndex(
                  (i) => (i - 1 + mentionCandidates.length) % mentionCandidates.length,
                );
                return;
              }
              if (e.key === "Enter" || e.key === "Tab") {
                e.preventDefault();
                const picked = mentionCandidates[mentionIndex];
                if (picked) insertMention(picked);
                return;
              }
              if (e.key === "Escape") {
                e.preventDefault();
                setMentionDismissed(true);
                return;
              }
            }
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              submit();
            }
          }}
          className="max-h-40 min-h-6 flex-1 resize-none bg-transparent py-0.5 text-caption leading-5 text-foreground outline-none placeholder:text-muted-foreground-3"
        />
        <Button variant="ghost"
          type="submit"
          disabled={!canSend}
          aria-label="Post comment"
          title="Post comment (⌘Enter)"
          className={cn(
            "inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md border-[0.5px] transition-[color,background-color,border-color,box-shadow] duration-100 disabled:cursor-not-allowed",
            canSend
              ? "border-[0.5px] border-border-2 bg-button text-foreground shadow-plate hover:bg-button-hover"
              : "border-transparent bg-secondary text-muted-foreground-3",
          )}
        >
          <ArrowUp className="size-3.5" />
        </Button>
      </form>
    </div>
  );
}
