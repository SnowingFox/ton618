import * as React from "react";
import {
  Check,
  Copy,
  FileCode2,
  History,
  ImagePlus,
  Pencil,
  RotateCcw,
  X,
} from "lucide-react";
import {
  useApi,
  useComposerStore,
  useEditTurn,
  usePlatform,
  useShellStore,
  useThread,
  useRewindTurn,
  type RewindTurnResult,
  type TurnAttachment,
  type ChatBlock,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import {
  AgentTranscriptEnter,
  Dialog,
  DialogContent,
  DialogTitle,
  EndOfTurnSummary,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  StreamingMarkdown,
  TextShimmer,
  WorkGroup,
  buildStepGroupSummary,
  cn,
  computeExplorationCounts,
  copyText,
  isServerAssetSrc,
  parseDriveFileHref,
  toast,
  type ChangedFileSummary,
  type WorkGroupAggregateSummary,
  useKeysAtMount,
  usePresence,
  fieldFocusWithin,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { machineFailureCopy } from "../machines/machine-model";
import {
  extractClipboardFiles,
  processAttachmentFiles,
} from "../composer/attachments";
import {
  getSkillNamesFromAttachments,
  mentionTokensFromAttachments,
  splitMentionSegments,
  tokenizeComposerText,
} from "../composer/composer-logic";
import { isFileCardAttachment } from "../composer/mention-tokens";
import { getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";
import { MentionChip } from "../composer/mention-chip";
import {
  BypassPermissionNotice,
  isBypassPermissionError,
} from "./bypass-permission-notice";
import {
  LlmErrorNotice,
  SERVER_RESTARTED_CODE,
  SERVER_RESTARTED_LABEL,
  formatGenericErrorTitle,
  isLlmGatewayError,
} from "./llm-error-notice";
import { RouteErrorNotice, isRouteError } from "./route-error-notice";
import { queuedForCheckoutHint } from "./checkout-status-model";
import { SetupEnvironmentLine, SetupErrorLine } from "./setup-environment-block";
import { CloudStartFailedLine, SandboxStatusLine, isCloudStartFailure } from "./cloud-transcript-lines";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { SavedToDriveChip } from "./saved-to-drive-chip";
import { ActionCardRow } from "./action-card-row";
import { InboundMessageBubble, resolveInboundMessage } from "./inbound-message";
import {
  ChatCaptainColumn,
  ChatHumanMessage,
  ChatThinkingLine,
  chatBubbleClass,
  useChatRoom,
} from "../workstreams/chat-presentation";
import { ChatMessageActions } from "./chat-message-actions";
import { MaybeAnswerBubble } from "./chat-answer-bubble";
import {
  formatChatTime,
  formatChatTimeFull,
  messageOrigin,
  resolveChatPerson,
  stripConnectorMetadata,
  turnSenderId,
} from "../workstreams/workstream-model";
import {
  OutcomeCommandStatus,
  OutcomeCommandToken,
  isOutcomeCommand,
  outcomeCommandGoal,
} from "./outcome-command";
import {
  MachineFailureNotice,
  MachineStatusLine,
  TurnRetryLine,
} from "./machine-turn-status";
import { SubagentGroup } from "./subagent-group";
import {
  deriveLiveActivity,
  estimateTokensFromBlocks,
  getSubagentWaveBoundaryMs,
  isMainAgentStreaming,
  isTaskActive,
  lastMainAgentActivityMs,
  parseTimeMs,
  computeTurnLineStats,
  partitionTurnBlocks,
  splitTurnIntoSegments,
  formatWaitingLabel,
  shouldShowWaitingHint,
  type WaitingHint,
} from "./transcript-model";

/**
 * Fallback gap after the main agent's last output before an active turn without
 * a server `turn_waiting` signal reads as "waiting". Must exceed long LLM
 * thinking/reasoning pauses between tool calls so `WorkGroup` never flips
 * Working ↔ Worked and makes subagent cards twitch. Real idle waits after an
 * intermediate `result` set `turn.waitingOnTasks` and switch immediately.
 */
const MAIN_AGENT_QUIET_MS = 90_000;

/**
 * Is the main agent itself working (streaming, running a tool, or between two
 * of those moments)? Settles to false a few seconds after its last output so
 * the header can switch to "Waiting for N subagents" without flickering.
 *
 * `sinceMs` is when the segment began (turn start or the last steer): a segment
 * where the main agent hasn't produced anything yet counts from then, so a fresh
 * turn reads "Working" rather than "Waiting for" an earlier turn's subagents.
 */
function useMainAgentBusy(
  blocks: readonly ChatBlock[],
  active: boolean,
  sinceMs?: number,
): boolean {
  const streaming = active && isMainAgentStreaming(blocks);
  const lastMs = active ? (lastMainAgentActivityMs(blocks) ?? sinceMs) : undefined;
  const [, forceTick] = React.useState(0);
  const quietForMs = lastMs !== undefined ? Date.now() - lastMs : Infinity;
  const recentlyActive = quietForMs < MAIN_AGENT_QUIET_MS;
  // Keyed on `lastMs`, not the render-time gap: that changed on every render and re-armed
  // the timer each time (TON-45).
  React.useEffect(() => {
    if (!active || streaming || !recentlyActive || lastMs === undefined) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, MAIN_AGENT_QUIET_MS - (Date.now() - lastMs)),
    );
    return () => window.clearTimeout(timer);
  }, [active, streaming, recentlyActive, lastMs]);
  return streaming || (active && recentlyActive);
}

/**
 * How long a live turn must stay quiet after a finished message before a Working line shows
 * under it. Most turns end within ~3s of their last text (p90 2.8s); this keeps that normal
 * ending from flashing a line, while a turn that keeps going says so.
 */
const TEXT_SETTLED_WORKING_MS = 4_000;

/**
 * True once `when` has held and `sinceMs` is at least `quietMs` old. Never sets state per
 * render: one timer re-arms when its inputs change (TON-95).
 */
function useQuietFor(when: boolean, sinceMs: number | undefined, quietMs: number): boolean {
  const [, forceTick] = React.useState(0);
  const quietForMs = when && sinceMs !== undefined ? Date.now() - sinceMs : 0;
  const reached = when && sinceMs !== undefined && quietForMs >= quietMs;
  React.useEffect(() => {
    if (!when || sinceMs === undefined || reached) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, quietMs - (Date.now() - sinceMs)),
    );
    return () => window.clearTimeout(timer);
  }, [when, sinceMs, reached, quietMs]);
  return reached;
}
import { TranscriptStepList, toTranscriptStep } from "./transcript-steps";
import { useThreadReadOnly } from "./thread-read-only";

const PLAN_PREFIX_RE = /^\s*\/plan\b\s*/i;

/** Pure-text colored inline slash tokens matching the composer. */
function PlanToken(): React.JSX.Element {
  return (
    <span
      data-slot="plan-token"
      className="mr-1.5 text-token-plan decoration-[1.5px] underline-offset-[3px] hover:underline"
    >
      /plan
    </span>
  );
}


export function InlineHighlightedText({
  text,
  attachments,
}: {
  text: string;
  attachments?: readonly TurnAttachment[];
}): React.JSX.Element {
  const skillNames = React.useMemo(
    () => getSkillNamesFromAttachments(attachments),
    [attachments],
  );
  const mentionTokens = React.useMemo(
    () => mentionTokensFromAttachments(attachments, "message"),
    [attachments],
  );
  // Hand-typed `@captain:ton618` tokens render as chips too, when they resolve (TON-186).
  const segments = React.useMemo(
    () => splitMentionSegments(tokenizeComposerText(text, skillNames), mentionTokens, { typed: true }),
    [text, skillNames, mentionTokens],
  );

  return (
    <>
      {segments.map((seg, idx) => {
        if (seg.kind === "text") return <React.Fragment key={idx}>{seg.text}</React.Fragment>;
        if (seg.kind === "mention") {
          return (
            <MentionChip
              key={idx}
              text={seg.text}
              kind={seg.mentionKind}
              attachment={attachments?.find((a) => a.id === seg.attachmentId)}
            />
          );
        }
        return (
          <span
            key={idx}
            data-slot={`${seg.kind}-token`}
            className={cn(
              "decoration-[1.5px] underline-offset-[3px] hover:underline",
              (seg.kind === "plan" || seg.kind === "outcomes") && "text-token-plan",
              seg.kind === "btw" && "text-token-btw",
              seg.kind === "skill" && "text-token-skill",
            )}
          >
            {seg.text}
          </span>
        );
      })}
    </>
  );
}

const MESSAGE_ACTION_CLASS =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground disabled:cursor-default disabled:opacity-40 disabled:hover:bg-transparent";

const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect;

/** Single lazy attachment thumbnail with a fixed-size Skeleton overlay and smooth fade-in. */
export function AttachmentThumbnailImage({
  src,
  alt,
  single,
  onOpen,
}: {
  src: string;
  alt: string;
  single: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  const imgRef = React.useRef<HTMLImageElement>(null);
  const [loaded, setLoaded] = React.useState(false);

  useIsomorphicLayoutEffect(() => {
    const img = imgRef.current;
    if (img && img.complete && img.naturalWidth > 0) {
      setLoaded(true);
    } else {
      setLoaded(false);
    }
  }, [src]);

  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={`Open ${alt}`}
      data-slot="attachment-thumbnail"
      data-loaded={loaded ? "true" : "false"}
      className={cn(
        "relative block shrink-0 cursor-zoom-in overflow-hidden rounded-md border-[0.5px] border-border-1 bg-background/40 outline-none transition-opacity hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40",
        single ? "h-20 w-28" : "size-14 sm:size-16",
      )}
    >
      {!loaded && (
        <Skeleton
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 size-full rounded-none"
        />
      )}
      <img
        ref={imgRef}
        src={src}
        alt={alt}
        loading="lazy"
        decoding="async"
        onLoad={() => setLoaded(true)}
        onError={() => setLoaded(true)}
        className={cn(
          "block size-full object-cover transition-opacity duration-200 ease-out",
          loaded ? "opacity-100" : "opacity-0",
        )}
      />
    </button>
  );
}

/**
 * Image attachments as rounded thumbnails (click opens a lightbox) and real files as small
 * cards. Skills and @-mentions (threads, captains, issues, people...) are inline in the text.
 */
export function AttachmentThumbnails({
  attachments,
  onOpenDrivePath,
}: {
  attachments: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
}): React.JSX.Element | null {
  const [openId, setOpenId] = React.useState<string | null>(null);
  const images = attachments.filter((a) => a.kind === "image" && a.dataUrl);
  const files = attachments.filter(isFileCardAttachment);
  const hasSavedDrive = attachments.some((a) => Boolean(a.drivePath?.trim()));
  const open = images.find((a) => a.id === openId);
  if (images.length === 0 && files.length === 0 && !hasSavedDrive) return null;
  return (
    <>
      {images.length > 0 && (
        <div
          data-slot="user-message-images"
          className="mb-2 flex flex-wrap items-center gap-1.5"
        >
          {images.map((image) => (
            <AttachmentThumbnailImage
              key={image.id}
              src={image.dataUrl!}
              alt={image.name}
              single={images.length === 1}
              onOpen={() => setOpenId(image.id)}
            />
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="mb-1.5 flex flex-wrap items-center gap-1">
          {files.map((att) => (
            <span
              key={att.id}
              className="inline-flex h-5 items-center gap-1 rounded-full border border-border-1 bg-card/80 px-1.5 font-mono text-[10.5px] text-muted-foreground-1"
            >
              <FileCode2 className="size-2.5" />
              <span>{att.name}</span>
            </span>
          ))}
        </div>
      )}
      {hasSavedDrive && (
        <SavedToDriveChip
          attachments={attachments}
          onOpenDrivePath={onOpenDrivePath}
        />
      )}
      <Dialog open={open !== undefined} onOpenChange={(next) => !next && setOpenId(null)}>
        <DialogContent
          showCloseButton
          className="max-h-[90dvh] w-auto max-w-[min(92vw,1100px)] overflow-hidden p-0 sm:max-w-[min(92vw,1100px)]"
        >
          <DialogTitle className="sr-only">{open?.name ?? "Image"}</DialogTitle>
          {open && (
            <img
              src={open.dataUrl}
              alt={open.name}
              className="block max-h-[90dvh] max-w-full object-contain"
            />
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}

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
          <button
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
        <button
          type="button"
          disabled={rewind.isPending}
          onClick={() => run(false)}
          className="flex w-full cursor-pointer flex-col items-start rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:opacity-50"
        >
          <span className="text-[13px] font-medium text-foreground">Rewind conversation</span>
          <span className="text-[11.5px] text-muted-foreground-3">Files stay as they are</span>
        </button>
        <button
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
        </button>
      </PopoverContent>
    </Popover>
  );
}

export function buildAggregateSummary(
  blocks: readonly ChatBlock[],
  isActive: boolean = false,
): WorkGroupAggregateSummary | undefined {
  if (blocks.length === 0) return undefined;
  const settledBlocks = blocks.filter(
    (b) =>
      !(
        b.kind === "tool_call" &&
        (b.status === "running" || (b.status as string) === "pending")
      ),
  );
  if (settledBlocks.length === 0) return undefined;
  const steps = settledBlocks.map(toTranscriptStep);
  const counts = computeExplorationCounts(steps);
  const tools =
    counts.directories +
    counts.files +
    counts.searches +
    counts.web +
    counts.mcpTools +
    counts.commands +
    counts.edits;
  if (tools === 0) return undefined;
  // While active, omit `steps` so a single completed shell command renders as
  // "Ran 1 command" (rolling cleanly into "2 commands") instead of echoing a
  // long shell snippet above the live line.
  const summary = buildStepGroupSummary(
    counts,
    false,
    isActive ? undefined : steps,
  );
  if (summary.detailParts.length === 0) return undefined;
  return { action: summary.action, detailParts: summary.detailParts };
}

export interface TurnViewProps {
  threadId: string;
  targetId?: string;
  isCloud?: boolean;
  cwd?: string;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  isActiveTurn?: boolean;
  /** Some turn in the thread is running (rewind is unavailable). */
  threadBusy?: boolean;
  onOpenDiff?: (filePath?: string) => void;
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void;
  /** Background work still running (only for the newest turn). */
  waitingHint?: WaitingHint | null;
  /** A later turn exists (proposed plans here were never reviewed). */
  isLatestTurn?: boolean;
  /** The thread's repository is still being cloned / prepared ("acme/web"): the active turn
   * waits for it, so it says so instead of "Working". */
  waitingForRepo?: string;
  /**
   * The thread's environment setup when it belongs to this turn (TON-88): while running it is
   * the turn's status line, on failure its error line, and once ready a row folded into the
   * turn's first "Worked for" group.
   */
  setupView?: SetupEnvironmentView | null;
  /** Thread for the setup line's inline fix. */
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
}

/**
 * A turn's error, restrained (TON-188, owner rule 2026-12-14): a small muted error dot, the title
 * in the normal foreground and the message muted below it; no card, no red text. Long messages
 * wrap (they are often the only clue), monospace only when they look like a path or command.
 */
export function TurnErrorLine({ title, message }: { title: string; message?: string }): React.JSX.Element {
  const text = message?.trim();
  return (
    <div data-slot="error-block" role="status" className="flex min-w-0 flex-col gap-0.5 text-[13px] leading-[18px]">
      <span className="flex min-w-0 items-center gap-1.5">
        <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-destructive/60" />
        <span className="font-medium text-foreground/85">{title}</span>
      </span>
      {text && (
        <span className="min-w-0 pl-3 whitespace-pre-wrap break-words text-muted-foreground-2">{text}</span>
      )}
    </div>
  );
}

/** A turn that never started because its repository couldn't be checked out: one line in the
 * error tone; the current one carries the fix (TON-88). */
function CheckoutFailedLine({
  message,
  setupView,
  setupThread,
}: {
  message?: string;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
}): React.JSX.Element {
  if (setupView?.phase === "error") {
    return <SetupEnvironmentLine view={setupView} thread={setupThread} />;
  }
  return (
    <div data-slot="checkout-failed">
      <SetupErrorLine message={message || "Couldn't check out the repository"} />
    </div>
  );
}

/** The final answer, as a chat bubble when the turn is drawn as a chat (TON-228). */
/**
 * The captain's side of a turn. In transcript presentation it is the plain stream column; in
 * chat presentation it gets the captain's avatar and name, and once the turn has answered its
 * steps fold behind one quiet "Show steps" row.
 */
function ChatCaptainFrame({
  room,
  working,
  showInlineThinking,
  timestamp,
  timestampTooltip,
  children,
}: {
  room: ReturnType<typeof useChatRoom>;
  working: boolean;
  showInlineThinking?: boolean;
  timestamp?: string;
  timestampTooltip?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  if (!room) {
    return <div className="flex flex-col gap-2.5 px-[var(--conversation-text-inset)]">{children}</div>;
  }
  return (
    <ChatCaptainColumn
      room={room}
      working={working}
      showInlineThinking={showInlineThinking}
      timestamp={timestamp}
      timestampTooltip={timestampTooltip}
    >
      {children}
    </ChatCaptainColumn>
  );
}

export const TurnView = React.memo(function TurnView({
  threadId,
  targetId,
  isCloud = false,
  cwd,
  turn,
  blocks,
  isActiveTurn = false,
  threadBusy = false,
  onOpenDiff,
  onOpenFile,
  waitingHint,
  isLatestTurn = true,
  waitingForRepo,
  setupView,
  setupThread,
}: TurnViewProps): React.JSX.Element {
  const platform = usePlatform();
  const editTurn = useEditTurn();
  const readOnly = useThreadReadOnly();


  /** Sent as `/outcomes new` (TON-176): shown as the command token, not as "New outcome:". */
  const outcomeCommand = isOutcomeCommand(turn.intent);
  const userMessageText = React.useMemo(
    () =>
      outcomeCommand
        ? outcomeCommandGoal(turn.userMessage)
        : turn.planMode
          ? turn.userMessage.replace(PLAN_PREFIX_RE, "")
          : turn.source?.kind === "connector"
            ? stripConnectorMetadata(turn.userMessage)
            : turn.userMessage,
    [outcomeCommand, turn.planMode, turn.userMessage, turn.source?.kind],
  );
  // The captain's name for the command's status line (the page already holds this thread).
  const captainTitle = useThread(threadId, { enabled: false }).data?.thread.title;

  /**
   * Chat presentation (TON-228): a workstream (or a captain set to chat) draws every human
   * message with its sender and folds the captain's steps away once it has answered.
   */
  const room = useChatRoom();
  const chatOrigin = room ? messageOrigin(turn.source) : undefined;
  // A person writing from a chat app (Lark) is still a person in the room: drawn as their
  // message with a small "from Lark" mark, not as an integration card.
  const chatPersonFromConnector = Boolean(room && chatOrigin?.via && turn.senderUserId);
  /** Non-null when an agent or integration (not the owner) sent this turn's message. */
  const hasFileAttachments = Boolean(turn.attachments?.some((a) => a.kind === "file"));
  const inboundMessage = React.useMemo(
    () =>
      chatPersonFromConnector
        ? null
        : resolveInboundMessage(turn.userMessage, turn.source, hasFileAttachments),
    [turn.userMessage, turn.source, chatPersonFromConnector, hasFileAttachments],
  );
  const chatSender = React.useMemo(
    () => (room ? resolveChatPerson(turnSenderId(turn, room.viewerId), room.members, room.viewerId) : null),
    [room, turn],
  );
  const [copiedUser, setCopiedUser] = React.useState(false);
  const [copiedAssistant, setCopiedAssistant] = React.useState(false);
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
    const uploadCount = editAttachments.filter((a) => a.kind !== "skill").length;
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

  const submitEditedUser = () => {
    // Read at submit time: subscribing re-rendered every mounted turn on each composer change.
    const { harness, modelKey, routeId, effort, fastMode, planMode, permissionMode } =
      useComposerStore.getState();
    const trimmed = editDraft.trim();
    const visibleEditAttachments = editAttachments.filter((a) => a.kind !== "skill");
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
          attachments: wireAttachments,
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

  // Retry a failed turn (F14): the same message and attachments, sent again in its place with
  // the composer's current model (so a model or connection fixed meanwhile is used). The
  // server keeps the stored attachments when none are sent.
  // A server update (restart, crash, drain cap) ended the turn, not the user (TON-145): a quiet
  // note with Retry instead of a bare "Cancelled". The next message resumes the same session.
  const interruptedByServer =
    turn.status === "cancelled" && turn.errorCode === SERVER_RESTARTED_CODE;
  const canRetry =
    (turn.status === "failed" || interruptedByServer) &&
    isLatestTurn &&
    !isActiveTurn &&
    !threadBusy &&
    !inboundMessage &&
    turn.errorCode !== "checkout_failed" &&
    (Boolean(turn.userMessage.trim()) || (turn.attachments?.length ?? 0) > 0);
  const retryTurn = () => {
    if (editTurn.isPending) return;
    const { harness, modelKey, routeId, effort, fastMode, permissionMode } =
      useComposerStore.getState();
    editTurn.mutate(
      {
        threadId,
        turnId: turn.id,
        input: {
          message: turn.userMessage,
          harness: harness || turn.harness,
          modelKey: modelKey || turn.modelKey,
          routeId: routeId || turn.routeId,
          effort: effort || turn.effort,
          fastMode,
          planMode: turn.planMode ?? false,
          permissionMode,
          intent: turn.intent,
        },
      },
      { onError: (err) => toast.error(`Couldn't retry: ${err.message}`) },
    );
  };

  const handleCopyPrompt = async () => {
    if (await copyText(userMessageText)) {
      setCopiedUser(true);
      window.setTimeout(() => setCopiedUser(false), 1600);
    }
  };

  const api = useApi();
  const handleOpenDrivePath = React.useCallback(
    (drivePath: string) => {
      getWorkspacePanelStore().openDriveFile(threadId, drivePath, { isBot: true });
      useShellStore.getState().setBotWorkspacePanelOpen(threadId, true);
    },
    [threadId],
  );
  const handleUrlClick = React.useCallback(
    (url: string) => {
      const driveRef = parseDriveFileHref(url);
      // Open unversioned same-captain Drive links inside the Drive panel; preserve pinned
      // historical revisions (`?v=N`), download links, and other captains' links by opening
      // the exact URL directly so `?v=N` is never dropped.
      if (
        driveRef &&
        driveRef.captainId === threadId &&
        driveRef.version === undefined &&
        !driveRef.download
      ) {
        getWorkspacePanelStore().openDriveFile(threadId, driveRef.path, { isBot: true });
        useShellStore.getState().setBotWorkspacePanelOpen(threadId, true);
        return;
      }
      const resolved = isServerAssetSrc(url)
        ? `${api.baseUrl.replace(/\/+$/, "")}${url}`
        : url;
      void platform.openExternal(resolved);
    },
    [api.baseUrl, platform, threadId],
  );

  const handleFileClick = React.useCallback(
    (path: string, opts?: { isDir?: boolean }) => {
      if (parseDriveFileHref(path) !== null || isServerAssetSrc(path)) {
        handleUrlClick(path);
        return;
      }
      if (onOpenFile) {
        onOpenFile(path, opts);
      } else {
        onOpenDiff?.(path);
      }
    },
    [handleUrlClick, onOpenFile, onOpenDiff],
  );

  // 1. De-duplicate background work (task blocks win over their tool calls) and
  //    pull subagents out into their own Created / Waiting section.
  // Tasks whose terminal event never arrived settle once the turn has ended
  // (a turn the page no longer treats as active but still says "running"
  // was left idle by the server, so it counts as ended)
  const taskTurnStatus =
    !isActiveTurn && (turn.status === "running" || turn.status === "queued")
      ? "completed"
      : turn.status;
  const startedAtMs = React.useMemo(
    () => parseTimeMs(turn.startedAt),
    [turn.startedAt],
  );
  const completedAtMs = React.useMemo(
    () => parseTimeMs(turn.completedAt),
    [turn.completedAt],
  );
  const partition = React.useMemo(
    () =>
      partitionTurnBlocks(blocks, {
        turnActive: isActiveTurn,
        turnStatus: taskTurnStatus,
        turnEndedAtMs: completedAtMs,
      }),
    [blocks, isActiveTurn, taskTurnStatus, completedAtMs],
  );

  const durationMs = React.useMemo(() => {
    if (typeof turn.durationMs === "number") return turn.durationMs;
    return startedAtMs !== undefined &&
      completedAtMs !== undefined &&
      completedAtMs >= startedAtMs
      ? completedAtMs - startedAtMs
      : undefined;
  }, [turn.durationMs, startedAtMs, completedAtMs]);

  // 2. Split chronologically at mid-turn steer blocks so prior work settles
  //    above the steer bubble and post-steer work renders live below it.
  const segments = React.useMemo(
    () => splitTurnIntoSegments(partition, startedAtMs, completedAtMs, !isLatestTurn),
    [partition, startedAtMs, completedAtMs, isLatestTurn],
  );
  const steerKeysAtMount = useKeysAtMount(
    segments.flatMap((seg) => (seg.steerAfter ? [seg.steerAfter.id] : [])),
  );
  const blockKeysAtMount = useKeysAtMount(blocks.map((b) => b.id));
  const hasChronologicalSteers = segments.length > 1;
  // The first work group of the first segment (setup's settled row folds into it)
  const firstWorkChunkId = segments[0]?.chunks.find((c) => c.kind === "work")?.id;
  const hasAnyErrorBlock = React.useMemo(
    () => segments.some((seg) => seg.errorBlocks.length > 0),
    [segments],
  );

  const lastSegment = segments[segments.length - 1];
  const lastSegmentBlocks = lastSegment?.blocks ?? blocks;
  const mainAgentBusy = useMainAgentBusy(
    lastSegmentBlocks,
    isActiveTurn,
    lastSegment?.startedAtMs ?? startedAtMs,
  );
  // The live turn's newest output is a finished message (no tool, nothing streaming).
  const lastSegmentEndsInText = Boolean(
    lastSegment &&
      (lastSegment.finalTextBlock || lastSegment.pureTextBlocks.length > 0) &&
      !isMainAgentStreaming(lastSegment.blocks),
  );
  const textSettledLong = useQuietFor(
    isActiveTurn && lastSegmentEndsInText,
    lastMainAgentActivityMs(lastSegmentBlocks),
    TEXT_SETTLED_WORKING_MS,
  );
  // Idle on background work: the main agent's group settles and a quiet
  // "Waiting for N subagents" line sits at the bottom of the turn.
  const tailWaiting = shouldShowWaitingHint(waitingHint, {
    mainAgentBusy,
    waitingOnTasks: turn.waitingOnTasks,
  });
  const hintPresence = usePresence(
    tailWaiting && waitingHint
      ? formatWaitingLabel(waitingHint.subagents, waitingHint.shells)
      : null,
    220,
  );

  const realOutputTokens = turn.usage?.outputTokens || turn.usage?.totalTokens;
  const estimatedTokens = React.useMemo(
    () =>
      isActiveTurn && !realOutputTokens ? estimateTokensFromBlocks(blocks) : 0,
    [isActiveTurn, realOutputTokens, blocks],
  );

  const fullAssistantText = React.useMemo(() => {
    const parts: string[] = [];
    for (const seg of segments) {
      if (seg.finalTextBlock?.content.trim()) {
        parts.push(seg.finalTextBlock.content);
      } else if (seg.pureTextBlocks.length > 0) {
        parts.push(seg.pureTextBlocks.map((b) => b.content).join("\n\n"));
      }
    }
    return parts.join("\n\n");
  }, [segments]);

  const handleCopyAssistant = async () => {
    if (!fullAssistantText) return;
    if (await copyText(fullAssistantText)) {
      setCopiedAssistant(true);
      window.setTimeout(() => setCopiedAssistant(false), 1600);
    }
  };

  // The turn's cloud machine is still waking: a status line replaces the empty work group.
  const machineStatus =
    turn.machineStatus &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued")
      ? turn.machineStatus
      : undefined;
  // The turn's cloud sandbox is starting or resuming (TON-204), until ready.
  const sandboxStatus =
    turn.sandboxStatus &&
    turn.sandboxStatus.stage !== "ready" &&
    turn.sandboxStatus.stage !== "failed" &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued") &&
    // The persisted setup steps say the same once they arrive.
    setupView?.phase !== "running"
      ? turn.sandboxStatus
      : undefined;
  // The environment is still being set up for this turn: its one status line (TON-88).
  const setupRunning = setupView?.phase === "running" && !machineStatus;
  // A live turn whose setup just failed says so where its status line was (the turn
  // record catches up with checkout_failed a moment later).
  const setupFailedLive =
    setupView?.phase === "error" &&
    !setupView.continued &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued");
  // The checkout failed but the turn ran anyway (a captain in its home, TON-140): one quiet
  // note on this turn, alongside its work, never in place of it.
  const setupFailedNote =
    setupView?.phase === "error" && setupView.continued ? (
      <SetupEnvironmentLine view={setupView} thread={setupThread} />
    ) : null;
  const repoWaiting =
    !setupRunning &&
    !setupFailedLive &&
    waitingForRepo !== undefined &&
    isActiveTurn &&
    !machineStatus &&
    blocks.length === 0;
  const machineWaking =
    Boolean(machineStatus && machineStatus.stage !== "failed") ||
    Boolean(sandboxStatus) ||
    repoWaiting ||
    setupRunning ||
    setupFailedLive;
  // Once ready, setup folds into the turn's first "Worked for" group as a settled row
  // (a turn without tool work shows nothing: a setup that went fine has nothing to say).
  const setupReadyRow =
    setupView?.phase === "ready" ? (
      <SetupEnvironmentLine view={setupView} thread={setupThread} />
    ) : null;
  // A cloud setup that has something to say (no code in the sandbox, a snapshot build started)
  // shows even when the turn did no tool work (TON-209: the owner's turn hid that /workspace was
  // empty). Otherwise it folds into the first "Worked for" group as before.
  const setupSaysSomething =
    setupView?.phase === "ready" &&
    Boolean(
      setupView.noCodeReason ||
        setupView.snapshotBuild ||
        setupView.steps.some(
          (s) => s.id === "folder_sync" || s.id === "local_changes" || s.id === "cloud_changes_applied",
        ),
    );
  const setupStandaloneRow =
    setupReadyRow && setupSaysSomething && firstWorkChunkId === undefined && !isActiveTurn ? setupReadyRow : null;
  // The harness is backing off after a retryable model error (429/5xx): say so instead of a bare "Working".
  const retrying =
    turn.retrying && (isActiveTurn || turn.status === "running")
      ? turn.retrying
      : undefined;

  const isSettled =
    !isActiveTurn &&
    (turn.status === "completed" || turn.status === "cancelled");
  const settledAbnormally =
    !isActiveTurn && (turn.status === "cancelled" || turn.status === "failed");
  // Chat presentation: once the captain has answered, its steps fold behind "Show steps" and
  // the answer reads as a chat bubble (TON-228). A failed or cancelled turn stays unfolded.
  const chatHasAnswer = segments.some(
    (seg) => (seg.finalTextBlock?.content.trim().length ?? 0) > 0 || seg.pureTextBlocks.length > 0,
  );
  const chatFolded = Boolean(room && isSettled && turn.status === "completed" && chatHasAnswer);
  const captainWorking = Boolean(
    isActiveTurn || turn.status === "running" || turn.status === "queued",
  );
  const showChatThinkingLine = Boolean(
    room && captainWorking && !chatHasAnswer && !machineWaking && !retrying && !hasAnyErrorBlock,
  );
  const showChatInlineThinking = Boolean(
    room && captainWorking && !showChatThinkingLine && !machineWaking && !retrying,
  );
  const timestampLabel = formatRelativeTimeAgo(
    turn.completedAt ?? turn.startedAt,
  );
  const chatHumanTime = room ? formatChatTime(turn.startedAt) : "";
  const chatHumanTimeFull = room ? formatChatTimeFull(turn.startedAt) : "";
  const chatAssistantIso = turn.completedAt ?? turn.startedAt;
  const chatAssistantTime = room ? formatChatTime(chatAssistantIso) : "";
  const chatAssistantTimeFull = room ? formatChatTimeFull(chatAssistantIso) : "";

  return (
    <article
      data-slot="turn-view"
      data-turn-id={turn.id}
      id={`turn-${turn.id}`}
      className="flex flex-col gap-2.5 py-3"
    >
      {/* Message from an agent or integration: one sender line; the text opens on hover */}
      {inboundMessage && (
        <div className="flex min-w-0 justify-end">
          <div className="flex min-w-0 max-w-full justify-end sm:max-w-[85%]">
            <InboundMessageBubble
              message={inboundMessage}
              timestamp={timestampLabel || undefined}
              attachments={
                turn.attachments && turn.attachments.length > 0 ? (
                  <AttachmentThumbnails attachments={turn.attachments} />
                ) : undefined
              }
            />
          </div>
        </div>
      )}

      {/* Human prompt bubble with inline editing */}
      {!inboundMessage &&
        (turn.userMessage || (turn.attachments && turn.attachments.length > 0)) && (
        <div className={cn("group/prompt flex", chatSender ? "min-w-0 flex-col" : "justify-end")}>
          {editingUser ? (
            <div
              data-slot="user-message-editor"
              className={cn("flex w-full max-w-[85%] flex-col gap-2 rounded-2xl border-[0.5px] border-border-2 bg-card px-3.5 py-2.5", fieldFocusWithin)}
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
              {editAttachments.some((a) => (a.kind === "image" && a.dataUrl) || isFileCardAttachment(a)) && (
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
                        <button
                          type="button"
                          aria-label={`Remove ${image.name}`}
                          onClick={() =>
                            setEditAttachments((prev) =>
                              prev.filter((item) => item.id !== image.id),
                            )
                          }
                          className="absolute top-0.5 right-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-full bg-background/85 text-foreground shadow-xs opacity-0 transition-opacity group-hover/eimg:opacity-100 focus-visible:opacity-100"
                        >
                          <X className="size-2.5" />
                        </button>
                      </div>
                    ))}
                  {editAttachments
                    .filter(isFileCardAttachment)
                    .map((att) => (
                      <span
                        key={att.id}
                        className="inline-flex h-6 items-center gap-1 rounded-full border border-border-1 bg-secondary/70 pr-1 pl-2 font-mono text-[11px] text-muted-foreground-1"
                      >
                        <FileCode2 className="size-3 shrink-0" />
                        <span className="max-w-[160px] truncate">{att.name}</span>
                        <button
                          type="button"
                          aria-label={`Remove ${att.name}`}
                          onClick={() =>
                            setEditAttachments((prev) =>
                              prev.filter((item) => item.id !== att.id),
                            )
                          }
                          className="inline-flex size-4 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                        >
                          <X className="size-2.5" />
                        </button>
                      </span>
                    ))}
                </div>
              )}
              <textarea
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
                className="max-h-[260px] w-full resize-none bg-transparent text-[13.5px] leading-relaxed text-foreground outline-none"
              />
              <div className="flex items-center justify-between gap-1.5">
                <button
                  type="button"
                  onClick={() => editFileInputRef.current?.click()}
                  title="Attach image or file"
                  aria-label="Attach image or file"
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  <ImagePlus className="size-3.5" />
                </button>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={cancelEditingUser}
                    className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-full px-2.5 text-[12px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    <span>Cancel</span>
                    <span className="text-[10.5px] text-muted-foreground-3">Esc</span>
                  </button>
                  <button
                    type="button"
                    disabled={
                      (!editDraft.trim() &&
                        editAttachments.every((a) => a.kind === "skill")) ||
                      editTurn.isPending
                    }
                    onClick={submitEditedUser}
                    className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-full border-[0.5px] border-border-3 px-3 text-[12px] font-medium text-foreground outline-none transition-colors duration-100 hover:bg-secondary disabled:opacity-45 focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    <span>{editTurn.isPending ? "Saving…" : "Save & Send"}</span>
                    <span className="text-[10.5px] opacity-80">⌘⏎</span>
                  </button>
                </div>
              </div>
            </div>
          ) : chatSender ? (
            // Chat presentation (TON-228): avatar + name, others left and you right. Only your
            // own message can be edited or rewound here: the history is the whole team's.
            <ChatHumanMessage
              person={chatSender}
              origin={chatOrigin}
              timestamp={chatHumanTime || undefined}
              timestampTooltip={chatHumanTimeFull || undefined}
              actions={
                <ChatMessageActions
                  threadId={threadId}
                  turnId={turn.id}
                  text={userMessageText}
                  isMine={chatSender.isYou}
                  readOnly={readOnly || Boolean(chatOrigin?.via)}
                  onEdit={startEditingUser}
                  blocks={blocks}
                  captainName={captainTitle}
                  timestamp={chatHumanTime || undefined}
                  timestampTooltip={chatHumanTimeFull || undefined}
                  showTimestamp={chatSender.isYou}
                />
              }
            >
              <div
                data-slot="user-message"
                onDoubleClick={readOnly || !chatSender.isYou || chatOrigin?.via ? undefined : startEditingUser}
                className={chatBubbleClass(chatSender.isYou)}
              >
                {turn.attachments && turn.attachments.length > 0 && (
                  <AttachmentThumbnails
                    attachments={turn.attachments}
                    onOpenDrivePath={handleOpenDrivePath}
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
              </div>
              {outcomeCommand && (
                <OutcomeCommandStatus
                  className="mt-1"
                  captainId={threadId}
                  captainName={captainTitle}
                  turnId={turn.id}
                  ended={turn.status === "failed" || turn.status === "cancelled"}
                />
              )}
            </ChatHumanMessage>
          ) : (
            <div className="flex max-w-[85%] min-w-0 flex-col items-end">
              <div
                data-slot="user-message"
                onDoubleClick={readOnly ? undefined : startEditingUser}
                className="max-w-full rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground"
              >
                {turn.attachments && turn.attachments.length > 0 && (
                  <AttachmentThumbnails
                    attachments={turn.attachments}
                    onOpenDrivePath={handleOpenDrivePath}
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

              {outcomeCommand && (
                <OutcomeCommandStatus
                  className="mt-1"
                  captainId={threadId}
                  captainName={captainTitle}
                  turnId={turn.id}
                  ended={turn.status === "failed" || turn.status === "cancelled"}
                />
              )}

              {/* Actions below the bubble: height always reserved, only opacity changes */}
              <div
                data-slot="user-message-actions"
                className="mt-1 flex h-6 items-center gap-0.5 opacity-0 transition-opacity duration-150 group-hover/prompt:opacity-100 focus-within:opacity-100"
              >
                {timestampLabel && (
                  <span className="mr-1 text-[11.5px] text-muted-foreground-3 tabular-nums">
                    {timestampLabel}
                  </span>
                )}
                {!readOnly && (
                  <button
                    type="button"
                    onClick={startEditingUser}
                    aria-label="Edit message"
                    title="Edit message"
                    className={MESSAGE_ACTION_CLASS}
                  >
                    <Pencil className="size-[13px]" />
                  </button>
                )}
                <button
                  type="button"
                  onClick={handleCopyPrompt}
                  aria-label="Copy message"
                  title="Copy message"
                  className={MESSAGE_ACTION_CLASS}
                >
                  {copiedUser ? (
                    <Check className="size-[13px]" />
                  ) : (
                    <Copy className="size-[13px]" />
                  )}
                </button>
                {!readOnly && (
                  <RewindAction
                    threadId={threadId}
                    turnId={turn.id}
                    disabled={threadBusy}
                  />
                )}
              </div>
            </div>
          )}
        </div>
      )}

      {/* Assistant turn stream (chronologically segmented around mid-turn steers) */}
      <ChatCaptainFrame
        room={room}
        working={captainWorking}
        showInlineThinking={showChatInlineThinking}
        timestamp={chatAssistantTime || undefined}
        timestampTooltip={chatAssistantTimeFull || undefined}
      >
        {machineStatus && <MachineStatusLine status={machineStatus} />}
        {sandboxStatus && <SandboxStatusLine status={sandboxStatus} />}
        {(setupRunning || setupFailedLive) && setupView && (
          <SetupEnvironmentLine view={setupView} thread={setupThread} />
        )}
        {!machineStatus && setupFailedNote}
        {!machineStatus && setupStandaloneRow}
        {repoWaiting && (
          <div
            data-slot="turn-waiting-for-repo"
            className="glass-rise-in flex min-h-6 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-2"
          >
            <TextShimmer tone="tertiary" className="font-medium">
              {queuedForCheckoutHint(waitingForRepo)}
            </TextShimmer>
          </div>
        )}
        {!machineWaking && retrying && <TurnRetryLine retrying={retrying} />}
        {showChatThinkingLine && <ChatThinkingLine />}
        {segments.map((seg, segIdx) => {
          const isLastSegment = segIdx === segments.length - 1;
          const segIsActive = isActiveTurn && isLastSegment && !tailWaiting;
          const segHasFinalAnswer = Boolean(
            seg.finalTextBlock && seg.finalTextBlock.content.trim().length > 0,
          );
          const segRunningSubagents = seg.subagentTasks.filter((t) =>
            isTaskActive(t.task),
          ).length;
          const pendingInteractiveBlocks = seg.blocks.filter(
            (b) =>
              (b.kind === "approval" && b.status === "pending") ||
              (b.kind === "question" && b.status === "pending") ||
              (b.kind === "plan" && b.status === "proposed"),
          );
          const lastChunk = seg.chunks[seg.chunks.length - 1];
          const lastChunkHasActiveSubagents =
            lastChunk?.kind === "subagents" &&
            lastChunk.tasks.some((t) => isTaskActive(t.task));
          const showTrailingActiveWorkGroup =
            !room &&
            segIsActive &&
            !seg.finalTextBlock &&
            seg.pureTextBlocks.length === 0 &&
            !machineWaking &&
            lastChunk?.kind !== "work" &&
            (!lastChunkHasActiveSubagents || pendingInteractiveBlocks.length > 0);
          // The live turn's last output is a finished message and it has been quiet since:
          // the turn is still working (between an answer and its next step), so a Working
          // line sits below the message instead of the transcript looking done (TON-138).
          const showWorkingAfterText =
            !room && segIsActive && isLastSegment && !machineWaking && textSettledLong;

          let workChunkCount = 0;
          let lastWorkChunkIdx = -1;
          seg.chunks.forEach((chunk, idx) => {
            if (chunk.kind === "work") {
              workChunkCount += 1;
              lastWorkChunkIdx = idx;
            }
          });
          const hasMultipleChunks = seg.chunks.length > 1;
          const useSingleChunkTurnTiming =
            !hasChronologicalSteers &&
            !hasMultipleChunks &&
            !showTrailingActiveWorkGroup;
          const segStartedAtMs = !hasChronologicalSteers
            ? startedAtMs
            : seg.startedAtMs;

          return (
            <React.Fragment key={seg.id}>
              {/* Chronological work & subagent waves in true creation order */}
              {seg.chunks.map((chunk, chunkIdx) => {
                if (chatFolded) return null;
                if (chunk.kind === "work" && room && !settledAbnormally) return null;
                if (chunk.kind === "subagents") {
                  return (
                    <SubagentGroup
                      key={chunk.id}
                      threadId={threadId}
                      tasks={chunk.tasks}
                      toolCallsByTaskId={partition.subagentToolCalls}
                      childrenByParent={partition.subagentChildren}
                      turnSettledAbnormally={settledAbnormally}
                      isCloud={isCloud}
                    />
                  );
                }

                const isLastChunkInSeg = chunkIdx === seg.chunks.length - 1;
                const chunkIsActive =
                  segIsActive && !seg.finalTextBlock && isLastChunkInSeg;
                const isLastWorkGroupInTurn =
                  isLastSegment &&
                  !showTrailingActiveWorkGroup &&
                  chunkIdx === lastWorkChunkIdx;
                const chunkStartedAtMs = useSingleChunkTurnTiming
                  ? startedAtMs
                  : (chunk.startedAtMs ?? (chunkIdx === 0 ? segStartedAtMs : undefined));
                const chunkQuietSince =
                  isActiveTurn && isLastSegment && tailWaiting && isLastChunkInSeg
                    ? lastMainAgentActivityMs(chunk.blocks)
                    : undefined;
                const chunkDurationMs = chunkIsActive
                  ? undefined
                  : useSingleChunkTurnTiming
                    ? (durationMs ??
                      chunk.durationMs ??
                      (chunkQuietSince !== undefined && startedAtMs !== undefined
                        ? Math.max(0, chunkQuietSince - startedAtMs)
                        : undefined))
                    : (chunk.durationMs ??
                      (chunkQuietSince !== undefined && chunkStartedAtMs !== undefined
                        ? Math.max(0, chunkQuietSince - chunkStartedAtMs)
                        : undefined));
                const chunkAggregateSummary = buildAggregateSummary(
                  chunk.blocks,
                  chunkIsActive,
                );
                const chunkLineStats =
                  workChunkCount === 1 && seg.subagentTasks.length === 0
                    ? computeTurnLineStats(seg.blocks)
                    : computeTurnLineStats(chunk.blocks);
                const chunkLiveBlocks =
                  pendingInteractiveBlocks.length > 0
                    ? [...chunk.blocks, ...pendingInteractiveBlocks]
                    : chunk.blocks;
                const chunkLiveActivity = chunkIsActive
                  ? deriveLiveActivity(chunkLiveBlocks, {
                      runningSubagents: segRunningSubagents,
                      planMode: turn.planMode && seg.chunks.length === 1 && chunkIdx === 0,
                    })
                  : undefined;
                const chunkHasFollowing =
                  segHasFinalAnswer ||
                  Boolean(seg.steerAfter) ||
                  chunkIdx < seg.chunks.length - 1 ||
                  showTrailingActiveWorkGroup;

                // The turn's first "Worked for" group opens with the setup it waited on
                const chunkSetupRow =
                  setupReadyRow && segIdx === 0 && chunk.id === firstWorkChunkId
                    ? setupReadyRow
                    : null;

                return (
                  <WorkGroup
                    key={chunk.id}
                    // Chat presentation: "Show steps" opens straight onto the steps.
                    defaultOpen={chatFolded ? true : undefined}
                    isActive={chunkIsActive}
                    startedAtMs={chunkStartedAtMs}
                    durationMs={chunkDurationMs}
                    outputTokens={isLastWorkGroupInTurn ? realOutputTokens : undefined}
                    estimatedTokens={isLastWorkGroupInTurn ? estimatedTokens : undefined}
                    hasFinalAnswer={chunkHasFollowing}
                    stepCount={chunk.blocks.length + (chunkSetupRow ? 1 : 0)}
                    aggregateSummary={chunkAggregateSummary}
                    lineStats={chunkLineStats}
                    currentActivity={chunkLiveActivity}
                    verbSeed={`${turn.id}:${chunk.id}`}
                  >
                    {chunkSetupRow}
                    <TranscriptStepList
                      threadId={threadId}
                      cwd={cwd}
                      turnActive={segIsActive && !seg.finalTextBlock}
                      // Only the newest active work chunk keeps its tail group live
                      liveTail={chunkIsActive}
                      blocks={chunk.blocks}
                      onOpenDiff={onOpenDiff}
                      onUrlClick={handleUrlClick}
                      onFileClick={handleFileClick}
                    />
                  </WorkGroup>
                );
              })}

              {/* Empty active WorkGroup when the turn just started or continues after a subagent wave */}
              {showTrailingActiveWorkGroup &&
                (() => {
                  const trailingWorkId = `${seg.id}:work-${workChunkCount}`;
                  const trailingStartedAtMs =
                    lastChunk?.kind === "subagents"
                      ? (getSubagentWaveBoundaryMs(lastChunk.tasks) ?? segStartedAtMs)
                      : segStartedAtMs;
                  const trailingLiveActivity = deriveLiveActivity(
                    pendingInteractiveBlocks,
                    {
                      runningSubagents: segRunningSubagents,
                      planMode: turn.planMode && seg.chunks.length === 0,
                    },
                  );
                  // Setup just finished and the agent hasn't done anything yet: "Working" opens to it
                  const trailingSetupRow =
                    setupReadyRow && segIdx === 0 && firstWorkChunkId === undefined
                      ? setupReadyRow
                      : null;
                  return (
                    <WorkGroup
                      key={trailingWorkId}
                      isActive
                      startedAtMs={trailingStartedAtMs}
                      outputTokens={isLastSegment ? realOutputTokens : undefined}
                      estimatedTokens={isLastSegment ? estimatedTokens : undefined}
                      hasFinalAnswer={false}
                      stepCount={trailingSetupRow ? 1 : 0}
                      currentActivity={trailingLiveActivity}
                      verbSeed={`${turn.id}:${trailingWorkId}`}
                    >
                      {trailingSetupRow}
                    </WorkGroup>
                  );
                })()}

              {/* Pure text response (segments without thinking/tools) */}
              {seg.pureTextBlocks.map((block) => (
                <AgentTranscriptEnter
                  key={block.id}
                  animate={segIsActive && !blockKeysAtMount.has(block.id)}
                >
                  <MaybeAnswerBubble
                    bubble={Boolean(room)}
                    showActions={Boolean(room && !isActiveTurn)}
                    text={block.content}
                    threadId={threadId}
                    turnId={turn.id}
                    blocks={blocks}
                    captainName={captainTitle}
                    timestamp={chatAssistantTime || undefined}
                    timestampTooltip={chatAssistantTimeFull || undefined}
                  >
                    <StreamingMarkdown
                      content={block.content}
                      isStreaming={Boolean(block.streaming)}
                      mode="full"
                      onUrlClick={handleUrlClick}
                      onFileClick={handleFileClick}
                      className="text-[13.5px] leading-[1.65] text-foreground"
                    />
                  </MaybeAnswerBubble>
                </AgentTranscriptEnter>
              ))}

              {/* Earlier messages with images: shown in full, never inside the collapsed group */}
              {seg.liftedTextBlocks.map((block) => (
                <AgentTranscriptEnter key={block.id} animate={false}>
                  <MaybeAnswerBubble
                    bubble={Boolean(room)}
                    showActions={Boolean(room && !isActiveTurn)}
                    text={block.content}
                    threadId={threadId}
                    turnId={turn.id}
                    blocks={blocks}
                    captainName={captainTitle}
                    timestamp={chatAssistantTime || undefined}
                    timestampTooltip={chatAssistantTimeFull || undefined}
                  >
                    <StreamingMarkdown
                      content={block.content}
                      isStreaming={false}
                      mode="full"
                      onUrlClick={handleUrlClick}
                      onFileClick={handleFileClick}
                      className="text-[13.5px] leading-[1.65] text-foreground"
                    />
                  </MaybeAnswerBubble>
                </AgentTranscriptEnter>
              ))}

              {/* Assistant response at the end of this segment */}
              {seg.finalTextBlock && (
                <AgentTranscriptEnter
                  key={seg.finalTextBlock.id}
                  animate={
                    segIsActive && !blockKeysAtMount.has(seg.finalTextBlock.id)
                  }
                >
                  <MaybeAnswerBubble
                    bubble={Boolean(room)}
                    showActions={Boolean(room && !isActiveTurn)}
                    text={seg.finalTextBlock.content}
                    threadId={threadId}
                    turnId={turn.id}
                    blocks={blocks}
                    captainName={captainTitle}
                    timestamp={chatAssistantTime || undefined}
                    timestampTooltip={chatAssistantTimeFull || undefined}
                  >
                    <StreamingMarkdown
                      content={seg.finalTextBlock.content}
                      isStreaming={Boolean(seg.finalTextBlock.streaming)}
                      mode="full"
                      onUrlClick={handleUrlClick}
                      onFileClick={handleFileClick}
                      className="text-[13.5px] leading-[1.65] text-foreground"
                    />
                  </MaybeAnswerBubble>
                </AgentTranscriptEnter>
              )}

              {/* Still live after its last message: say so below it (TON-138) */}
              {showWorkingAfterText && (
                <div data-slot="turn-working-after-text" className="glass-rise-in">
                  <WorkGroup
                    key={`${seg.id}:after-text`}
                    isActive
                    startedAtMs={lastMainAgentActivityMs(seg.blocks) ?? segStartedAtMs}
                    hasFinalAnswer={false}
                    stepCount={0}
                    currentActivity={deriveLiveActivity(pendingInteractiveBlocks, {
                      runningSubagents: segRunningSubagents,
                    })}
                    verbSeed={`${turn.id}:${seg.id}:after-text`}
                  >
                    {null}
                  </WorkGroup>
                </div>
              )}

              {/* Decision cards ton618 added to this turn (outcomes, automations) */}
              {seg.actionCardBlocks.map((block) => (
                <ActionCardRow key={block.id} block={block} threadId={threadId} />
              ))}

              {/* Diff snapshots in this segment */}
              {seg.endDiffBlocks.map((block) => {
                const summaryFiles: ChangedFileSummary[] = block.files.map(
                  (f) => ({
                    path: f.path,
                    additions: f.additions,
                    deletions: f.deletions,
                    status: f.status,
                  }),
                );
                return (
                  <EndOfTurnSummary
                    key={block.id}
                    files={summaryFiles}
                    onReview={() => onOpenDiff?.()}
                    onSelectFile={(path) => onOpenDiff?.(path)}
                  />
                );
              })}

              {/* Error blocks in this segment (permission, machine & gateway failures get friendly copy) */}
              {seg.errorBlocks.map((block) =>
                block.code === "checkout_failed" ? (
                  setupFailedLive ? null : (
                    <CheckoutFailedLine
                      key={block.id}
                      message={block.message}
                      setupView={setupView}
                      setupThread={setupThread}
                    />
                  )
                ) : isBypassPermissionError(block.code, block.message) ? (
                  <BypassPermissionNotice
                    key={block.id}
                    targetId={targetId}
                    cwd={cwd}
                    message={block.message}
                    isCloud={isCloud}
                  />
                ) : isRouteError(block.code) ? (
                  <RouteErrorNotice
                    key={block.id}
                    code={block.code}
                    message={block.message}
                    model={turn.modelKey}
                  />
                ) : machineFailureCopy(block.code) ? (
                  <MachineFailureNotice
                    key={block.id}
                    code={block.code}
                    message={block.message}
                  />
                ) : isLlmGatewayError(block.code, block.message) ? (
                  <LlmErrorNotice
                    key={block.id}
                    code={block.code}
                    message={block.message}
                    model={turn.modelKey}
                  />
                ) : (
                  <TurnErrorLine
                    key={block.id}
                    title={formatGenericErrorTitle(block.code)}
                    message={block.message}
                  />
                ),
              )}

              {/* Chronological mid-turn steer bubble: renders exactly where the agent picked it up */}
              {seg.steerAfter &&
                (() => {
                  const steerText = (
                    seg.steerAfter.steerText ||
                    seg.steerAfter.text ||
                    ""
                  ).trim();
                  const steerCommand = isOutcomeCommand(seg.steerAfter.intent);
                  const steerAttachments = seg.steerAfter.attachments ?? [];
                  if (!steerText && steerAttachments.length === 0) return null;
                  const animateSteer =
                    isActiveTurn && !steerKeysAtMount.has(seg.steerAfter.id);
                  const inboundSteer = resolveInboundMessage(
                    steerText,
                    seg.steerAfter.source,
                    steerAttachments.some((a) => a.kind === "file"),
                  );
                  if (inboundSteer) {
                    return (
                      <div className="flex flex-col items-end gap-1 py-1.5">
                        <InboundMessageBubble
                          message={inboundSteer}
                          className={cn("max-w-[85%]", animateSteer && "glass-rise-in")}
                          attachments={
                            steerAttachments.length > 0 ? (
                              <AttachmentThumbnails attachments={steerAttachments} />
                            ) : undefined
                          }
                        />
                      </div>
                    );
                  }
                  return (
                    <div className="flex flex-col items-end gap-1 py-1.5">
                      <div
                        data-slot="turn-steer-message"
                        className={cn(
                          animateSteer && "glass-rise-in",
                          "max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground",
                        )}
                      >
                        {steerAttachments.length > 0 && (
                          <AttachmentThumbnails
                            attachments={steerAttachments}
                            onOpenDrivePath={handleOpenDrivePath}
                          />
                        )}
                        {steerText && (
                          <CollapsibleMessageText>
                            <p className="whitespace-pre-wrap break-words">
                              {steerCommand && <OutcomeCommandToken />}
                              <InlineHighlightedText
                                text={steerCommand ? outcomeCommandGoal(steerText) : steerText}
                                attachments={steerAttachments}
                              />
                            </p>
                          </CollapsibleMessageText>
                        )}
                      </div>
                      {steerCommand ? (
                        <OutcomeCommandStatus
                          captainId={threadId}
                          captainName={captainTitle}
                          turnId={turn.id}
                          steerId={seg.steerAfter.steerId}
                          ended={turn.status === "failed" || turn.status === "cancelled"}
                        />
                      ) : (
                        <span className="pr-1 text-[11px] text-muted-foreground-3">
                          Steered mid-turn
                        </span>
                      )}
                    </div>
                  );
                })()}
            </React.Fragment>
          );
        })}

        {/* Legacy fallback when steer texts exist on turn record without steer blocks */}
        {!hasChronologicalSteers && turn.steers && turn.steers.length > 0 && (
          <div className="flex flex-col items-end gap-2 py-1">
            {turn.steers
              .filter((steerText) => steerText.trim().length > 0)
              .map((steerText, idx) => {
                const inboundSteer = resolveInboundMessage(steerText);
                if (inboundSteer) {
                  return (
                    <div key={`steer-${idx}`} className="flex w-full justify-end">
                      <InboundMessageBubble message={inboundSteer} className="max-w-[85%]" />
                    </div>
                  );
                }
                return (
                  <div
                    key={`steer-${idx}`}
                    data-slot="turn-steer-message"
                    className="max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground"
                  >
                    <CollapsibleMessageText>
                      <p className="whitespace-pre-wrap break-words">{steerText}</p>
                    </CollapsibleMessageText>
                  </div>
                );
              })}
          </div>
        )}

        {/* Turn-level error fallback if no error block exists */}
        {turn.status === "failed" &&
          !hasAnyErrorBlock &&
          (turn.errorCode === "checkout_failed" || (turn.errorCode === "harness_missing" && setupView?.phase === "error") ? (
            setupFailedLive ? null : (
              <CheckoutFailedLine
                message={turn.errorMessage}
                setupView={setupView}
                setupThread={setupThread}
              />
            )
          ) : isBypassPermissionError(turn.errorCode, turn.errorMessage) ? (
            <BypassPermissionNotice
              targetId={targetId}
              cwd={cwd}
              message={turn.errorMessage}
              isCloud={isCloud}
            />
          ) : isRouteError(turn.errorCode) ? (
            <RouteErrorNotice
              code={turn.errorCode}
              message={turn.errorMessage}
              model={turn.modelKey}
            />
          ) : isCloudStartFailure(turn.errorCode) &&
            (isCloud || Boolean(turn.sandboxRequestId) || Boolean(turn.sandboxStatus)) ? (
            <CloudStartFailedLine
              code={turn.errorCode}
              message={turn.errorMessage}
              requestId={turn.sandboxRequestId ?? turn.sandboxStatus?.requestId}
            />
          ) : machineFailureCopy(turn.errorCode) ? (
            <MachineFailureNotice code={turn.errorCode} message={turn.errorMessage} />
          ) : isLlmGatewayError(turn.errorCode, turn.errorMessage) ? (
            <LlmErrorNotice
              code={turn.errorCode}
              message={turn.errorMessage}
              model={turn.modelKey}
            />
          ) : (
            turn.errorMessage && (
              <TurnErrorLine title={formatGenericErrorTitle(turn.errorCode)} message={turn.errorMessage} />
            )
          ))}

        {/* Failed turn: a quiet Retry under the error (F14) */}
        {canRetry && (
          <div
            data-slot="turn-retry"
            className="flex items-center gap-2 pt-0.5 text-micro text-muted-foreground-3"
          >
            <button
              type="button"
              onClick={retryTurn}
              disabled={editTurn.isPending}
              aria-label="Retry this message"
              title="Send this message again"
              className="-ml-1.5 inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-60 disabled:hover:bg-transparent"
            >
              <RotateCcw className="size-3" />
              {editTurn.isPending ? (
                <TextShimmer tone="tertiary" className="text-micro">
                  Retrying
                </TextShimmer>
              ) : (
                <span>Retry</span>
              )}
            </button>
            {interruptedByServer && <span>{SERVER_RESTARTED_LABEL}</span>}
            {timestampLabel && <span>{timestampLabel}</span>}
          </div>
        )}

        {/* Quiet turn footer (transcript mode only; chat layout keeps copy & time hover-only) */}
        {!room && isSettled && (fullAssistantText || timestampLabel) && (
          <div className="flex items-center gap-2 pt-0.5 text-micro text-muted-foreground-3">
            {fullAssistantText && (
              <button
                type="button"
                onClick={handleCopyAssistant}
                aria-label="Copy response"
                title="Copy response"
                className="inline-flex size-6 -ml-1 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                {copiedAssistant ? (
                  <Check className="size-3.5 text-success" />
                ) : (
                  <Copy className="size-3.5" />
                )}
              </button>
            )}
            {/* The Retry row above already carries the time and the interruption note. */}
            {timestampLabel && !canRetry && <span>{timestampLabel}</span>}
            {turn.status === "cancelled" &&
              !canRetry &&
              (interruptedByServer ? (
                <span>· {SERVER_RESTARTED_LABEL}</span>
              ) : (
                <span>· Cancelled</span>
              ))}
          </div>
        )}
        {room && isSettled && turn.status === "cancelled" && !canRetry && (
          <div className="flex items-center gap-2 pt-0.5 text-micro text-muted-foreground-3">
            <span>{interruptedByServer ? SERVER_RESTARTED_LABEL : "Cancelled"}</span>
          </div>
        )}

        {/* Idle on background work: a quiet text hint (glides smoothly without snapping height) */}
        {hintPresence.value && (
          <div
            data-slot="waiting-hint"
            aria-live="polite"
            className={cn(
              "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
              hintPresence.leaving
                ? "grid-rows-[0fr] opacity-0"
                : "grid-rows-[1fr] opacity-100",
            )}
          >
            <div className="min-h-0 overflow-hidden">
              <div className="flex min-h-6 items-center text-[13px] leading-[18px]">
                <TextShimmer tone="secondary" className="font-medium">
                  {hintPresence.value}
                </TextShimmer>
              </div>
            </div>
          </div>
        )}
      </ChatCaptainFrame>
    </article>
  );
});
