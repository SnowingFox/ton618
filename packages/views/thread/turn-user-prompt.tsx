import * as React from "react";
import { Check, Copy, FileCode2, History, ImagePlus, Pencil, X } from "lucide-react";
import {
  editedClipboardRanges,
  trimBlankLines,
  useEditTurn,
  useRewindTurn,
  type ChatBlock,
  type RewindTurnResult,
  type TurnAttachment,
  type TurnRecord,
} from "@ton618/core";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
  Textarea,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  extractClipboardFiles,
  processAttachmentFiles,
} from "../composer/attachments";
import { isFileCardAttachment } from "../composer/mention-tokens";
import {
  WorkstreamHumanTurnRow,
  type WorkstreamTurnMeta,
} from "../workstreams/workstream-message-row";
import type { ChatPerson, messageOrigin } from "../workstreams/workstream-model";
import { ThreadPromptRow } from "./captain-message-bubble";
import type { RowPlace } from "./chat-row-groups";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { InboundMessageBubble, type InboundMessage } from "./inbound-message";
import { OutcomeCommandStatus, OutcomeCommandToken } from "./outcome-command";
import {
  AttachmentThumbnails,
  InlineHighlightedText,
  MESSAGE_ACTION_CLASS,
  PlanToken,
} from "./turn-attachments";
import { useThreadRunSettings } from "./thread-run-settings";
import { TurnReplyHeader } from "./turn-reply-header";
import { WaitingActions, namedThread, useMessageRow } from "./waiting-row";

/** Quiet confirmation once a rewind put the message back in the composer. */
export function rewoundToast(result: RewindTurnResult): void {
  const restored = result.userMessage.trim() || (result.attachments?.length ?? 0) > 0;
  const title = result.filesRestored ? "Rewound · files restored" : "Rewound";
  toast.message(title, {
    id: `rewound-${result.threadId}`,
    description: restored ? "Your message is back in the composer" : undefined,
  });
}

/** "Rewind to here" with a confirm popover (conversation only, or + files). */
function RewindAction({
  threadId,
  turnId,
  disabled,
}: {
  threadId: string;
  turnId: string;
  disabled: boolean;
}): React.JSX.Element {
  // The prompt goes back in the composer and the toast shows from the hook's own callbacks:
  // this row unmounts as soon as the transcript is trimmed (TON-128).
  const rewind = useRewindTurn({
    onRewound: rewoundToast,
    onError: (err) => toast.error(`Couldn't rewind: ${err.message}`),
  });
  const [open, setOpen] = React.useState(false);

  const run = (restoreFiles: boolean) => {
    setOpen(false);
    rewind.mutate({ threadId, turnId, restoreFiles });
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Pressable
            type="button"
            disabled={disabled}
            aria-label="Rewind to here"
            title={disabled ? "Stop the agent to rewind" : "Rewind to here"}
            data-slot="user-message-rewind"
            className={MESSAGE_ACTION_CLASS}
          />
        }
      >
        <History className="size-[13px]" />
      </PopoverTrigger>
      <PopoverContent side="bottom" align="end" className="w-64 p-1.5">
        <p className="px-2 pt-1 pb-1.5 text-[12px] leading-snug text-muted-foreground-2">
          Remove this message and everything after it, then edit and resend.
        </p>
        <Pressable
          type="button"
          disabled={rewind.isPending}
          onClick={() => run(false)}
          className="flex w-full cursor-pointer flex-col items-start rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:opacity-50"
        >
          <span className="text-[13px] font-medium text-foreground">Rewind conversation</span>
          <span className="text-[11.5px] text-muted-foreground-3">Files stay as they are</span>
        </Pressable>
        <Pressable
          type="button"
          disabled={rewind.isPending}
          onClick={() => run(true)}
          className="flex w-full cursor-pointer flex-col items-start rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:opacity-50"
        >
          <span className="text-[13px] font-medium text-foreground">
            Rewind conversation + restore files
          </span>
          <span className="text-[11.5px] text-muted-foreground-3">
            Undo file changes made since this message
          </span>
        </Pressable>
      </PopoverContent>
    </Popover>
  );
}

export interface TurnUserPromptProps {
  threadId: string;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  userMessageText: string;
  outcomeCommand: boolean;
  captainTitle?: string;
  readOnly: boolean;
  threadBusy: boolean;
  timestampLabel: string;
  inboundMessage: InboundMessage | null;
  chatSender: ChatPerson | null;
  chatOrigin: ReturnType<typeof messageOrigin> | undefined;
  chatMeta: WorkstreamTurnMeta;
  place?: RowPlace;
  onOpenDrivePath: (drivePath: string) => void;
}

export function TurnUserPrompt({
  threadId,
  turn,
  blocks,
  userMessageText,
  outcomeCommand,
  captainTitle,
  readOnly,
  threadBusy,
  timestampLabel,
  inboundMessage,
  chatSender,
  chatOrigin,
  chatMeta,
  place,
  onOpenDrivePath,
}: TurnUserPromptProps): React.JSX.Element | null {
  const editTurn = useEditTurn();
  const row = useMessageRow();
  const { waiting } = row;
  const [copiedUser, setCopiedUser] = React.useState(false);
  const [editingUser, setEditingUser] = React.useState(false);
  const [editDraft, setEditDraft] = React.useState(userMessageText);
  const [editAttachments, setEditAttachments] = React.useState<TurnAttachment[]>([]);
  const originalAttachmentIdsRef = React.useRef<Set<string>>(new Set());
  const editTextareaRef = React.useRef<HTMLTextAreaElement>(null);
  const editFileInputRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (!editingUser) {
      setEditDraft(userMessageText);
    }
  }, [userMessageText, editingUser]);

  React.useLayoutEffect(() => {
    if (!editingUser) return;
    const el = editTextareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 260)}px`;
  }, [editingUser, editDraft]);

  const startEditingUser = () => {
    const existing = turn.attachments ?? [];
    originalAttachmentIdsRef.current = new Set(existing.map((a) => a.id));
    setEditAttachments(existing);
    setEditDraft(userMessageText);
    setEditingUser(true);
    window.requestAnimationFrame(() => {
      const el = editTextareaRef.current;
      if (el) {
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      }
    });
  };

  const cancelEditingUser = () => {
    setEditingUser(false);
    setEditDraft(userMessageText);
    setEditAttachments([]);
  };

  const addEditFiles = async (files: readonly File[]) => {
    if (files.length === 0) return;
    const uploadCount = editAttachments.filter((a) => a.kind !== "skill" && a.kind !== "clipboard").length;
    const { attachments: added, errors } = await processAttachmentFiles(files, uploadCount);
    for (const msg of errors) toast.error(msg);
    if (added.length > 0) {
      setEditAttachments((prev) => [...prev, ...added]);
    }
  };

  const handleEditPaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const files = extractClipboardFiles(event.clipboardData);
    if (files.length === 0) return;
    const hasText = Boolean(event.clipboardData?.getData("text/plain"));
    if (!hasText) event.preventDefault();
    void addEditFiles(files);
  };

  const handleEditFilePick = (event: React.ChangeEvent<HTMLInputElement>) => {
    const files = event.target.files ? Array.from(event.target.files) : [];
    event.target.value = "";
    if (files.length > 0) void addEditFiles(files);
    editTextareaRef.current?.focus();
  };

  const runSettings = useThreadRunSettings();
  const submitEditedUser = () => {
    // Read at submit time: subscribing re-rendered every mounted turn on each composer change.
    const { harness, modelKey, routeId, effort, fastMode, planMode, permissionMode } = runSettings.read();
    const trimmed = trimBlankLines(editDraft);
    const visibleEditAttachments = editAttachments.filter((a) => a.kind !== "skill" && a.kind !== "clipboard");
    if ((!trimmed && visibleEditAttachments.length === 0) || editTurn.isPending) return;
    // Reuse already-stored images/files by ID (and blobId for uploads) without re-sending their
    // bytes; only newly pasted/picked attachments carry `dataUrl`. The stored compact URL is a
    // reference, never re-sent as image data (TON-87).
    const wireAttachments: TurnAttachment[] = editAttachments.map((att) => {
      if (
        originalAttachmentIdsRef.current.has(att.id) &&
        (att.kind === "image" || att.kind === "file")
      ) {
        return {
          id: att.id,
          kind: att.kind,
          name: att.name,
          mimeType: att.mimeType,
          size: att.size,
          path: att.path,
          ...(att.blobId ? { blobId: att.blobId } : {}),
          ...(att.drivePath ? { drivePath: att.drivePath } : {}),
        };
      }
      return att;
    });
    editTurn.mutate(
      {
        threadId,
        turnId: turn.id,
        input: {
          message: trimmed,
          attachments: editedClipboardRanges(userMessageText, trimmed, wireAttachments),
          harness: harness || turn.harness,
          modelKey: modelKey || turn.modelKey,
          routeId: routeId || turn.routeId,
          effort: effort || turn.effort,
          fastMode,
          planMode: turn.planMode ?? planMode,
          permissionMode,
          // An edited outcome command stays one; the captain still reads "New outcome: …".
          ...(outcomeCommand ? { message: `New outcome: ${trimmed}`, intent: turn.intent } : {}),
        },
      },
      {
        onSuccess: () => {
          setEditingUser(false);
          setEditAttachments([]);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleCopyPrompt = async () => {
    if (await copyText(userMessageText)) {
      setCopiedUser(true);
      window.setTimeout(() => setCopiedUser(false), 1600);
    }
  };

  // A crew thread's brief or a captain's message to it: the captain's chat message (TON-349). In a chat,
  // the message of a thread that waits for its turn (TON-433).
  if (inboundMessage?.kind === "thread" && (!chatSender || namedThread(row, inboundMessage) !== undefined)) {
    return (
      <ThreadPromptRow
        threadId={threadId}
        message={inboundMessage}
        sentAt={turn.startedAt}
        timestampLabel={timestampLabel}
        attachments={turn.attachments}
        onOpenDrivePath={onOpenDrivePath}
        place={place}
      />
    );
  }

  if (inboundMessage) {
    return (
      <div className="flex min-w-0 justify-end">
        <div className="flex min-w-0 max-w-full flex-col items-end sm:max-w-[85%]">
          <InboundMessageBubble
            message={inboundMessage}
            timestamp={waiting ? undefined : timestampLabel || undefined}
            attachments={
              turn.attachments && turn.attachments.length > 0 ? (
                <AttachmentThumbnails attachments={turn.attachments} />
              ) : undefined
            }
          />
          {waiting && <WaitingActions waiting={waiting} text={inboundMessage.body} at="below" word />}
        </div>
      </div>
    );
  }

  if (!turn.userMessage && !(turn.attachments && turn.attachments.length > 0)) {
    return null;
  }

  return (
    <div className={cn("group/prompt flex", chatSender ? "min-w-0 flex-col" : "justify-end")}>
      {editingUser ? (
        <div
          data-slot="user-message-editor"
          className={cn(
            "flex w-full max-w-[85%] flex-col gap-2 rounded-2xl border-[0.5px] border-border-2 bg-card px-3.5 py-2.5",
          )}
        >
          <input
            ref={editFileInputRef}
            type="file"
            multiple
            accept="image/png,image/jpeg,image/gif,image/webp,*/*"
            tabIndex={-1}
            aria-hidden="true"
            onChange={handleEditFilePick}
            className="hidden"
          />
          {editAttachments.some(
            (a) => (a.kind === "image" && a.dataUrl) || isFileCardAttachment(a),
          ) && (
            <div
              data-slot="edit-message-attachments"
              className="flex flex-wrap items-center gap-1.5"
            >
              {editAttachments
                .filter((a) => a.kind === "image" && a.dataUrl)
                .map((image) => (
                  <div
                    key={image.id}
                    className="group/eimg relative size-14 shrink-0 overflow-hidden rounded-md border-[0.5px] border-border-1 bg-background/40"
                  >
                    <img
                      src={image.dataUrl}
                      alt={image.name}
                      className="block size-full object-cover"
                    />
                    <Pressable
                      type="button"
                      aria-label={`Remove ${image.name}`}
                      onClick={() =>
                        setEditAttachments((prev) =>
                          prev.filter((item) => item.id !== image.id),
                        )
                      }
                      className="absolute top-0.5 right-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-full bg-background/85 text-foreground shadow-xs opacity-0 transition-opacity group-hover/eimg:opacity-100 focus-visible:opacity-100 focus-visible:ring-0"
                    >
                      <X className="size-2.5" />
                    </Pressable>
                  </div>
                ))}
              {editAttachments.filter(isFileCardAttachment).map((att) => (
                <span
                  key={att.id}
                  className="inline-flex h-6 items-center gap-1 rounded-full border border-border-1 bg-secondary/70 pr-1 pl-2 font-mono text-[11px] text-muted-foreground-1"
                >
                  <FileCode2 className="size-3 shrink-0" />
                  <span className="max-w-[160px] truncate">{att.name}</span>
                  <Pressable
                    type="button"
                    aria-label={`Remove ${att.name}`}
                    onClick={() =>
                      setEditAttachments((prev) =>
                        prev.filter((item) => item.id !== att.id),
                      )
                    }
                    className="inline-flex size-4 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 hover:bg-secondary hover:text-foreground focus-visible:ring-0"
                  >
                    <X className="size-2.5" />
                  </Pressable>
                </span>
              ))}
            </div>
          )}
          <Textarea
            ref={editTextareaRef}
            rows={1}
            value={editDraft}
            onChange={(e) => setEditDraft(e.target.value)}
            onPaste={handleEditPaste}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                cancelEditingUser();
              } else if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                submitEditedUser();
              }
            }}
            className="block field-sizing-fixed min-h-0 max-h-[260px] w-full resize-none rounded-none border-0 bg-transparent px-0 py-0 text-[13.5px] leading-relaxed text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0"
          />
          <div className="flex items-center justify-between gap-1.5">
            <Pressable
              type="button"
              onClick={() => editFileInputRef.current?.click()}
              title="Attach image or file"
              aria-label="Attach image or file"
              className="inline-flex size-7 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <ImagePlus className="size-3.5" />
            </Pressable>
            <div className="flex items-center gap-1.5">
              <Pressable
                type="button"
                onClick={cancelEditingUser}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-full px-2.5 text-[12px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                <span>Cancel</span>
                <span className="text-[10.5px] text-muted-foreground-3">Esc</span>
              </Pressable>
              <Pressable
                type="button"
                disabled={
                  (!editDraft.trim() &&
                    editAttachments.every((a) => a.kind === "skill" || a.kind === "clipboard")) ||
                  editTurn.isPending
                }
                onClick={submitEditedUser}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-full border-[0.5px] border-border-3 px-3 text-[12px] font-medium text-foreground outline-none transition-colors duration-100 hover:bg-secondary disabled:opacity-45 focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                <span>{editTurn.isPending ? "Saving…" : "Save & Send"}</span>
                <span className="text-[10.5px] opacity-80">⌘⏎</span>
              </Pressable>
            </div>
          </div>
        </div>
      ) : chatSender ? (
        <WorkstreamHumanTurnRow
          person={chatSender}
          place={place}
          origin={chatOrigin}
          meta={chatMeta}
          threadId={threadId}
          turnId={turn.id}
          turnStatus={turn.status}
          text={userMessageText}
          replyTo={turn.replyTo}
          readOnly={readOnly}
          onEdit={startEditingUser}
          blocks={blocks}
          captainName={captainTitle}
          outcomeCommand={outcomeCommand}
        >
          {turn.attachments && turn.attachments.length > 0 && (
            <AttachmentThumbnails
              attachments={turn.attachments}
              onOpenDrivePath={onOpenDrivePath}
            />
          )}
          {(turn.planMode || outcomeCommand || userMessageText) && (
            <CollapsibleMessageText>
              <p className="whitespace-pre-wrap break-words">
                {outcomeCommand ? <OutcomeCommandToken /> : turn.planMode && <PlanToken />}
                {userMessageText && (
                  <InlineHighlightedText text={userMessageText} attachments={turn.attachments} />
                )}
              </p>
            </CollapsibleMessageText>
          )}
        </WorkstreamHumanTurnRow>
      ) : (
        <div className="flex max-w-[92%] min-w-0 flex-col items-end sm:max-w-[85%]">
          {turn.replyTo && (
            <TurnReplyHeader
              threadId={threadId}
              replyTo={turn.replyTo}
              align="end"
              className="max-w-full"
            />
          )}
          <div
            data-slot="user-message"
            onDoubleClick={readOnly || waiting ? undefined : startEditingUser}
            className="max-w-full rounded-2xl bg-secondary/75 px-3 py-2 text-[12.5px] leading-[1.55] text-foreground"
          >
            {turn.attachments && turn.attachments.length > 0 && (
              <AttachmentThumbnails
                attachments={turn.attachments}
                onOpenDrivePath={onOpenDrivePath}
              />
            )}
            {(turn.planMode || outcomeCommand || userMessageText) && (
              <CollapsibleMessageText>
                <p className="whitespace-pre-wrap break-words">
                  {outcomeCommand ? <OutcomeCommandToken /> : turn.planMode && <PlanToken />}
                  {userMessageText && (
                    <InlineHighlightedText
                      text={userMessageText}
                      attachments={turn.attachments}
                    />
                  )}
                </p>
              </CollapsibleMessageText>
            )}
          </div>

          {outcomeCommand && !waiting && (
            <OutcomeCommandStatus
              className="mt-1"
              captainId={threadId}
              captainName={captainTitle}
              turnId={turn.id}
              ended={turn.status === "failed" || turn.status === "cancelled"}
            />
          )}

          {/* Actions below the bubble: height always reserved, only opacity changes */}
          {waiting ? <div className="mt-1"><WaitingActions waiting={waiting} text={userMessageText} at="below" word /></div> : <div
            data-slot="user-message-actions"
            className="mt-1 flex h-6 items-center gap-0.5 opacity-0 transition-opacity duration-150 group-hover/prompt:opacity-100 focus-within:opacity-100"
          >
            {timestampLabel && (
              <span className="mr-1 text-[10.5px] text-muted-foreground-2 tabular-nums">
                {timestampLabel}
              </span>
            )}
            {!readOnly && (
              <Pressable
                type="button"
                onClick={startEditingUser}
                aria-label="Edit message"
                title="Edit message"
                className={MESSAGE_ACTION_CLASS}
              >
                <Pencil className="size-[13px]" />
              </Pressable>
            )}
            <Pressable
              type="button"
              onClick={handleCopyPrompt}
              aria-label="Copy message"
              title="Copy message"
              className={MESSAGE_ACTION_CLASS}
            >
              {copiedUser ? (
                <Check className="size-[13px]" />
              ) : (
                <Copy className="size-3" />
              )}
            </Pressable>
            {!readOnly && (
              <RewindAction
                threadId={threadId}
                turnId={turn.id}
                disabled={threadBusy}
              />
            )}
          </div>}
        </div>
      )}
    </div>
  );
}
