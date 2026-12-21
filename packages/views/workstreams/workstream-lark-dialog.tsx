import * as React from "react";
import { Check, RefreshCw, Unlink, Users } from "lucide-react";
import {
  isWorkstream,
  useBindWorkstreamChat,
  useConnectorGroups,
  useConnectors,
  useUnbindWorkstreamChat,
  useWorkstream,
  type ChatGroup,
  type Thread,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  LarkLogo,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { StatusDot } from "../settings/settings-page-header";
import { validateLarkGroupId } from "../settings/connectors/lark-bound-group";
import {
  larkConnectionPhase,
  larkConnectionView,
  larkRegionLabel,
  larkScopeGrantUrl,
  workstreamsLarkConnector,
} from "../settings/connectors/lark-integration-model";

/**
 * Tiny Lark mark rendered next to a workstream's title in the TopBar when it is bound to a Lark
 * group (TON-242). Renders nothing when unbound or not a workstream.
 */
export function WorkstreamTitleLarkMark({
  thread,
}: {
  thread?: Thread;
}): React.JSX.Element | null {
  const workstream = isWorkstream(thread);
  const query = useWorkstream(workstream ? thread?.id : undefined, {
    enabled: workstream,
    staleTime: 10_000,
  });
  const boundId = query.data?.chat?.externalChatId?.trim();
  if (!workstream || !boundId) return null;
  const boundName = query.data?.chat?.name?.trim() || boundId;
  return (
    <span
      data-slot="workstream-title-lark-mark"
      title={`Bound to Lark group: ${boundName}`}
      aria-label={`Bound to Lark group: ${boundName}`}
      className="inline-flex shrink-0 items-center"
    >
      <LarkLogo size={12} aria-hidden="true" />
    </span>
  );
}

/**
 * Dialog opened from a workstream's header `⋯` menu ("Bind a Lark group…" / "Lark group: <name>").
 * Lists existing Lark groups the workspace Workstreams Lark bot belongs to and enforces the 1:1
 * workstream <-> group rule (TON-242). Never creates new Lark groups.
 */
export function WorkstreamLarkGroupDialog({
  workstreamId,
  workstreamName,
  open,
  onOpenChange,
}: {
  workstreamId: string;
  workstreamName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        data-slot="workstream-lark-dialog"
        className="gap-4 sm:max-w-md flat-overlay"
      >
        <DialogHeader>
          <DialogTitle>Lark group</DialogTitle>
          <DialogDescription>
            Bind one existing Lark group to {workstreamName}. @mentions in that group reach this
            workstream and replies go back.
          </DialogDescription>
        </DialogHeader>
        {open && (
          <WorkstreamLarkGroupPicker
            workstreamId={workstreamId}
            onNavigateToWorkstreams={() => onOpenChange(false)}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

/** Captain Settings › Integrations pane for a Workstream (same workspace-bot picker, no per-workstream bot). */
export function WorkstreamLarkSettingsPane({
  workstreamId,
  workstreamName,
  onCloseSettings,
}: {
  workstreamId: string;
  workstreamName: string;
  onCloseSettings?: () => void;
}): React.JSX.Element {
  return (
    <section
      data-slot="workstream-lark-settings-pane"
      className="flex flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4"
    >
      <div className="flex flex-col gap-0.5">
        <h3 className="text-label font-medium text-foreground">Lark group</h3>
        <p className="text-caption text-muted-foreground-2">
          Bind one existing Lark group to {workstreamName} using the workspace Lark bot.
        </p>
      </div>
      <WorkstreamLarkGroupPicker
        workstreamId={workstreamId}
        onNavigateToWorkstreams={onCloseSettings}
      />
    </section>
  );
}

export function WorkstreamLarkGroupPicker({
  workstreamId,
  onNavigateToWorkstreams,
}: {
  workstreamId: string;
  onNavigateToWorkstreams?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const wsQuery = useWorkstream(workstreamId);
  const connectorsQuery = useConnectors();
  const wsBot = workstreamsLarkConnector(connectorsQuery.data ?? []);
  const bindMutation = useBindWorkstreamChat(workstreamId);
  const unbindMutation = useUnbindWorkstreamChat(workstreamId);
  const mutating = bindMutation.isPending || unbindMutation.isPending;

  const canManage = wsQuery.data?.canManageMembers ?? true;
  const canBrowseGroups = wsBot ? wsBot.canManage !== false : false;
  const boundId = wsQuery.data?.chat?.externalChatId?.trim() ?? "";
  const boundName = wsQuery.data?.chat?.name?.trim() ?? "";

  const [manualId, setManualId] = React.useState("");
  const [manualErr, setManualErr] = React.useState("");

  const groupsQuery = useConnectorGroups(
    wsBot?.id,
    Boolean(wsBot && wsBot.enabled && canManage && canBrowseGroups),
  );
  const fetchedGroups = groupsQuery.data ?? [];
  const groupsErr = groupsQuery.error as (Error & { code?: string }) | null;
  const missingScope =
    Boolean(groupsErr) &&
    (groupsErr?.code === "missing_scope" ||
      groupsErr?.message?.includes("im:chat:readonly") ||
      groupsErr?.message?.includes("missing_scope"));

  const [groupFilter, setGroupFilter] = React.useState("");
  const boundGroup = React.useMemo<ChatGroup | undefined>(() => {
    if (!boundId) return undefined;
    return fetchedGroups.find((g) => g.chatId === boundId) ?? {
      chatId: boundId,
      name: boundName || boundId,
      bound: true,
      boundWorkstreamId: workstreamId,
    };
  }, [boundId, boundName, fetchedGroups, workstreamId]);
  const availableGroups = React.useMemo(
    () => fetchedGroups
      .filter((g) => g.chatId !== boundId && !g.bound)
      .sort((a, b) => (a.name || a.chatId).localeCompare(b.name || b.chatId, undefined, { sensitivity: "base" })),
    [boundId, fetchedGroups],
  );
  const elsewhereGroups = React.useMemo(
    () => fetchedGroups
      .filter((g) => g.chatId !== boundId && g.bound)
      .sort((a, b) => (a.name || a.chatId).localeCompare(b.name || b.chatId, undefined, { sensitivity: "base" })),
    [boundId, fetchedGroups],
  );
  const searchableGroups = availableGroups.length + elsewhereGroups.length;
  const visibleAvailableGroups = React.useMemo(() => {
    const needle = groupFilter.trim().toLocaleLowerCase();
    if (!needle) return availableGroups;
    return availableGroups.filter((g) => `${g.name} ${g.chatId}`.toLocaleLowerCase().includes(needle));
  }, [availableGroups, groupFilter]);
  const visibleElsewhereGroups = React.useMemo(() => {
    const needle = groupFilter.trim().toLocaleLowerCase();
    if (!needle) return elsewhereGroups;
    return elsewhereGroups.filter((g) => `${g.name} ${g.chatId}`.toLocaleLowerCase().includes(needle));
  }, [elsewhereGroups, groupFilter]);
  const noFilteredGroups = Boolean(groupFilter.trim()) && visibleAvailableGroups.length === 0 && visibleElsewhereGroups.length === 0;

  const goToWorkstreams = () => {
    onNavigateToWorkstreams?.();
    nav.push("/workstreams");
  };

  if (connectorsQuery.isLoading && !wsBot) {
    return (
      <div aria-hidden="true" className="flex flex-col gap-2">
        <Skeleton className="h-9 w-full rounded-md" />
        <Skeleton className="h-9 w-full rounded-md" />
      </div>
    );
  }

  if (!wsBot) {
    return (
      <div data-slot="workstream-lark-no-bot" className="flex flex-col gap-3">
        <p className="text-caption text-muted-foreground-2">
          No workspace Lark bot is connected yet. Connect one on the Workstreams page, add it to an
          existing Lark group, then bind it here.
        </p>
        <div className="flex justify-end">
          <Button type="button" variant="outline" size="sm" onClick={goToWorkstreams}>
            Go to Workstreams
          </Button>
        </div>
      </div>
    );
  }

  const region = wsBot.lark?.domain ?? "feishu";
  const cloud = larkRegionLabel(region);
  const appId = wsBot.lark?.appId ?? "";
  const botName = wsBot.lark?.botName || wsBot.name || "Lark bot";
  const phase = larkConnectionPhase(wsBot);
  const view = larkConnectionView(phase);
  const busy = phase === "waiting" || phase === "connecting";

  const bindGroup = (chatId: string, name?: string) => {
    bindMutation.mutate(
      {
        connectorId: wsBot.id,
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
      onSuccess: () => toast.success("Unbound Lark group"),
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
    <div data-slot="workstream-lark-picker" className="flex flex-col gap-3">
      {/* Workspace bot status strip */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border-[0.5px] border-border-1 bg-section/60 px-3 py-2 text-caption">
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <LarkLogo size={14} className="shrink-0" aria-hidden="true" />
          <span className="truncate font-medium text-foreground">{botName}</span>
          <span className="inline-flex shrink-0 items-center gap-1 text-micro text-muted-foreground-2">
            {busy ? <DotGridLoader size={8} /> : <StatusDot tone={view.tone} />}
            {view.label}
          </span>
        </span>
        <span className="flex shrink-0 items-center gap-1 max-sm:basis-full max-sm:justify-end">
          {!groupsQuery.isLoading && !groupsQuery.error && canBrowseGroups && wsBot.enabled && (
            <span className="text-micro tabular-nums text-muted-foreground-3">
              {fetchedGroups.length === 0
                ? "0 groups"
                : `${fetchedGroups.length} ${fetchedGroups.length === 1 ? "group" : "groups"} · ${availableGroups.length} available`}
            </span>
          )}
          {canManage && canBrowseGroups && wsBot.enabled && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Refresh groups"
              disabled={groupsQuery.isFetching}
              onClick={() => void groupsQuery.refetch()}
              className="text-muted-foreground-2 hover:text-foreground"
            >
              <RefreshCw className={cn("size-3.5", groupsQuery.isFetching && "animate-spin")} />
            </Button>
          )}
        </span>
      </div>

      {!canManage ? (
        boundId ? (
          <div className="flex items-center justify-between gap-2 rounded-md border-[0.5px] border-border-1 bg-secondary/45 px-3 py-2">
            <span className="flex min-w-0 items-center gap-2">
              <Users className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
              <span className="truncate text-caption font-medium text-foreground">
                {boundName || boundId}
              </span>
            </span>
            <Check className="size-3.5 shrink-0 text-foreground" aria-label="Bound" />
          </div>
        ) : (
          <p className="text-caption text-muted-foreground-2">
            No {cloud} group bound yet. Ask this workstream’s owner or a workspace admin to bind one.
          </p>
        )
      ) : !wsBot.enabled ? (
        <div className="flex flex-col gap-2">
          <p className="text-caption text-muted-foreground-2">
            The workspace Lark bot is paused. Resume it on the Workstreams page to list groups.
          </p>
          <div className="flex justify-end gap-2">
            {boundId && (
              <Button type="button" variant="ghost" size="sm" disabled={mutating} onClick={unbindGroup}>
                Unbind
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" onClick={goToWorkstreams}>
              Go to Workstreams
            </Button>
          </div>
        </div>
      ) : groupsQuery.isLoading && fetchedGroups.length === 0 && !boundGroup ? (
        <div aria-hidden="true" className="flex flex-col gap-1.5">
          {[0, 1].map((i) => (
            <div key={i} className="flex items-center gap-2.5 px-2 py-2">
              <Skeleton className="size-6 rounded-md" />
              <div className="flex flex-1 flex-col gap-1">
                <Skeleton className="h-3.5 w-32 rounded-[3px]" />
                <Skeleton className="h-2.5 w-24 rounded-[3px]" />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <>
          {fetchedGroups.length > 0 || boundGroup ? (
            <>
              {searchableGroups >= 5 && (
                <Input value={groupFilter} onChange={(e) => setGroupFilter(e.target.value)} placeholder="Filter groups…" aria-label="Filter Lark groups" className="h-7 text-caption" />
              )}
              <div data-slot="lark-group-list" className="flex max-h-72 flex-col gap-3 overflow-y-auto">
              {boundGroup && (
                <GroupSection title="Bound to this workstream" count={1}>
                  <GroupRow group={boundGroup} action={
                    <span className="flex shrink-0 items-center gap-1">
                      <Check className="size-3.5 text-foreground" aria-label="Bound" />
                      <Button type="button" variant="ghost" size="xs" disabled={mutating} onClick={unbindGroup} className="text-muted-foreground-2 hover:text-foreground">
                        <Unlink className="size-3" aria-hidden="true" /> Unbind
                      </Button>
                    </span>
                  } highlighted />
                </GroupSection>
              )}
              <GroupSection title="Available" count={availableGroups.length} subtitle="Not bound to any workstream">
                {visibleAvailableGroups.length > 0 ? visibleAvailableGroups.map((g) => (
                  <GroupRow key={g.chatId} group={g} action={<Button type="button" variant="outline" size="xs" disabled={mutating} onClick={() => bindGroup(g.chatId, g.name)}>Bind</Button>} />
                )) : noFilteredGroups ? null : <p className="px-2 text-caption text-muted-foreground-2">{groupFilter.trim() ? "No available groups match this filter." : availableGroups.length === 0 && elsewhereGroups.length > 0 ? `No unbound groups left — add ${botName} to another ${cloud} group to bind it here.` : "No available groups."}</p>}
              </GroupSection>
              {visibleElsewhereGroups.length > 0 && (
                <GroupSection title="Bound to other workstreams" count={visibleElsewhereGroups.length} muted>
                  {visibleElsewhereGroups.map((g) => <GroupRow key={g.chatId} group={g} muted action={<span className="shrink-0 text-micro text-muted-foreground-3">In use</span>} />)}
                </GroupSection>
              )}
              {groupFilter.trim() && visibleAvailableGroups.length === 0 && visibleElsewhereGroups.length === 0 && (
                <p className="px-2 text-caption text-muted-foreground-2">No groups match this filter.</p>
              )}
              </div>
            </>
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
              to list groups, or paste an existing group ID below.
            </p>
          ) : groupsQuery.error ? (
            <p className="text-caption text-muted-foreground-2">
              Couldn’t load groups — refresh or paste an existing group ID below.
            </p>
          ) : !canBrowseGroups ? (
            <p className="text-caption text-muted-foreground-2">
              Paste your {cloud} group ID (<code className="font-mono text-[11px] text-foreground">oc_…</code>) below, or ask a workspace admin to browse the bot’s groups.
            </p>
          ) : (
            <p className="text-caption text-muted-foreground-2">
              {fetchedGroups.length === 0 ? `${botName} isn’t in any ${cloud} groups yet. Add ${botName} to an existing group — it will appear here automatically, or click refresh.` : `Add ${botName} to an existing ${cloud} group, then click refresh.`}
            </p>
          )}

          <form onSubmit={submitManual} className="flex items-center gap-1.5 pt-1">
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
  );
}

function GroupSection({
  title,
  count,
  subtitle,
  muted,
  children,
}: {
  title: string;
  count: number;
  subtitle?: string;
  muted?: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <section className={cn("flex flex-col gap-1.5", muted && "opacity-75")}>
      <div className="flex items-baseline justify-between gap-2 px-1">
        <div className="flex min-w-0 items-baseline gap-1.5">
          <h4 className="text-micro font-medium uppercase tracking-[0.08em] text-muted-foreground-2">{title} · {count}</h4>
          {subtitle && <span className="truncate text-micro text-muted-foreground-3">{subtitle}</span>}
        </div>
      </div>
      <div className="flex flex-col gap-1">{children}</div>
    </section>
  );
}

function GroupRow({
  group,
  action,
  highlighted,
  muted,
}: {
  group: ChatGroup;
  action: React.ReactNode;
  highlighted?: boolean;
  muted?: boolean;
}): React.JSX.Element {
  return (
    <div className={cn("flex items-center justify-between gap-2.5 rounded-md border-[0.5px] border-transparent px-2.5 py-2", highlighted && "border-border-2 bg-secondary/60", !highlighted && !muted && "hover:border-border-1 hover:bg-secondary/35")}>
      <span className="flex min-w-0 items-center gap-2">
        {group.avatarUrl ? <img src={group.avatarUrl} alt="" className="size-6 shrink-0 rounded-md object-cover" /> : <span className="grid size-6 shrink-0 place-items-center rounded-md bg-secondary text-muted-foreground-2"><Users className="size-3.5" aria-hidden="true" /></span>}
        <span className="flex min-w-0 flex-col">
          <span className="truncate text-label font-medium text-foreground">{group.name || group.chatId}</span>
          <span className={cn("truncate text-micro text-muted-foreground-3", (!group.bound || highlighted) && "font-mono")}>
            {highlighted ? group.chatId : group.bound && group.boundWorkstreamName ? `Bound to ${group.boundWorkstreamName}` : group.bound ? "Bound to another workstream" : group.chatId}
          </span>
        </span>
      </span>
      {action}
    </div>
  );
}
