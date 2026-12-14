import * as React from "react";
import {
  ExternalLink,
  KeyRound,
  MessageCircle,
  Pause,
  Play,
  Trash2,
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
  DotGridLoader,
  LarkLogo,
  Skeleton,
  TextShimmer,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { StatusDot } from "../settings-page-header";
import { LarkConnectDialog } from "./lark-connect-dialog";
import {
  botLarkConnectors,
  larkBotChatUrl,
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkReachCopy,
  larkRegionLabel,
} from "./lark-integration-model";
import { CopyButton, LarkQrScan, useLarkQrSetup } from "./lark-qr-setup";
import { RegionPicker } from "./lark-region-picker";

/**
 * Captain settings › Lark: the one place to connect a captain to Feishu/Lark. Idle: pick the
 * cloud and scan a QR code (Feishu creates a bot the user owns, bound to this captain). Waiting:
 * the code, polled every second. Connected: the bot's name and status, how to message it, Manage
 * in Feishu, Test, Pause/Resume and Disconnect.
 */
export function CaptainLarkPane({ captainId, captainName }: { captainId: string; captainName: string }): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const mine = botLarkConnectors(connectorsQuery.data ?? [], captainId);
  const setup = useLarkQrSetup();
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [manualOpen, setManualOpen] = React.useState(false);
  const scanning = setup.phase !== "idle" && setup.phase !== "success";
  // A just-finished scan shows its connector at once, before the list refetch lands.
  const fresh = setup.phase === "success" ? setup.session?.connector : undefined;
  const list = fresh && !mine.some((c) => c.id === fresh.id) ? [...mine, fresh] : mine;

  return (
    <div data-slot="captain-lark-pane" className="flex flex-col gap-4">
      {connectorsQuery.isLoading ? (
        <PaneCardSkeleton />
      ) : scanning ? (
        <section className="flex flex-col gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card p-4 shadow-card">
          <LarkQrScan region={region} setup={setup} onRetry={() => setup.start({ region, botId: captainId })} />
          <div className="flex justify-end">
            <Button type="button" size="xs" variant="ghost" onClick={setup.stop}>
              Cancel
            </Button>
          </div>
        </section>
      ) : list.length === 0 ? (
        <section className="flex flex-col gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card p-4 shadow-card">
          <div className="flex items-start gap-3">
            <span className="grid size-9 shrink-0 place-items-center rounded-lg border-[0.5px] border-border-2 bg-background">
              <LarkLogo size={18} />
            </span>
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-label font-medium text-foreground">Create a Feishu / Lark bot for {captainName}</span>
              <span className="text-caption text-muted-foreground-2">
                Scan a QR code and Feishu creates a bot you own. Its DMs and group @-mentions reach this captain, and it
                replies in the chat. No App ID or secret to copy.
              </span>
            </div>
          </div>
          <RegionPicker value={region} onChange={setRegion} />
          <div className="flex items-center justify-between gap-2">
            <button
              type="button"
              className="text-caption text-muted-foreground-2 underline-offset-4 hover:text-foreground hover:underline"
              onClick={() => setManualOpen(true)}
            >
              Use an existing app
            </button>
            <Button type="button" size="sm" onClick={() => setup.start({ region, botId: captainId })}>
              <KeyRound className="size-3.5" />
              Create bot with QR
            </Button>
          </div>
        </section>
      ) : (
        <div className="flex flex-col gap-3">
          {list.map((c) => (
            <LarkBotCard key={c.id} connector={c} />
          ))}
        </div>
      )}

      {manualOpen && <LarkConnectDialog botId={captainId} startManual onClose={() => setManualOpen(false)} />}
    </div>
  );
}

function PaneCardSkeleton(): React.JSX.Element {
  return (
    <section aria-hidden="true" className="flex flex-col gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card p-4 shadow-card">
      <div className="flex items-start gap-3">
        <Skeleton className="size-9 rounded-lg" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-4 w-48 rounded-[3px]" />
          <Skeleton className="h-3 w-full rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-[58px] w-full rounded-lg" />
      <div className="flex justify-end">
        <Skeleton className="h-[var(--button-height-sm)] w-36" />
      </div>
    </section>
  );
}

/** A connected bot: status, how to reach it, and its actions. */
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
  const detail = c.lastError || c.notice;
  const chatUrl = appId ? larkBotChatUrl(region, appId) : "";

  return (
    <section
      data-slot="lark-bot-card"
      className="flex flex-col divide-y-[0.5px] divide-border-1 rounded-lg border-[0.5px] border-card-hairline bg-card shadow-card"
    >
      <div className="flex items-center gap-3 px-4 py-3">
        <span className="grid size-9 shrink-0 place-items-center rounded-lg border-[0.5px] border-border-2 bg-background">
          <LarkLogo size={18} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">{botName}</span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            {phase === "waiting" || phase === "connecting" ? <DotGridLoader size={9} label={view.label} /> : <StatusDot tone={view.tone} />}
            {phase === "waiting" ? (
              <TextShimmer tone="tertiary">{view.label}</TextShimmer>
            ) : (
              <span className={cn("truncate", phase === "error" && "text-destructive")}>{view.label}</span>
            )}
            <span className="text-muted-foreground-3">· {cloud}</span>
          </span>
        </div>
        {appId && (
          <a
            href={larkConsoleUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={cn(buttonVariants({ variant: "outline", size: "xs" }), "shrink-0")}
          >
            Manage in {cloud}
            <ExternalLink className="size-3" />
          </a>
        )}
      </div>

      <div className="flex items-center justify-between gap-3 px-4 py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">Message it from {cloud}</span>
          <span className="text-caption text-muted-foreground-2">{larkReachCopy(botName)}</span>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <CopyButton text={botName} label="Copy name" />
          {chatUrl && (
            <a href={chatUrl} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "outline", size: "xs" })}>
              <MessageCircle className="size-3" />
              Open chat
            </a>
          )}
        </div>
      </div>

      {detail && (
        <p className={cn("px-4 py-2.5 text-caption", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>{detail}</p>
      )}

      <div className="flex flex-wrap items-center gap-1.5 px-4 py-2.5">
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={test.isPending}
          onClick={() =>
            test.mutate(c.id, {
              onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
              onError: (err) => toast.error(err.message),
            })
          }
        >
          <Zap className="size-3" />
          <span className="inline-block min-w-[6ch] text-left">{test.isPending ? "Testing…" : "Test"}</span>
        </Button>
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={update.isPending}
          onClick={() => update.mutate({ id: c.id, patch: { enabled: !c.enabled } }, { onError: (err) => toast.error(err.message) })}
        >
          {c.enabled ? <Pause className="size-3" /> : <Play className="size-3" />}
          <span className="inline-block min-w-[6ch] text-left">{c.enabled ? "Pause" : "Resume"}</span>
        </Button>
        <Button type="button" size="xs" variant="ghost" onClick={() => setShowLinked((v) => !v)} aria-pressed={showLinked}>
          <Users className="size-3" />
          Linked accounts
        </Button>
        {confirmRemove ? (
          <span className="ml-auto flex items-center gap-1">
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
                  onSuccess: () => toast.success(`Disconnected ${botName}`),
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              Disconnect
            </Button>
          </span>
        ) : (
          <Button type="button" size="xs" variant="destructiveGhost" className="ml-auto" onClick={() => setConfirmRemove(true)}>
            <Trash2 className="size-3" />
            Disconnect
          </Button>
        )}
      </div>
      {confirmRemove && (
        <p className="px-4 py-2 text-caption text-muted-foreground-2">
          Stop answering in {cloud}? Past conversations stay with this captain. The app itself stays in your {cloud} console.
        </p>
      )}
      {showLinked && <LinkedAccounts connectorId={c.id} />}
    </section>
  );
}

function LinkedAccounts({ connectorId }: { connectorId: string }): React.JSX.Element {
  const q = useConnectorIdentities(connectorId);
  const unlink = useUnlinkConnectorIdentity(connectorId);
  const list = q.data ?? [];
  return (
    <div className="flex flex-col gap-1.5 px-4 py-2.5">
      {q.isLoading ? (
        <Skeleton className="h-3.5 w-40 rounded-[3px]" />
      ) : list.length === 0 ? (
        <span className="text-caption text-muted-foreground-3">Nobody yet. People link their ton618 account on their first message.</span>
      ) : (
        list.map((ci) => (
          <div key={ci.id} className="flex items-center gap-2 text-caption">
            <span className="min-w-0 flex-1 truncate text-foreground">
              {ci.userName || ci.userEmail || ci.userId}
              <span className="ml-1.5 font-mono text-micro text-muted-foreground-3">{ci.externalId}</span>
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
