import * as React from "react";
import {
  ArrowUp,
  Check,
  Copy,
  CornerDownRight,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react";
import { useApi, usePlatform } from "@ton618/core";
import {
  DotGridLoader,
  Markdown,
  TextShimmer,
  cn,
  copyText,
  formatDuration,
  toast,
  ModelName,
} from "@ton618/ui";
import { shortModelLabel } from "./issue-model";
import { PanelIconButton } from "./issue-primitives";
import {
  buildSideChatPrompt,
  getSideChatStore,
  sendSideChatQuestion,
  useSideChat,
  type SideChatMessage,
} from "./side-chat-store";

export interface SideChatTabProps {
  threadId: string;
  sideId: string;
  onClose: () => void;
  className?: string;
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = React.useState(false);
  return (
    <button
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
    </button>
  );
}

function SideMessageItem({
  message,
  onRetry,
}: {
  message: SideChatMessage;
  onRetry?: () => void;
}) {
  const platform = usePlatform();

  if (message.role === "user") {
    return (
      <div data-slot="side-chat-user-msg" className="ton-row-enter flex justify-end">
        <div className="max-w-[88%] rounded-lg border-[0.5px] border-border-1 bg-secondary/75 px-3 py-2 text-label leading-[1.5] whitespace-pre-wrap break-words text-foreground">
          {message.content}
        </div>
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
            <button
              type="button"
              onClick={onRetry}
              className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-destructive/30 bg-panel/80 px-2 text-micro font-medium text-destructive transition-colors hover:bg-panel"
            >
              <RotateCcw className="size-3" />
              Retry
            </button>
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
  const [draft, setDraft] = React.useState("");
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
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

  const submit = () => {
    const text = draft.trim();
    if (!text || hasPending) return;
    setDraft("");
    void sendSideChatQuestion(api, threadId, sideId, text);
  };

  const retryMessage = (errorMsgIndex: number) => {
    if (hasPending) return;
    const errorMsg = messages[errorMsgIndex];
    if (!errorMsg) return;
    // Find the user question right before this error assistant message.
    let question = "";
    let priorSlice: SideChatMessage[] = [];
    for (let i = errorMsgIndex - 1; i >= 0; i -= 1) {
      if (messages[i]?.role === "user") {
        question = messages[i]!.content;
        priorSlice = messages.slice(0, i);
        break;
      }
    }
    if (!question) return;
    const store = getSideChatStore();
    store.updateMessage(threadId, sideId, errorMsg.id, {
      status: "pending",
      error: undefined,
    });
    const prompt = buildSideChatPrompt(priorSlice, question);
    void api
      .askBtw(threadId, { question: prompt })
      .then((res) => {
        getSideChatStore().updateMessage(threadId, sideId, errorMsg.id, {
          content: res.answer,
          model: res.model,
          durationMs: res.durationMs,
          status: "done",
          error: undefined,
        });
      })
      .catch((err: unknown) => {
        const msg =
          err instanceof Error ? err.message : "Couldn't answer side question";
        getSideChatStore().updateMessage(threadId, sideId, errorMsg.id, {
          status: "error",
          error: msg,
        });
      });
  };

  const canSend = Boolean(draft.trim()) && !hasPending;

  return (
    <div
      data-slot="side-chat-tab"
      data-side-id={sideId}
      className={cn("ton-tab-enter flex min-h-0 flex-1 flex-col", className)}
    >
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
            {messages.map((msg, idx) => (
              <SideMessageItem
                key={msg.id}
                message={msg}
                onRetry={msg.status === "error" ? () => retryMessage(idx) : undefined}
              />
            ))}
          </div>
        )}
      </div>

      {/* Sticky flat follow-up composer */}
      <div className="shrink-0 border-t-[0.5px] border-border-1 bg-panel px-3 pt-2 pb-3">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          className="flex items-end gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card px-2.5 py-1.5 transition-colors focus-within:border-border-3"
        >
          <textarea
            ref={textareaRef}
            autoFocus={messages.length === 0}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            rows={1}
            placeholder={messages.length > 0 ? "Ask a follow-up…" : "Ask on the side…"}
            aria-label="Side chat question"
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (e.key === "Enter" && (!e.shiftKey || e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                submit();
              }
            }}
            className="max-h-36 min-h-6 flex-1 resize-none bg-transparent py-0.5 text-label text-foreground outline-none placeholder:text-muted-foreground-3"
          />
          <button
            type="submit"
            disabled={!canSend}
            aria-label="Send side question"
            title="Send (Enter)"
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
    </div>
  );
}
