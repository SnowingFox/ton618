import * as React from "react";
import {
  ArrowUp,
  Check,
  Copy,
  CornerDownRight,
  Plus,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react";
import { useApi, usePlatform, type TurnAttachment } from "@ton618/core";
import {
  Textarea,
  Button,
  DotGridLoader,
  Markdown,
  TextShimmer,
  cn,
  copyText,
  formatDuration,
  toast,
  ModelName,
} from "@ton618/ui";
import type { ComposerAttachmentItem } from "../composer/attachments";
import { useAttachmentIntake } from "../composer/attachment-intake";
import {
  AttachmentDropOverlay,
  AttachmentFileInput,
  AttachmentLightbox,
  ComposerAttachmentStrip,
} from "../composer/composer-attachments";
import { AttachmentThumbnails, InlineHighlightedText } from "../thread/turn-view";
import { shortModelLabel } from "./issue-model";
import { PanelIconButton } from "./issue-primitives";
import {
  getSideChatStore,
  retrySideChatAnswer,
  sendSideChatQuestion,
  useSideChat,
  type SideChatMessage,
} from "./side-chat-store";
import { useThreadReadOnly } from "../thread/thread-read-only";

export interface SideChatTabProps {
  threadId: string;
  sideId: string;
  onClose: () => void;
  className?: string;
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = React.useState(false);
  return (
    <Button variant="ghost"
      type="button"
      aria-label="Copy answer"
      title="Copy answer"
      onClick={() => {
        void copyText(text).then((ok) => {
          if (!ok) return;
          setCopied(true);
          toast.success("Copied");
          window.setTimeout(() => setCopied(false), 1200);
        });
      }}
      className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity group-hover/smsg:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
    >
      {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
    </Button>
  );
}

export function SideMessageItem({
  message,
  onRetry,
}: {
  message: SideChatMessage;
  onRetry?: () => void;
}) {
  const platform = usePlatform();

  if (message.role === "user") {
    const attachments = message.attachments ?? [];
    return (
      <div
        data-slot="side-chat-user-msg"
        className="ton-row-enter flex flex-col items-end"
      >
        {attachments.length > 0 && (
          <div data-slot="side-chat-user-attachments" className="flex max-w-[88%] justify-end">
            <AttachmentThumbnails attachments={attachments} />
          </div>
        )}
        {message.content && (
          <div className="max-w-[88%] rounded-lg border-[0.5px] border-border-1 bg-secondary/75 px-3 py-2 text-label leading-[1.5] whitespace-pre-wrap break-words text-foreground">
            <InlineHighlightedText text={message.content} attachments={attachments} />
          </div>
        )}
      </div>
    );
  }

  const isPending = message.status === "pending";
  const isError = message.status === "error";
  const modelSlug = shortModelLabel(message.model, 28);

  return (
    <div
      data-slot="side-chat-assistant-msg"
      className="group/smsg ton-row-enter flex flex-col gap-1 pr-1"
    >
      {isPending ? (
        <div className="flex items-center gap-2 py-1 text-caption text-muted-foreground-2">
          <DotGridLoader size={10} label="Thinking" className="text-foreground/70" />
          <TextShimmer tone="secondary">Thinking…</TextShimmer>
        </div>
      ) : isError ? (
        <div className="flex items-start justify-between gap-2 rounded-lg border-[0.5px] border-destructive/30 bg-destructive-soft px-3 py-2 text-caption text-destructive">
          <span className="min-w-0 flex-1 break-words">
            {message.error || "Couldn't answer side question."}
          </span>
          {onRetry && (
            <Button variant="ghost"
              type="button"
              onClick={onRetry}
              className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-destructive/30 bg-panel/80 px-2 text-micro font-medium text-destructive transition-colors hover:bg-panel"
            >
              <RotateCcw className="size-3" />
              Retry
            </Button>
          )}
        </div>
      ) : (
        <>
          <div className="text-label leading-[1.55] text-foreground/95">
            <Markdown onUrlClick={(url) => void platform.openExternal(url)}>
              {message.content}
            </Markdown>
          </div>
          {(modelSlug || message.durationMs !== undefined || message.content) && (
            <div className="flex items-center gap-1.5 text-micro text-muted-foreground-3 tabular-nums">
              {modelSlug && (
                <ModelName
                  name={modelSlug}
                  model={message.model}
                  size={11}
                  nameClassName="font-mono text-[10.5px]"
                />
              )}
              {modelSlug && message.durationMs !== undefined && <span>·</span>}
              {message.durationMs !== undefined && (
                <span>{formatDuration(message.durationMs)}</span>
              )}
              {message.content && <CopyButton text={message.content} />}
            </div>
          )}
        </>
      )}
    </div>
  );
}

export function SideChatTab({
  threadId,
  sideId,
  onClose,
  className,
}: SideChatTabProps): React.JSX.Element {
  const api = useApi();
  const chat = useSideChat(threadId, sideId);
  // TON-116: side chat turns are thread writes; viewers read the existing answers only.
  const readOnly = useThreadReadOnly();
  const [draft, setDraft] = React.useState("");
  const [attachments, setAttachments] = React.useState<TurnAttachment[]>([]);
  const [lightboxId, setLightboxId] = React.useState<string | null>(null);
  const openLightbox = React.useCallback(
    (item: ComposerAttachmentItem) => setLightboxId(item.id),
    [],
  );
  const closeLightbox = React.useCallback(() => setLightboxId(null), []);
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const sendNowRef = React.useRef<() => void>(() => undefined);
  const addAttachment = React.useCallback(
    (att: TurnAttachment) => setAttachments((prev) => [...prev, att]),
    [],
  );
  const removeAttachment = React.useCallback(
    (id: string) => setAttachments((prev) => prev.filter((a) => a.id !== id)),
    [],
  );
  const intake = useAttachmentIntake({
    attachments,
    onAdd: addAttachment,
    onRemove: removeAttachment,
    onDeferredSend: () => sendNowRef.current(),
    focusInput: () => textareaRef.current?.focus(),
    scopeKey: `${threadId}:${sideId}`,
  });
  const lightboxItem = React.useMemo(
    () => (lightboxId ? (intake.items.find((item) => item.id === lightboxId) ?? null) : null),
    [lightboxId, intake.items],
  );
  const scrollRef = React.useRef<HTMLDivElement>(null);

  const messages = chat?.messages ?? [];
  const hasPending = messages.some((m) => m.status === "pending");

  React.useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 140)}px`;
  }, [draft]);

  React.useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, [messages.length, hasPending]);

  const sendNow = () => {
    const text = draft.trim();
    if ((!text && attachments.length === 0) || hasPending) return;
    const outgoing = attachments;
    setDraft("");
    setAttachments([]);
    void sendSideChatQuestion(api, threadId, sideId, text, outgoing);
  };
  sendNowRef.current = sendNow;

  const submit = () => {
    if (hasPending) return;
    const text = draft.trim();
    if (!text && attachments.length === 0 && !intake.hasProcessing) return;
    if (intake.hasProcessing) {
      intake.queueSend();
      return;
    }
    sendNow();
  };

  const retryMessage = (errorMsgId: string) => {
    if (hasPending) return;
    void retrySideChatAnswer(api, threadId, sideId, errorMsgId).then((ok) => {
      if (!ok) toast.error("This image is no longer stored. Attach it again to ask.");
    });
  };

  const canSend =
    (Boolean(draft.trim()) || attachments.length > 0 || intake.hasProcessing) && !hasPending;

  return (
    <div
      data-slot="side-chat-tab"
      data-side-id={sideId}
      className={cn("ton-tab-enter relative flex min-h-0 flex-1 flex-col", className)}
      {...intake.dropZoneProps}
    >
      {intake.isDraggingFiles && (
        <AttachmentDropOverlay slot="side-chat-drop-overlay" className="rounded-none" />
      )}
      {/* Header hint */}
      <div className="flex h-9 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3">
        <div className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <CornerDownRight className="size-3 shrink-0 text-muted-foreground-3" />
          <span className="truncate">Side chat · doesn&apos;t interrupt main turn</span>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          {messages.length > 0 && (
            <PanelIconButton
              aria-label="Clear side chat"
              title="Clear messages"
              onClick={() => getSideChatStore().clearMessages(threadId, sideId)}
            >
              <Trash2 />
            </PanelIconButton>
          )}
          <PanelIconButton
            aria-label="Close side chat"
            title="Close side chat"
            onClick={onClose}
          >
            <X />
          </PanelIconButton>
        </div>
      </div>

      {/* Scrollable conversation */}
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto px-3 py-3">
        {messages.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-1.5 px-4 text-center">
            <CornerDownRight className="size-4 text-muted-foreground-3" />
            <p className="text-caption font-medium text-foreground/85">
              Ask a question on the side
            </p>
            <p className="max-w-[24ch] text-micro text-muted-foreground-2">
              Uses this thread&apos;s context without touching or interrupting the active turn.
            </p>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {messages.map((msg) => (
              <SideMessageItem
                key={msg.id}
                message={msg}
                onRetry={msg.status === "error" ? () => retryMessage(msg.id) : undefined}
              />
            ))}
          </div>
        )}
      </div>

      {/* Sticky flat follow-up composer */}
      {readOnly ? (
        <div
          data-slot="side-chat-read-only"
          className="shrink-0 border-t-[0.5px] border-border-1 bg-panel px-3 py-2.5 text-caption text-muted-foreground-3"
        >
          View only
        </div>
      ) : (
      <div className="shrink-0 border-t-[0.5px] border-border-1 bg-panel px-3 pt-2 pb-3">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (intake.isWaitingToSend) {
              intake.cancelQueuedSend();
              return;
            }
            submit();
          }}
          data-slot="side-chat-composer"
          className="flex flex-col rounded-lg border-[0.5px] border-border-1 bg-card shadow-composer transition-[border-color,box-shadow] duration-fast ease-out-quint focus-within:border-(--focus-border) focus-within:shadow-(--sh-composer-focus) motion-reduce:transition-none"
        >
          <AttachmentFileInput
            inputRef={intake.fileInputRef}
            onChange={intake.onFileInputChange}
            slot="side-chat-file-input"
          />
          <ComposerAttachmentStrip
            items={intake.items}
            onRemove={intake.remove}
            onRetry={intake.retry}
            onPreview={openLightbox}
            slotPrefix="side-chat"
            className="px-2.5 pt-2.5"
          />
          <div className="flex items-end gap-1.5 px-1.5 py-1.5">
            <Button variant="ghost"
              type="button"
              onClick={intake.openFilePicker}
              aria-label="Attach images or files"
              title="Attach images or files"
              data-slot="side-chat-attach-button"
              className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors outline-none hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <Plus className="size-3.5" />
            </Button>
            <Textarea
              ref={textareaRef}
              autoFocus={messages.length === 0}
              value={draft}
              onChange={(e) => {
                if (intake.isWaitingToSend) intake.cancelQueuedSend();
                setDraft(e.target.value);
              }}
              onPaste={intake.onPaste}
              rows={1}
              placeholder={messages.length > 0 ? "Ask a follow-up…" : "Ask on the side…"}
              aria-label="Side chat question"
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                if (e.key === "Escape" && intake.isWaitingToSend) {
                  e.preventDefault();
                  intake.cancelQueuedSend();
                  return;
                }
                if (e.key === "Enter" && (!e.shiftKey || e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  submit();
                }
              }}
              className="max-h-36 min-h-6 flex-1 resize-none bg-transparent py-0.5 text-label text-foreground outline-none placeholder:text-muted-foreground-3"
            />
            <Button variant="ghost"
              type="submit"
              disabled={!canSend && !intake.isWaitingToSend}
              aria-label={
                intake.isWaitingToSend
                  ? "Preparing attachments to send"
                  : "Send side question"
              }
              title={
                intake.isWaitingToSend
                  ? "Preparing attachments… (click or Esc to cancel)"
                  : "Send (Enter)"
              }
              data-slot="side-chat-send-button"
              data-preparing={intake.isWaitingToSend || undefined}
              className={cn(
                "inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md border-[0.5px] transition-[color,background-color,border-color,box-shadow] duration-100 disabled:cursor-not-allowed",
                canSend || intake.isWaitingToSend
                  ? "border-[0.5px] border-border-2 bg-button text-foreground shadow-plate hover:bg-button-hover"
                  : "border-transparent bg-secondary text-muted-foreground-3",
              )}
            >
              {intake.isWaitingToSend ? (
                <DotGridLoader size={10} label="Preparing attachments" />
              ) : (
                <ArrowUp className="size-3.5" />
              )}
            </Button>
          </div>
        </form>
      </div>
      )}

      <AttachmentLightbox
        attachment={lightboxItem}
        onClose={closeLightbox}
        onRemove={intake.remove}
        slot="side-chat-image-lightbox"
      />
    </div>
  );
}
