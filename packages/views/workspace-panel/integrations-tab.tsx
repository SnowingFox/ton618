import * as React from "react";
import {
  ArrowUp,
  Check,
  ChevronDown,
  ListFilter,
  MessageSquare,
  Pause,
  Play,
  Plus,
  Settings2,
  UserRound,
  Users,
  Volume2,
  VolumeX,
} from "lucide-react";
import {
  INTEGRATIONS_POLL_MS,
  useBotIntegrations,
  useBotPRs,
  useConversationDetail,
  useIssues,
  useReplyExternalConversation,
  useUpdateConversation,
  type BotIntegrations,
  type ConversationMessage,
  type IntegrationConversation,
  type IntegrationConversationDetail,
  type IntegrationProviderSummary,
  type Issue,
  type Thread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  LarkLogo,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { LarkConnectDialog } from "../settings/connectors/lark-connect-dialog";
import {
  INTEGRATION_FILTERS,
  conversationActivityAt,
  conversationMetaLine,
  conversationPullRequests,
  countIntegrationFilters,
  filterIntegrationConversations,
  integrationProgress,
  messageAuthor,
  type IntegrationFilter,
} from "./integrations-model";
import { CollapsibleGroup, IssueStatusIcon, SectionHeader } from "./issue-primitives";
import type { IssueTabRef } from "./workspace-panel-store";
import { PRStacksSection } from "./pr-stacks-section";

export interface IntegrationsTabProps {
  botId: string;
  thread?: Thread;
  onOpenIssue: (issue: IssueTabRef) => void;
  onNavigateThread?: (threadId: string) => void;
}

const ACTION =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3 disabled:opacity-50";

function Retry({ what, retry }: { what: string; retry: () => void }) {
  return (
    <p role="alert" className="px-1.5 py-2 text-caption text-muted-foreground-2">
      Couldn’t load {what}.{" "}
      <button type="button" className="cursor-pointer text-foreground hover:underline" onClick={retry}>
        Retry
      </button>
    </p>
  );
}

export function IntegrationsTab(props: IntegrationsTabProps): React.JSX.Element {
  const { botId } = props;
  const query = useBotIntegrations(botId, { refetchInterval: INTEGRATIONS_POLL_MS });
  const [connecting, setConnecting] = React.useState(false);
  const [selected, setSelected] = React.useState<string>();
  const providers = query.data?.providers ?? [];
  const provider = providers.find((p) => p.connectorId === selected) ?? providers[0];
  if (query.isLoading) return <IntegrationsTabSkeleton />;
  return (
    <div data-slot="integrations-tab" className="flex min-w-0 flex-col gap-2 p-3">
      {query.error && <Retry what="integrations" retry={() => void query.refetch()} />}
      {provider && query.data ? (
        <>
          <div className="flex h-9 items-center gap-1 border-b-[0.5px] border-border-1 pr-0.5 pb-2 pl-1.5">
            <LarkLogo size={16} className="mr-1 shrink-0" />
            {providers.length > 1 ? (
              <DropdownMenu>
                <DropdownMenuTrigger className={cn(ACTION, "min-w-0 shrink px-1 text-label text-foreground")}>
                  <span className="truncate">{provider.botName || provider.label}</span>
                  <ChevronDown className="size-3 shrink-0" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="max-w-64 flat-overlay">
                  {providers.map((p) => (
                    <DropdownMenuItem key={p.connectorId} onClick={() => setSelected(p.connectorId)}>
                      <span className="flex-1 truncate">{p.botName || p.label}</span>
                      <span className="text-caption text-muted-foreground-2">{p.label}</span>
                      {p === provider && <Check className="size-3.5" />}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : (
              <span className="truncate text-label font-medium text-foreground">{provider.label}</span>
            )}
            <span
              className={cn(
                "ml-1 truncate text-caption text-muted-foreground-2",
                provider.status === "error" && "text-destructive",
              )}
            >
              {provider.status === "running"
                ? "Connected"
                : provider.status === "disabled"
                  ? "Paused"
                  : provider.status === "error"
                    ? "Connection problem"
                    : "Connecting…"}
            </span>
            <Button
              size="icon-sm"
              variant="ghost"
              className="ml-auto"
              aria-label="Integration settings"
              title="Integration settings"
              onClick={() => openCaptainSettings(botId, "integrations")}
            >
              <Settings2 className="size-3.5" />
            </Button>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label="Add integration"
              title="Add integration"
              onClick={() => setConnecting(true)}
            >
              <Plus className="size-4" />
            </Button>
          </div>
          <Connection key={provider.connectorId} {...props} data={query.data} provider={provider} />
        </>
      ) : (
        query.data && (
          <div data-slot="integration-connect" className="flex items-center gap-3 px-1.5 py-2">
            <LarkLogo size={24} className="shrink-0" />
            <div className="min-w-0 flex-1">
              <h3 className="text-label font-medium text-foreground">Lark / Feishu</h3>
              <p className="mt-0.5 text-caption text-muted-foreground-2">
                Message your captain directly or mention it in a group.
              </p>
            </div>
            <Button size="sm" onClick={() => setConnecting(true)} className="shadow-none">
              Connect
            </Button>
          </div>
        )
      )}
      {connecting && (
        <LarkConnectDialog
          botId={botId}
          onClose={() => {
            setConnecting(false);
            void query.refetch();
          }}
        />
      )}
    </div>
  );
}

type ConnectionProps = IntegrationsTabProps & { provider: IntegrationProviderSummary; data: BotIntegrations };

function Connection(props: ConnectionProps) {
  const { provider, data, botId, thread, onOpenIssue, onNavigateThread } = props;
  const [view, setView] = React.useState<"Conversations" | "Progress">("Conversations");
  const [filter, setFilter] = React.useState<IntegrationFilter>("all");
  const [openId, setOpenId] = React.useState<string>();
  const conversations = data.conversations.filter((c) => c.connectorId === provider.connectorId);
  const counts = countIntegrationFilters(conversations);
  const visible = filterIntegrationConversations(conversations, filter);
  if (!conversations.length) {
    return (
      <p className="px-1.5 py-2 text-caption text-muted-foreground-2">
        {provider.status === "running"
          ? `Send a direct message in ${provider.label} to start a conversation.`
          : "Check the connection in Integration settings to start receiving messages."}
      </p>
    );
  }
  return (
    <>
      <div className="flex items-center gap-1">
        {(["Conversations", "Progress"] as const).map((v) => (
          <button
            key={v}
            type="button"
            aria-pressed={view === v}
            onClick={() => setView(v)}
            className={cn(ACTION, view === v && "bg-secondary text-foreground")}
          >
            {v}
          </button>
        ))}
        {view === "Conversations" && (
          <DropdownMenu>
            <DropdownMenuTrigger aria-label="Filter conversations" className={cn(ACTION, "ml-auto")}>
              {filter !== "all" && INTEGRATION_FILTERS.find((f) => f.id === filter)?.label}
              <ListFilter className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-40 flat-overlay">
              {INTEGRATION_FILTERS.map((f) => (
                <DropdownMenuItem key={f.id} onClick={() => setFilter(f.id)}>
                  <span className="flex-1">{f.label}</span>
                  <span className="text-caption text-muted-foreground-2 tabular-nums">{counts[f.id]}</span>
                  <Check className={cn("size-3", f.id !== filter && "invisible")} />
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
      {view === "Progress" ? (
        <Progress {...props} />
      ) : visible.length === 0 ? (
        <p className="px-1.5 py-2 text-caption text-muted-foreground-2">
          No matches.{" "}
          <button
            type="button"
            className="cursor-pointer text-foreground hover:underline"
            onClick={() => setFilter("all")}
          >
            Show all
          </button>
        </p>
      ) : (
        visible.map((c) => (
          <ConversationItem
            key={c.id}
            conversation={c}
            providerLabel={provider.label}
            botId={botId}
            botName={thread?.title || "Captain"}
            open={openId === c.id}
            onToggle={() => setOpenId(openId === c.id ? undefined : c.id)}
            onOpenIssue={onOpenIssue}
            onNavigateThread={onNavigateThread}
          />
        ))
      )}
    </>
  );
}

function WorkSection({ label, count, children }: { label: string; count: number | null; children: React.ReactNode }) {
  const [open, setOpen] = React.useState(true);
  return (
    <section className="flex flex-col gap-1">
      <SectionHeader label={label} count={count} open={open} onToggle={() => setOpen(!open)} />
      <CollapsibleGroup open={open}>{children}</CollapsibleGroup>
    </section>
  );
}

function Progress({ botId, provider, data, onNavigateThread, onOpenIssue }: ConnectionProps) {
  const issues = useIssues({ captainId: botId, limit: 250 });
  const prs = useBotPRs(botId);
  const work = integrationProgress(data, provider.connectorId);
  const related = conversationPullRequests(prs.data?.pullRequests ?? [], work.issueCodes, work.threadIds);
  const byCode = new Map(issues.data?.map((i) => [i.code, i]));
  return (
    <div data-slot="integration-progress" className="flex flex-col gap-3">
      {(["Needs you", "Working"] as const).map((label) => {
        const rows = label === "Working" ? work.running : work.attention;
        if (!rows.length && label === "Needs you") return null;
        return (
          <WorkSection key={label} label={label} count={rows.length}>
            {rows.map((t) => (
              <ThreadEntityChip
                key={t.id}
                thread={t}
                variant="reference"
                onNavigateThread={onNavigateThread}
                className="flex min-w-0 items-center gap-2 rounded-md px-1.5 py-1.5"
              >
                <MessageSquare strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" />
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="truncate text-label text-foreground">{t.title}</span>
                  <span className="truncate text-caption text-muted-foreground-2">
                    <span className="font-mono text-[11px]">{t.code}</span>
                    {!t.isIntegrationThread && ` · ${t.conversationName}`}
                  </span>
                </span>
                {label === "Working" ? (
                  <DotGridLoader size={10} label="Working" />
                ) : (
                  <IssueStatusIcon status="needs_you" size={13} />
                )}
              </ThreadEntityChip>
            ))}
            {label === "Working" && (
              <p className="px-1.5 py-1.5 text-caption text-muted-foreground-2 tabular-nums">
                {provider.completedThreads
                  ? `${provider.completedThreads} crew ${provider.completedThreads === 1 ? "thread" : "threads"} finished`
                  : rows.length
                    ? "No finished threads yet"
                    : "No threads running"}
              </p>
            )}
          </WorkSection>
        );
      })}
      <WorkSection label="Issues" count={work.issueCodes.length}>
        {issues.isLoading ? (
          work.issueCodes.map((code) => <Skeleton key={code} className="mx-1.5 my-2 h-3.5 w-3/4" />)
        ) : issues.error ? (
          <Retry what="issues" retry={() => void issues.refetch()} />
        ) : (
          <>
            {work.issueCodes.map((code) => {
              const issue = byCode.get(code);
              // Older issues can fall outside the captain’s most recent page. Tabs resolve codes too.
              return issue ? (
                <IssueLine key={code} issue={issue} onOpenIssue={onOpenIssue} />
              ) : (
                <button
                  key={code}
                  type="button"
                  className="block w-full cursor-pointer rounded-md px-1.5 py-1.5 text-left font-mono text-caption hover:bg-secondary/50"
                  onClick={() => onOpenIssue(code)}
                >
                  {code}
                </button>
              );
            })}
            <p className="px-1.5 py-1.5 text-caption text-muted-foreground-2 tabular-nums">
              {work.issueCodes.length
                ? `${provider.openIssues ?? 0} open · ${provider.doneIssues ?? 0} done`
                : "No issues opened here yet"}
            </p>
          </>
        )}
      </WorkSection>
      {prs.isLoading ? (
        <Skeleton className="h-8 w-full rounded-lg" />
      ) : prs.error ? (
        <Retry what="pull requests" retry={() => void prs.refetch()} />
      ) : (
        related.length > 0 && (
          <WorkSection label="Pull requests" count={related.length}>
            <PRStacksSection hideHeader collapsible={false} pullRequests={related} defaultLimit={4} />
          </WorkSection>
        )
      )}
    </div>
  );
}

function IssueLine({ issue, onOpenIssue }: { issue: Issue; onOpenIssue: (issue: Issue) => void }) {
  return (
    <button
      type="button"
      onClick={() => onOpenIssue(issue)}
      className="flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1.5 text-left hover:bg-secondary/50"
    >
      <IssueStatusIcon
        status={issue.needsYou && issue.status !== "done" && issue.status !== "cancelled" ? "needs_you" : issue.status}
        size={13}
      />
      <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">{issue.code}</span>
      <span className="min-w-0 flex-1 truncate text-label text-foreground">{issue.title}</span>
    </button>
  );
}

function ConversationAvatar({ conversation: c }: { conversation: IntegrationConversation }) {
  const [failed, setFailed] = React.useState<string>();
  const dm = c.kind === "dm";
  const initials = c.name
    .trim()
    .split(/\s+/)
    .slice(0, 2)
    .map((word) => Array.from(word)[0])
    .join("")
    .toUpperCase();
  const fallback = dm ? <UserRound className="size-4" /> : <Users className="size-4" />;
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid size-8 shrink-0 place-items-center overflow-hidden bg-secondary text-caption font-medium text-muted-foreground-1",
        dm ? "rounded-full" : "rounded-lg",
      )}
    >
      {c.avatarUrl && failed !== c.avatarUrl ? (
        <img
          src={c.avatarUrl}
          referrerPolicy="no-referrer"
          alt=""
          onError={() => setFailed(c.avatarUrl)}
          className="size-full object-cover"
        />
      ) : !c.displayName && /^(Lark user|Feishu user|Group chat|Group topic)$/.test(c.name) ? (
        fallback
      ) : (
        initials || fallback
      )}
    </span>
  );
}

function ConversationItem({
  conversation: c,
  providerLabel,
  botId,
  botName,
  open,
  onToggle,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  providerLabel: string;
  botId: string;
  botName: string;
  open: boolean;
  onToggle: () => void;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}) {
  const update = useUpdateConversation(botId);
  const working = c.workingThreadCount ?? c.activeCrewCount;
  const meta = conversationMetaLine(c);

  const toggle = () => {
    if (!open && c.unread) {
      update.mutate({ conversationId: c.id, patch: { read: true } });
    }
    onToggle();
  };

  return (
    <div
      data-slot="integration-conversation"
      data-kind={c.kind}
      data-open={open || undefined}
      className="flex flex-col"
    >
      <button
        type="button"
        aria-expanded={open}
        onClick={toggle}
        className={cn(
          // A fixed height keeps quiet rows (no meta line) on the same rhythm as busy ones.
          "flex min-h-12 w-full cursor-pointer items-center gap-3 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50",
          open && "bg-secondary/40",
        )}
      >
        <ConversationAvatar conversation={c} />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-2">
            <span
              className={cn("min-w-0 truncate text-label text-foreground", c.unread ? "font-semibold" : "font-medium")}
            >
              {c.name}
            </span>
            {c.status === "needs_you" && <IssueStatusIcon status="needs_you" size={13} />}
            {c.paused && <Pause aria-label="Paused" className="size-3 text-muted-foreground-2" />}
            {c.muted && <VolumeX aria-label="Muted" className="size-3 text-muted-foreground-2" />}
            <span className="ml-auto w-9 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
              {formatRelativeTime(conversationActivityAt(c))}
            </span>
          </span>
          {meta && (
            <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums">
              {working > 0 && <DotGridLoader size={9} label="Working" className="text-foreground/70" />}
              <span className="truncate">{meta}</span>
            </span>
          )}
        </span>
      </button>
      {open && (
        <ConversationPanel
          conversation={c}
          providerLabel={providerLabel}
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
  providerLabel,
  botId,
  botName,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  providerLabel: string;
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
      className="mt-1.5 mb-1.5 ml-[22px] flex min-w-0 flex-col gap-2.5 border-l-[0.5px] border-border-2 py-1 pl-3"
    >
      <div className="flex flex-wrap items-center gap-0.5">
        {threadId && (
          <ThreadEntityChip
            variant="reference"
            onNavigateThread={onNavigateThread}
            className="max-w-full px-1.5 py-1 text-caption"
            thread={{ id: threadId, code: c.threadCode, title: c.name, status: c.threadStatus }}
          />
        )}
        <button
          type="button"
          className={ACTION}
          disabled={update.isPending}
          onClick={() => update.mutate({ conversationId: c.id, patch: { muted: !c.muted } })}
        >
          {c.muted ? (
            <Volume2 className="size-3" aria-hidden="true" />
          ) : (
            <VolumeX className="size-3" aria-hidden="true" />
          )}
          {c.muted ? "Unmute" : "Mute"}
        </button>
        <button
          type="button"
          className={ACTION}
          disabled={update.isPending}
          onClick={() =>
            update.mutate(
              { conversationId: c.id, patch: { paused: !c.paused } },
              {
                onSuccess: () =>
                  toast.success(
                    c.paused
                      ? "Resumed: the captain answers this chat again"
                      : "Paused: messages are kept but not answered",
                  ),
              },
            )
          }
        >
          {c.paused ? <Play className="size-3" aria-hidden="true" /> : <Pause className="size-3" aria-hidden="true" />}
          {c.paused ? "Resume" : "Pause"}
        </button>
        {c.legacyThreadId && (
          <ThreadEntityChip
            variant="reference"
            thread={{ id: c.legacyThreadId, title: "Earlier history" }}
            onNavigateThread={onNavigateThread}
            className="px-1.5 text-caption"
          />
        )}
      </div>

      {detailQuery.isLoading ? (
        <ConversationPanelSkeleton />
      ) : !detail ? (
        <Retry what="this conversation" retry={() => void detailQuery.refetch()} />
      ) : (
        <>
          <ProgressLine detail={detail} />
          <MessageList providerLabel={providerLabel} messages={detail.messages} botName={botName} />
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
                <IssueLine key={iss.id} issue={iss} onOpenIssue={onOpenIssue} />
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

      <ReplyBox conversation={c} providerLabel={providerLabel} />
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
          <MessageSquare className="size-3 text-muted-foreground-3" aria-hidden="true" />
        )}
      </span>
      <span className="min-w-0 flex-1 text-muted-foreground-2">
        {needs ? (
          <span className="font-medium text-foreground">
            {st === "awaiting_approval"
              ? "Needs your approval"
              : st === "awaiting_plan"
                ? "Plan ready for review"
                : "Waiting for your answer"}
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

function MessageList({
  messages,
  botName,
  providerLabel,
}: {
  messages: readonly ConversationMessage[];
  botName: string;
  providerLabel: string;
}) {
  const [expanded, setExpanded] = React.useState(false);
  const tail = expanded ? messages : messages.slice(-3);
  if (tail.length === 0) {
    return <p className="px-1.5 text-caption text-muted-foreground-3">No messages yet.</p>;
  }
  return (
    <ol data-slot="integration-messages" className="flex flex-col gap-1.5">
      {messages.length > tail.length && (
        <li className="px-1.5 text-micro text-muted-foreground-3 tabular-nums">
          <button
            type="button"
            className="cursor-pointer text-caption text-muted-foreground-2 hover:underline"
            onClick={() => setExpanded(true)}
          >
            Show {messages.length - tail.length} earlier {messages.length - tail.length === 1 ? "message" : "messages"}
          </button>
        </li>
      )}
      {tail.map((m) => {
        const out = m.direction === "out";
        return (
          <li
            key={m.id}
            data-direction={m.direction}
            className={cn("flex flex-col gap-0.5", out ? "items-end" : "items-start")}
          >
            <span className="flex max-w-full items-center gap-1.5 px-1 text-micro text-muted-foreground-3">
              <span className="truncate font-medium text-muted-foreground-2">
                {messageAuthor(m, botName, providerLabel)}
              </span>
              <span className="tabular-nums">{formatRelativeTime(m.createdAt)}</span>
            </span>
            <span
              className={cn(
                "max-w-[92%] whitespace-pre-wrap break-words rounded-lg px-2.5 py-1.5 text-caption leading-[1.45]",
                out
                  ? "bg-secondary/70 text-foreground/80"
                  : "border-[0.5px] border-card-hairline bg-card text-foreground",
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
    <ThreadEntityChip
      thread={t}
      variant="reference"
      onNavigateThread={onNavigateThread}
      className="flex w-full items-center gap-2 rounded-md px-1.5 py-1 text-left"
    >
      <MessageSquare strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      <span
        className={cn(
          "min-w-0 flex-1 truncate text-caption text-foreground/90",
          needs && "font-semibold text-foreground",
        )}
      >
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
    </ThreadEntityChip>
  );
}

function ReplyBox({
  conversation: c,
  providerLabel,
}: {
  conversation: IntegrationConversation;
  providerLabel: string;
}) {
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
          toast.error(err.message || `Couldn’t send to ${providerLabel}`);
        },
      },
    );
  };
  return (
    <div className="flex items-end gap-1.5 rounded-lg border-[0.5px] border-border-2 bg-card px-2 py-1.5 focus-within:border-border-3">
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
        placeholder={`Reply in ${providerLabel}…`}
        aria-label={`Reply to ${c.name} in ${providerLabel}`}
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
    <div className="flex h-[50px] items-center gap-3 px-1.5 py-1.5" aria-hidden="true">
      <Skeleton className="size-8 rounded-full" />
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
      <div className="flex h-9 items-center gap-2 border-b-[0.5px] border-border-1 pb-2 pl-1.5">
        <Skeleton className="size-4 rounded" />
        <Skeleton className="h-3 w-28" />
      </div>
      <div className="flex gap-1">
        <Skeleton className="h-7 w-24 rounded-md" />
        <Skeleton className="h-7 w-16 rounded-md" />
      </div>
      {Array.from({ length: 3 }, (_, i) => (
        <ConversationRowSkeleton key={i} />
      ))}
    </div>
  );
}
