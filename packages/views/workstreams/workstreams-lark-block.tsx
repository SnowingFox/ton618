import * as React from "react";
import { ExternalLink, MoreHorizontal, Pause, Pencil, Play, RefreshCw, Unplug, Users, Zap } from "lucide-react";
import {
  isAdminPrincipal,
  useBindWorkstreamChatFromList,
  useAuthMe,
  useConnectors,
  useConnectorGroups,
  useDeleteConnector,
  useTestConnector,
  useUpdateConnector,
  type Connector,
  type WorkstreamCard,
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
  LarkLogo,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { AppLink, workstreamRoutePath } from "../navigation";
import { StatusDot } from "../settings/settings-page-header";
import { ConnectorDialog } from "../settings/connectors/connector-dialog";
import {
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkRegionLabel,
  workstreamsLarkConnector,
} from "../settings/connectors/lark-integration-model";
import { WorkstreamsLarkConnectDialog } from "./workstreams-lark-connect-dialog";

/**
 * Restrained "Lark for Workstreams" block placed LOWER on the top-level Workstreams page (TON-242).
 * One user-created Lark bot per workspace serves every workstream; each workstream binds 1:1 to
 * an existing Lark group via its header ⋯ menu.
 */
export function WorkstreamsLarkBlock({
  workstreams,
}: {
  workstreams: readonly WorkstreamCard[];
}): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const me = useAuthMe({ staleTime: 60_000 });
  const [connectMode, setConnectMode] = React.useState<"qr" | "manual" | null>(null);

  const bot = workstreamsLarkConnector(connectorsQuery.data ?? []);
  const canManage = bot ? bot.canManage !== false : isAdminPrincipal(me.data);
  const boundWorkstreams = React.useMemo(
    () => workstreams.filter((w) => Boolean(w.chat?.externalChatId)),
    [workstreams],
  );

  if (connectorsQuery.isLoading && !bot) {
    return (
      <section
        aria-label="Lark for Workstreams"
        data-slot="workstreams-lark-block"
        data-state="loading"
        className="rounded-(--radius-panel) border-[0.5px] border-card-hairline bg-card px-4 py-3.5 shadow-card sm:px-5"
      >
        <div className="flex items-center justify-between gap-3" aria-hidden="true">
          <div className="flex items-center gap-3">
            <Skeleton className="size-8 rounded-lg" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              <Skeleton className="h-3 w-56 rounded-[3px]" />
            </div>
          </div>
          <Skeleton className="h-7 w-28 rounded-md" />
        </div>
      </section>
    );
  }

  return (
    <>
      {!bot ? (
        <section
          aria-label="Lark for Workstreams"
          data-slot="workstreams-lark-block"
          data-state="unconfigured"
          className="flex flex-col gap-3 rounded-(--radius-panel) border-[0.5px] border-card-hairline bg-card px-4 py-3.5 shadow-card sm:flex-row sm:items-center sm:justify-between sm:px-5"
        >
          <div className="flex min-w-0 items-center gap-3">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary/75">
              <LarkLogo size={16} aria-hidden="true" />
            </span>
            <div className="flex min-w-0 flex-col gap-0.5">
              <h2 className="text-label font-medium text-foreground">Lark for Workstreams</h2>
              <p className="text-caption text-muted-foreground-2">
                Not set up · One Lark bot per workspace serves every workstream.
              </p>
            </div>
          </div>
          {canManage ? (
            <div className="flex shrink-0 items-center gap-1.5 self-start sm:self-center">
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="text-muted-foreground-2 hover:text-foreground"
                onClick={() => setConnectMode("manual")}
              >
                Use existing app
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setConnectMode("qr")}
              >
                Connect Lark bot
              </Button>
            </div>
          ) : (
            <span className="text-micro text-muted-foreground-3">
              Ask a workspace admin to connect a Lark bot.
            </span>
          )}
        </section>
      ) : (
        <ConnectedWorkspaceLarkCard
          connector={bot}
          canManage={canManage}
          workstreams={workstreams}
        />
      )}

      {connectMode !== null && (
        <WorkstreamsLarkConnectDialog
          startManual={connectMode === "manual"}
          onClose={() => setConnectMode(null)}
        />
      )}
    </>
  );
}

function ConnectedWorkspaceLarkCard({
  connector: c,
  canManage,
  workstreams,
}: {
  connector: Connector;
  canManage: boolean;
  workstreams: readonly WorkstreamCard[];
}): React.JSX.Element {
  const region = c.lark?.domain ?? "feishu";
  const cloud = larkRegionLabel(region);
  const appId = c.lark?.appId ?? "";
  const botName = c.lark?.botName || c.name || "Lark bot";
  const phase = larkConnectionPhase(c);
  const view = larkConnectionView(phase);
  const busy = phase === "waiting" || phase === "connecting";
  const detail = c.lastError || c.notice;

  const test = useTestConnector();
  const update = useUpdateConnector();
  const remove = useDeleteConnector();
  const [editing, setEditing] = React.useState(false);
  const [confirmRemove, setConfirmRemove] = React.useState(false);
  const groupsQuery = useConnectorGroups(c.id, Boolean(c.enabled && canManage));
  const bindFromList = useBindWorkstreamChatFromList();
  const boundWorkstreams = React.useMemo(() => workstreams.filter((w) => Boolean(w.chat?.externalChatId)), [workstreams]);
  const unboundWorkstreams = React.useMemo(() => workstreams.filter((w) => !w.chat?.externalChatId), [workstreams]);
  const unboundGroups = React.useMemo(
    () => (groupsQuery.data ?? []).filter((group) => !group.bound).sort((a, b) => (a.name || a.chatId).localeCompare(b.name || b.chatId, undefined, { sensitivity: "base" })),
    [groupsQuery.data],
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
    <section
      aria-label="Lark for Workstreams"
      data-slot="workstreams-lark-block"
      data-state="connected"
      className="overflow-hidden rounded-(--radius-panel) border-[0.5px] border-card-hairline bg-card shadow-card"
    >
      <div className="flex items-center justify-between gap-3 px-4 py-3.5 sm:px-5">
        <div className="flex min-w-0 items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary/75">
            <LarkLogo size={16} aria-hidden="true" />
          </span>
          <div className="flex min-w-0 flex-col gap-0.5">
            <div className="flex min-w-0 items-center gap-2">
              <h2 className="truncate text-label font-medium text-foreground">Lark for Workstreams</h2>
              <span className="truncate text-caption text-muted-foreground-2">{botName}</span>
            </div>
            <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted-foreground-2">
              {busy ? <DotGridLoader size={9} /> : <StatusDot tone={view.tone} />}
              {busy ? (
                <TextShimmer tone="tertiary">{view.label}</TextShimmer>
              ) : (
                <span className={cn(phase === "error" && "text-destructive")}>{view.label}</span>
              )}
              <span className="text-muted-foreground-3">· {cloud}</span>
              {groupsQuery.data ? (
                <span className="text-muted-foreground-3 tabular-nums">
                  · {groupsQuery.data.length} {groupsQuery.data.length === 1 ? "group" : "groups"} · {unboundGroups.length} available
                </span>
              ) : boundWorkstreams.length > 0 ? (
                <span className="text-muted-foreground-3 tabular-nums">
                  · {boundWorkstreams.length} {boundWorkstreams.length === 1 ? "workstream bound" : "workstreams bound"}
                </span>
              ) : null}
            </div>
          </div>
        </div>

        {canManage && (
          <div className="flex shrink-0 items-center gap-1">
            {c.enabled && (
              <Button type="button" variant="ghost" size="icon-xs" aria-label="Refresh groups" disabled={groupsQuery.isFetching} onClick={() => void groupsQuery.refetch()} className="text-muted-foreground-2 hover:text-foreground">
                <RefreshCw className={cn("size-3.5", groupsQuery.isFetching && "animate-spin")} aria-hidden="true" />
              </Button>
            )}
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={test.isPending}
              onClick={runTest}
              className="text-muted-foreground-1 hover:text-foreground"
            >
              <Zap className="size-3.5" aria-hidden="true" />
              {test.isPending ? "Testing…" : "Test"}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Lark for Workstreams actions"
                    data-slot="workstreams-lark-menu"
                  />
                }
              >
                <MoreHorizontal className="size-4" aria-hidden="true" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-48 flat-overlay">
                <DropdownMenuItem disabled={update.isPending} onClick={togglePause}>
                  {c.enabled ? <Pause className="size-3.5" /> : <Play className="size-3.5" />}
                  {c.enabled ? "Pause bot" : "Resume bot"}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => setEditing(true)}>
                  <Pencil className="size-3.5" />
                  Edit details
                </DropdownMenuItem>
                {appId && (
                  <DropdownMenuItem
                    onClick={() => window.open(larkConsoleUrl(region, appId), "_blank", "noreferrer")}
                  >
                    <ExternalLink className="size-3.5" />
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
        )}
      </div>

      {detail && (
        <p
          role={c.lastError ? "alert" : undefined}
          className={cn(
            "border-t-[0.5px] border-border-1 px-4 py-2 text-caption sm:px-5",
            c.lastError ? "text-destructive" : "text-muted-foreground-2",
          )}
        >
          {detail}
        </p>
      )}

      {boundWorkstreams.length > 0 ? (
        <div
          data-slot="workstreams-lark-bound-list"
          className="flex flex-col divide-y-[0.5px] divide-border-1 border-t-[0.5px] border-border-1"
        >
          {boundWorkstreams.map((ws) => (
            <AppLink
              key={ws.id}
              to={workstreamRoutePath(ws.id)}
              className="flex min-w-0 items-center justify-between gap-3 px-4 py-2.5 text-caption transition-colors outline-none hover:bg-card-hover focus-visible:bg-card-hover sm:px-5"
            >
              <span className="flex min-w-0 items-center gap-2">
                <CaptainAvatar avatar={ws.captainAvatar} name={ws.title} seed={ws.id} size={20} />
                <span className="truncate font-medium text-foreground">{ws.title}</span>
              </span>
              <span className="flex min-w-0 shrink-0 items-center gap-1.5 text-muted-foreground-2">
                <LarkLogo size={12} className="shrink-0" aria-hidden="true" />
                <span className="max-w-[200px] truncate">{ws.chat?.name || ws.chat?.externalChatId}</span>
              </span>
            </AppLink>
          ))}
        </div>
      ) : unboundGroups.length === 0 ? (
        <div className="border-t-[0.5px] border-border-1 px-4 py-2.5 text-caption text-muted-foreground-2 sm:px-5">
          Add {botName} to an existing {cloud} group, then open any workstream’s ⋯ menu and choose{" "}
          <span className="text-foreground">Bind a Lark group…</span>
        </div>
      ) : null}

      {c.enabled && canManage && unboundGroups.length > 0 && (
        <div data-slot="workstreams-lark-available-list" className="flex flex-col divide-y-[0.5px] divide-border-1 border-t-[0.5px] border-border-1">
          <div className="flex items-baseline gap-2 px-4 py-2.5 sm:px-5">
            <h3 className="text-micro font-medium uppercase tracking-[0.08em] text-muted-foreground-2">Available groups · {unboundGroups.length}</h3>
            <span className="text-micro text-muted-foreground-3">Not bound to a workstream</span>
          </div>
          {unboundGroups.map((group) => (
            <div key={group.chatId} className="flex items-center justify-between gap-3 px-4 py-2.5 sm:px-5">
              <span className="flex min-w-0 items-center gap-2">
                {group.avatarUrl ? <img src={group.avatarUrl} alt="" className="size-6 shrink-0 rounded-md object-cover" /> : <span className="grid size-6 shrink-0 place-items-center rounded-md bg-secondary text-muted-foreground-2"><Users className="size-3.5" aria-hidden="true" /></span>}
                <span className="flex min-w-0 flex-col"><span className="truncate text-caption font-medium text-foreground">{group.name || group.chatId}</span><span className="truncate font-mono text-micro text-muted-foreground-3">{group.chatId}</span></span>
              </span>
              {unboundWorkstreams.length > 0 ? (
                <DropdownMenu>
                  <DropdownMenuTrigger render={<Button type="button" variant="outline" size="xs" disabled={bindFromList.isPending}>Bind to…</Button>} />
                  <DropdownMenuContent align="end" className="w-56 flat-overlay">
                    {unboundWorkstreams.map((ws) => <DropdownMenuItem key={ws.id} onClick={() => bindFromList.mutate({ workstreamId: ws.id, connectorId: c.id, externalChatId: group.chatId, externalChatName: group.name }, { onSuccess: () => toast.success(`Bound ${group.name || group.chatId} to ${ws.title}`), onError: (err) => toast.error(err.message) })}>{ws.title}</DropdownMenuItem>)}
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : <span className="text-micro text-muted-foreground-3">Available</span>}
            </div>
          ))}
        </div>
      )}

      {editing && <ConnectorDialog state={{ mode: "edit", connector: c }} onClose={() => setEditing(false)} />}

      <Dialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <DialogContent forceBackdrop className="sm:max-w-[380px] flat-overlay">
          <DialogHeader>
            <DialogTitle>Disconnect {botName}?</DialogTitle>
            <DialogDescription className="text-caption text-muted-foreground-2">
              All bound workstream groups will be unbound and {botName} will stop answering in {cloud}.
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
    </section>
  );
}
