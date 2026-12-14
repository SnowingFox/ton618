import * as React from "react";
import {
  ChevronRight,
  ExternalLink,
  Github,
  MessageCircle,
  Pencil,
  Plus,
  Trash2,
  Zap,
} from "lucide-react";
import {
  useCaptains,
  useConnectors,
  useDeleteConnector,
  useTestConnector,
  useUpdateConnector,
  type CaptainCard,
  type Connector,
} from "@ton618/core";
import {
  Badge,
  Button,
  LarkLogo,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { openCaptainSettings } from "../../captains/captain-settings-store";
import { AppLink } from "../../navigation";
import { StatusDot } from "../settings-page-header";
import { ConnectorDialog, type ConnectorDialogState } from "./connector-dialog";
import { connectorStatusView, connectorSummary } from "./connector-form";
import { LarkConnectDialog } from "./lark-connect-dialog";
import {
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkIntegrationStatus,
  larkRegionLabel,
  type IntegrationTone,
} from "./lark-integration-model";

/**
 * Settings › Integrations › Lark / Feishu. Lists the connected Feishu/Lark bots (each routes chats
 * into a ton618 bot over a long connection), creates new ones by QR, and keeps the GitHub issue &
 * PR triggers as a secondary section.
 */
export function LarkIntegrationPage(): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const all = connectorsQuery.data ?? [];
  const larkConnectors = all.filter((c) => c.kind === "lark");
  const githubConnectors = all.filter((c) => c.kind === "github");
  const loading = connectorsQuery.isLoading;
  const [connectOpen, setConnectOpen] = React.useState(false);
  const [dialog, setDialog] = React.useState<ConnectorDialogState>(null);
  const status = larkIntegrationStatus(all);
  const captainsQuery = useCaptains();
  const captainById = React.useMemo(
    () => new Map((captainsQuery.data ?? []).map((c) => [c.id, c] as const)),
    [captainsQuery.data],
  );

  return (
    <div className="flex flex-col gap-6">
      <nav aria-label="Breadcrumb" className="-mb-2 flex items-center gap-1.5 text-caption">
        <AppLink to="/settings/integrations" className="text-muted-foreground-2 transition-colors hover:text-foreground">
          Integrations
        </AppLink>
        <ChevronRight className="size-3 shrink-0 text-muted-foreground-3" />
        <span className="font-medium text-foreground">Lark / Feishu</span>
      </nav>

      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span className="grid size-10 shrink-0 place-items-center rounded-lg border-[0.5px] border-card-hairline bg-card text-foreground shadow-card">
            <LarkLogo size={20} />
          </span>
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">Lark / Feishu</h1>
              {loading ? <Skeleton className="h-5 w-24 rounded-full" /> : <StatusPill tone={status.tone} label={status.label} />}
            </div>
            <p className="text-caption text-muted-foreground-2">
              Chat with your bots from Feishu or Lark. Direct messages and group @-mentions reach the bot; it replies in the chat.
            </p>
          </div>
        </div>
        <Button size="sm" onClick={() => setConnectOpen(true)}>
          <Plus className="size-3.5" />
          <span>Connect bot</span>
        </Button>
      </header>

      <SettingsSection title="Connected bots">
        <SettingsCard>
          {loading ? (
            <BotRowsSkeleton />
          ) : larkConnectors.length === 0 ? (
            <div className="flex flex-col items-center gap-3 px-4 py-8 text-center">
              <p className="max-w-sm text-caption text-muted-foreground-2">
                No Feishu or Lark bot yet. Pick a captain, then scan a QR code in Feishu to create its bot. It takes about a minute.
              </p>
              <Button size="sm" variant="outline" onClick={() => setConnectOpen(true)}>
                <Plus className="size-3.5" />
                Connect bot
              </Button>
            </div>
          ) : (
            larkConnectors.map((c) => (
              <LarkBotRow
                key={c.id}
                connector={c}
                captain={captainById.get(c.botId)}
                captainLoading={captainsQuery.isLoading}
                onEdit={() => setDialog({ mode: "edit", connector: c })}
              />
            ))
          )}
        </SettingsCard>
      </SettingsSection>

      <SettingsSection title="How it works">
        <SettingsCard>
          <SettingsRow
            icon={<MessageCircle className="size-4" />}
            title="Long connection, no public URL"
            description={
              <>
                ton618 holds a long connection to Feishu/Lark, so it works behind NAT. Each person links their ton618
                account on their first message, and only members of this workspace are heard. The bot sees each message as{" "}
                <code className="font-mono text-micro">[via lark · conversation &lt;id&gt; · from …]</code> and answers with{" "}
                <code className="font-mono text-micro">ton connectors reply</code>. Each bot binds to one captain; manage it in that captain&apos;s settings › Lark.
              </>
            }
          />
        </SettingsCard>
      </SettingsSection>

      <SettingsSection
        title="GitHub issue & PR triggers"
        description="Poll repositories through this machine's gh login; issues, PRs and comments with the trigger word reach a bot."
        action={
          <Button size="xs" variant="outline" onClick={() => setDialog({ mode: "create", kind: "github" })}>
            <Github className="size-3.5" />
            Add trigger
          </Button>
        }
      >
        <SettingsCard>
          {loading ? (
            <BotRowsSkeleton count={1} />
          ) : githubConnectors.length === 0 ? (
            <div className="px-4 py-5 text-center text-caption text-muted-foreground-2">No GitHub triggers.</div>
          ) : (
            githubConnectors.map((c) => (
              <GitHubTriggerRow key={c.id} connector={c} onEdit={() => setDialog({ mode: "edit", connector: c })} />
            ))
          )}
        </SettingsCard>
      </SettingsSection>

      {connectOpen && <LarkConnectDialog onClose={() => setConnectOpen(false)} />}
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

function BotRowsSkeleton({ count = 2 }: { count?: number }): React.JSX.Element {
  return (
    <>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="flex items-center justify-between gap-4 px-4 py-3">
          <div className="flex min-w-0 items-start gap-2.5">
            <Skeleton className="mt-0.5 size-4" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-40" />
              <Skeleton className="h-3 w-64" />
            </div>
          </div>
          <div className="flex items-center gap-1.5">
            <Skeleton className="h-6 w-14" />
            <Skeleton className="size-6" />
            <Skeleton className="size-6" />
            <Skeleton className="h-[18px] w-8 rounded-full" />
          </div>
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

function LarkBotRow({
  connector: c,
  captain,
  captainLoading,
  onEdit,
}: {
  connector: Connector;
  captain?: CaptainCard;
  captainLoading: boolean;
  onEdit: () => void;
}): React.JSX.Element {
  const status = larkConnectionView(larkConnectionPhase(c));
  const detail = c.lastError || c.notice;
  const region = c.lark?.domain ?? "feishu";
  const appId = c.lark?.appId ?? "";
  const users = c.lark?.allowedUsers.length ?? 0;
  const captainName = captain?.title || c.botName || c.botId.slice(0, 8);
  return (
    <SettingsRow
      data-slot="lark-bot-row"
      icon={<LarkLogo className="size-4" />}
      title={
        <span className="inline-flex min-w-0 flex-wrap items-center gap-2">
          <span className="truncate">{c.lark?.botName || c.name}</span>
          <Badge variant="outline" className="text-[10px]">
            {larkRegionLabel(region)}
          </Badge>
          <span className="inline-flex items-center gap-1.5 text-caption font-normal text-muted-foreground-2">
            <StatusDot tone={status.tone} />
            {status.label}
          </span>
        </span>
      }
      description={
        <span className="flex flex-col gap-1">
          <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5">
            <span>Answers as</span>
            {captainLoading && !captain ? (
              <Skeleton className="inline-block h-4 w-24 align-middle" />
            ) : (
              <button
                type="button"
                data-slot="lark-bot-row-captain"
                onClick={() => openCaptainSettings(c.botId, "lark")}
                className="inline-flex min-w-0 cursor-pointer items-center gap-1.5 rounded-md text-foreground underline-offset-4 hover:underline"
                title={`Open ${captainName}'s Lark settings`}
              >
                <CaptainAvatar avatar={captain?.captainAvatar} name={captainName} seed={c.botId} size={16} />
                <span className="truncate font-medium">{captainName}</span>
              </button>
            )}
            <span className="text-muted-foreground-3">·</span>
            <span className="font-mono">{appId || "no app id"}</span>
            {users > 0 && <span>· {users} allowed without linking</span>}
          </span>
          {detail && <span className={c.lastError ? "text-destructive" : "text-muted-foreground-2"}>{detail}</span>}
        </span>
      }
      control={
        <RowControls
          c={c}
          onEdit={onEdit}
          extra={
            appId ? (
              <a
                href={larkConsoleUrl(region, appId)}
                target="_blank"
                rel="noreferrer"
                aria-label={`Manage ${c.name} in ${larkRegionLabel(region)}`}
                className={buttonVariants({ variant: "ghost", size: "icon-xs" })}
              >
                <ExternalLink className="size-3.5" />
              </a>
            ) : undefined
          }
        />
      }
    />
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
