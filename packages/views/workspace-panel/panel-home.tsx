import * as React from "react";
import { AlertCircle, Globe, MessageCircle, Monitor, Plus, Search, Server, SquareTerminal } from "lucide-react";
import {
  useAutomations, useCaptainCrew, useCore, useIssues, useMachines, useWakeMachine,
  type PullRequestInfo, type Thread, type ThreadStreamState,
} from "@ton618/core";
import { Button, Pressable, toast } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { isMachineAsleep, machineStatusMeta, resolveDisplayStatus } from "../machines/machine-model";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import { collectThreadTasks } from "../thread/transcript-model";
import { botOverviewSections, isThreadAwaitingOwner } from "./issue-model";
import { useCaptainOutcomes, useOutcomeDecisions } from "./outcomes-tab";
import { panelAddMenuEntries, type PanelAddMenuInput, type PanelAddMenuPage } from "./panel-add-menu-model";
import { PanelHomeOutcomeList } from "./panel-home-outcomes";
import { PanelHomeSection } from "./panel-home-section";
import { PanelSearch } from "./panel-search";
import { dynamicTabLabel, type PanelSearchItem, type SearchScope } from "./panel-search-model";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PANEL_HOME_LAYOUT } from "./section-bar";
import type { DocumentKind, DocumentTabId } from "./document-tab-ids";
import { PanelHomeRecent } from "./panel-home-recent";
import { TAB_META } from "./panel-tab-meta";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

const META = {
  ...TAB_META,
  browser: { label: "Browser", ariaLabel: "Browser", Icon: Globe },
  shell: { label: "Terminal", ariaLabel: "Terminal", Icon: SquareTerminal },
  preview: { label: "Preview", ariaLabel: "Preview", Icon: Globe },
  desktop: { label: "Desktop", ariaLabel: "Desktop", Icon: Monitor },
  thread: { label: "Thread", ariaLabel: "New side thread", Icon: Plus },
  threads: { label: "Threads", ariaLabel: "Threads", Icon: MessageCircle },
  devices: { label: "Devices", ariaLabel: "Devices", Icon: Server },
  views: { label: "Everything else", ariaLabel: "Everything else", Icon: Search },
};

const NOT_HERE: Partial<Record<string, string>> = {
  browser: "The browser needs the desktop app",
  shell: "No terminal on this computer",
};

/** The tools in one row (TON-609). */
const TOOL_ITEMS = ["browser", "shell", "files", "thread"] as const;

/** Everything else, always in the same place (TON-609). */
const MORE_ITEMS = [
  "threads",
  "devices",
  "prs",
  "issues",
  "setup",
  "automations",
  "drive",
  "memory",
  "overview",
  "outcomes",
  "views",
] as const;

interface PanelHomeProps extends Omit<PanelAddMenuInput, "visibleTabs" | "subagentCount" | "openPRCount"> {
  visibleTabs: readonly WorkspacePanelTabId[];
  threadId: string;
  thread?: Thread;
  stream?: ThreadStreamState;
  machineId?: string;
  prs: readonly PullRequestInfo[];
  canEdit: boolean;
  pending?: { label: string; onJump?: () => void } | null;
  onOpen: (page: PanelAddMenuPage) => void;
  onSelect: (tab: WorkspacePanelTabId) => void;
  onOutcome: (ref?: string) => void;
  onNewThread?: () => void;
  /** Files opened lately, newest first. */
  recent?: readonly DocumentTabId[];
  onOpenDocument: (kind: DocumentKind, path: string) => void;
}

function Attention({ captainId, onOpen }: { captainId: string; onOpen: () => void }) {
  const crew = useCaptainCrew(captainId, { refetchInterval: 5_000 });
  const issues = useIssues({ captainId, limit: 250 });
  const automations = useAutomations({ captainId });
  const decisions = useOutcomeDecisions(captainId);
  const { needsYouIssues, needsYouThreads } = botOverviewSections(issues.data ?? [], crew.data ?? []);
  const count = needsYouIssues.length + needsYouThreads.length + decisions.length +
    (automations.data ?? []).filter((a) => a.approval === "pending").length;
  return count ? <Notice label={`Needs you · ${count}`} onOpen={onOpen} /> : null;
}

function Notice({ label, onOpen }: { label: string; onOpen: () => void }) {
  return (
    <Pressable
      onClick={onOpen}
      className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[12.5px] font-medium text-foreground transition-colors duration-100 hover:bg-secondary"
    >
      <AlertCircle className="size-4 shrink-0 text-foreground/80" strokeWidth={1.6} aria-hidden />
      <span className="truncate">{label}</span>
    </Pressable>
  );
}

function BoundMachine({ machineId, targetId, canEdit }: { machineId?: string; targetId?: string; canEdit: boolean }) {
  const machines = useMachines();
  const wake = useWakeMachine();
  const machine = machines.data?.find((m) => machineId ? m.id === machineId : targetId && m.targetId === targetId);
  if (!machine) return null;
  const status = resolveDisplayStatus(machine);
  return (
    <div className="flex h-8 items-center gap-2 px-2 text-caption text-muted-foreground-2">
      <Server aria-hidden strokeWidth={1.6} className="size-4 shrink-0 text-muted-foreground-2" />
      <span className="min-w-0 flex-1 truncate">{machine.name}</span>
      {canEdit && (isMachineAsleep(status) || status === "error") ? (
        <Button variant="ghost" size="xs" disabled={wake.isPending} onClick={() => wake.mutate(machine.id, {
          onSuccess: () => toast.success(`Waking ${machine.name}`),
          onError: (err) => toast.error(err.message),
        })}>Wake</Button>
      ) : machineStatusMeta(machine).label}
    </div>
  );
}

/** The page behind "+": search, the tools in one row, recent files and threads, open goals, then More (TON-609, TON-623). */
export function PanelHome(props: PanelHomeProps) {
  const { threadId, thread, isBot, stream, prs, onOpen, onNewThread, pending } = props;
  const nav = useNavigation();
  const { queryClient } = useCore();
  const [scope, setScope] = React.useState<SearchScope>("all");
  const subagentCount = React.useMemo(() => collapseSubagentLineages(
    collectThreadTasks(stream).filter((entry) => entry.task.kind === "subagent"),
  ).length, [stream]);
  const entries = panelAddMenuEntries({
    ...props,
    subagentCount,
    openPRCount: prs.filter((pr) => ["open", "draft"].includes(effectivePullRequestState(pr))).length,
  });
  const counts = new Map<keyof typeof META, number>();
  const actions = new Map<keyof typeof META, () => void>();
  for (const { id, count } of entries) {
    actions.set(id, () => onOpen(id));
    if (count && count > 0) counts.set(id, count);
  }
  if (actions.has("outcomes")) actions.set("outcomes", () => props.onOutcome());
  if (props.browserAvailable) actions.set("browser", () => onOpen("browser"));
  if (onNewThread) actions.set("thread", () => onNewThread());
  actions.set("overview", () => onOpen("overview"));
  actions.set("threads", () => setScope("threads"));
  actions.set("devices", () => nav.push("/devices"));
  actions.set("views", () => setScope("views"));

  const canShowOutcomes = Boolean(isBot && actions.has("outcomes"));
  const outcomes = useCaptainOutcomes(threadId, canShowOutcomes, false);
  const showOutcomesSection =
    canShowOutcomes &&
    !(outcomes.query.error && !outcomes.query.data) &&
    (outcomes.query.isLoading || outcomes.open.length > 0);

  const views: PanelSearchItem[] = entries.map(({ id, count, open }) => ({
    key: id, label: META[id].label, detail: [count, open && "Open"].filter(Boolean).join(" · "), open: actions.get(id)!,
  }));
  for (const id of ["overview", "devices", "thread", "browser"] as const) {
    const open = actions.get(id);
    if (open && !views.some((v) => v.key === id)) {
      const entry = META[id];
      views.push({ key: id, label: "ariaLabel" in entry ? entry.ariaLabel : entry.label, open });
    }
  }
  for (const tab of props.visibleTabs) {
    const label = dynamicTabLabel(tab, queryClient);
    if (label) views.push({ key: tab, label, detail: "Open", open: () => props.onSelect(tab) });
  }

  // Somebody who may use the tools always finds all four in the same place; one that can't work here says why.
  const tools = TOOL_ITEMS.filter((id) => actions.has(id) || (props.canEdit && id in NOT_HERE));
  const moreItems = MORE_ITEMS.filter((id) => {
    if (!actions.has(id)) return false;
    if (id === "outcomes" && showOutcomesSection) return false;
    return true;
  });

  return (
    <div data-slot="panel-home" className={PANEL_HOME_LAYOUT}>
      <PanelSearch threadId={threadId} autoFocus views={views} prs={prs} scope={scope} onScope={setScope}>
        <div className="@container/newtab flex flex-col gap-2">
          {isBot ? <Attention captainId={threadId} onOpen={() => onOpen("overview")} /> :
            (pending || (thread && isThreadAwaitingOwner(thread.status))) && (
              <Notice label={pending?.label || "Needs you"} onOpen={pending?.onJump ?? (() => onOpen("overview"))} />
            )}

          {tools.length > 0 && (
            <div
              role="toolbar"
              aria-label="Open a tab"
              data-slot="panel-home-tools"
              className="flex h-8 max-w-109 items-center gap-1"
            >
              {tools.map((id) => {
                const open = actions.get(id);
                const entry = META[id];
                const { Icon, label } = entry;
                const ariaLabel = "ariaLabel" in entry ? entry.ariaLabel : label;
                return (
                  <Pressable
                    key={id}
                    data-page={id}
                    aria-label={ariaLabel}
                    title={open ? ariaLabel : NOT_HERE[id]}
                    aria-disabled={!open || undefined}
                    onClick={open}
                    className="aria-disabled:cursor-default aria-disabled:opacity-45 aria-disabled:hover:bg-transparent aria-disabled:hover:text-muted-foreground relative flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-md px-2 text-[12.5px] font-normal whitespace-nowrap text-muted-foreground transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:outline-ring-inset @max-[30rem]/newtab:px-1 @max-[30rem]/newtab:text-xs @max-[22rem]/newtab:w-8"
                  >
                    <span className="relative flex shrink-0 [&_svg]:size-4">
                      <Icon aria-hidden strokeWidth={1.6} />
                    </span>
                    <span className="@max-[22rem]/newtab:hidden">{label}</span>
                  </Pressable>
                );
              })}
            </div>
          )}

          <PanelHomeRecent threadId={threadId} documents={props.recent ?? []} onOpenDocument={props.onOpenDocument} />

          {showOutcomesSection && (
            <PanelHomeOutcomeList
              outcomes={outcomes.open}
              isLoading={outcomes.query.isLoading}
              onOpen={props.onOutcome}
            />
          )}

          {moreItems.length > 0 && (
            <PanelHomeSection data-slot="panel-home-more" label="More" empty={false}>
              <nav aria-label="More workspace views" data-slot="panel-home-list" className="flex flex-col">
                {moreItems.map((id) => {
                  const open = actions.get(id)!;
                  const { Icon, label } = META[id];
                  const count = counts.get(id);
                  return (
                    <Pressable
                      key={id}
                      data-page={id}
                      data-pane-row=""
                      onClick={open}
                      className="flex h-8 w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[12.5px] font-normal text-foreground transition-colors duration-100 hover:bg-secondary focus-visible:outline-ring-inset"
                    >
                      <span className="flex size-4 shrink-0 items-center justify-center text-muted-foreground-2">
                        <Icon aria-hidden strokeWidth={1.6} className="size-4" />
                      </span>
                      <span className="min-w-0 flex-1 truncate">{label}</span>
                      {count !== undefined && count > 0 && (
                        <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                          {count}
                        </span>
                      )}
                    </Pressable>
                  );
                })}
              </nav>
            </PanelHomeSection>
          )}

          <BoundMachine machineId={props.machineId} targetId={thread?.targetId} canEdit={props.canEdit} />
        </div>
      </PanelSearch>
    </div>
  );
}
