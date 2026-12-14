import * as React from "react";
import {
  ArrowUp,
  ExternalLink,
  Hash,
  History,
  MessageCircle,
  Pause,
  Play,
  Plug,
  User,
  Users,
  Volume2,
  VolumeX,
} from "lucide-react";
import {
  INTEGRATIONS_POLL_MS,
  useBotIntegrations,
  useBotPRs,
  useConversationDetail,
  useReplyExternalConversation,
  useUpdateConversation,
  type ConversationMessage,
  type IntegrationConversation,
  type IntegrationConversationDetail,
  type IntegrationProviderSummary,
  type Issue,
  type Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  LarkLogo,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { formatRelativeTime } from "../common/format";
import {
  INTEGRATION_FILTERS,
  conversationActivityAt,
  conversationMetaLine,
  conversationPreview,
  conversationPullRequests,
  countIntegrationFilters,
  filterIntegrationConversations,
  messageAuthor,
  type IntegrationFilter,
} from "./integrations-model";
import { IssueStatusIcon } from "./issue-primitives";
import { PRStacksSection } from "./pr-stacks-section";

export interface IntegrationsTabProps {
  botId: string;
  thread?: Thread;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}

const CHIP =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2.5 text-caption font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/25";

const ACTION =
  "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-[11px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 disabled:opacity-50";

/** The captain's integration conversations (Lark DMs, groups and topics), off the main chat. */
export function IntegrationsTab({
  botId,
  thread,
  onOpenIssue,
  onNavigateThread,
}: IntegrationsTabProps): React.JSX.Element {
  const query = useBotIntegrations(botId, { refetchInterval: INTEGRATIONS_POLL_MS });
  const [filter, setFilter] = React.useState<IntegrationFilter>("all");
  const [openId, setOpenId] = React.useState<string | null>(null);
  const botName = thread?.title || "this captain";

  const conversations = React.useMemo(() => query.data?.conversations ?? [], [query.data]);
  const providers = query.data?.providers ?? [];
  const counts = React.useMemo(() => countIntegrationFilters(conversations), [conversations]);
  const visible = React.useMemo(
    () => filterIntegrationConversations(conversations, filter),
    [conversations, filter],
  );

  if (query.isLoading) return <IntegrationsTabSkeleton />;

  if (query.error) {
    return (
      <div className="px-3 py-3">
        <p className="px-1.5 py-2 text-caption text-muted-foreground-2">
          Couldn&apos;t load integrations.{" "}
          <button
            type="button"
            onClick={() => void query.refetch()}
            className="cursor-pointer font-medium text-foreground underline-offset-2 hover:underline"
          >
            Retry
          </button>
        </p>
      </div>
    );
  }

  if (providers.length === 0) {
    return (
      <div data-slot="integrations-tab" data-state="empty" className="px-3 py-3">
        <div className="flex flex-col items-start gap-2 rounded-lg border-[0.5px] border-card-hairline bg-card px-4 py-4 shadow-card">
          <span className="grid size-8 place-items-center rounded-lg bg-secondary text-muted-foreground-1">
            <Plug className="size-4" aria-hidden="true" />
          </span>
          <span className="text-label font-medium text-foreground">No integrations yet</span>
          <span className="text-caption text-muted-foreground-2">
            Connect Lark or Feishu so people can message {botName} there. Each DM and group gets
            its own thread here, so the main chat stays clean.
          </span>
          <button
            type="button"
            onClick={() => openCaptainSettings(botId, "integrations")}
            className="mt-1 inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-button px-2.5 text-caption font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
          >
            <LarkLogo size={12} />
            Connect Lark
          </button>
        </div>
      </div>
    );
  }

  return (
    <div data-slot="integrations-tab" className="flex flex-col gap-2 px-3 py-3">
      {providers.map((p) => (
        <ProviderLine key={p.connectorId} provider={p} botId={botId} />
      ))}

      <div className="no-scrollbar flex items-center gap-1 overflow-x-auto">
        {INTEGRATION_FILTERS.map((pill) => {
          const active = filter === pill.id;
          return (
            <button
              key={pill.id}
              type="button"
              aria-pressed={active}
              onClick={() => setFilter(pill.id)}
              className={cn(
                CHIP,
                active
                  ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                  : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
              )}
            >
              <span>{pill.label}</span>
              <span className="min-w-[1ch] text-muted-foreground-2 tabular-nums">{counts[pill.id]}</span>
            </button>
          );
        })}
      </div>

      {conversations.length === 0 ? (
        <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
          No conversations yet. Message {botName} in Lark to start one.
        </p>
      ) : visible.length === 0 ? (
        <p className="px-1.5 py-2 text-caption text-muted-foreground-3">Nothing here.</p>
      ) : (
        <div className="flex flex-col">
          {visible.map((c) => (
            <ConversationItem
              key={c.id}
              conversation={c}
              botId={botId}
              botName={thread?.title || "Captain"}
              open={openId === c.id}
              onToggle={() => setOpenId((cur) => (cur === c.id ? null : c.id))}
              onOpenIssue={onOpenIssue}
              onNavigateThread={onNavigateThread}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function ProviderLine({ provider, botId }: { provider: IntegrationProviderSummary; botId: string }) {
  const live = provider.status === "running";
  const failing = provider.status === "error";
  return (
    <button
      type="button"
      onClick={() => openCaptainSettings(botId, "integrations")}
      title="Manage in Captain settings"
      className="flex h-8 cursor-pointer items-center gap-2 rounded-lg bg-secondary/65 px-2.5 text-left transition-colors hover:bg-secondary/90"
    >
      <LarkLogo size={14} className="shrink-0" />
      <span className="text-label font-medium text-foreground">{provider.label || "Lark"}</span>
      <span className="flex min-w-0 flex-1 items-center justify-end gap-1.5 text-caption text-muted-foreground-2">
        <span
          aria-hidden="true"
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            live ? "bg-success" : failing ? "bg-destructive" : "bg-muted-foreground-3",
          )}
        />
        <span className="truncate">
          {live ? "Connected" : failing ? "Connection problem" : provider.status === "disabled" ? "Paused" : "Connecting…"}
        </span>
      </span>
    </button>
  );
}

function KindIcon({ kind }: { kind: IntegrationConversation["kind"] }) {
  const Icon = kind === "dm" ? User : kind === "topic" ? Hash : Users;
  return (
    <Icon
      aria-label={kind === "dm" ? "Direct message" : kind === "topic" ? "Topic" : "Group chat"}
      strokeWidth={1.75}
      className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2"
    />
  );
}

function StatusSlot({ conversation }: { conversation: IntegrationConversation }) {
  return (
    <span className="flex h-[18px] w-9 shrink-0 items-center justify-end gap-1.5">
      {conversation.status === "running" && (
        <DotGridLoader size={10} label="Working" className="text-foreground/70" />
      )}
      {conversation.status === "needs_you" && <IssueStatusIcon status="needs_you" size={13} />}
      {conversation.status === "paused" && (
        <Pause aria-label="Paused" className="size-3 text-muted-foreground-3" />
      )}
      {conversation.muted && conversation.status !== "paused" && (
        <VolumeX aria-label="Muted" className="size-3 text-muted-foreground-3" />
      )}
      <span
        aria-label={conversation.unread ? "Unread" : undefined}
        className={cn(
          "size-1.5 shrink-0 rounded-full",
          conversation.unread ? "bg-[oklch(62%_0.17_250)]" : "bg-transparent",
        )}
      />
    </span>
  );
}

function ConversationItem({
  conversation: c,
  botId,
  botName,
  open,
  onToggle,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  botId: string;
  botName: string;
  open: boolean;
  onToggle: () => void;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}) {
  const update = useUpdateConversation(botId);
  const preview = conversationPreview(c, botName);
  const meta = conversationMetaLine(c);

  const toggle = () => {
    if (!open && c.unread) {
      update.mutate({ conversationId: c.id, patch: { read: true } });
    }
    onToggle();
  };

  return (
    <div data-slot="integration-conversation" data-kind={c.kind} data-open={open || undefined} className="flex flex-col">
      <button
        type="button"
        aria-expanded={open}
        onClick={toggle}
        className={cn(
          "group/conv flex w-full cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50",
          open && "bg-secondary/40",
        )}
      >
        <KindIcon kind={c.kind} />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-baseline gap-2">
            <span
              className={cn(
                "min-w-0 flex-1 truncate text-label text-foreground/90 group-hover/conv:text-foreground",
                (c.unread || c.status === "needs_you") && "font-semibold text-foreground",
              )}
            >
              {c.name || "Lark chat"}
            </span>
            <span className="w-8 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
              {formatRelativeTime(conversationActivityAt(c))}
            </span>
          </span>
          <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
            <span className="min-w-0 flex-1 truncate">{preview || "No messages yet"}</span>
            {meta && <span className="shrink-0 text-muted-foreground-3 tabular-nums">{meta}</span>}
          </span>
        </span>
        <StatusSlot conversation={c} />
      </button>
      {open && (
        <ConversationPanel
          conversation={c}
          botId={botId}
          botName={botName}
          onOpenIssue={onOpenIssue}
          onNavigateThread={onNavigateThread}
        />
      )}
    </div>
  );
}

function ConversationPanel({
  conversation: c,
  botId,
  botName,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  botId: string;
  botName: string;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}) {
  const detailQuery = useConversationDetail(c.id, { refetchInterval: INTEGRATIONS_POLL_MS });
  const prsQuery = useBotPRs(botId);
  const update = useUpdateConversation(botId);
  const detail = detailQuery.data;
  const threadId = detail?.thread?.id || c.threadId;

  const prs = React.useMemo(
    () =>
      conversationPullRequests(
        prsQuery.data?.pullRequests ?? [],
        (detail?.issues ?? []).map((i) => i.code),
        (detail?.crew ?? []).map((t) => t.id),
      ),
    [prsQuery.data, detail],
  );

  return (
    <div
      data-slot="integration-conversation-panel"
      className="mb-1.5 ml-[22px] flex flex-col gap-2.5 border-l-[0.5px] border-border-2 py-1.5 pl-3"
    >
      <div className="flex flex-wrap items-center gap-0.5">
        {threadId && onNavigateThread && (
          <button type="button" className={ACTION} onClick={() => onNavigateThread(threadId)}>
            <ExternalLink className="size-3" aria-hidden="true" />
            Open thread
          </button>
        )}
        <button
          type="button"
          className={ACTION}
          disabled={update.isPending}
          onClick={() => update.mutate({ conversationId: c.id, patch: { muted: !c.muted } })}
        >
          {c.muted ? <Volume2 className="size-3" aria-hidden="true" /> : <VolumeX className="size-3" aria-hidden="true" />}
          {c.muted ? "Unmute" : "Mute"}
        </button>
        <button
          type="button"
          className={ACTION}
          disabled={update.isPending}
          onClick={() =>
            update.mutate(
              { conversationId: c.id, patch: { paused: !c.paused } },
              { onSuccess: () => toast.success(c.paused ? "Resumed: the captain answers this chat again" : "Paused: messages are kept but not answered") },
            )
          }
        >
          {c.paused ? <Play className="size-3" aria-hidden="true" /> : <Pause className="size-3" aria-hidden="true" />}
          {c.paused ? "Resume" : "Pause"}
        </button>
        {c.legacyThreadId && onNavigateThread && (
          <button type="button" className={ACTION} onClick={() => onNavigateThread(c.legacyThreadId!)}>
            <History className="size-3" aria-hidden="true" />
            Earlier history
          </button>
        )}
      </div>

      {detailQuery.isLoading ? (
        <ConversationPanelSkeleton />
      ) : !detail ? (
        <p className="text-caption text-muted-foreground-3">Couldn&apos;t load this conversation.</p>
      ) : (
        <>
          <ProgressLine detail={detail} />
          <MessageList messages={detail.messages} botName={botName} />
          {detail.crew.length > 0 && (
            <PanelGroup label="Crew threads" count={detail.crew.length}>
              {detail.crew.map((t) => (
                <CrewLine key={t.id} thread={t} onNavigateThread={onNavigateThread} />
              ))}
            </PanelGroup>
          )}
          {detail.issues.length > 0 && (
            <PanelGroup label="Issues" count={detail.issues.length}>
              {detail.issues.map((iss) => (
                <button
                  key={iss.id}
                  type="button"
                  onClick={() => onOpenIssue(iss)}
                  className="flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left outline-none transition-colors hover:bg-secondary/50"
                >
                  <IssueStatusIcon
                    status={iss.needsYou && iss.status !== "done" && iss.status !== "cancelled" ? "needs_you" : iss.status}
                    size={13}
                  />
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">{iss.code}</span>
                  <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">{iss.title}</span>
                </button>
              ))}
            </PanelGroup>
          )}
          {prs.length > 0 && (
            <PanelGroup label="Pull requests" count={prs.length}>
              <PRStacksSection hideHeader collapsible={false} pullRequests={prs} defaultLimit={4} />
            </PanelGroup>
          )}
        </>
      )}

      <ReplyBox conversation={c} />
    </div>
  );
}

function PanelGroup({ label, count, children }: { label: string; count: number; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="flex items-center gap-1.5 px-1.5 text-micro font-medium text-muted-foreground-2">
        {label}
        <span className="text-muted-foreground-3 tabular-nums">{count}</span>
      </span>
      {children}
    </div>
  );
}

function ProgressLine({ detail }: { detail: IntegrationConversationDetail }) {
  const st = detail.thread?.status;
  if (!detail.thread) return null;
  const running = st === "running";
  const needs = st === "awaiting_approval" || st === "awaiting_question" || st === "awaiting_plan";
  const preview = detail.threadPreview?.replace(/\s+/g, " ").trim();
  if (!running && !needs && !preview) return null;
  return (
    <div className="flex items-start gap-1.5 px-1.5 text-caption">
      <span className="mt-[3px] flex w-3 shrink-0 justify-center">
        {running ? (
          <DotGridLoader size={9} label="Working" className="text-foreground/70" />
        ) : needs ? (
          <IssueStatusIcon status="needs_you" size={12} />
        ) : (
          <MessageCircle className="size-3 text-muted-foreground-3" aria-hidden="true" />
        )}
      </span>
      <span className="min-w-0 flex-1 text-muted-foreground-2">
        {needs ? (
          <span className="font-medium text-foreground">
            {st === "awaiting_approval" ? "Needs your approval" : st === "awaiting_plan" ? "Plan ready for review" : "Waiting for your answer"}
          </span>
        ) : running ? (
          <TextShimmer tone="tertiary">{preview || "Working…"}</TextShimmer>
        ) : (
          <span className="line-clamp-2">{preview}</span>
        )}
      </span>
    </div>
  );
}

function MessageList({ messages, botName }: { messages: readonly ConversationMessage[]; botName: string }) {
  const tail = messages.slice(-30);
  if (tail.length === 0) {
    return <p className="px-1.5 text-caption text-muted-foreground-3">No messages yet.</p>;
  }
  return (
    <ol data-slot="integration-messages" className="flex flex-col gap-1.5">
      {messages.length > tail.length && (
        <li className="px-1.5 text-micro text-muted-foreground-3 tabular-nums">
          {messages.length - tail.length} earlier messages
        </li>
      )}
      {tail.map((m) => {
        const out = m.direction === "out";
        return (
          <li key={m.id} data-direction={m.direction} className={cn("flex flex-col gap-0.5", out ? "items-end" : "items-start")}>
            <span className="flex items-center gap-1.5 px-1 text-micro text-muted-foreground-3">
              <span className="font-medium text-muted-foreground-2">{messageAuthor(m, botName)}</span>
              <span className="tabular-nums">{formatRelativeTime(m.createdAt)}</span>
            </span>
            <span
              className={cn(
                "max-w-[92%] whitespace-pre-wrap break-words rounded-lg px-2.5 py-1.5 text-caption leading-[1.45]",
                out
                  ? "bg-secondary/70 text-foreground/80"
                  : "border-[0.5px] border-card-hairline bg-card text-foreground shadow-card",
                m.id.startsWith("optimistic-") && "opacity-70",
              )}
            >
              {m.text}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function CrewLine({ thread: t, onNavigateThread }: { thread: Thread; onNavigateThread?: (id: string) => void }) {
  const running = t.status === "running";
  const needs = t.status === "awaiting_approval" || t.status === "awaiting_question" || t.status === "awaiting_plan";
  return (
    <button
      type="button"
      onClick={() => onNavigateThread?.(t.id)}
      className="flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left outline-none transition-colors hover:bg-secondary/50"
    >
      <MessageCircle strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      <span className={cn("min-w-0 flex-1 truncate text-caption text-foreground/90", needs && "font-semibold text-foreground")}>
        {t.title || "Untitled thread"}
      </span>
      {t.code && <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">{t.code}</span>}
      <span className="flex w-4 shrink-0 justify-end">
        {running ? (
          <DotGridLoader size={9} label="Working" className="text-foreground/70" />
        ) : needs ? (
          <IssueStatusIcon status="needs_you" size={12} />
        ) : null}
      </span>
    </button>
  );
}

function ReplyBox({ conversation: c }: { conversation: IntegrationConversation }) {
  const reply = useReplyExternalConversation();
  const [text, setText] = React.useState("");
  const send = () => {
    const body = text.trim();
    if (!body) return;
    setText("");
    reply.mutate(
      { conversationId: c.id, text: body },
      {
        onError: (err) => {
          setText((cur) => cur || body);
          toast.error(err.message || "Couldn't send to Lark");
        },
      },
    );
  };
  return (
    <div className="flex items-end gap-1.5 rounded-lg border-[0.5px] border-border-2 bg-card px-2 py-1.5 shadow-card focus-within:border-border-3">
      <textarea
        value={text}
        rows={1}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            send();
          }
        }}
        placeholder="Reply in Lark…"
        aria-label={`Reply to ${c.name} in Lark`}
        className="max-h-28 min-h-6 min-w-0 flex-1 resize-none bg-transparent py-0.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 [field-sizing:content]"
      />
      <button
        type="button"
        onClick={send}
        disabled={!text.trim()}
        aria-label="Send reply"
        className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-full bg-foreground text-background transition-opacity disabled:cursor-default disabled:opacity-30"
      >
        <ArrowUp className="size-3.5" />
      </button>
    </div>
  );
}

function ConversationRowSkeleton() {
  return (
    <div className="flex items-start gap-2 px-1.5 py-1.5" aria-hidden="true">
      <Skeleton className="mt-0.5 size-3.5 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
        <Skeleton className="h-3 w-2/5 rounded-[3px]" />
        <Skeleton className="h-2.5 w-3/4 rounded-[3px]" />
      </div>
      <Skeleton className="mt-1 h-2.5 w-6 rounded-[3px]" />
    </div>
  );
}

function ConversationPanelSkeleton() {
  return (
    <div className="flex flex-col gap-1.5" aria-hidden="true">
      <Skeleton className="h-8 w-3/4 rounded-lg" />
      <Skeleton className="ml-auto h-8 w-2/3 rounded-lg" />
    </div>
  );
}

function IntegrationsTabSkeleton() {
  return (
    <div data-slot="integrations-tab" data-loading="true" className="flex flex-col gap-2 px-3 py-3" aria-hidden="true">
      <div className="flex h-8 items-center gap-2 rounded-lg bg-secondary/65 px-2.5">
        <Skeleton className="size-3.5 rounded-[3px]" />
        <Skeleton className="h-3 w-12 rounded-[3px]" />
      </div>
      <div className="flex items-center gap-1">
        {[36, 44, 56, 72].map((w) => (
          <Skeleton key={w} className="h-7 rounded-full" style={{ width: w }} />
        ))}
      </div>
      <div className="flex flex-col">
        {Array.from({ length: 3 }, (_, i) => (
          <ConversationRowSkeleton key={i} />
        ))}
      </div>
    </div>
  );
}
