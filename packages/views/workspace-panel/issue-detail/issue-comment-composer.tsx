import * as React from "react";
import { ArrowUp } from "lucide-react";
import { useAddIssueComment, type Issue } from "@ton618/core";
import { cn, toast } from "@ton618/ui";

/** Sticky "Leave a comment" composer at the bottom of an issue tab. ⌘/Ctrl+Enter posts. */
export function IssueCommentComposer({ issue }: { issue: Issue }): React.JSX.Element {
  const addComment = useAddIssueComment();
  const [draft, setDraft] = React.useState("");
  const ref = React.useRef<HTMLTextAreaElement>(null);

  React.useEffect(() => {
    setDraft("");
  }, [issue.id]);

  // Grow with the text up to ~8 lines.
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft]);

  const submit = () => {
    const body = draft.trim();
    if (!body || addComment.isPending) return;
    setDraft("");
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
      className="shrink-0 border-t-[0.5px] border-border-1 bg-panel px-3 pt-2 pb-3"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className="flex items-end gap-1.5 rounded-lg border-[0.5px] border-border-2 bg-card px-2.5 py-1.5 shadow-card transition-colors focus-within:border-border-3"
      >
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          rows={1}
          placeholder="Leave a comment…"
          aria-label="Leave a comment"
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              submit();
            }
          }}
          className="max-h-40 min-h-6 flex-1 resize-none bg-transparent py-0.5 text-label text-foreground outline-none placeholder:text-muted-foreground-3"
        />
        <button
          type="submit"
          disabled={!canSend}
          aria-label="Post comment"
          title="Post comment (⌘Enter)"
          className={cn(
            "inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors disabled:cursor-not-allowed",
            canSend
              ? "bg-primary text-primary-foreground hover:opacity-90"
              : "bg-secondary text-muted-foreground-3",
          )}
        >
          <ArrowUp className="size-3.5" />
        </button>
      </form>
    </div>
  );
}
