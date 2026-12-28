import * as React from "react";
import { ChevronRight, Github, Pencil, Plus, Trash2, Zap } from "lucide-react";
import {
  useConnectorAgents,
  useConnectors,
  useDeleteConnector,
  useHasGitHub,
  useMyLinkedAccounts,
  useTestConnector,
  useUnlinkMyLinkedAccount,
  useUpdateConnector,
  type CaptainCard,
  type Connector,
  type ConnectorLinkedAccount,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  EmptyState,
  LarkLogo,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { formatRelativeTimeAgo } from "../../common/format";
import { openCaptainSettings } from "../../captains/captain-settings-store";
import { AddConnectorDialog } from "../../connectors-hub/add-connector-dialog";
import { useNavigation } from "../../navigation";
import { StatusDot } from "../settings-page-header";
import { ConnectorDialog, type ConnectorDialogState } from "./connector-dialog";
import { connectorStatusView, connectorSummary } from "./connector-form";
import {
  larkConnectionPhase,
  larkConnectionView,
  larkIntegrationStatus,
  larkRegionLabel,
  type IntegrationTone,
} from "./lark-integration-model";

/**
 * Settings › Integrations › Lark / Feishu: a calm header, the connected bots (one row each:
 * captain avatar + name, bot name and status; the row opens that captain's Lark pane, where
 * the bot is managed), one "Connect a bot" button, and the GitHub triggers below.
 */
export function LarkIntegrationPage(): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const all = connectorsQuery.data ?? [];
  const larkConnectors = all.filter((c) => c.kind === "lark");
  const githubConnectors = all.filter((c) => c.kind === "github");
  const loading = connectorsQuery.isLoading;
  const hasGitHub = useHasGitHub() !== false;
  const [connectOpen, setConnectOpen] = React.useState(false);
  const [dialog, setDialog] = React.useState<ConnectorDialogState>(null);
  const status = larkIntegrationStatus(all);
  const agentsQuery = useConnectorAgents();
  const agentById = React.useMemo(
    () => new Map((agentsQuery.data ?? []).map((c) => [c.id, c] as const)),
    [agentsQuery.data],
  );

  return (
    <div className="flex flex-col gap-6">
      {/* The pane's top bar carries "Settings › Integrations › Lark / Feishu" (TON-171). */}
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <span className="grid size-10 shrink-0 place-items-center rounded-[10px] border-[0.5px] border-border-2 bg-section">
            <LarkLogo size={20} />
          </span>
          <div className="flex min-w-0 flex-col gap-0.5">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-title-sm font-medium tracking-[-0.01em] text-foreground">Lark / Feishu</h2>
              {loading ? <Skeleton className="h-5 w-24 rounded-full" /> : <StatusPill tone={status.tone} label={status.label} />}
            </div>
            <p className="text-caption text-muted-foreground-2">Chat with an agent from Feishu or Lark.</p>
          </div>
        </div>
        <Button variant="outline" size="sm" onClick={() => setConnectOpen(true)}>
          <Plus />
          <span>Connect a bot</span>
        </Button>
      </header>

      <SettingsSection title="Bots" count={loading ? undefined : larkConnectors.length}>
        <SettingsCard>
          {loading ? (
            <BotRowsSkeleton />
          ) : larkConnectors.length === 0 ? (
            <EmptyState
              size="sm"
              illustration="chat"
              title="No bots yet"
              description="Connect one and message its agent from Feishu."
              className="py-8"
            />
          ) : (
            larkConnectors.map((c) => (
              <LarkBotRow key={c.id} connector={c} captain={agentById.get(c.botId)} captainLoading={agentsQuery.isLoading} />
            ))
          )}
        </SettingsCard>
      </SettingsSection>

      <YourLinkedAccounts />

      {hasGitHub && (
        <SettingsSection
          title="GitHub issue & PR triggers"
          description="Issues, PRs and comments with the trigger word reach the agent of a connector."
          action={
            <Button size="xs" variant="outline" onClick={() => setDialog({ mode: "create", kind: "github" })}>
              <Github className="size-3.5" />
              Add trigger
            </Button>
          }
        >
          <SettingsCard>
            {loading ? (
              <BotRowsSkeleton trailing="controls" />
            ) : githubConnectors.length === 0 ? (
              <div className="px-4 py-5 text-center text-caption text-muted-foreground-2">No GitHub triggers.</div>
            ) : (
              githubConnectors.map((c) => (
                <GitHubTriggerRow key={c.id} connector={c} onEdit={() => setDialog({ mode: "edit", connector: c })} />
              ))
            )}
          </SettingsCard>
        </SettingsSection>
      )}

      <AddConnectorDialog open={connectOpen} onOpenChange={setConnectOpen} />
      {dialog && (
        <ConnectorDialog
          key={dialog.mode === "edit" ? dialog.connector.id : `new-${dialog.kind}`}
          state={dialog}
          onClose={() => setDialog(null)}
        />
      )}
    </div>
  );
}

function StatusPill({ tone, label }: { tone: IntegrationTone; label: string }): React.JSX.Element {
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center gap-1.5 rounded-full border-[0.5px] px-2 text-micro font-medium",
        tone === "error" ? "border-destructive/40 text-destructive" : "border-border-2 text-muted-foreground-1",
      )}
    >
      <StatusDot tone={tone} />
      {label}
    </span>
  );
}

function BotRowsSkeleton({ count = 1, trailing = "chevron" }: { count?: number; trailing?: "chevron" | "controls" }): React.JSX.Element {
  return (
    <>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} aria-hidden="true" className="flex items-center justify-between gap-4 px-4 py-3">
          <div className="flex min-w-0 items-center gap-3">
            <Skeleton className="size-8 rounded-lg" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-32" />
              <Skeleton className="h-3 w-52" />
            </div>
          </div>
          {trailing === "chevron" ? (
            <Skeleton className="size-4" />
          ) : (
            <div className="flex items-center gap-1.5">
              <Skeleton className="h-6 w-14" />
              <Skeleton className="size-6" />
              <Skeleton className="size-6" />
              <Skeleton className="h-[18px] w-8 rounded-full" />
            </div>
          )}
        </div>
      ))}
    </>
  );
}

function useConnectorActions(c: Connector) {
  const update = useUpdateConnector();
  const remove = useDeleteConnector();
  const test = useTestConnector();
  return {
    test,
    runTest: () =>
      test.mutate(c.id, {
        onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
        onError: (err) => toast.error(err.message),
      }),
    remove: () =>
      remove.mutate(c.id, {
        onSuccess: () => toast.success(`Removed "${c.name}"`),
        onError: (err) => toast.error(err.message),
      }),
    toggle: (checked: boolean) =>
      update.mutate({ id: c.id, patch: { enabled: checked } }, { onError: (err) => toast.error(err.message) }),
  };
}

function RowControls({
  c,
  onEdit,
  extra,
}: {
  c: Connector;
  onEdit: () => void;
  extra?: React.ReactNode;
}): React.JSX.Element {
  const a = useConnectorActions(c);
  return (
    <div className="flex items-center gap-1.5">
      {extra}
      <Button type="button" variant="outline" size="xs" disabled={a.test.isPending} onClick={a.runTest}>
        <Zap className="size-3" />
        {/* Fixed width so "Test" → "Testing…" never shifts the row. */}
        <span className="inline-block min-w-[6ch] text-left">{a.test.isPending ? "Testing…" : "Test"}</span>
      </Button>
      <Button type="button" variant="ghost" size="icon-xs" aria-label={`Edit ${c.name}`} onClick={onEdit}>
        <Pencil className="size-3.5" />
      </Button>
      <Button type="button" variant="ghost" size="icon-xs" aria-label={`Remove ${c.name}`} onClick={a.remove}>
        <Trash2 className="size-3.5 text-destructive" />
      </Button>
      <Switch
        checked={c.enabled}
        aria-label={c.enabled ? "Disable" : "Enable"}
        onCheckedChange={(checked) => a.toggle(Boolean(checked))}
      />
    </div>
  );
}

/** One connected bot, led by its captain; the whole row opens that captain's Lark pane. */
function LarkBotRow({
  connector: c,
  captain,
  captainLoading,
}: {
  connector: Connector;
  captain?: CaptainCard;
  captainLoading: boolean;
}): React.JSX.Element {
  const nav = useNavigation();
  const phase = larkConnectionPhase(c);
  const status = larkConnectionView(phase);
  const isWorkstreamsScope = c.scope === "workstreams";
  const captainName = isWorkstreamsScope
    ? "Workstreams"
    : captain?.title || c.botName || c.botId.slice(0, 8);
  const botName = c.lark?.botName || c.name;
  return (
    <Button
      type="button"
      variant="ghost"
      data-slot="lark-bot-row"
      onClick={() =>
        isWorkstreamsScope ? nav.push("/workstreams") : nav.push("/captains/connectors")
      }
      aria-label={`${captainName}: ${botName}, ${status.label}. Open Lark settings`}
      className="group flex h-auto w-full items-center justify-start gap-3 rounded-none border-0 px-4 py-3 text-left font-normal hover:bg-secondary/40 focus-visible:bg-secondary/40 focus-visible:ring-inset"
    >
      {isWorkstreamsScope ? (
        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
          <LarkLogo size={16} aria-hidden="true" />
        </span>
      ) : captainLoading && !captain ? (
        <Skeleton className="size-8 rounded-lg" />
      ) : (
        <CaptainAvatar avatar={captain?.captainAvatar} name={captainName} seed={c.botId} size={32} />
      )}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span data-slot="lark-bot-row-captain" className="truncate text-label font-medium text-foreground">
          {!isWorkstreamsScope && captainLoading && !captain ? (
            <Skeleton className="inline-block h-3.5 w-24 align-middle" />
          ) : (
            captainName
          )}
        </span>
        <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
          <LarkLogo size={12} className="shrink-0" />
          <span className="truncate">{botName}</span>
          <span className="text-muted-foreground-3">·</span>
          {phase === "waiting" || phase === "connecting" ? (
            <DotGridLoader size={9} className="shrink-0" />
          ) : (
            <StatusDot tone={status.tone} />
          )}
          {phase === "waiting" || phase === "connecting" ? (
            <TextShimmer tone="tertiary" className="truncate">
              {status.label}
            </TextShimmer>
          ) : (
            <span className={cn("shrink-0", phase === "error" && "text-destructive")}>{status.label}</span>
          )}
          <span className="hidden shrink-0 text-muted-foreground-3 sm:inline">· {larkRegionLabel(c.lark?.domain)}</span>
        </span>
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground-3 transition-transform group-hover:translate-x-0.5 group-hover:text-muted-foreground-1" />
    </Button>
  );
}

function GitHubTriggerRow({ connector: c, onEdit }: { connector: Connector; onEdit: () => void }): React.JSX.Element {
  const status = connectorStatusView(c);
  const detail = c.lastError || c.notice;
  return (
    <SettingsRow
      icon={<Github className="size-4" />}
      title={
        <span className="inline-flex min-w-0 flex-wrap items-center gap-2">
          <span className="truncate">{c.name}</span>
          <span className="inline-flex items-center gap-1.5 text-caption font-normal text-muted-foreground-2">
            <StatusDot tone={status.tone} />
            {status.label}
          </span>
        </span>
      }
      description={
        <span className="flex flex-col gap-0.5">
          <span>
            {connectorSummary(c)} · bot <span className="text-foreground">{c.botName || c.botId.slice(0, 8)}</span>
          </span>
          {detail && <span className={c.lastError ? "text-destructive" : "text-muted-foreground-2"}>{detail}</span>}
        </span>
      }
      control={<RowControls c={c} onEdit={onEdit} />}
    />
  );
}

/**
 * The Feishu/Lark accounts that talk to captains as you (TON-131). Each can be unlinked here;
 * the person can also send /unlink to the bot.
 */
function YourLinkedAccounts(): React.JSX.Element {
  const q = useMyLinkedAccounts();
  const list = q.data ?? [];
  return (
    <SettingsSection
      title="Your linked accounts"
      count={q.isLoading || list.length === 0 ? undefined : list.length}
      description="Chat accounts that talk to captains as you."
    >
      <SettingsCard>
        {q.isLoading ? (
          <LinkedAccountRowSkeleton />
        ) : q.error ? (
          <div className="px-4 py-3 text-caption text-muted-foreground-2">
            Couldn’t load linked accounts.{" "}
            <button type="button" className="cursor-pointer text-foreground hover:underline" onClick={() => void q.refetch()}>
              Retry
            </button>
          </div>
        ) : list.length === 0 ? (
          <div className="px-4 py-3 text-caption text-muted-foreground-2">None. Message a captain’s bot in Feishu to link yours.</div>
        ) : (
          list.map((a) => <LinkedAccountRow key={a.id} account={a} />)
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function LinkedAccountRow({ account: a }: { account: ConnectorLinkedAccount }): React.JSX.Element {
  const unlink = useUnlinkMyLinkedAccount();
  const who = a.externalName?.trim() || `${a.cloud} account`;
  return (
    <SettingsRow
      data-slot="linked-account-row"
      icon={<LarkLogo size={16} />}
      title={<span className="truncate">{who}</span>}
      description={
        <span className="tabular-nums">
          {a.connectorName || "Bot"}
          {a.botName ? ` · ${a.botName}` : ""} · linked {formatRelativeTimeAgo(a.createdAt)}
        </span>
      }
      control={
        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={unlink.isPending}
          onClick={() =>
            unlink.mutate(a.id, {
              onSuccess: () => toast.success(`Unlinked ${who}`),
              onError: (err) => toast.error(err.message),
            })
          }
        >
          {/* Fixed width so "Unlink" → "Unlinking…" never shifts the row. */}
          <span className="inline-block min-w-[8ch] text-center">{unlink.isPending ? "Unlinking…" : "Unlink"}</span>
        </Button>
      }
    />
  );
}

function LinkedAccountRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden="true" className="flex items-center justify-between gap-4 px-4 py-3">
      <div className="flex min-w-0 items-start gap-2.5">
        <Skeleton className="mt-0.5 size-4 rounded-[3px]" />
        <div className="flex flex-col gap-1.5">
          <Skeleton className="h-3.5 w-28" />
          <Skeleton className="h-3 w-48" />
        </div>
      </div>
      <Skeleton className="h-6 w-[72px]" />
    </div>
  );
}
