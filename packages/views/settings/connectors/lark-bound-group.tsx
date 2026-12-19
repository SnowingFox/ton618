import * as React from "react";
import { Check, ChevronRight, RefreshCw, Unlink, Users } from "lucide-react";
import {
  useBindWorkstreamChat,
  useConnectorGroups,
  useConnectors,
  useUnbindWorkstreamChat,
  type ChatGroup,
  type Connector,
  type WorkstreamDetail,
} from "@ton618/core";
import { IconButton, Button,
  DotGridLoader,
  Input,
  LarkLogo,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../../captains/captain-settings-store";
import { registerWorkstreamChatCard } from "../../workstreams/workstream-overview";
import { StatusDot } from "../settings-page-header";
import {
  botLarkConnectors,
  larkConnectionPhase,
  larkConnectionView,
  larkRegionLabel,
  larkScopeGrantUrl,
} from "./lark-integration-model";

/** Validates a manually pasted Feishu/Lark group chat ID (must start with `oc_`). */
export function validateLarkGroupId(
  raw: string,
): { ok: true; chatId: string } | { ok: false; error: string } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ok: false, error: "Enter a group chat ID starting with oc_." };
  }
  if (!trimmed.startsWith("oc_") || /\s/.test(trimmed) || trimmed.length < 6) {
    return { ok: false, error: "Lark group chat IDs start with oc_ and contain no spaces." };
  }
  return { ok: true, chatId: trimmed };
}

export interface WorkstreamLarkState {
  connector?: Connector;
  boundGroupId?: string;
  boundGroupName?: string;
  phase?: ReturnType<typeof larkConnectionPhase>;
  /** Human-readable subtitle for the Workstream right-pane card. */
  statusText: string;
}

/** Summarizes a Workstream's single bound Lark group state from the workspace connectors list. */
export function workstreamLarkSummary(
  connectors: readonly Connector[],
  workstreamId: string,
): WorkstreamLarkState {
  const mine = botLarkConnectors(connectors, workstreamId);
  const first = mine[0];
  if (!first) {
    return { statusText: "Bind a Lark group" };
  }
  const phase = larkConnectionPhase(first);
  const boundGroupId = first.lark?.boundGroupId?.trim() || undefined;
  const boundGroupName = first.lark?.boundGroupName?.trim() || undefined;
  if (phase === "error") {
    return { connector: first, boundGroupId, boundGroupName, phase, statusText: "Needs attention" };
  }
  if (phase === "disabled") {
    return { connector: first, boundGroupId, boundGroupName, phase, statusText: "Paused" };
  }
  if (!boundGroupId) {
    return { connector: first, phase, statusText: "Pick a group" };
  }
  return {
    connector: first,
    boundGroupId,
    boundGroupName,
    phase,
    statusText: boundGroupName || boundGroupId,
  };
}

/**
 * Single Lark group binding section for a Workstream's Lark bot (TON-229).
 * A Workstream binds at most ONE Lark group: in that group the bot only acts when @mentioned,
 * messages land in the Workstream chat marked "from Lark", and replies go back to the group.
 */
export function LarkBoundGroupSection({ connector: c }: { connector: Connector }): React.JSX.Element {
  const bindMutation = useBindWorkstreamChat(c.botId);
  const unbindMutation = useUnbindWorkstreamChat(c.botId);
  const mutating = bindMutation.isPending || unbindMutation.isPending;
  const canManage = c.canManage !== false;
  const region = c.lark?.domain ?? "feishu";
  const cloud = larkRegionLabel(region);
  const appId = c.lark?.appId ?? "";
  const boundId = c.lark?.boundGroupId?.trim() ?? "";
  const boundName = c.lark?.boundGroupName?.trim() ?? "";
  const [manualId, setManualId] = React.useState("");
  const [manualErr, setManualErr] = React.useState("");

  const groupsQuery = useConnectorGroups(c.id, canManage && c.enabled);
  const fetchedGroups = groupsQuery.data ?? [];
  const groupsErr = groupsQuery.error as (Error & { code?: string }) | null;
  const missingScope =
    Boolean(groupsErr) &&
    (groupsErr?.code === "missing_scope" ||
      groupsErr?.message?.includes("im:chat:readonly") ||
      groupsErr?.message?.includes("missing_scope"));

  // Always show the currently bound group first (even if pasted manually or while scope is missing).
  const displayGroups: ChatGroup[] = React.useMemo(() => {
    const out: ChatGroup[] = [];
    const matchedBound = boundId ? fetchedGroups.find((g) => g.chatId === boundId) : undefined;
    if (boundId) {
      out.push(matchedBound ?? { chatId: boundId, name: boundName || boundId });
    }
    for (const g of fetchedGroups) {
      if (g.chatId !== boundId) out.push(g);
    }
    return out;
  }, [boundId, boundName, fetchedGroups]);

  const bindGroup = (chatId: string, name?: string) => {
    bindMutation.mutate(
      {
        connectorId: c.id,
        externalChatId: chatId,
        externalChatName: name?.trim() ?? "",
      },
      {
        onSuccess: (res) => {
          setManualId("");
          setManualErr("");
          toast.success(`Bound to ${res.name || name?.trim() || chatId}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const unbindGroup = () => {
    unbindMutation.mutate(undefined, {
      onSuccess: () => {
        toast.success("Unbound Lark group");
      },
      onError: (err) => toast.error(err.message),
    });
  };

  const submitManual = (e: React.FormEvent) => {
    e.preventDefault();
    const res = validateLarkGroupId(manualId);
    if (!res.ok) {
      setManualErr(res.error);
      return;
    }
    setManualErr("");
    const matched = fetchedGroups.find((g) => g.chatId === res.chatId);
    bindGroup(res.chatId, matched?.name);
  };

  return (
    <section aria-label="Bound group" data-slot="lark-bound-group" className="flex flex-col">
      <div className="flex items-center justify-between gap-2 px-4 pt-3">
        <h3 className="text-micro font-medium text-muted-foreground-2">Bound group</h3>
        {canManage && c.enabled && (
          <IconButton
            type="button"
            variant="ghost"
            size="icon-xs"
            label="Refresh groups"
            disabled={groupsQuery.isFetching}
            onClick={() => void groupsQuery.refetch()}
            className="text-muted-foreground-2 hover:text-foreground"
          >
            <RefreshCw className={cn("size-3.5", groupsQuery.isFetching && "animate-spin")} />
          </IconButton>
        )}
      </div>

      <div className="flex flex-col gap-2.5 px-4 pt-1 pb-3">
        <p className="text-caption text-muted-foreground-2">
          Bind one {cloud} group; replies only to @mentions.
        </p>

        {!canManage ? (
          boundId ? (
            <div className="flex items-center justify-between gap-2.5 rounded-md border-[0.5px] border-border-1 bg-secondary/45 px-2.5 py-2">
              <span className="flex min-w-0 items-center gap-2">
                <span className="grid size-6 shrink-0 place-items-center rounded-md bg-secondary text-muted-foreground-2">
                  <Users className="size-3.5" />
                </span>
                <span className="flex min-w-0 flex-col">
                  <span className="truncate text-label font-medium text-foreground">
                    {boundName || boundId}
                  </span>
                  <span className="truncate font-mono text-[11px] text-muted-foreground-3">
                    {boundId}
                  </span>
                </span>
              </span>
              <Check className="size-3.5 shrink-0 text-foreground" aria-label="Bound" />
            </div>
          ) : (
            <p className="text-caption text-muted-foreground-3">
              No {cloud} group bound yet.
            </p>
          )
        ) : !c.enabled ? (
          <p className="text-caption text-muted-foreground-3">
            Resume this bot to list its {cloud} groups.
          </p>
        ) : groupsQuery.isLoading && displayGroups.length === 0 ? (
          <GroupListSkeleton />
        ) : (
          <>
            {displayGroups.length > 0 ? (
              <ul data-slot="lark-group-list" className="flex max-h-48 flex-col gap-1 overflow-y-auto">
                {displayGroups.map((g: ChatGroup) => {
                  const selected = g.chatId === boundId;
                  return (
                    <li
                      key={g.chatId}
                      className={cn(
                        "flex items-center justify-between gap-2.5 rounded-md border-[0.5px] px-2.5 py-1.5 transition-colors",
                        selected
                          ? "border-border-2 bg-secondary/60 text-foreground"
                          : "border-transparent hover:border-border-1 hover:bg-secondary/35",
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        {g.avatarUrl ? (
                          <img
                            src={g.avatarUrl}
                            alt=""
                            className="size-6 shrink-0 rounded-md object-cover"
                          />
                        ) : (
                          <span className="grid size-6 shrink-0 place-items-center rounded-md bg-secondary text-muted-foreground-2">
                            <Users className="size-3.5" />
                          </span>
                        )}
                        <span className="flex min-w-0 flex-col">
                          <span className="truncate text-label font-medium text-foreground">
                            {g.name || g.chatId}
                          </span>
                          <span className="truncate font-mono text-[11px] text-muted-foreground-3">
                            {g.chatId}
                          </span>
                        </span>
                      </span>
                      {selected ? (
                        <span className="flex shrink-0 items-center gap-1">
                          <Check className="size-3.5 text-foreground" aria-label="Bound" />
                          <IconButton
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            label="Unbind group"
                            disabled={mutating}
                            onClick={unbindGroup}
                            className="text-muted-foreground-3 hover:text-foreground"
                          >
                            <Unlink className="size-3" />
                          </IconButton>
                        </span>
                      ) : (
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          disabled={mutating}
                          onClick={() => bindGroup(g.chatId, g.name)}
                          className="shrink-0 text-muted-foreground-1 hover:text-foreground"
                        >
                          Bind
                        </Button>
                      )}
                    </li>
                  );
                })}
              </ul>
            ) : missingScope ? (
              <p className="text-caption text-muted-foreground-2">
                Grant{" "}
                {appId ? (
                  <a
                    href={larkScopeGrantUrl(region, appId)}
                    target="_blank"
                    rel="noreferrer"
                    className="font-mono text-[11px] text-foreground underline-offset-4 hover:underline"
                  >
                    im:chat:readonly
                  </a>
                ) : (
                  <code className="font-mono text-[11px] text-foreground">im:chat:readonly</code>
                )}{" "}
                to list groups, or paste an ID below.
              </p>
            ) : groupsQuery.error ? (
              <p className="text-caption text-muted-foreground-2">
                Couldn’t load groups — refresh or paste an ID below.
              </p>
            ) : (
              <p className="text-caption text-muted-foreground-3">
                Add the bot to a {cloud} group, then refresh.
              </p>
            )}

            <form onSubmit={submitManual} className="flex items-center gap-1.5 pt-0.5">
              <Input
                value={manualId}
                onChange={(e) => {
                  setManualId(e.target.value);
                  if (manualErr) setManualErr("");
                }}
                placeholder="Or paste group ID (oc_…)"
                aria-label="Lark group chat ID"
                className="h-7 flex-1 font-mono text-caption"
              />
              <Button
                type="submit"
                variant="outline"
                size="xs"
                disabled={mutating || !manualId.trim()}
              >
                {bindMutation.isPending ? "Binding…" : "Bind"}
              </Button>
            </form>
            {manualErr && (
              <p role="alert" className="text-caption text-destructive">
                {manualErr}
              </p>
            )}
          </>
        )}
      </div>
    </section>
  );
}

function GroupListSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden="true" className="flex flex-col gap-1.5">
      {[0, 1].map((i) => (
        <div key={i} className="flex items-center gap-2.5 px-2.5 py-2">
          <Skeleton className="size-6 rounded-md" />
          <div className="flex flex-1 flex-col gap-1">
            <Skeleton className="h-3.5 w-32 rounded-[3px]" />
            <Skeleton className="h-2.5 w-24 rounded-[3px]" />
          </div>
        </div>
      ))}
    </div>
  );
}

/**
 * Compact right-pane Overview card for a Workstream's bound Lark group (TON-229).
 * Matches the flat hairline footprint of BotMessagingSummary with zero layout shift on load.
 */
export function WorkstreamLarkCard({
  workstreamId,
  onManage,
}: {
  workstreamId: string;
  onManage?: () => void;
}): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const summary = workstreamLarkSummary(connectorsQuery.data ?? [], workstreamId);
  const view = summary.phase ? larkConnectionView(summary.phase) : undefined;
  const busy = summary.phase === "waiting" || summary.phase === "connecting";

  const openManage = () => {
    if (onManage) {
      onManage();
      return;
    }
    openCaptainSettings(workstreamId, "integrations");
  };

  return (
    <section
      data-slot="workstream-lark-card"
      className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <div className="flex items-center justify-between pb-1">
        <span className="text-micro font-medium text-muted-foreground-1">Lark group</span>
        {summary.boundGroupId && (
          <span className="text-[11px] text-muted-foreground-3">@mention only</span>
        )}
      </div>
      {connectorsQuery.isLoading ? (
        <div className="flex min-h-9 items-center justify-between gap-3 py-1.5" aria-hidden="true">
          <Skeleton className="h-3.5 w-20 rounded-[3px]" />
          <Skeleton className="h-3.5 w-28 rounded-[3px]" />
        </div>
      ) : (
        <Button variant="ghost"
          type="button"
          onClick={openManage}
          aria-label={
            summary.boundGroupId
              ? `Lark group: ${summary.boundGroupName || summary.boundGroupId}. Manage`
              : `Lark group: ${summary.statusText}`
          }
          className="group -mx-1.5 flex min-h-9 cursor-pointer items-center justify-between gap-3 rounded-md px-1.5 py-1.5 text-left transition-colors outline-none hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <span className="flex min-w-0 items-center gap-2">
            <LarkLogo size={14} className="shrink-0" />
            <span className="truncate text-caption font-medium text-foreground">
              {summary.boundGroupId ? summary.boundGroupName || summary.boundGroupId : "Lark"}
            </span>
          </span>
          <span className="flex min-w-0 shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            {summary.connector && view && summary.phase ? (
              <>
                {busy ? (
                  <DotGridLoader size={8} className="shrink-0" />
                ) : (
                  <StatusDot tone={summary.boundGroupId ? view.tone : "busy"} />
                )}
                <span className={cn("max-w-[140px] truncate", summary.phase === "error" && "text-destructive")}>
                  {summary.boundGroupId
                    ? summary.phase === "connected"
                      ? "Bound"
                      : view.label
                    : summary.statusText}
                </span>
              </>
            ) : (
              <span className="text-foreground">Bind group</span>
            )}
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 transition-transform group-hover:translate-x-0.5" />
          </span>
        </Button>
      )}
    </section>
  );
}

/**
 * Workstream Overview "Chat group" slot card (TON-229 seam registered via
 * `registerWorkstreamChatCard` in `workstream-overview.tsx`).
 * Displays the single bound Lark group with live status and opens Workstream Settings › Integrations
 * (in single-group mode) to connect a bot, pick/change the bound group, or unbind.
 */
export function WorkstreamLarkOverviewCard({
  workstream,
  className,
}: {
  workstream: WorkstreamDetail;
  className?: string;
}): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const summary = workstreamLarkSummary(connectorsQuery.data ?? [], workstream.id);
  const view = summary.phase ? larkConnectionView(summary.phase) : undefined;
  const busy = summary.phase === "waiting" || summary.phase === "connecting";

  const hasConnectors = connectorsQuery.data !== undefined;
  const boundId = hasConnectors
    ? summary.boundGroupId || ""
    : workstream.chat?.externalChatId?.trim() || "";
  const boundName = hasConnectors
    ? summary.boundGroupName ||
      (boundId && workstream.chat?.externalChatId === boundId ? workstream.chat?.name?.trim() || "" : "")
    : workstream.chat?.name?.trim() || "";
  const hasBot = hasConnectors ? Boolean(summary.connector) : Boolean(workstream.chat?.connectorId);
  const label = boundName || boundId;
  const actionLabel = boundId ? "Manage" : hasBot ? "Pick group" : "Bind";

  return (
    <section
      data-section="workstream-chat"
      data-slot="workstream-lark-overview-card"
      className={cn(
        "flex flex-col gap-2 rounded-xl border-[0.5px] border-border-1 bg-card px-3 py-2.5",
        className,
      )}
    >
      <div className="flex h-6 items-center justify-between gap-2">
        <span className="text-micro font-medium text-muted-foreground-2">Chat group</span>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          onClick={() => openCaptainSettings(workstream.id, "integrations")}
          className="h-6 px-2 text-micro text-muted-foreground-1 hover:text-foreground"
        >
          {actionLabel}
        </Button>
      </div>
      {connectorsQuery.isLoading && !workstream.chat?.externalChatId ? (
        <div className="flex h-6 items-center gap-2" aria-hidden="true">
          <Skeleton className="size-4 rounded-[3px]" />
          <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        </div>
      ) : (
        <Button variant="ghost"
          type="button"
          onClick={() => openCaptainSettings(workstream.id, "integrations")}
          aria-label={label ? `Lark group: ${label}. Manage` : `Lark group: ${actionLabel}`}
          className="group -mx-1.5 flex min-h-7 cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1 text-left transition-colors outline-none hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <span className="flex min-w-0 items-center gap-2">
            <LarkLogo size={14} className="shrink-0" aria-hidden="true" />
            <span className="truncate text-caption font-medium text-foreground">
              {label || (hasBot ? summary.connector?.lark?.botName || workstream.chat?.botName || "Lark bot connected" : "Lark group · not connected")}
            </span>
          </span>
          <span className="flex min-w-0 shrink-0 items-center gap-1.5 text-micro text-muted-foreground-2">
            {hasBot && view && summary.phase ? (
              <>
                {busy ? (
                  <DotGridLoader size={8} className="shrink-0" />
                ) : (
                  <StatusDot tone={boundId ? view.tone : "busy"} />
                )}
                <span className={cn("max-w-[110px] truncate", summary.phase === "error" && "text-destructive")}>
                  {boundId ? (summary.phase === "connected" ? "@mention" : view.label) : "No group"}
                </span>
              </>
            ) : null}
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 transition-transform group-hover:translate-x-0.5" />
          </span>
        </Button>
      )}
      <p className="text-micro text-muted-foreground-3">
        {boundId
          ? "Answers only when @mentioned in this Lark group; messages land here marked from Lark and replies go back."
          : "Bind one Lark group. @mentions in that group land here marked from Lark and replies go back."}
      </p>
    </section>
  );
}

registerWorkstreamChatCard(WorkstreamLarkOverviewCard);
