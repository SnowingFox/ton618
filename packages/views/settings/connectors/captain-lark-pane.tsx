import * as React from "react";
import {
  AtSign,
  CircleDot,
  ExternalLink,
  HelpCircle,
  MessageSquare,
  MoreHorizontal,
  Pause,
  Pencil,
  Play,
  Unplug,
  Users,
  Zap,
} from "lucide-react";
import {
  useConnectorIdentities,
  useConnectors,
  useDeleteConnector,
  useTestConnector,
  useUnlinkConnectorIdentity,
  useUpdateConnector,
  type Connector,
  type LarkDomain,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  EmptyState,
  LarkLogo,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { StatusDot } from "../settings-page-header";
import { ConnectorDialog } from "./connector-dialog";
import { ChatLink, LarkConnectDialog, RegionSegmented } from "./lark-connect-dialog";
import {
  botLarkConnectors,
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkRegionLabel,
} from "./lark-integration-model";
import { CopyButton, LarkQrScan, SuccessCheck, useLarkQrSetup } from "./lark-qr-setup";

/**
 * Captain settings › Lark: the one place to manage a captain's Feishu/Lark bot.
 * Not connected: an empty state with "Connect Feishu" (region switch above it); the QR runs
 * inline, then a short success moment. Connected: one card per bot with an identity row, an
 * overflow menu (Test, Pause, Linked accounts, Manage, Disconnect with a confirm) and "Message
 * it from Feishu" with copy.
 */
export function CaptainLarkPane({ captainId, captainName }: { captainId: string; captainName: string }): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const mine = botLarkConnectors(connectorsQuery.data ?? [], captainId);
  const setup = useLarkQrSetup();
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [manualOpen, setManualOpen] = React.useState(false);
  // A just-finished scan shows its connector at once, before the list refetch lands.
  const [fresh, setFresh] = React.useState<Connector>();
  const success = setup.phase === "success" ? setup.session : undefined;
  React.useEffect(() => {
    if (success?.connector) setFresh(success.connector);
  }, [success?.connector]);
  const list = fresh && !mine.some((c) => c.id === fresh.id) ? [...mine, fresh] : mine;
  const scanning = setup.phase !== "idle" && setup.phase !== "success";
  const start = () => setup.start({ region, botId: captainId });

  let body: React.ReactNode;
  if (connectorsQuery.isLoading) {
    body = <BotCardSkeleton />;
  } else if (success) {
    const cloudRegion = success.region ?? region;
    body = (
      <PaneCard className="items-center gap-4 px-6 py-8">
        <ConnectedMomentInline botName={success.botName || success.connector?.name || "Your bot"} captainName={captainName} />
        <div className="flex items-center gap-2">
          <Button type="button" variant="ghost" size="sm" onClick={setup.stop}>
            Done
          </Button>
          <ChatLink region={cloudRegion} appId={success.appId ?? success.connector?.lark?.appId ?? ""} />
        </div>
      </PaneCard>
    );
  } else if (scanning) {
    body = (
      <PaneCard className="items-center gap-2 px-6 pt-7 pb-4">
        <LarkQrScan region={region} setup={setup} onRetry={start} />
        <Button type="button" variant="ghost" size="xs" className="mt-1 text-muted-foreground-2" onClick={setup.stop}>
          Cancel
        </Button>
      </PaneCard>
    );
  } else if (list.length === 0) {
    body = (
      <PaneCard>
        <EmptyState
          data-slot="lark-pane-empty"
          illustration="chat"
          title="Not connected"
          description={`Message ${captainName} from Feishu or Lark.`}
          className="py-12"
          action={
            <div className="flex flex-col items-center gap-3">
              <RegionSegmented value={region} onChange={setRegion} />
              <Button type="button" size="sm" onClick={start}>
                <LarkLogo size={14} />
                Connect {larkRegionLabel(region)}
              </Button>
              <button
                type="button"
                className="rounded-md px-1 text-caption text-muted-foreground-2 underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring/25"
                onClick={() => setManualOpen(true)}
              >
                Use an existing app
              </button>
            </div>
          }
        />
      </PaneCard>
    );
  } else {
    body = (
      <div className="flex flex-col gap-3">
        {list.map((c) => (
          <LarkBotCard key={c.id} connector={c} />
        ))}
      </div>
    );
  }

  return (
    <div data-slot="captain-lark-pane" className="flex flex-col gap-4">
      {body}
      {manualOpen && <LarkConnectDialog botId={captainId} startManual onClose={() => setManualOpen(false)} />}
    </div>
  );
}

/** The success moment inside the pane (the settings modal already owns the dialog title). */
function ConnectedMomentInline({ botName, captainName }: { botName: string; captainName: string }): React.JSX.Element {
  return (
    <div role="status" data-slot="lark-connected" className="flex flex-col items-center gap-3 text-center">
      <SuccessCheck size={52} />
      <div className="flex flex-col gap-1">
        <p className="text-title-sm leading-snug font-medium text-foreground">
          {botName} is connected to {captainName}
        </p>
        <p className="text-caption text-muted-foreground-2">DM it, or @mention it in a group.</p>
      </div>
    </div>
  );
}

function PaneCard({ children, className }: { children: React.ReactNode; className?: string }): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex flex-col rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card",
        className,
      )}
    >
      {children}
    </section>
  );
}

function BotCardSkeleton(): React.JSX.Element {
  return (
    <PaneCard className="divide-y-[0.5px] divide-border-1">
      <div aria-hidden="true" className="flex items-center gap-3 px-4 py-3">
        <Skeleton className="size-9 rounded-lg" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-3.5 w-40 rounded-[3px]" />
          <Skeleton className="h-3 w-28 rounded-[3px]" />
        </div>
        <Skeleton className="size-7 rounded-md" />
      </div>
      <div aria-hidden="true" className="flex items-center justify-between gap-3 px-4 py-3">
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-3.5 w-36 rounded-[3px]" />
          <Skeleton className="h-3 w-56 rounded-[3px]" />
        </div>
        <Skeleton className="h-[var(--button-height-xs)] w-16" />
      </div>
    </PaneCard>
  );
}

/** One connected bot: identity row + overflow menu, then how to message it. */
export function LarkBotCard({ connector: c }: { connector: Connector }): React.JSX.Element {
  const region = c.lark?.domain ?? "feishu";
  const cloud = larkRegionLabel(region);
  const appId = c.lark?.appId ?? "";
  const botName = c.lark?.botName || c.name;
  const phase = larkConnectionPhase(c);
  const view = larkConnectionView(phase);
  const update = useUpdateConnector();
  const remove = useDeleteConnector();
  const test = useTestConnector();
  const [confirmRemove, setConfirmRemove] = React.useState(false);
  const [showLinked, setShowLinked] = React.useState(false);
  const [editing, setEditing] = React.useState(false);
  const detail = c.lastError || c.notice;

  const runTest = () =>
    test.mutate(c.id, {
      onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
      onError: (err) => toast.error(err.message),
    });
  const togglePause = () =>
    update.mutate(
      { id: c.id, patch: { enabled: !c.enabled } },
      {
        onSuccess: () => toast.success(c.enabled ? `Paused ${botName}` : `Resumed ${botName}`),
        onError: (err) => toast.error(err.message),
      },
    );

  return (
    <PaneCard className="divide-y-[0.5px] divide-border-1">
      <div data-slot="lark-bot-card" className="flex items-center gap-3 px-4 py-3">
        <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-secondary">
          <LarkLogo size={18} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">{botName}</span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            {phase === "waiting" || phase === "connecting" ? <DotGridLoader size={9} /> : <StatusDot tone={view.tone} />}
            {phase === "waiting" || phase === "connecting" ? (
              <TextShimmer tone="tertiary">{view.label}</TextShimmer>
            ) : (
              <span className={cn("truncate", phase === "error" && "text-destructive")}>{view.label}</span>
            )}
            <span className="text-muted-foreground-3">· {cloud}</span>
          </span>
        </div>
        <span aria-live="polite" className="sr-only">
          {test.isPending ? "Testing" : ""}
        </span>
        {test.isPending && <DotGridLoader size={11} className="text-muted-foreground-2" />}
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button type="button" variant="ghost" size="icon-sm" aria-label={`${botName} actions`} data-slot="lark-bot-menu" />
            }
          >
            <MoreHorizontal className="size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-52">
            <DropdownMenuItem disabled={test.isPending} onClick={runTest}>
              <Zap className="size-3.5 text-muted-foreground-1" />
              Test connection
            </DropdownMenuItem>
            <DropdownMenuItem disabled={update.isPending} onClick={togglePause}>
              {c.enabled ? <Pause className="size-3.5 text-muted-foreground-1" /> : <Play className="size-3.5 text-muted-foreground-1" />}
              {c.enabled ? "Pause" : "Resume"}
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => setShowLinked((v) => !v)}>
              <Users className="size-3.5 text-muted-foreground-1" />
              {showLinked ? "Hide linked accounts" : "Linked accounts"}
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => setEditing(true)}>
              <Pencil className="size-3.5 text-muted-foreground-1" />
              Edit details
            </DropdownMenuItem>
            {appId && (
              <DropdownMenuItem onClick={() => window.open(larkConsoleUrl(region, appId), "_blank", "noreferrer")}>
                <ExternalLink className="size-3.5 text-muted-foreground-1" />
                Manage in {cloud}
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => setConfirmRemove(true)}>
              <Unplug className="size-3.5" />
              Disconnect
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      <div className="flex items-center justify-between gap-3 px-4 py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">Message it from {cloud}</span>
          <span className="truncate text-caption text-muted-foreground-2">
            DM {botName}, or @mention it in a group
          </span>
        </div>
        <CopyButton text={botName} label="Copy name" className="shrink-0" />
      </div>

      {/* Scannable shortcuts & directives */}
      <div data-slot="lark-shortcuts" className="flex flex-col gap-2 px-4 py-3">
        <span className="text-micro font-medium text-muted-foreground-2">
          Shortcuts &amp; commands
        </span>
        <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
          <ShortcutHint
            icon={<MessageSquare strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" />}
            command="DM directly"
            description="Private thread synced to Integrations"
          />
          <ShortcutHint
            icon={<AtSign strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" />}
            command={`@${botName}`}
            description="Summon in any group chat or topic"
          />
          <ShortcutHint
            icon={<CircleDot strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" />}
            command="/issue <title>"
            description="File an issue; extra lines add details"
          />
          <ShortcutHint
            icon={<HelpCircle strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" />}
            command="/help"
            description="List chat commands right inside chat"
          />
        </div>
      </div>

      {detail && (
        <p role={c.lastError ? "alert" : undefined} className={cn("px-4 py-2.5 text-caption", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>
          {detail}
        </p>
      )}
      {showLinked && <LinkedAccounts connectorId={c.id} />}
      {editing && <ConnectorDialog state={{ mode: "edit", connector: c }} onClose={() => setEditing(false)} />}

      <Dialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <DialogContent className="sm:max-w-[380px]">
          <DialogHeader>
            <DialogTitle>Disconnect {botName}?</DialogTitle>
            <DialogDescription className="text-caption text-muted-foreground-2">
              It stops answering in {cloud}. Past chats stay with this captain.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="ghost" size="sm" onClick={() => setConfirmRemove(false)}>
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              disabled={remove.isPending}
              onClick={() =>
                remove.mutate(c.id, {
                  onSuccess: () => {
                    setConfirmRemove(false);
                    toast.success(`Disconnected ${botName}`);
                  },
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              {remove.isPending ? "Disconnecting…" : "Disconnect"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </PaneCard>
  );
}

function ShortcutHint({
  icon,
  command,
  description,
}: {
  icon: React.ReactNode;
  command: string;
  description: string;
}): React.JSX.Element {
  return (
    <div className="flex items-start gap-2 rounded-md border-[0.5px] border-border-1 bg-panel/50 px-2.5 py-2">
      <span className="mt-0.5 shrink-0">{icon}</span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <code className="truncate font-mono text-[11.5px] font-medium text-foreground">
          {command}
        </code>
        <span className="text-micro leading-snug text-muted-foreground-2">{description}</span>
      </div>
    </div>
  );
}

function LinkedAccounts({ connectorId }: { connectorId: string }): React.JSX.Element {
  const q = useConnectorIdentities(connectorId);
  const unlink = useUnlinkConnectorIdentity(connectorId);
  const list = q.data ?? [];
  return (
    <div data-slot="lark-linked-accounts" className="flex flex-col gap-2 px-4 py-3">
      <span className="text-micro font-medium text-muted-foreground-2">Linked accounts</span>
      {q.isLoading ? (
        <Skeleton className="h-4 w-40 rounded-[3px]" />
      ) : list.length === 0 ? (
        <span className="text-caption text-muted-foreground-3">Nobody yet. People link on their first message.</span>
      ) : (
        <ul className="flex flex-col gap-1.5">
          {list.map((ci) => (
            <li key={ci.id} className="flex items-center gap-2 text-caption">
              <span className="min-w-0 flex-1 truncate text-foreground">
                {ci.userName || ci.userEmail || ci.userId}
                <span className="ml-1.5 font-mono text-micro text-muted-foreground-3">{ci.externalId}</span>
              </span>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="text-muted-foreground-2 hover:text-destructive"
                disabled={unlink.isPending}
                onClick={() => unlink.mutate(ci.id, { onError: (err) => toast.error(err.message) })}
              >
                Unlink
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
