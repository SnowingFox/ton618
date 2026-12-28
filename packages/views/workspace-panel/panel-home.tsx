import * as React from "react";
import { AlertCircle, Files, Globe, MessagesSquare, Monitor, Plus, Search, Server, SquareTerminal } from "lucide-react";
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
import { useOutcomeDecisions } from "./outcomes-tab";
import { panelAddMenuEntries, type PanelAddMenuInput, type PanelAddMenuPage } from "./panel-add-menu-model";
import { PanelSearch } from "./panel-search";
import { dynamicTabLabel, type PanelSearchItem, type SearchScope } from "./panel-search-model";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PANEL_HOME_LAYOUT } from "./section-bar";
import { TAB_META } from "./workspace-panel-tabbar";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

const META = {
  ...TAB_META,
  browser: { label: "Browser", Icon: Globe },
  shell: { label: "Terminal", Icon: SquareTerminal },
  files: { label: "Files", Icon: Files },
  preview: { label: "Preview", Icon: Globe },
  desktop: { label: "Desktop", Icon: Monitor },
  thread: { label: "New side thread", Icon: Plus },
  threads: { label: "Threads", Icon: MessagesSquare },
  devices: { label: "Devices", Icon: Server },
  views: { label: "Everything else", Icon: Search },
};

/** Unified Capy 0.13.1 vertical list order (TON-607); only items relevant to the thread/captain render. */
const UNIFIED_ITEMS = [
  "browser",
  "shell",
  "files",
  "thread",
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
      className="flex h-[34px] w-full cursor-pointer items-center gap-2.5 rounded-md px-2 text-left text-[13px] font-medium text-foreground transition-colors duration-100 hover:bg-row-hover"
    >
      <AlertCircle className="size-[15px] shrink-0 text-foreground/80" strokeWidth={1.6} aria-hidden />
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
    <div className="flex h-[34px] items-center gap-2.5 px-2 text-caption text-muted-foreground-2">
      <Server aria-hidden strokeWidth={1.6} className="size-[15px] shrink-0 text-muted-foreground-2" />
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

/** The page behind "+": search, and a clean unified vertical list of everything this panel can open (TON-607). */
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

  const views: PanelSearchItem[] = entries.map(({ id, count, open }) => ({
    key: id, label: META[id].label, detail: [count, open && "Open"].filter(Boolean).join(" · "), open: actions.get(id)!,
  }));
  for (const id of ["overview", "devices", "thread", "browser"] as const) {
    const open = actions.get(id);
    if (open && !views.some((v) => v.key === id)) views.push({ key: id, label: META[id].label, open });
  }
  for (const tab of props.visibleTabs) {
    const label = dynamicTabLabel(tab, queryClient);
    if (label) views.push({ key: tab, label, detail: "Open", open: () => props.onSelect(tab) });
  }

  return (
    <div data-slot="panel-home" className={PANEL_HOME_LAYOUT}>
      <PanelSearch threadId={threadId} autoFocus views={views} prs={prs} scope={scope} onScope={setScope}>
        <nav
          aria-label="Workspace actions"
          data-slot="panel-home-list"
          className="flex flex-col gap-0.5 pt-0.5"
        >
          {isBot ? <Attention captainId={threadId} onOpen={() => onOpen("overview")} /> :
            (pending || (thread && isThreadAwaitingOwner(thread.status))) && (
              <Notice label={pending?.label || "Needs you"} onOpen={pending?.onJump ?? (() => onOpen("overview"))} />
            )}
          {UNIFIED_ITEMS.map((id) => {
            const open = actions.get(id);
            if (!open) return null;
            const { Icon, label } = META[id];
            const count = counts.get(id);
            return (
              <Pressable
                key={id}
                data-page={id}
                onClick={open}
                className="flex h-[34px] w-full cursor-pointer items-center gap-2.5 rounded-md px-2 text-left text-[13px] font-normal text-foreground transition-colors duration-100 hover:bg-row-hover"
              >
                <Icon aria-hidden className="size-[15px] shrink-0 stroke-[1.6] text-muted-foreground-2" />
                <span className="min-w-0 flex-1 truncate">{label}</span>
                {count !== undefined && count > 0 && (
                  <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                    {count}
                  </span>
                )}
              </Pressable>
            );
          })}
          <BoundMachine machineId={props.machineId} targetId={thread?.targetId} canEdit={props.canEdit} />
        </nav>
      </PanelSearch>
    </div>
  );
}
