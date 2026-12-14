import * as React from "react";
import {
  ArrowRight,
  ArrowUp,
  CircleDot,
  Hash,
  History,
  MessageSquare,
  Pause,
  Play,
  Plug,
  Plus,
  Settings2,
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
  type ConversationMessage,
  type IntegrationActiveThread,
  type IntegrationConversation,
  type IntegrationConversationDetail,
  type IntegrationProviderSummary,
  type Issue,
  type Thread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  GitHubLogo,
  LarkLogo,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { formatRelativeTime } from "../common/format";
import { ThreadLinkChip } from "../entities/entity-chips";
import {
  INTEGRATION_FILTERS,
  conversationActivityAt,
  conversationInitials,
  conversationPreview,
  conversationPullRequests,
  conversationWorkStats,
  countIntegrationFilters,
  filterIntegrationConversations,
  messageAuthor,
  providerOverviewTotals,
  safeConversationName,
  type IntegrationFilter,
  type IntegrationViewMode,
} from "./integrations-model";
import {
  AgeLabel,
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
  panelFilterChipClass,
} from "./issue-primitives";
import { PRStacksSection } from "./pr-stacks-section";

export interface IntegrationsTabProps {
  botId: string;
  thread?: Thread;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}

const ACTION =
  "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-[11px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-border-3 disabled:opacity-50";

/** The captain's resident Integrations tab: Overview + Conversations perspectives, off the main chat. */
export function IntegrationsTab({
  botId,
  thread,
  onOpenIssue,
  onNavigateThread,
}: IntegrationsTabProps): React.JSX.Element {
  const query = useBotIntegrations(botId, { refetchInterval: INTEGRATIONS_POLL_MS });
  const [view, setView] = React.useState<IntegrationViewMode>("overview");
  const [filter, setFilter] = React.useState<IntegrationFilter>("all");
  const [openId, setOpenId] = React.useState<string | null>(null);
  const botName = thread?.title || "this captain";

  const conversations = React.useMemo(() => query.data?.conversations ?? [], [query.data]);
  const providers = React.useMemo(() => query.data?.providers ?? [], [query.data]);
  const activeThreads = React.useMemo(() => query.data?.activeThreads ?? [], [query.data]);
  const providerById = React.useMemo(
    () => new Map(providers.map((p) => [p.connectorId, p])),
    [providers],
  );
  const counts = React.useMemo(() => countIntegrationFilters(conversations), [conversations]);
  const visible = React.useMemo(
    () => filterIntegrationConversations(conversations, filter),
    [conversations, filter],
  );

  const openConversation = React.useCallback((id: string) => {
    setView("conversations");
    setFilter("all");
    setOpenId(id);
  }, []);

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
    return <IntegrationsEmptyState botId={botId} botName={botName} />;
  }

  return (
    <div data-slot="integrations-tab" data-view={view} className="flex flex-col gap-3 px-3 py-3">
      {/* Perspective switch (Overview | Conversations) + Connect entry */}
      <div className="flex items-center justify-between gap-2">
        <SegmentedControl aria-label="Integrations perspective">
          <SegmentedControlItem
            size="sm"
            active={view === "overview"}
            onClick={() => setView("overview")}
          >
            Overview
          </SegmentedControlItem>
          <SegmentedControlItem
            size="sm"
            active={view === "conversations"}
            onClick={() => setView("conversations")}
          >
            <span>Conversations</span>
            {conversations.length > 0 && (
              <span className="text-[10.5px] font-normal text-muted-foreground-2 tabular-nums">
                {conversations.length}
              </span>
            )}
          </SegmentedControlItem>
        </SegmentedControl>

        <button
          type="button"
          onClick={() => openCaptainSettings(botId, "integrations")}
          data-slot="integrations-connect-button"
          className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-[7px] border border-border-1 bg-card px-2 text-caption font-medium text-muted-foreground-1 outline-none transition-colors hover:border-border-2 hover:text-foreground focus-visible:border-border-3"
        >
          <Plus className="size-3" strokeWidth={1.75} aria-hidden="true" />
          <span>Connect</span>
        </button>
      </div>

      {view === "overview" ? (
        <IntegrationsOverviewPerspective
          botId={botId}
          botName={thread?.title || "Captain"}
          providers={providers}
          conversations={conversations}
          activeThreads={activeThreads}
          providerById={providerById}
          onOpenConversation={openConversation}
          onViewAllConversations={() => setView("conversations")}
          onOpenIssue={onOpenIssue}
          onNavigateThread={onNavigateThread}
        />
      ) : (
        <div className="flex flex-col gap-2">
          <div
            data-slot="integrations-filter-bar"
            className="no-scrollbar flex items-center gap-1.5 overflow-x-auto"
          >
            {INTEGRATION_FILTERS.map((pill) => {
              const active = filter === pill.id;
              return (
                <button
                  key={pill.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setFilter(pill.id)}
                  className={panelFilterChipClass(active)}
                >
                  <span>{pill.label}</span>
                  <span className="min-w-[1ch] font-normal text-muted-foreground-2 tabular-nums">
                    {counts[pill.id]}
                  </span>
                </button>
              );
            })}
          </div>

          {conversations.length === 0 ? (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
              No conversations yet. Message {botName} in {providers[0]?.label || "Lark"} to start one.
            </p>
          ) : visible.length === 0 ? (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-3">Nothing here.</p>
          ) : (
            <div className="flex flex-col gap-0.5">
              {visible.map((c) => (
                <ConversationItem
                  key={c.id}
                  conversation={c}
                  cloudLabel={providerById.get(c.connectorId)?.label || "Feishu"}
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
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Empty state                                                                */
/* -------------------------------------------------------------------------- */

function IntegrationsEmptyState({
  botId,
  botName,
}: {
  botId: string;
  botName: string;
}): React.JSX.Element {
  return (
    <div data-slot="integrations-tab" data-state="empty" className="flex flex-col gap-3 px-3 py-3">
      <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card">
        <div className="flex flex-col items-start gap-2 px-4 py-4">
          <span className="grid size-8 place-items-center rounded-lg bg-secondary text-muted-foreground-1">
            <Plug className="size-4" strokeWidth={1.75} aria-hidden="true" />
          </span>
          <div className="flex flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">
              Connect chat apps to {botName}
            </span>
            <span className="text-caption leading-relaxed text-muted-foreground-2">
              Let teammates DM or @mention {botName} where they already work. Each conversation runs
              in its own thread so the main chat stays quiet.
            </span>
          </div>
        </div>

        {/* Primary available integration: Lark / Feishu */}
        <div className="flex items-center gap-3 px-4 py-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg border-[0.5px] border-border-1 bg-secondary/50">
            <LarkLogo size={16} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">Lark / Feishu</span>
            <span className="truncate text-caption text-muted-foreground-2">
              DMs, group chats, topics &amp; /issue
            </span>
          </div>
          <Button
            type="button"
            size="sm"
            onClick={() => openCaptainSettings(botId, "integrations")}
            className="shrink-0"
          >
            Connect
          </Button>
        </div>

        {/* Room for upcoming integrations */}
        <div className="flex flex-col divide-y-[0.5px] divide-border-1 bg-panel/45">
          <div className="flex items-center gap-3 px-4 py-2.5 text-muted-foreground-2">
            <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-1 bg-card">
              <GitHubLogo size={14} mono className="opacity-70" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-caption font-medium text-foreground/75">GitHub</span>
              <span className="truncate text-micro text-muted-foreground-3">
                Issue &amp; pull request mentions
              </span>
            </div>
            <span className="shrink-0 rounded-md border-[0.5px] border-border-1 px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground-3">
              Soon
            </span>
          </div>
          <div className="flex items-center gap-3 px-4 py-2.5 text-muted-foreground-2">
            <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-1 bg-card">
              <Hash className="size-3.5 text-muted-foreground-2" strokeWidth={1.75} aria-hidden="true" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-caption font-medium text-foreground/75">Slack</span>
              <span className="truncate text-micro text-muted-foreground-3">
                Channels, DMs &amp; thread sync
              </span>
            </div>
            <span className="shrink-0 rounded-md border-[0.5px] border-border-1 px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground-3">
              Soon
            </span>
          </div>
        </div>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Overview perspective                                                       */
/* -------------------------------------------------------------------------- */

function IntegrationsOverviewPerspective({
  botId,
  botName,
  providers,
  conversations,
  activeThreads,
  providerById,
  onOpenConversation,
  onViewAllConversations,
  onOpenIssue,
  onNavigateThread,
}: {
  botId: string;
  botName: string;
  providers: readonly IntegrationProviderSummary[];
  conversations: readonly IntegrationConversation[];
  activeThreads: readonly IntegrationActiveThread[];
  providerById: ReadonlyMap<string, IntegrationProviderSummary>;
  onOpenConversation: (id: string) => void;
  onViewAllConversations: () => void;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const [activeOpen, setActiveOpen] = React.useState(true);
  const [issuesOpen, setIssuesOpen] = React.useState(true);
  const [prsOpen, setPrsOpen] = React.useState(true);
  const [recentOpen, setRecentOpen] = React.useState(true);

  const issuesQuery = useIssues({ captainId: botId, limit: 250 });
  const prsQuery = useBotPRs(botId);

  const allIssueCodes = React.useMemo(() => {
    const codes = new Set<string>();
    for (const c of conversations) {
      for (const code of c.issueCodes ?? []) codes.add(code);
    }
    return codes;
  }, [conversations]);

  const allCrewIds = React.useMemo(() => {
    const ids: string[] = [];
    for (const c of conversations) {
      for (const id of c.crewThreadIds ?? []) ids.push(id);
    }
    return ids;
  }, [conversations]);

  const integrationIssues = React.useMemo(() => {
    if (allIssueCodes.size === 0) return [];
    return (issuesQuery.data ?? []).filter((iss) => allIssueCodes.has(iss.code));
  }, [issuesQuery.data, allIssueCodes]);

  const integrationPRs = React.useMemo(
    () =>
      conversationPullRequests(
        prsQuery.data?.pullRequests ?? [],
        [...allIssueCodes],
        allCrewIds,
      ),
    [prsQuery.data, allIssueCodes, allCrewIds],
  );

  const recentConversations = React.useMemo(
    () => conversations.slice(0, 4),
    [conversations],
  );

  return (
    <div data-slot="integrations-overview" className="flex flex-col gap-3">
      {/* Per-integration status + flat KPI strip */}
      {providers.map((p) => (
        <ProviderStatusCard
          key={p.connectorId}
          provider={p}
          conversations={conversations}
          botId={botId}
        />
      ))}

      {/* Active right now */}
      <section data-section="integrations-active" className="flex flex-col gap-0.5">
        <SectionHeader
          label="Active now"
          count={activeThreads.length}
          open={activeOpen}
          onToggle={() => setActiveOpen((v) => !v)}
        />
        <CollapsibleGroup open={activeOpen}>
          <div className="flex flex-col pt-0.5">
            {activeThreads.length === 0 ? (
              <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
                No tasks running right now.
              </p>
            ) : (
              activeThreads.map((t) => (
                <ActiveIntegrationThreadRow
                  key={t.id}
                  item={t}
                  onNavigateThread={onNavigateThread}
                />
              ))
            )}
          </div>
        </CollapsibleGroup>
      </section>

      {/* Integration-originated issues (when any exist) */}
      {integrationIssues.length > 0 && (
        <section data-section="integrations-issues" className="flex flex-col gap-0.5">
          <SectionHeader
            label="Issues"
            count={integrationIssues.length}
            open={issuesOpen}
            onToggle={() => setIssuesOpen((v) => !v)}
          />
          <CollapsibleGroup open={issuesOpen}>
            <div className="flex flex-col pt-0.5">
              {integrationIssues.slice(0, 6).map((iss) => (
                <button
                  key={iss.id}
                  type="button"
                  onClick={() => onOpenIssue(iss)}
                  className="flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50"
                >
                  <IssueStatusIcon
                    status={
                      iss.needsYou && iss.status !== "done" && iss.status !== "cancelled"
                        ? "needs_you"
                        : iss.status
                    }
                    size={13}
                  />
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                    {iss.code}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">
                    {iss.title}
                  </span>
                  <AgeLabel iso={iss.updatedAt || iss.createdAt} />
                </button>
              ))}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      {/* Integration pull requests (when any exist) */}
      {integrationPRs.length > 0 && (
        <section data-section="integrations-prs" className="flex flex-col gap-1">
          <SectionHeader
            label="Pull requests"
            count={integrationPRs.length}
            open={prsOpen}
            onToggle={() => setPrsOpen((v) => !v)}
          />
          <CollapsibleGroup open={prsOpen}>
            <PRStacksSection
              hideHeader
              collapsible={false}
              pullRequests={integrationPRs}
              defaultLimit={5}
            />
          </CollapsibleGroup>
        </section>
      )}

      {/* Recent conversations */}
      <section data-section="integrations-recent" className="flex flex-col gap-0.5">
        <SectionHeader
          label="Recent activity"
          count={conversations.length}
          open={recentOpen}
          onToggle={() => setRecentOpen((v) => !v)}
          actions={
            conversations.length > 0 ? (
              <button
                type="button"
                onClick={onViewAllConversations}
                className="inline-flex h-6 cursor-pointer items-center gap-0.5 rounded-md px-1.5 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
              >
                <span>All</span>
                <ArrowRight className="size-3" aria-hidden="true" />
              </button>
            ) : undefined
          }
        />
        <CollapsibleGroup open={recentOpen}>
          <div className="flex flex-col pt-0.5">
            {recentConversations.length === 0 ? (
              <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
                No conversations yet. Message {botName} in {providers[0]?.label || "Feishu"} to start one.
              </p>
            ) : (
              recentConversations.map((c) => {
                const cloud = providerById.get(c.connectorId)?.label || "Feishu";
                const name = safeConversationName(c, cloud);
                const preview = conversationPreview(c, botName);
                const stats = conversationWorkStats(c);
                return (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => onOpenConversation(c.id)}
                    className="group/rec flex w-full cursor-pointer items-start gap-2.5 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50"
                  >
                    <ConversationAvatar
                      name={name}
                      avatarUrl={c.avatarUrl}
                      kind={c.kind}
                      size={26}
                      className="mt-0.5"
                    />
                    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <span className="flex min-w-0 items-baseline gap-1.5">
                        <span
                          className={cn(
                            "min-w-0 flex-1 truncate text-label text-foreground/90 group-hover/rec:text-foreground",
                            (c.unread || c.status === "needs_you") && "font-semibold text-foreground",
                          )}
                        >
                          {name}
                        </span>
                        <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                          {formatRelativeTime(conversationActivityAt(c))}
                        </span>
                      </span>
                      <span className="truncate text-caption text-muted-foreground-2">
                        {preview || "No messages yet"}
                      </span>
                      <ConversationStatsLine stats={stats} />
                    </span>
                    <StatusSlot conversation={c} compact />
                  </button>
                );
              })
            )}
          </div>
        </CollapsibleGroup>
      </section>
    </div>
  );
}

function ProviderStatusCard({
  provider,
  conversations,
  botId,
}: {
  provider: IntegrationProviderSummary;
  conversations: readonly IntegrationConversation[];
  botId: string;
}): React.JSX.Element {
  const live = provider.status === "running";
  const failing = provider.status === "error";
  const totals = React.useMemo(
    () => providerOverviewTotals(provider, conversations),
    [provider, conversations],
  );
  const statusText = live
    ? "Connected"
    : failing
      ? "Connection problem"
      : provider.status === "disabled"
        ? "Paused"
        : "Connecting…";

  return (
    <div
      data-slot="integration-provider-card"
      className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card"
    >
      <div className="flex items-center gap-2 px-3 py-2.5">
        <LarkLogo size={16} className="shrink-0" />
        <div className="flex min-w-0 flex-1 items-baseline gap-1.5">
          <span className="truncate text-label font-medium text-foreground">
            {provider.label || "Feishu"}
          </span>
          {provider.botName && (
            <span className="truncate text-caption text-muted-foreground-3">
              · {provider.botName}
            </span>
          )}
        </div>
        <span className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
          <span
            aria-hidden="true"
            className={cn(
              "size-1.5 shrink-0 rounded-full",
              live ? "bg-success" : failing ? "bg-destructive" : "bg-muted-foreground-3",
            )}
          />
          <span className={cn(failing && "text-destructive")}>{statusText}</span>
        </span>
        <PanelIconButton
          aria-label={`Manage ${provider.label || "Lark"} settings`}
          title="Integration settings"
          onClick={() => openCaptainSettings(botId, "integrations")}
        >
          <Settings2 strokeWidth={1.75} />
        </PanelIconButton>
      </div>

      {/* Flat 4-column KPI strip */}
      <div className="grid grid-cols-4 divide-x-[0.5px] divide-border-1">
        <MetricCell
          label="Working"
          value={
            <span className="inline-flex items-center gap-1.5">
              {totals.workingThreads > 0 && (
                <DotGridLoader size={9} label="Working" className="text-foreground/75" />
              )}
              <span>{totals.workingThreads}</span>
            </span>
          }
        />
        <MetricCell label="Completed" value={totals.completedTasks} />
        <MetricCell
          label="Issues"
          title={`${totals.openIssues} open · ${totals.doneIssues} done`}
          value={
            <span>
              <span>{totals.openIssues}</span>
              <span className="font-normal text-muted-foreground-3">/{totals.doneIssues}</span>
            </span>
          }
        />
        <MetricCell
          label="Needs you"
          value={
            <span className={cn(totals.needsYou > 0 && "text-destructive")}>
              {totals.needsYou}
            </span>
          }
        />
      </div>
    </div>
  );
}

function MetricCell({
  label,
  value,
  title,
}: {
  label: string;
  value: React.ReactNode;
  title?: string;
}): React.JSX.Element {
  return (
    <div title={title} className="flex flex-col gap-0.5 px-2.5 py-2">
      <span className="text-[14px] leading-5 font-semibold text-foreground tabular-nums">
        {value}
      </span>
      <span className="truncate text-[10.5px] leading-tight text-muted-foreground-2">{label}</span>
    </div>
  );
}

function ActiveIntegrationThreadRow({
  item,
  onNavigateThread,
}: {
  item: IntegrationActiveThread;
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const running = item.status === "running";
  const needsYou =
    item.status === "awaiting_approval" ||
    item.status === "awaiting_question" ||
    item.status === "awaiting_plan";

  return (
    <div
      data-slot="integration-active-thread"
      className="flex items-start gap-2 rounded-md px-1.5 py-1.5 transition-colors hover:bg-secondary/50"
    >
      <span className="flex h-[18px] w-4 shrink-0 items-center justify-center">
        {running ? (
          <DotGridLoader size={10} label="Working" className="text-foreground/75" />
        ) : needsYou ? (
          <IssueStatusIcon status="needs_you" size={13} />
        ) : (
          <MessageSquare strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" />
        )}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-1.5">
          <ThreadLinkChip
            threadId={item.id}
            codeLabel={item.code}
            titleLabel={item.title}
            showTitle
            showLiveStatus={false}
            iconSize={12}
            onNavigateThread={onNavigateThread}
            className="mx-0 min-w-0 px-0.5 py-0 text-label"
          />
        </div>
        <div className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
          <ConversationAvatar
            name={item.conversationName}
            avatarUrl={item.conversationAvatarUrl}
            kind={item.conversationKind}
            size={14}
          />
          <span className="truncate">{item.conversationName}</span>
          {running && (
            <>
              <span className="text-muted-foreground-3">·</span>
              <TextShimmer tone="tertiary" className="shrink-0 text-micro">
                Working…
              </TextShimmer>
            </>
          )}
          {needsYou && (
            <>
              <span className="text-muted-foreground-3">·</span>
              <span className="shrink-0 font-medium text-foreground">Needs you</span>
            </>
          )}
        </div>
      </div>
      {item.lastActivityAt && (
        <span className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
          {formatRelativeTime(item.lastActivityAt)}
        </span>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Shared conversation avatar & metadata line                                 */
/* -------------------------------------------------------------------------- */

function ConversationAvatar({
  name,
  avatarUrl,
  kind,
  size = 28,
  className,
}: {
  name: string;
  avatarUrl?: string;
  kind: IntegrationConversation["kind"];
  size?: number;
  className?: string;
}): React.JSX.Element {
  const [imgFailed, setImgFailed] = React.useState(false);
  React.useEffect(() => setImgFailed(false), [avatarUrl]);
  const isDm = kind === "dm";
  const radiusClass = isDm ? "rounded-full" : size <= 16 ? "rounded-[4px]" : "rounded-[7px]";

  if (avatarUrl && !imgFailed) {
    return (
      <img
        src={avatarUrl}
        alt={name}
        width={size}
        height={size}
        onError={() => setImgFailed(true)}
        className={cn(
          "shrink-0 border-[0.5px] border-border-1 bg-secondary object-cover",
          radiusClass,
          className,
        )}
        style={{ width: size, height: size }}
      />
    );
  }

  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-grid shrink-0 place-items-center border-[0.5px] border-border-1 bg-secondary font-medium text-foreground/80 select-none",
        radiusClass,
        className,
      )}
      style={{
        width: size,
        height: size,
        fontSize: Math.max(8, Math.round(size * 0.39)),
      }}
    >
      {isDm ? (
        conversationInitials(name)
      ) : kind === "topic" ? (
        <Hash strokeWidth={1.75} style={{ width: Math.round(size * 0.52), height: Math.round(size * 0.52) }} />
      ) : (
        <Users strokeWidth={1.75} style={{ width: Math.round(size * 0.52), height: Math.round(size * 0.52) }} />
      )}
    </span>
  );
}

function ConversationKindBadge({ kind }: { kind: IntegrationConversation["kind"] }) {
  const label = kind === "dm" ? "DM" : kind === "topic" ? "Topic" : "Group";
  return (
    <span className="shrink-0 rounded-[4px] border-[0.5px] border-border-1 px-1 py-px text-[10px] leading-tight font-medium text-muted-foreground-3">
      {label}
    </span>
  );
}

function ConversationStatsLine({
  stats,
}: {
  stats: ReturnType<typeof conversationWorkStats>;
}): React.JSX.Element | null {
  if (
    stats.workingThreads === 0 &&
    stats.completedThreads === 0 &&
    stats.totalIssues === 0
  ) {
    return null;
  }
  return (
    <span
      data-slot="conversation-stats-line"
      className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-muted-foreground-2 tabular-nums"
    >
      {stats.workingThreads > 0 && (
        <span className="inline-flex items-center gap-1 font-medium text-foreground/85">
          <DotGridLoader size={8} label="Working" className="text-foreground/75" />
          <span>{stats.workingThreads} working</span>
        </span>
      )}
      {stats.completedThreads > 0 && (
        <span className="inline-flex items-center gap-1 text-muted-foreground-3">
          <MessageSquare strokeWidth={1.75} className="size-2.5" aria-hidden="true" />
          <span>{stats.completedThreads} done</span>
        </span>
      )}
      {stats.totalIssues > 0 && (
        <span className="inline-flex items-center gap-1 text-muted-foreground-2">
          <CircleDot strokeWidth={1.75} className="size-2.5 text-muted-foreground-3" aria-hidden="true" />
          <span>
            {stats.openIssues > 0 && stats.doneIssues > 0
              ? `${stats.openIssues} open · ${stats.doneIssues} done`
              : stats.openIssues > 0
                ? `${stats.openIssues} open ${stats.openIssues === 1 ? "issue" : "issues"}`
                : `${stats.doneIssues} done ${stats.doneIssues === 1 ? "issue" : "issues"}`}
          </span>
        </span>
      )}
    </span>
  );
}

function StatusSlot({
  conversation,
  compact = false,
}: {
  conversation: IntegrationConversation;
  compact?: boolean;
}) {
  return (
    <span className={cn("flex h-[18px] shrink-0 items-center justify-end gap-1.5", compact ? "w-5" : "w-7")}>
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

/* -------------------------------------------------------------------------- */
/* Conversations perspective rows & expandable detail                         */
/* -------------------------------------------------------------------------- */

function ConversationItem({
  conversation: c,
  cloudLabel,
  botId,
  botName,
  open,
  onToggle,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  cloudLabel: string;
  botId: string;
  botName: string;
  open: boolean;
  onToggle: () => void;
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
}) {
  const update = useUpdateConversation(botId);
  const name = safeConversationName(c, cloudLabel);
  const preview = conversationPreview(c, botName);
  const stats = conversationWorkStats(c);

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
          "group/conv flex w-full cursor-pointer items-start gap-2.5 rounded-md px-1.5 py-2 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50",
          open && "bg-secondary/45",
        )}
      >
        <ConversationAvatar
          name={name}
          avatarUrl={c.avatarUrl}
          kind={c.kind}
          size={28}
          className="mt-0.5"
        />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span
              className={cn(
                "min-w-0 truncate text-label text-foreground/90 group-hover/conv:text-foreground",
                (c.unread || c.status === "needs_you") && "font-semibold text-foreground",
              )}
            >
              {name}
            </span>
            <ConversationKindBadge kind={c.kind} />
            <span className="ml-auto shrink-0 text-micro text-muted-foreground-3 tabular-nums">
              {formatRelativeTime(conversationActivityAt(c))}
            </span>
          </span>
          <span className="truncate text-caption text-muted-foreground-2">
            {preview || "No messages yet"}
          </span>
          <ConversationStatsLine stats={stats} />
        </span>
        <StatusSlot conversation={c} />
      </button>
      {open && (
        <ConversationPanel
          conversation={c}
          displayName={name}
          cloudLabel={cloudLabel}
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
  displayName,
  cloudLabel,
  botId,
  botName,
  onOpenIssue,
  onNavigateThread,
}: {
  conversation: IntegrationConversation;
  displayName: string;
  cloudLabel: string;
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
      className="mb-1.5 ml-[20px] flex flex-col gap-2.5 border-l-[0.5px] border-border-2 py-1.5 pl-3"
    >
      <div className="flex flex-wrap items-center gap-1">
        {threadId && (
          <ThreadLinkChip
            thread={detail?.thread}
            threadId={threadId}
            codeLabel={detail?.thread?.code || c.threadCode || "Open thread"}
            showLiveStatus={false}
            iconSize={12}
            onNavigateThread={onNavigateThread}
            className="mx-0 h-6 rounded-md px-1.5 py-0 text-[11px]"
          />
        )}
        <button
          type="button"
          className={ACTION}
          disabled={update.isPending}
          onClick={() => update.mutate({ conversationId: c.id, patch: { muted: !c.muted } })}
        >
          {c.muted ? (
            <Volume2 className="size-3" strokeWidth={1.75} aria-hidden="true" />
          ) : (
            <VolumeX className="size-3" strokeWidth={1.75} aria-hidden="true" />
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
          {c.paused ? (
            <Play className="size-3" strokeWidth={1.75} aria-hidden="true" />
          ) : (
            <Pause className="size-3" strokeWidth={1.75} aria-hidden="true" />
          )}
          {c.paused ? "Resume" : "Pause"}
        </button>
        {c.legacyThreadId && onNavigateThread && (
          <button
            type="button"
            className={ACTION}
            onClick={() => onNavigateThread(c.legacyThreadId!)}
          >
            <History className="size-3" strokeWidth={1.75} aria-hidden="true" />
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
                    status={
                      iss.needsYou && iss.status !== "done" && iss.status !== "cancelled"
                        ? "needs_you"
                        : iss.status
                    }
                    size={13}
                  />
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                    {iss.code}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">
                    {iss.title}
                  </span>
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

      <ReplyBox conversation={c} displayName={displayName} cloudLabel={cloudLabel} />
    </div>
  );
}

function PanelGroup({
  label,
  count,
  children,
}: {
  label: string;
  count: number;
  children: React.ReactNode;
}) {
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
  const needs =
    st === "awaiting_approval" || st === "awaiting_question" || st === "awaiting_plan";
  const preview = detail.threadPreview?.replace(/\s+/g, " ").trim();
  if (!running && !needs && !preview) return null;
  return (
    <div className="flex items-start gap-1.5 px-1.5 text-caption">
      <span className="flex h-[16px] w-3.5 shrink-0 items-center justify-center">
        {running ? (
          <DotGridLoader size={9} label="Working" className="text-foreground/70" />
        ) : needs ? (
          <IssueStatusIcon status="needs_you" size={12} />
        ) : (
          <MessageSquare
            strokeWidth={1.75}
            className="size-3 text-muted-foreground-3"
            aria-hidden="true"
          />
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
}: {
  messages: readonly ConversationMessage[];
  botName: string;
}) {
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
          <li
            key={m.id}
            data-direction={m.direction}
            className={cn("flex flex-col gap-0.5", out ? "items-end" : "items-start")}
          >
            <span className="flex items-center gap-1.5 px-1 text-micro text-muted-foreground-3">
              <span className="font-medium text-muted-foreground-2">
                {messageAuthor(m, botName)}
              </span>
              <span className="tabular-nums">{formatRelativeTime(m.createdAt)}</span>
            </span>
            <span
              className={cn(
                "max-w-[92%] whitespace-pre-wrap break-words rounded-lg px-2.5 py-1.5 text-caption leading-[1.45]",
                out
                  ? "bg-secondary/70 text-foreground/85"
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

function CrewLine({
  thread: t,
  onNavigateThread,
}: {
  thread: Thread;
  onNavigateThread?: (id: string) => void;
}) {
  const running = t.status === "running";
  const needs =
    t.status === "awaiting_approval" ||
    t.status === "awaiting_question" ||
    t.status === "awaiting_plan";
  return (
    <div className="flex w-full items-center gap-2 rounded-md px-1.5 py-1 transition-colors hover:bg-secondary/50">
      <ThreadLinkChip
        thread={t}
        showTitle
        showLiveStatus={false}
        iconSize={13}
        onNavigateThread={onNavigateThread}
        className="mx-0 min-w-0 flex-1 px-0.5 py-0 text-caption"
      />
      <span className="flex w-4 shrink-0 justify-end">
        {running ? (
          <DotGridLoader size={9} label="Working" className="text-foreground/70" />
        ) : needs ? (
          <IssueStatusIcon status="needs_you" size={12} />
        ) : null}
      </span>
    </div>
  );
}

function ReplyBox({
  conversation: c,
  displayName,
  cloudLabel,
}: {
  conversation: IntegrationConversation;
  displayName: string;
  cloudLabel: string;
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
          toast.error(err.message || `Couldn't send to ${cloudLabel}`);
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
        placeholder={`Reply in ${cloudLabel}…`}
        aria-label={`Reply to ${displayName} in ${cloudLabel}`}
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

/* -------------------------------------------------------------------------- */
/* Skeletons (no layout shift on load)                                        */
/* -------------------------------------------------------------------------- */

function ConversationRowSkeleton() {
  return (
    <div className="flex items-start gap-2.5 px-1.5 py-2" aria-hidden="true">
      <Skeleton className="mt-0.5 size-7 rounded-full" />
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
    <div
      data-slot="integrations-tab"
      data-loading="true"
      className="flex flex-col gap-3 px-3 py-3"
      aria-hidden="true"
    >
      <div className="flex items-center justify-between gap-2">
        <Skeleton className="h-7 w-40 rounded-md" />
        <Skeleton className="h-7 w-20 rounded-[7px]" />
      </div>
      <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card">
        <div className="flex h-10 items-center gap-2 px-3">
          <Skeleton className="size-4 rounded-[3px]" />
          <Skeleton className="h-3 w-24 rounded-[3px]" />
          <Skeleton className="ml-auto h-3 w-16 rounded-[3px]" />
        </div>
        <div className="grid grid-cols-4 divide-x-[0.5px] divide-border-1">
          {Array.from({ length: 4 }, (_, i) => (
            <div key={i} className="flex flex-col gap-1.5 px-2.5 py-2">
              <Skeleton className="h-4 w-7 rounded-[3px]" />
              <Skeleton className="h-2.5 w-12 rounded-[3px]" />
            </div>
          ))}
        </div>
      </div>
      <div className="flex flex-col">
        {Array.from({ length: 3 }, (_, i) => (
          <ConversationRowSkeleton key={i} />
        ))}
      </div>
    </div>
  );
}
