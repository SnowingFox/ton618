import * as React from "react";
import {
  Check,
  ChevronDown,
  ExternalLink,
  ListFilter,
  MessageSquare,
  MoreHorizontal,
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
  useIssues,
  useUpdateConversation,
  type BotIntegrations,
  type IntegrationActiveThread,
  type IntegrationConversation,
  type IntegrationProviderSummary,
  type Issue,
  type Thread,
} from "@ton618/core";
import {
  Pressable, Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  LarkLogo,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { THREAD_ROW_TITLE_LINE, ThreadGlyph } from "../entities/thread-glyph";
import { LarkConnectDialog } from "../settings/connectors/lark-connect-dialog";
import {
  DEFAULT_INTEGRATION_VIEW,
  INTEGRATION_FILTERS,
  INTEGRATION_PAGE_SIZE,
  INTEGRATION_VIEWS,
  conversationActivityAt,
  conversationPullRequests,
  conversationSubtitle,
  countIntegrationFilters,
  filterIntegrationConversations,
  integrationFinished,
  integrationFinishedStats,
  integrationProgress,
  openIssueCodes,
  pageOf,
  type IntegrationFilter,
  type IntegrationFinishedItem,
  type IntegrationView,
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
      <Pressable type="button" className="cursor-pointer text-foreground hover:underline" onClick={retry}>
        Retry
      </Pressable>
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
          <ScopeHint provider={provider} />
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
            <Button variant="outline" size="sm" onClick={() => setConnecting(true)} className="shadow-none">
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
  const { provider, data, botId, onNavigateThread } = props;
  const [view, setView] = React.useState<IntegrationView>(DEFAULT_INTEGRATION_VIEW);
  const [filter, setFilter] = React.useState<IntegrationFilter>("all");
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
        {INTEGRATION_VIEWS.map((v) => (
          <Pressable
            key={v}
            type="button"
            aria-pressed={view === v}
            onClick={() => setView(v)}
            className={cn(ACTION, "justify-center", VIEW_WIDTH[v], view === v && "bg-secondary text-foreground")}
          >
            {v}
          </Pressable>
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
      ) : view === "Finished" ? (
        <Finished {...props} />
      ) : visible.length === 0 ? (
        <p className="px-1.5 py-2 text-caption text-muted-foreground-2">
          No matches.{" "}
          <Pressable
            type="button"
            className="cursor-pointer text-foreground hover:underline"
            onClick={() => setFilter("all")}
          >
            Show all
          </Pressable>
        </p>
      ) : (
        <Paged key={filter} list={visible} slot="integration-conversations">
          {(c) => (
            <ConversationRow
              key={c.id}
              conversation={c}
              providerLabel={provider.label}
              botId={botId}
              canManage={data.canManage === true}
              onNavigateThread={onNavigateThread}
            />
          )}
        </Paged>
      )}
    </>
  );
}

/** Each view button keeps one width whether selected or not, so the row never shifts. */
const VIEW_WIDTH: Record<IntegrationView, string> = {
  Progress: "w-[4.75rem]",
  Finished: "w-[4.5rem]",
  Conversations: "w-[6.75rem]",
};

/** "Show 20 more" under a long list; the same quiet button the Overview uses. */
function ShowMore({ remaining, onMore }: { remaining: number; onMore: () => void }) {
  if (remaining <= 0) return null;
  return (
    <Pressable
      type="button"
      onClick={onMore}
      className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
    >
      Show {Math.min(remaining, INTEGRATION_PAGE_SIZE)} more
    </Pressable>
  );
}

/** A list shown a page at a time (INTEGRATION_PAGE_SIZE rows), with "Show N more" after it. */
function Paged<T>({
  list,
  slot,
  children,
}: {
  list: readonly T[];
  slot?: string;
  children: (item: T) => React.ReactNode;
}) {
  const [pages, setPages] = React.useState(1);
  const { items, remaining } = pageOf(list, pages);
  return (
    <div data-slot={slot} className="flex flex-col">
      {items.map(children)}
      <ShowMore remaining={remaining} onMore={() => setPages((p) => p + 1)} />
    </div>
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
  const openCodes = openIssueCodes(work.issueCodes, byCode);
  return (
    <div data-slot="integration-progress" className="flex flex-col gap-3">
      {(["Needs you", "Working"] as const).map((label) => {
        const rows = label === "Working" ? work.running : work.attention;
        if (!rows.length && label === "Needs you") return null;
        return (
          <WorkSection key={label} label={label} count={rows.length}>
            <Paged list={rows}>
              {(t) => (
                <WorkThreadRow
                  key={t.id}
                  thread={t}
                  onNavigateThread={onNavigateThread}
                  trailing={
                    label === "Needs you" ? (
                      <span className="flex h-[18px] shrink-0 items-center">
                        <IssueStatusIcon status="needs_you" size={13} />
                      </span>
                    ) : undefined
                  }
                />
              )}
            </Paged>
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
      <WorkSection label="Issues" count={issues.isLoading ? null : openCodes.length}>
        {issues.isLoading ? (
          work.issueCodes.slice(0, INTEGRATION_PAGE_SIZE).map((code) => (
            <Skeleton key={code} className="mx-1.5 my-2 h-3.5 w-3/4" />
          ))
        ) : issues.error ? (
          <Retry what="issues" retry={() => void issues.refetch()} />
        ) : (
          <>
            {/* Done and cancelled issues live in Finished; Progress is what is still open. */}
            <Paged list={openCodes}>
              {(code) => {
                const issue = byCode.get(code);
                // Older issues can fall outside the captain’s most recent page. Tabs resolve codes too.
                return issue ? (
                  <IssueLine key={code} issue={issue} onOpenIssue={onOpenIssue} />
                ) : (
                  <Pressable
                    key={code}
                    type="button"
                    className="block w-full cursor-pointer rounded-md px-1.5 py-1.5 text-left font-mono text-caption hover:bg-secondary/50"
                    onClick={() => onOpenIssue(code)}
                  >
                    {code}
                  </Pressable>
                );
              }}
            </Paged>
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

/** A thread a conversation started: live glyph, title, code and (for crew) the conversation. */
function WorkThreadRow({
  thread: t,
  onNavigateThread,
  trailing,
}: {
  thread: IntegrationActiveThread;
  onNavigateThread?: (threadId: string) => void;
  trailing?: React.ReactNode;
}) {
  return (
    <ThreadEntityChip
      thread={t}
      variant="reference"
      onNavigateThread={onNavigateThread}
      className="flex min-w-0 items-start gap-2 rounded-md px-1.5 py-1.5"
    >
      {/* The glyph is the row's live state: dot loader while working (TON-138) */}
      <ThreadGlyph threadId={t.id} status={t.status} line={THREAD_ROW_TITLE_LINE} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label text-foreground">{t.title}</span>
        <span className="truncate text-caption text-muted-foreground-2">
          <span className="font-mono text-[11px]">{t.code}</span>
          {!t.isIntegrationThread && ` · ${t.conversationName}`}
        </span>
      </span>
      {trailing}
    </ThreadEntityChip>
  );
}

/** Small count tiles above the Finished list, in the Usage page's tile style. Zeros read "—". */
function FinishedStats({
  stats,
  loading,
}: {
  stats: { issuesDone: number; threadsFinished: number; thisWeek: number };
  loading: boolean;
}) {
  const tiles = [
    { label: "Issues done", value: stats.issuesDone },
    { label: "Threads finished", value: stats.threadsFinished },
    { label: "This week", value: stats.thisWeek },
  ];
  return (
    <div
      data-slot="integration-finished-stats"
      className="grid grid-cols-3 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card"
    >
      {tiles.map((tile) => (
        <div key={tile.label} className="flex min-w-0 flex-col gap-0.5 bg-card px-3 py-2.5">
          <span className="truncate text-micro text-muted-foreground-2">{tile.label}</span>
          {loading ? (
            <Skeleton className="my-[3px] h-[18px] w-8 rounded-[3px]" />
          ) : (
            <span
              className={cn(
                "h-6 truncate text-title-sm font-semibold tracking-[-0.02em] tabular-nums",
                tile.value > 0 ? "text-foreground" : "text-muted-foreground-3",
              )}
            >
              {tile.value > 0 ? tile.value.toLocaleString() : "—"}
            </span>
          )}
        </div>
      ))}
    </div>
  );
}

/** One finished row: a done issue or a finished crew thread, with when it finished. */
function FinishedRow({
  item,
  onOpenIssue,
  onNavigateThread,
}: {
  item: IntegrationFinishedItem;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}) {
  const age = (
    <span
      className="flex h-[18px] w-9 shrink-0 items-center justify-end text-micro text-muted-foreground-3 tabular-nums"
      title={item.at ? new Date(item.at).toLocaleString() : undefined}
    >
      {formatRelativeTime(item.at)}
    </span>
  );
  if (item.kind === "thread") {
    return <WorkThreadRow thread={item.thread} onNavigateThread={onNavigateThread} trailing={age} />;
  }
  const { issue } = item;
  return (
    <Pressable
      type="button"
      onClick={() => onOpenIssue(issue)}
      className="flex w-full min-w-0 cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left hover:bg-secondary/50"
    >
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        <IssueStatusIcon status={issue.status} size={13} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label text-foreground">{issue.title}</span>
        <span className="truncate text-caption text-muted-foreground-2">
          <span className="font-mono text-[11px]">{issue.code}</span>
          {item.conversationName && ` · ${item.conversationName}`}
        </span>
      </span>
      {age}
    </Pressable>
  );
}

function FinishedRowSkeleton() {
  return (
    <div className="flex items-start gap-2 px-1.5 py-1.5" aria-hidden="true">
      <Skeleton className="mt-0.5 size-3.5 rounded-full" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
        <Skeleton className="h-3 w-3/5 rounded-[3px]" />
        <Skeleton className="h-2.5 w-2/5 rounded-[3px]" />
      </div>
      <Skeleton className="mt-1 h-2.5 w-6 rounded-[3px]" />
    </div>
  );
}

/** Done issues and finished crew threads of this connection, newest first, with counts on top. */
function Finished({ botId, provider, data, onNavigateThread, onOpenIssue }: ConnectionProps) {
  const issues = useIssues({ captainId: botId, limit: 250 });
  const items = React.useMemo(
    () => integrationFinished(data, provider.connectorId, issues.data ?? []),
    [data, provider.connectorId, issues.data],
  );
  const stats = integrationFinishedStats(items, provider);
  return (
    <div data-slot="integration-finished" className="flex flex-col gap-3">
      <FinishedStats stats={stats} loading={issues.isLoading} />
      {issues.isLoading ? (
        <div className="flex flex-col">
          {Array.from({ length: 3 }, (_, i) => (
            <FinishedRowSkeleton key={i} />
          ))}
        </div>
      ) : (
        <>
          {issues.error && <Retry what="issues" retry={() => void issues.refetch()} />}
          {items.length === 0 ? (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-2">
              Nothing finished yet. Done issues and finished threads from these chats show up here.
            </p>
          ) : (
            <Paged list={items} slot="integration-finished-list">
              {(item) => (
                <FinishedRow
                  key={`${item.kind}:${item.id}`}
                  item={item}
                  onOpenIssue={onOpenIssue}
                  onNavigateThread={onNavigateThread}
                />
              )}
            </Paged>
          )}
        </>
      )}
    </div>
  );
}

function IssueLine({ issue, onOpenIssue }: { issue: Issue; onOpenIssue: (issue: Issue) => void }) {
  return (
    <Pressable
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
    </Pressable>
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

/**
 * One conversation: who or where, what is running, issues. Not a chat client (TON-90): people
 * reply in Feishu, the captain replies with its own tools. The row opens the conversation's
 * thread; its menu opens the chat in Feishu and mutes or pauses it.
 */
function ConversationRow({
  conversation: c,
  providerLabel,
  botId,
  canManage,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  providerLabel: string;
  botId: string;
  canManage: boolean;
  onNavigateThread?: (threadId: string) => void;
}) {
  const update = useUpdateConversation(botId);
  const working = c.workingThreadCount ?? c.activeCrewCount;
  const subtitle = conversationSubtitle(c);
  const markRead = () => {
    if (c.unread) update.mutate({ conversationId: c.id, patch: { read: true } });
  };
  const body = (
    <>
      <ConversationAvatar conversation={c} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          <span
            className={cn("min-w-0 truncate text-label text-foreground", c.unread ? "font-semibold" : "font-medium")}
          >
            {c.name}
          </span>
          {c.status === "needs_you" && <IssueStatusIcon status="needs_you" size={13} />}
          {c.paused && <Pause aria-label="Paused" className="size-3 shrink-0 text-muted-foreground-2" />}
          {c.muted && <VolumeX aria-label="Muted" className="size-3 shrink-0 text-muted-foreground-2" />}
        </span>
        {subtitle && (
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums">
            {working > 0 && <DotGridLoader size={9} label="Working" className="text-foreground/70" />}
            <span className="truncate">{subtitle}</span>
          </span>
        )}
      </span>
      <span className="w-9 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(conversationActivityAt(c))}
      </span>
    </>
  );
  // A fixed height keeps quiet rows (no second line) on the same rhythm as busy ones.
  const rowClass =
    "flex min-h-12 min-w-0 flex-1 items-center gap-3 rounded-md py-1.5 pr-1 pl-1.5 text-left outline-none";
  return (
    <div
      data-slot="integration-conversation"
      data-kind={c.kind}
      className="group/conv flex items-center gap-0.5 rounded-md transition-colors hover:bg-secondary/50 has-[:focus-visible]:bg-secondary/50"
    >
      {c.threadId ? (
        <ThreadEntityChip
          variant="reference"
          thread={{ id: c.threadId, code: c.threadCode, title: c.name, status: c.threadStatus }}
          onNavigateThread={onNavigateThread}
          linkProps={{ onClick: markRead }}
          className={cn(rowClass, "cursor-pointer hover:bg-transparent focus-visible:bg-transparent")}
        >
          {body}
        </ThreadEntityChip>
      ) : (
        <div className={rowClass}>{body}</div>
      )}
      <ConversationMenu
        conversation={c}
        providerLabel={providerLabel}
        botId={botId}
        canManage={canManage}
        onNavigateThread={onNavigateThread}
      />
    </div>
  );
}

function ConversationMenu({
  conversation: c,
  providerLabel,
  botId,
  canManage,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  providerLabel: string;
  botId: string;
  /** Mute and pause change what the captain does: owners/admins and the captain's owner only. */
  canManage: boolean;
  onNavigateThread?: (threadId: string) => void;
}) {
  const update = useUpdateConversation(botId);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`${c.name} actions`}
        className="mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 opacity-0 outline-none transition-opacity group-hover/conv:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-border-3 data-[popup-open]:opacity-100"
      >
        <MoreHorizontal className="size-3.5" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-48 flat-overlay [&_svg]:stroke-[1.75]">
        {c.threadId && (
          <DropdownMenuItem onClick={() => onNavigateThread?.(c.threadId!)} disabled={!onNavigateThread}>
            <MessageSquare className="size-3.5 text-muted-foreground-1" />
            Open thread
          </DropdownMenuItem>
        )}
        {c.openUrl && (
          <DropdownMenuItem onClick={() => window.open(c.openUrl, "_blank", "noreferrer")}>
            <ExternalLink className="size-3.5 text-muted-foreground-1" />
            Open in {providerLabel}
          </DropdownMenuItem>
        )}
        {c.legacyThreadId && (
          <DropdownMenuItem onClick={() => onNavigateThread?.(c.legacyThreadId!)} disabled={!onNavigateThread}>
            <MessageSquare className="size-3.5 text-muted-foreground-1" />
            Earlier history
          </DropdownMenuItem>
        )}
        {canManage && <DropdownMenuSeparator />}
        {canManage && (
        <DropdownMenuItem
          disabled={update.isPending}
          onClick={() => update.mutate({ conversationId: c.id, patch: { muted: !c.muted } })}
        >
          {c.muted ? (
            <Volume2 className="size-3.5 text-muted-foreground-1" />
          ) : (
            <VolumeX className="size-3.5 text-muted-foreground-1" />
          )}
          {c.muted ? "Unmute" : "Mute"}
        </DropdownMenuItem>
        )}
        {canManage && (
        <DropdownMenuItem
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
          {c.paused ? (
            <Play className="size-3.5 text-muted-foreground-1" />
          ) : (
            <Pause className="size-3.5 text-muted-foreground-1" />
          )}
          {c.paused ? "Resume" : "Pause"}
        </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** One quiet line when the bot can't read names yet: open the console with the scopes pre-selected. */
function ScopeHint({ provider }: { provider: IntegrationProviderSummary }) {
  if (!provider.missingScopes?.length || !provider.scopesUrl) return null;
  return (
    <p data-slot="integration-scope-hint" className="px-1.5 text-caption text-muted-foreground-2">
      Names need contact access.{" "}
      <a
        href={provider.scopesUrl}
        target="_blank"
        rel="noreferrer"
        className="text-foreground underline-offset-4 hover:underline"
      >
        Add it in {provider.label}
      </a>
      , then publish a version.
    </p>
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

function IntegrationsTabSkeleton() {
  return (
    <div data-slot="integrations-tab" data-loading="true" className="flex flex-col gap-2 px-3 py-3" aria-hidden="true">
      <div className="flex h-9 items-center gap-2 border-b-[0.5px] border-border-1 pb-2 pl-1.5">
        <Skeleton className="size-4 rounded" />
        <Skeleton className="h-3 w-28" />
      </div>
      <div className="flex gap-1">
        <Skeleton className="h-7 w-[4.75rem] rounded-md" />
        <Skeleton className="h-7 w-[4.5rem] rounded-md" />
        <Skeleton className="h-7 w-[6.75rem] rounded-md" />
      </div>
      {Array.from({ length: 3 }, (_, i) => (
        <ConversationRowSkeleton key={i} />
      ))}
    </div>
  );
}
