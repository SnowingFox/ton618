import * as React from "react";
import { ExternalLink, MessageCircle, MoreHorizontal, Pause, Play, Plus, Trash2, Users, Zap } from "lucide-react";
import {
  useConnectorIdentities,
  useConnectors,
  useDeleteConnector,
  useTestConnector,
  useUnlinkConnectorIdentity,
  useUpdateConnector,
  type Connector,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  LarkLogo,
  Skeleton,
  TextShimmer,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { LarkConnectDialog } from "../settings/connectors/lark-connect-dialog";
import {
  botLarkConnectors,
  larkBotChatUrl,
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkRegionLabel,
} from "../settings/connectors/lark-integration-model";
import { StatusDot } from "../settings/settings-page-header";

/**
 * Setup › Messaging: the chat apps this bot answers in. Captains only: plain threads, crew
 * threads and subagents never show it (see larkMessagingCardState) and the server refuses them. One Feishu/Lark bot per ton618 bot: add it
 * by QR, then watch it go from "Waiting for first message" to "Connected". "Manage in Feishu"
 * opens the app in the developer console; the menu tests, pauses, shows linked accounts or
 * disconnects it.
 */
export function BotMessagingCard({ botId }: { botId: string }): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const mine = botLarkConnectors(connectorsQuery.data ?? [], botId);
  const [connectOpen, setConnectOpen] = React.useState(false);
  const loading = connectorsQuery.isLoading;

  return (
    <section
      data-slot="setup-messaging-card"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <div className="flex items-center justify-between">
        <span className="text-micro font-medium text-muted-foreground-1">Messaging</span>
        {!loading && mine.length > 0 && (
          <span className="text-[10.5px] text-muted-foreground-3">DMs and group @-mentions</span>
        )}
      </div>

      {loading ? (
        <MessagingRowSkeleton />
      ) : mine.length === 0 ? (
        <div className="flex items-center gap-2.5 py-0.5">
          <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-2 bg-background text-foreground">
            <LarkLogo size={14} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="text-caption font-medium text-foreground">Feishu / Lark</span>
            <span className="text-[10.5px] text-muted-foreground-3">Chat with this bot from Feishu or Lark</span>
          </div>
          <Button type="button" size="xs" variant="outline" onClick={() => setConnectOpen(true)}>
            <Plus className="size-3" />
            <span>Add</span>
          </Button>
        </div>
      ) : (
        <div className="flex flex-col divide-y-[0.5px] divide-border-1/70">
          {mine.map((c) => (
            <LarkChannelRow key={c.id} connector={c} />
          ))}
        </div>
      )}

      {connectOpen && <LarkConnectDialog botId={botId} onClose={() => setConnectOpen(false)} />}
    </section>
  );
}

function MessagingRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-2.5 py-1" aria-hidden="true">
      <Skeleton className="size-7 rounded-md" />
      <div className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-44 rounded-[3px]" />
      </div>
      <Skeleton className="h-6 w-24 rounded-md" />
    </div>
  );
}

/** Same footprint as BotMessagingCard, while it is not yet known whether this is a captain. */
export function BotMessagingCardSkeleton(): React.JSX.Element {
  return (
    <section
      aria-hidden="true"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <MessagingRowSkeleton />
    </section>
  );
}

function LarkChannelRow({ connector: c }: { connector: Connector }): React.JSX.Element {
  const region = c.lark?.domain ?? "feishu";
  const cloud = larkRegionLabel(region);
  const appId = c.lark?.appId ?? "";
  const phase = larkConnectionPhase(c);
  const view = larkConnectionView(phase);
  const [showLinked, setShowLinked] = React.useState(false);
  const update = useUpdateConnector();
  const remove = useDeleteConnector();
  const test = useTestConnector();
  const [confirmRemove, setConfirmRemove] = React.useState(false);
  const detail = c.lastError || c.notice;

  return (
    <div className="flex flex-col gap-1.5 py-1.5 first:pt-0 last:pb-0">
      <div className="flex items-center gap-2.5">
        <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-2 bg-background text-foreground">
          <LarkLogo size={14} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-caption font-medium text-foreground">{c.lark?.botName || c.name}</span>
          <span className="flex min-w-0 items-center gap-1.5 whitespace-nowrap text-[10.5px] text-muted-foreground-2">
            {phase === "waiting" || phase === "connecting" ? (
              <DotGridLoader size={8} label={view.label} />
            ) : (
              <StatusDot tone={view.tone} />
            )}
            {phase === "waiting" ? (
              <TextShimmer tone="tertiary" className="truncate">
                {view.label}
              </TextShimmer>
            ) : (
              <span className={cn("truncate", phase === "error" && "text-destructive")}>
                {view.label} · {cloud}
              </span>
            )}
          </span>
        </div>
        {appId && (
          <a
            href={larkConsoleUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={cn(buttonVariants({ variant: "outline", size: "xs" }), "shrink-0")}
          >
            <span>Manage in {cloud}</span>
            <ExternalLink className="size-3" />
          </a>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={`More for ${c.name}`}
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-48">
            {appId && (
              <DropdownMenuItem
                className="text-caption"
                onClick={() => window.open(larkBotChatUrl(region, appId), "_blank", "noreferrer")}
              >
                <MessageCircle className="size-3.5" />
                <span>Open chat in {cloud}</span>
              </DropdownMenuItem>
            )}
            <DropdownMenuItem
              className="text-caption"
              disabled={test.isPending}
              onClick={() =>
                test.mutate(c.id, {
                  onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              <Zap className="size-3.5" />
              <span>Test connection</span>
            </DropdownMenuItem>
            <DropdownMenuItem className="text-caption" onClick={() => setShowLinked((v) => !v)}>
              <Users className="size-3.5" />
              <span>{showLinked ? "Hide linked accounts" : "Linked accounts"}</span>
            </DropdownMenuItem>
            <DropdownMenuItem
              className="text-caption"
              onClick={() =>
                update.mutate(
                  { id: c.id, patch: { enabled: !c.enabled } },
                  { onError: (err) => toast.error(err.message) },
                )
              }
            >
              {c.enabled ? <Pause className="size-3.5" /> : <Play className="size-3.5" />}
              <span>{c.enabled ? "Pause" : "Resume"}</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" className="text-caption" onClick={() => setConfirmRemove(true)}>
              <Trash2 className="size-3.5" />
              <span>Disconnect…</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {phase === "waiting" && (
        <p className="pl-[38px] text-[10.5px] leading-relaxed text-muted-foreground-2">
          Send the bot a message in {cloud} to finish.{" "}
          {appId && (
            <a href={larkBotChatUrl(region, appId)} target="_blank" rel="noreferrer" className="text-foreground underline-offset-4 hover:underline">
              Open the chat
            </a>
          )}
        </p>
      )}
      {detail && phase !== "waiting" && (
        <p className={cn("line-clamp-2 pl-[38px] text-[10.5px]", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>
          {detail}
        </p>
      )}
      {confirmRemove && (
        <div className="ml-[38px] flex items-center gap-1.5 rounded-md border-[0.5px] border-destructive/40 px-2 py-1.5">
          <span className="flex-1 text-[10.5px] text-muted-foreground-1">
            Stop answering in {cloud}? Past conversations stay in this thread.
          </span>
          <Button type="button" size="xs" variant="ghost" onClick={() => setConfirmRemove(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            size="xs"
            variant="destructive"
            disabled={remove.isPending}
            onClick={() =>
              remove.mutate(c.id, {
                onSuccess: () => toast.success(`Disconnected ${c.lark?.botName || c.name}`),
                onError: (err) => toast.error(err.message),
              })
            }
          >
            Disconnect
          </Button>
        </div>
      )}
      {showLinked && <LinkedAccounts connectorId={c.id} />}
    </div>
  );
}

function LinkedAccounts({ connectorId }: { connectorId: string }): React.JSX.Element {
  const q = useConnectorIdentities(connectorId);
  const unlink = useUnlinkConnectorIdentity(connectorId);
  const list = q.data ?? [];
  return (
    <div className="ml-[38px] flex flex-col gap-1 rounded-md border-[0.5px] border-border-1 px-2 py-1.5">
      <span className="text-[10.5px] font-medium text-muted-foreground-2">Linked accounts</span>
      {q.isLoading ? (
        <Skeleton className="h-3.5 w-40 rounded-[3px]" />
      ) : list.length === 0 ? (
        <span className="text-[10.5px] text-muted-foreground-3">
          Nobody yet. People link their ton618 account on their first message.
        </span>
      ) : (
        list.map((ci) => (
          <div key={ci.id} className="flex items-center gap-2 text-[10.5px]">
            <span className="min-w-0 flex-1 truncate text-foreground">
              {ci.userName || ci.userEmail || ci.userId}
              <span className="ml-1.5 font-mono text-muted-foreground-3">{ci.externalId}</span>
            </span>
            <button
              type="button"
              className="cursor-pointer text-muted-foreground-2 hover:text-destructive"
              disabled={unlink.isPending}
              onClick={() => unlink.mutate(ci.id, { onError: (err) => toast.error(err.message) })}
            >
              Unlink
            </button>
          </div>
        ))
      )}
    </div>
  );
}
