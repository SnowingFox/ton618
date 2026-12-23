import * as React from "react";
import { AlertCircle, Files, Globe, MessagesSquare, Monitor, Plus, Search, Server, SquareTerminal } from "lucide-react";
import {
  useAutomations, useCaptainCrew, useCore, useIssues, useMachines, useWakeMachine,
  type PullRequestInfo, type Thread, type ThreadStreamState,
} from "@ton618/core";
import { Button, Pressable, cn, toast } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { isMachineAsleep, machineStatusMeta, resolveDisplayStatus } from "../machines/machine-model";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import { collectThreadTasks } from "../thread/transcript-model";
import { botOverviewSections, isThreadAwaitingOwner } from "./issue-model";
import { OutcomesSummaryRow, useOutcomeDecisions } from "./outcomes-tab";
import { OverviewSection } from "./overview-section";
import { panelAddMenuEntries, type PanelAddMenuInput, type PanelAddMenuPage } from "./panel-add-menu-model";
import { PanelSearch } from "./panel-search";
import { dynamicTabLabel, type PanelSearchItem, type SearchScope } from "./panel-search-model";
import { effectivePullRequestState } from "./pr-stacks-model";
import { OVERVIEW_LAYOUT } from "./section-bar";
import { TAB_META } from "./workspace-panel-tabbar";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

const META = {
  ...TAB_META,
  browser: { label: "Browser", Icon: Globe },
  shell: { label: "Terminal", Icon: SquareTerminal },
  files: { label: "Files", Icon: Files },
  preview: { label: "Preview", Icon: Globe },
  desktop: { label: "Desktop", Icon: Monitor },
  thread: { label: "Thread", Icon: Plus },
  threads: { label: "Threads", Icon: MessagesSquare },
  devices: { label: "Devices", Icon: Server },
  views: { label: "Everything else", Icon: Search },
};

const SHORTCUTS = ["browser", "shell", "files", "thread"] as const;
const LINKS = ["threads", "devices", "prs", "issues", "setup", "automations", "activity", "views"] as const;

interface PanelHomeProps extends Omit<PanelAddMenuInput, "visibleTabs" | "subagentCount" | "openPRCount"> {
  visibleTabs: readonly WorkspacePanelTabId[];
  threadId: string;
  thread?: Thread;
  stream?: ThreadStreamState;
  machineId?: string;
  prs: readonly PullRequestInfo[];
  newTab: boolean;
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
    <Pressable onClick={onOpen} className="flex h-8 items-center gap-2 rounded-md px-2 text-label font-medium hover:bg-secondary">
      <AlertCircle className="size-4 shrink-0" aria-hidden />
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
      <Server aria-hidden className="size-4" />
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

/** The pinned Overview and the temporary New tab share one capability-filtered page. */
export function PanelHome(props: PanelHomeProps) {
  const { threadId, thread, isBot, isWorkstream, stream, prs, onOpen, onNewThread, pending } = props;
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
  const actions = new Map<keyof typeof META, () => void>();
  for (const { id } of entries) actions.set(id, () => onOpen(id));
  if (actions.has("outcomes")) actions.set("outcomes", () => props.onOutcome());
  if (props.browserAvailable) actions.set("browser", () => onOpen("browser"));
  if (onNewThread) actions.set("thread", () => onNewThread());
  actions.set("overview", () => onOpen("overview"));
  actions.set("activity", () => onOpen("activity"));
  actions.set("threads", () => setScope("threads"));
  actions.set("devices", () => nav.push("/devices"));
  actions.set("views", () => setScope("views"));

  const views: PanelSearchItem[] = entries.map(({ id, count, open }) => ({
    key: id, label: META[id].label, detail: [count, open && "Open"].filter(Boolean).join(" · "), open: actions.get(id)!,
  }));
  for (const id of ["overview", "activity", "devices", "thread", "browser"] as const) {
    const open = actions.get(id);
    if (open && !views.some((v) => v.key === id)) views.push({ key: id, label: id === "thread" ? "New side thread" : META[id].label, open });
  }
  for (const tab of props.visibleTabs) {
    const label = dynamicTabLabel(tab, queryClient);
    if (label) views.push({ key: tab, label, detail: "Open", open: () => props.onSelect(tab) });
  }

  function link(id: keyof typeof META, quick: boolean) {
    const open = actions.get(id);
    if (!open) return null;
    const { Icon, label } = META[id];
    return (
      <Pressable
        key={id}
        data-page={id}
        onClick={open}
        className={cn("flex items-center rounded-md px-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground",
          quick ? "h-7 gap-1 whitespace-nowrap text-caption font-medium text-muted-foreground-1" : "h-8 w-full gap-2 text-label text-foreground")}
      >
        {quick ? (
          <span className="grid size-4 shrink-0 place-items-center"><Icon aria-hidden className="size-3.5" /></span>
        ) : (
          <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground-2" />
        )}
        {label}
      </Pressable>
    );
  }

  return (
    <div data-slot="panel-home" className={OVERVIEW_LAYOUT}>
      <PanelSearch threadId={threadId} autoFocus={props.newTab} views={views} prs={prs} scope={scope} onScope={setScope}>
        <div data-slot="panel-shortcuts" className="my-2 flex flex-wrap items-center gap-0.5">
          {SHORTCUTS.map((id) => link(id, true))}
        </div>
        {isBot && !isWorkstream && <OutcomesSummaryRow captainId={threadId} onOpen={props.onOutcome} />}
        {isBot ? <Attention captainId={threadId} onOpen={() => onOpen("activity")} /> :
          (pending || (thread && isThreadAwaitingOwner(thread.status))) && (
            <Notice label={pending?.label || "Needs you"} onOpen={pending?.onJump ?? (() => onOpen("activity"))} />
          )}
        <OverviewSection label="More" data-section="more">
          {LINKS.map((id) => link(id, false))}
          <BoundMachine machineId={props.machineId} targetId={thread?.targetId} canEdit={props.canEdit} />
        </OverviewSection>
      </PanelSearch>
    </div>
  );
}
