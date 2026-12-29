import * as React from "react";
import { Check, Lock, Pencil, X } from "lucide-react";
import type { Thread } from "@ton618/core";
import { DotGridLoader, Input, LarkLogo, Pressable, Skeleton, cn } from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import type { getThreadStatusMeta } from "../common/format";
import { WorkstreamTitleLarkMark } from "../workstreams";

export interface ThreadTitleProps {
  threadId: string | undefined;
  thread: Thread | undefined;
  isBot: boolean;
  isLoading: boolean;
  readOnly: boolean;
  statusMeta: ReturnType<typeof getThreadStatusMeta>;
  editingTitle: boolean;
  titleInput: string;
  onTitleInputChange: (value: string) => void;
  onStartTitleEdit: () => void;
  onCommitTitleEdit: () => void;
  onCancelTitleEdit: () => void;
}

/** The thread's name in the top bar; a click renames it. Its files and pages are tabs of the right panel (TON-623). */
export function ThreadTitle({
  threadId, thread, isBot, isLoading, readOnly, statusMeta, editingTitle, titleInput,
  onTitleInputChange, onStartTitleEdit, onCommitTitleEdit, onCancelTitleEdit,
}: ThreadTitleProps): React.JSX.Element {
  if (editingTitle) {
    return (
      <form
        onSubmit={(e) => {
          e.preventDefault();
          onCommitTitleEdit();
        }}
        className="flex items-center gap-1"
      >
        <Input
          type="text"
          value={titleInput}
          onChange={(e) => onTitleInputChange(e.target.value)}
          onBlur={onCommitTitleEdit}
          onKeyDown={(e) => {
            if (e.key === "Escape") onCancelTitleEdit();
          }}
          autoFocus
          className="h-7 w-64 rounded-md border border-ring bg-field-bg px-2 py-0 text-label font-medium text-foreground outline-none focus-visible:ring-0"
        />
        <Pressable
          type="submit"
          aria-label="Save title"
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-success hover:bg-secondary"
        >
          <Check className="size-3.5" />
        </Pressable>
        <Pressable
          type="button"
          onClick={onCancelTitleEdit}
          aria-label="Cancel rename"
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary"
        >
          <X className="size-3.5" />
        </Pressable>
      </form>
    );
  }

  return (
    <Pressable
      type="button"
      data-slot="thread-title"
      onClick={onStartTitleEdit}
      title="Click to rename thread"
      className="group/title flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left transition-colors outline-none -ml-1.5 text-label hover:bg-secondary"
    >
      {isBot ? (
        // Bot: 18px avatar with the status dot as a bottom-right badge. The
        // slot is fixed so loading → loaded never shifts the title.
        <span
          data-slot="bot-header-avatar"
          className="relative grid size-[18px] shrink-0 place-items-center"
        >
          {thread || !isLoading ? (
            <CaptainAvatar
              avatar={thread?.captainAvatar}
              name={thread?.title || "Bot"}
              seed={thread?.id ?? threadId}
              size={18}
            />
          ) : (
            <Skeleton className="size-[18px] rounded-[4px]" />
          )}
          {statusMeta.tone === "working" ? (
            // Working: the pixel loader in a small plate, like the sidebar's bot row
            <span
              data-slot="thread-header-working"
              className="absolute -right-1 -bottom-1 grid size-3 place-items-center rounded-[3px] bg-panel text-foreground/80"
            >
              <DotGridLoader size={8} label="Working" />
            </span>
          ) : (
            <span
              aria-hidden="true"
              className={cn(
                "absolute -right-[3px] -bottom-[3px] size-[7px] rounded-full ring-[1.5px] ring-panel",
                statusMeta.dotClass,
              )}
            />
          )}
        </span>
      ) : (
        // Fixed slot: the dot at rest, the pixel loader while working (TON-138)
        <span className="grid size-2.5 shrink-0 place-items-center">
          {statusMeta.tone === "working" ? (
            <span
              data-slot="thread-header-working"
              className="grid place-items-center text-foreground/75"
            >
              <DotGridLoader size={10} label="Working" />
            </span>
          ) : (
            <span className={cn("size-2 rounded-full", statusMeta.dotClass)} />
          )}
        </span>
      )}
      {thread?.visibility === "private" && (
        <Lock
          aria-label="Private thread (only you and its editors can see it)"
          className="size-3 shrink-0 text-muted-foreground-2"
        />
      )}
      {readOnly && (
        <span
          data-slot="thread-view-only-chip"
          title="You can view this thread but not change it"
          className="inline-flex shrink-0 items-center rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
        >
          View only
        </span>
      )}
      {thread?.integrationBotId && (
        <span
          data-slot="integration-thread-chip"
          title="A Lark conversation, answered by its captain off the main chat"
          className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
        >
          <LarkLogo size={10} />
          Lark
        </span>
      )}
      <span
        key={thread?.title ?? "loading"}
        className="animate-crossfade-in max-w-[240px] truncate font-medium text-foreground sm:max-w-[360px]"
      >
        {thread?.title || (isLoading ? "Loading…" : "Thread")}
      </span>
      <WorkstreamTitleLarkMark thread={thread} />
      <Pencil
        aria-hidden="true"
        className="size-3 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity group-hover/title:opacity-100"
      />
    </Pressable>
  );
}
