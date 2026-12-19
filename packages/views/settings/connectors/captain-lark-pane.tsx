import * as React from "react";
import { ExternalLink, MoreHorizontal, Pause, Pencil, Play, Plus, Unplug, Users, Zap } from "lucide-react";
import {
  useBotIntegrations,
  useConnectorIdentities,
  useWhoAmI,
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
import { LarkAccessSection } from "./lark-access";
import { LarkBoundGroupSection } from "./lark-bound-group";
import { ChatLink, LarkConnectDialog, RegionSegmented } from "./lark-connect-dialog";
import {
  botLarkConnectors,
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkRegionLabel,
  larkScopeGrantUrl,
} from "./lark-integration-model";
import { CopyButton, LarkQrScan, SuccessCheck, useLarkQrSetup } from "./lark-qr-setup";

/**
 * Captain settings › Lark: the one place to manage a captain's Feishu/Lark bot.
 * Not connected: an empty state with "Connect Feishu" (region switch above it); the QR runs
 * inline, then a short success moment. Connected: one card per bot with an identity row, an
 * overflow menu (Test, Pause, Linked accounts, Manage, Disconnect with a confirm), "Message
 * it from Feishu" with copy, and Access: who can use the bot (TON-90). Only workspace owners and
 * admins, or the captain's owner, see the actions that change it (the server enforces the same).
 */
export function CaptainLarkPane({
  captainId,
  captainName,
  singleGroupOnly = false,
}: {
  captainId: string;
  captainName: string;
  /** Workstreams bind at most ONE Lark group (TON-229). */
  singleGroupOnly?: boolean;
}): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const mine = botLarkConnectors(connectorsQuery.data ?? [], captainId);
  const setup = useLarkQrSetup();
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [adding, setAdding] = React.useState(false);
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
  if (connectorsQuery.error && !connectorsQuery.data) {
    return <p role="alert" className="text-caption text-muted-foreground-2">Couldn’t load connections. <button type="button" className="cursor-pointer text-foreground hover:underline" onClick={() => void connectorsQuery.refetch()}>Retry</button></p>;
  }
  if (connectorsQuery.isLoading) {
    body = <BotCardSkeleton />;
  } else if (success) {
    const cloudRegion = success.region ?? region;
    body = (
      <PaneCard className="items-center gap-4 px-6 py-8">
        <ConnectedMomentInline
          botName={success.botName || success.connector?.name || "Your bot"}
          captainName={captainName}
          singleGroupOnly={singleGroupOnly}
        />
        <div className="flex items-center gap-2">
          <Button type="button" variant="ghost" size="sm" onClick={setup.stop}>
            {singleGroupOnly ? "Pick group" : "Done"}
          </Button>
          {!singleGroupOnly && <ChatLink region={cloudRegion} appId={success.appId ?? success.connector?.lark?.appId ?? ""} />}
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
          title="Lark / Feishu"
          description={
            singleGroupOnly
              ? `Bind one Lark group to ${captainName}. @mention the bot in that group and replies go back there.`
              : `Message ${captainName} from Feishu or Lark.`
          }
          className="py-12"
          action={
            <div className="flex flex-col items-center gap-3">
              <RegionSegmented value={region} onChange={setRegion} />
              <Button variant="outline" type="button" size="sm" onClick={start}>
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
        {(singleGroupOnly ? list.slice(0, 1) : list).map((c) => (
          <LarkBotCard key={c.id} connector={c} singleGroupOnly={singleGroupOnly} />
        ))}
        {!singleGroupOnly && (
          <Button size="sm" variant="ghost" className="self-start text-muted-foreground-1" onClick={() => setAdding(true)}>
            <Plus className="size-3.5" /> Add integration
          </Button>
        )}
        <section className="mt-2 space-y-2.5 border-t-[0.5px] border-border-1 pt-4 text-caption text-muted-foreground-2">
          <h3 className="font-medium text-foreground">Chat commands</h3>
          <p><code className="mr-2 inline-block w-28 text-foreground">/issue &lt;title&gt;</code>Open an issue. Add details on the next line.</p>
          <p><code className="mr-2 inline-block w-28 text-foreground">/help</code>See available commands in chat.</p>
        </section>
      </div>
    );
  }

  return (
    <div data-slot="captain-lark-pane" className="flex flex-col gap-4">
      {body}
      {adding && <LarkConnectDialog botId={captainId} onClose={() => setAdding(false)} />}
      {manualOpen && <LarkConnectDialog botId={captainId} startManual onClose={() => setManualOpen(false)} />}
    </div>
  );
}

/** The success moment inside the pane (the settings modal already owns the dialog title). */
function ConnectedMomentInline({
  botName,
  captainName,
  singleGroupOnly = false,
}: {
  botName: string;
  captainName: string;
  singleGroupOnly?: boolean;
}): React.JSX.Element {
  return (
    <div role="status" data-slot="lark-connected" className="flex flex-col items-center gap-3 text-center">
      <SuccessCheck size={52} />
      <div className="flex flex-col gap-1">
        <p className="text-title-sm leading-snug font-medium text-foreground">
          {botName} is connected to {captainName}
        </p>
        <p className="text-caption text-muted-foreground-2">
          {singleGroupOnly
            ? "Add it to one Lark group, then bind that group below."
            : "DM it, or @mention it in a group."}
        </p>
      </div>
    </div>
  );
}

function PaneCard({ children, className }: { children: React.ReactNode; className?: string }): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex flex-col rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card",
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
export function LarkBotCard({
  connector: c,
  singleGroupOnly = false,
}: {
  connector: Connector;
  singleGroupOnly?: boolean;
}): React.JSX.Element {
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
  const canManage = c.canManage !== false;
  // The server reports when the bot was last seen unable to read names (older bots lack the scope).
  const integrations = useBotIntegrations(c.botId);
  const scopesMissing = Boolean(
    integrations.data?.providers.find((p) => p.connectorId === c.id)?.missingScopes?.length,
  );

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
          <DropdownMenuContent align="end" className="w-52 flat-overlay [&_svg]:stroke-[1.75]">
            {canManage && (
              <>
                <DropdownMenuItem disabled={test.isPending} onClick={runTest}>
                  <Zap className="size-3.5 text-muted-foreground-1" />
                  Test connection
                </DropdownMenuItem>
                <DropdownMenuItem disabled={update.isPending} onClick={togglePause}>
                  {c.enabled ? <Pause className="size-3.5 text-muted-foreground-1" /> : <Play className="size-3.5 text-muted-foreground-1" />}
                  {c.enabled ? "Pause" : "Resume"}
                </DropdownMenuItem>
              </>
            )}
            <DropdownMenuItem onClick={() => setShowLinked((v) => !v)}>
              <Users className="size-3.5 text-muted-foreground-1" />
              {showLinked ? "Hide linked accounts" : "Linked accounts"}
            </DropdownMenuItem>
            {canManage && (
              <DropdownMenuItem onClick={() => setEditing(true)}>
                <Pencil className="size-3.5 text-muted-foreground-1" />
                Edit details
              </DropdownMenuItem>
            )}
            {appId && canManage && (
              <DropdownMenuItem onClick={() => window.open(larkConsoleUrl(region, appId), "_blank", "noreferrer")}>
                <ExternalLink className="size-3.5 text-muted-foreground-1" />
                Manage in {cloud}
              </DropdownMenuItem>
            )}
            {canManage && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onClick={() => setConfirmRemove(true)}>
                  <Unplug className="size-3.5" />
                  Disconnect
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      <div className="flex items-center justify-between gap-3 px-4 py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">Message {botName}</span>
          <span className="text-caption text-muted-foreground-2">
            {singleGroupOnly
              ? "@mention the bot in the bound group; messages land in this workstream marked from Lark."
              : "Send a direct message or @mention the bot in a group."}
          </span>
        </div>
        <CopyButton text={botName} label="Copy" className="shrink-0" />
      </div>

      {detail && (
        <p role={c.lastError ? "alert" : undefined} className={cn("px-4 py-2.5 text-caption", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>
          {detail}
        </p>
      )}
      {showLinked && <LinkedAccounts connectorId={c.id} canManage={canManage} />}
      {singleGroupOnly ? (
        <section aria-label="Bound group" className="flex flex-col">
          <h3 className="px-4 pt-3 text-micro font-medium text-muted-foreground-2">Bound group</h3>
          <LarkBoundGroupSection connector={c} />
        </section>
      ) : (
        <section aria-label="Access" className="flex flex-col">
          <h3 className="px-4 pt-3 text-micro font-medium text-muted-foreground-2">Access</h3>
          <LarkAccessSection connector={c} />
        </section>
      )}
      {appId && canManage && scopesMissing && (
        <p data-slot="lark-names-hint" className="px-4 py-2.5 text-caption text-muted-foreground-2">
          Lark names and avatars need contact access.{" "}
          <a
            href={larkScopeGrantUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className="text-muted-foreground-1 underline-offset-4 hover:text-foreground hover:underline"
          >
            Add contact access
          </a>{" "}
          in {cloud}, then publish a version.
        </p>
      )}
      {editing && <ConnectorDialog state={{ mode: "edit", connector: c }} onClose={() => setEditing(false)} />}

      <Dialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <DialogContent forceBackdrop className="sm:max-w-[380px] flat-overlay">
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

function LinkedAccounts({ connectorId, canManage }: { connectorId: string; canManage: boolean }): React.JSX.Element {
  const q = useConnectorIdentities(connectorId);
  // Everyone may unlink their own account (TON-131); managers anyone's.
  const myUserId = useWhoAmI().data?.userId;
  const unlink = useUnlinkConnectorIdentity(connectorId);
  const list = q.data ?? [];
  return (
    <div data-slot="lark-linked-accounts" className="flex flex-col gap-2 px-4 py-3">
      <span className="text-micro font-medium text-muted-foreground-2">Linked accounts</span>
      {q.isLoading ? (
        <Skeleton className="h-4 w-40 rounded-[3px]" />
      ) : q.error ? (
        <button className="text-left text-caption" onClick={() => void q.refetch()}>Couldn’t load accounts. Retry</button>
      ) : list.length === 0 ? (
        <span className="text-caption text-muted-foreground-3">Nobody yet. People link on their first message.</span>
      ) : (
        <ul className="flex flex-col gap-1.5">
          {list.map((ci) => (
            <li key={ci.id} className="flex items-center gap-2 text-caption">
              <span className="min-w-0 flex-1 truncate text-foreground">
                {ci.userName || ci.userEmail || "Linked account"}
              </span>
              {(canManage || ci.userId === myUserId) && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="text-muted-foreground-2 hover:text-foreground"
                  disabled={unlink.isPending}
                  onClick={() => unlink.mutate(ci.id, { onError: (err) => toast.error(err.message) })}
                >
                  Unlink
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
