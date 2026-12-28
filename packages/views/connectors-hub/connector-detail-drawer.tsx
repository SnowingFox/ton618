import * as React from "react";
import { MessageCircle, Settings2, Unplug, X } from "lucide-react";
import {
  projectPlaceProblem,
  useCloudConfig,
  useDeleteConnector,
  useProjects,
  useTargets,
  useTestConnector,
  useUpdateConnector,
  type CaptainCard,
  type ExecutionTarget,
  type HarnessId,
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
  HarnessLogo,
  LarkLogo,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SideSheetBack,
  SideSheetBody,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { FLAT_SELECT_TRIGGER, NO_PROJECT, isHarnessInstalled } from "../captains/captain-dialog-model";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { useLocalWorkOffer } from "../cloud/local-work-offer";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { SettingsDrawerFrame } from "../common/settings-drawer";
import { AddDeviceDialog } from "../machines/devices-section";
import { ModelPicker } from "../model-picker/model-picker";
import { captainRoutePath, useNavigation } from "../navigation";
import { IN_CLOUD, MachineMenu, menuComputer } from "../projects/machine-menu";
import { PlaceProblem } from "../projects/place-problem";
import { ProjectPicker } from "../projects/project-picker";
import { ConnectorDialog } from "../settings/connectors/connector-dialog";
import { LarkAccessSection } from "../settings/connectors/lark-access";
import { larkRegionLabel } from "../settings/connectors/lark-integration-model";
import { StatusDot } from "../settings/settings-page-header";
import {
  defaultConnectorRuntime,
  diffConnectorAgentPatch,
  isConnectorRuntimeReady,
} from "./connector-agent-patch";
import { ConnectorConnectionSection, DrawerPropertyRow } from "./connector-connection-section";
import {
  connectorStatusSummary,
  type ConnectorWithAgentMeta,
  type ResolvedConnectorAgent,
} from "./connectors-hub-model";
import { useUpdateConnectorAgent } from "./use-connector-agents";

const SECTION_HEADING = "mb-2 text-[11.5px] font-medium text-muted-foreground-2";

/**
 * Flat Capy 0.13.1 connector inspector drawer: single `bg-panel` surface, borderless sections
 * divided only by 0.5px hairlines, compact 34px property rows, and a calm bottom hairline footer.
 */
export function ConnectorDetailDrawer({
  connector: c,
  agent,
  agents,
  agentsLoading = false,
  agentsError = false,
  onRetryAgents,
  onClose,
}: {
  connector: ConnectorWithAgentMeta;
  agent: ResolvedConnectorAgent | undefined;
  agents: readonly CaptainCard[];
  agentsLoading?: boolean;
  agentsError?: boolean;
  onRetryAgents?: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const cloud = useCloudConfig();
  const targetsQuery = useTargets();
  const projectsQuery = useProjects();
  const updateConnector = useUpdateConnector();
  const updateAgent = useUpdateConnectorAgent();
  const testConnector = useTestConnector();
  const deleteConnector = useDeleteConnector();

  const [editingCredentials, setEditingCredentials] = React.useState(false);
  const [confirmDisconnect, setConfirmDisconnect] = React.useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);

  const botName = c.lark?.botName || c.name || "Connector";
  const region = c.lark?.domain ?? "feishu";
  const cloudRegion = larkRegionLabel(region);
  const summary = connectorStatusSummary(c);
  const busy = summary.phase === "waiting" || summary.phase === "connecting";
  const canManage = c.canManage !== false;
  const cloudOn = cloud.data?.enabled ?? false;
  // Require the loaded managed-agent card before allowing edits so delayed loads never clear untouched fields (M1).
  const loadedCard = agent?.card;

  const targets = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !t.machineId && t.kind !== "cloud"),
    [targetsQuery.data],
  );
  const projects = React.useMemo(
    () => (projectsQuery.data ?? []).filter((p) => !p.archived),
    [projectsQuery.data],
  );

  const cardRuntime = loadedCard
    ? loadedCard.runOn === "cloud"
      ? IN_CLOUD
      : loadedCard.targetId || defaultConnectorRuntime(targets, cloudOn)
    : "";

  const [runtime, setRuntime] = React.useState<string>(cardRuntime);
  const [projectId, setProjectId] = React.useState<string>(loadedCard?.projectId || NO_PROJECT);
  const [harness, setHarness] = React.useState<HarnessId>(loadedCard?.harness ?? "claude-code");
  const [modelKey, setModelKey] = React.useState<string>(loadedCard?.modelKey ?? "");
  const [routeId, setRouteId] = React.useState<string>(loadedCard?.routeId ?? "");

  React.useEffect(() => {
    if (!loadedCard) return;
    setRuntime(
      loadedCard.runOn === "cloud"
        ? IN_CLOUD
        : loadedCard.targetId || defaultConnectorRuntime(targets, cloudOn),
    );
    setProjectId(loadedCard.projectId || NO_PROJECT);
    setHarness(loadedCard.harness ?? "claude-code");
    setModelKey(loadedCard.modelKey ?? "");
    setRouteId(loadedCard.routeId ?? "");
  }, [
    loadedCard?.id,
    loadedCard?.runOn,
    loadedCard?.targetId,
    loadedCard?.projectId,
    loadedCard?.harness,
    loadedCard?.modelKey,
    loadedCard?.routeId,
    cloudOn,
    targets,
  ]);

  const selectedProject = React.useMemo(
    () => (projectId === NO_PROJECT ? undefined : projects.find((p) => p.id === projectId)),
    [projectId, projects],
  );
  const computers = React.useMemo(
    () => targets.map((t) => menuComputer(t, selectedProject, t.id)),
    [targets, selectedProject],
  );
  const selectedTarget: ExecutionTarget | undefined =
    runtime === IN_CLOUD ? undefined : targets.find((t) => t.id === runtime);
  const placeProblem = selectedProject
    ? projectPlaceProblem(selectedProject, runtime === IN_CLOUD ? "cloud" : selectedTarget ?? {})
    : undefined;
  const localWork = useLocalWorkOffer(
    selectedProject,
    Boolean(!placeProblem && cloudOn && runtime === IN_CLOUD),
  );

  const pendingPatch = React.useMemo(
    () =>
      loadedCard
        ? diffConnectorAgentPatch(loadedCard, { runtime, projectId, harness, modelKey, routeId })
        : null,
    [loadedCard, runtime, projectId, harness, modelKey, routeId],
  );
  const runtimeChanged = Boolean(
    pendingPatch && (pendingPatch.runOn !== undefined || pendingPatch.targetId !== undefined),
  );
  const runtimeValid = !runtimeChanged || isConnectorRuntimeReady(runtime, cloudOn, selectedTarget);
  const canSaveAgent = Boolean(
    loadedCard && pendingPatch && !placeProblem && runtimeValid && !updateAgent.isPending,
  );

  const handleRebind = (nextBotId: string) => {
    if (!nextBotId || nextBotId === c.botId) return;
    updateConnector.mutate(
      { id: c.id, patch: { botId: nextBotId } },
      {
        onSuccess: () => {
          const picked = agents.find((a) => a.id === nextBotId);
          toast.success(`Bound ${botName} to ${picked?.title || "managed agent"}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleSaveAgent = () => {
    if (!loadedCard || !pendingPatch || !canSaveAgent) return;
    updateAgent.mutate(
      { id: loadedCard.id, patch: pendingPatch },
      {
        onSuccess: () => toast.success("Managed agent updated"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const runTest = () =>
    testConnector.mutate(c.id, {
      onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
      onError: (err) => toast.error(err.message),
    });

  const toggleEnabled = (enabled: boolean) =>
    updateConnector.mutate(
      { id: c.id, patch: { enabled } },
      {
        onSuccess: () => toast.success(enabled ? `Resumed ${botName}` : `Paused ${botName}`),
        onError: (err) => toast.error(err.message),
      },
    );

  const handleDisconnect = () =>
    deleteConnector.mutate(c.id, {
      onSuccess: () => {
        toast.success(`Disconnected ${botName}`);
        setConfirmDisconnect(false);
        onClose();
      },
      onError: (err) => toast.error(err.message),
    });

  const chatsLabel =
    typeof c.conversationCount === "number" && c.conversationCount > 0
      ? `${c.conversationCount} ${c.conversationCount === 1 ? "chat" : "chats"}`
      : null;

  return (
    <>
      <SettingsDrawerFrame label={`${botName} connector settings`} onClose={onClose}>
        <header className="flex min-h-14 shrink-0 items-center gap-2.5 border-b-[0.5px] border-border-1/75 bg-panel px-5 py-3">
          <SideSheetBack />
          <span className="grid size-8 shrink-0 place-items-center rounded-[8px] bg-secondary/75">
            <LarkLogo size={16} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="truncate text-[13.5px] font-medium tracking-[-0.01em] text-foreground">
              {botName}
            </span>
            <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
              {busy ? <DotGridLoader size={8} /> : <StatusDot tone={summary.tone} />}
              {busy ? (
                <TextShimmer tone="tertiary">{summary.label}</TextShimmer>
              ) : (
                <span className={cn(summary.phase === "error" && "text-destructive")}>
                  {summary.label}
                </span>
              )}
              <span className="text-muted-foreground-3">· {cloudRegion}</span>
              {chatsLabel && (
                <span className="text-muted-foreground-3 tabular-nums">· {chatsLabel}</span>
              )}
            </span>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label="Close"
            onClick={onClose}
            className="-mr-1.5 text-muted-foreground-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground"
          >
            <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
          </Button>
        </header>

        <SideSheetBody className="flex flex-col divide-y-[0.5px] divide-border-1/75 bg-panel text-caption">
          <section aria-label="Agent" className="px-5 py-4">
            <h3 className={SECTION_HEADING}>Agent</h3>

            <div className="flex items-center gap-2.5 pb-2">
              {agent ? (
                <CaptainAvatar avatar={agent.avatar} name={agent.title} seed={agent.id} size={28} />
              ) : (
                <span className="size-7 shrink-0 rounded-[6px] bg-secondary" />
              )}
              <div className="flex min-w-0 flex-1 flex-col">
                {canManage && agents.length > 0 ? (
                  <Select
                    value={c.botId || ""}
                    onValueChange={(v) => {
                      if (v) handleRebind(v);
                    }}
                    disabled={updateConnector.isPending}
                  >
                    <SelectTrigger
                      size="sm"
                      aria-label="Bound managed agent"
                      className="h-7 -ml-1.5 w-fit max-w-full justify-start gap-1 rounded-[6px] border-transparent bg-transparent px-1.5 text-[13px] font-medium text-foreground shadow-none transition-colors duration-100 hover:bg-secondary data-[popup-open]:bg-secondary focus-visible:border-transparent focus-visible:ring-1 focus-visible:ring-ring/35 [&>svg:last-child]:size-3 [&>svg:last-child]:text-muted-foreground-3"
                    >
                      <SelectValue className="min-w-0">
                        <span className="truncate">{agent?.title || "Select agent"}</span>
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent align="start" className="flat-overlay">
                      {agents.map((a) => (
                        <SelectItem key={a.id} value={a.id}>
                          <span className="flex min-w-0 items-center gap-2">
                            <CaptainAvatar avatar={a.captainAvatar} name={a.title || "Agent"} seed={a.id} size={16} />
                            <span className="truncate">{a.title || "Managed agent"}</span>
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                ) : (
                  <span className="truncate text-[13px] font-medium text-foreground">
                    {agent?.title || "No agent bound"}
                  </span>
                )}
                <span className="truncate text-[11.5px] text-muted-foreground-3">
                  Managed agent · Hidden from sidebar
                </span>
              </div>
              {agent && (
                <div className="flex shrink-0 items-center gap-0.5">
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    className="h-7 rounded-[6px] px-2 text-caption font-normal text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
                    onClick={() => {
                      onClose();
                      nav.push(captainRoutePath({ id: agent.id }));
                    }}
                  >
                    <MessageCircle className="size-3.5" strokeWidth={1.75} />
                    Open
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Open agent settings"
                    className="size-7 rounded-[6px] text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                    onClick={() => openCaptainSettings(agent.id, "general")}
                  >
                    <Settings2 className="size-3.5" strokeWidth={1.75} />
                  </Button>
                </div>
              )}
            </div>

            {agent && canManage && !loadedCard && (
              agentsError ? (
                <div className="flex items-center justify-between gap-3 pt-2 text-caption text-muted-foreground-2">
                  <span>Couldn’t load agent settings.</span>
                  {onRetryAgents && (
                    <Button type="button" variant="ghost" size="xs" onClick={onRetryAgents}>
                      Retry
                    </Button>
                  )}
                </div>
              ) : agentsLoading ? (
                <div aria-hidden="true" className="flex flex-col gap-1 pt-1">
                  {[1, 2, 3, 4].map((i) => (
                    <div key={i} className="flex h-[34px] items-center justify-between">
                      <Skeleton className="h-3 w-14" />
                      <Skeleton className="h-3.5 w-28" />
                    </div>
                  ))}
                </div>
              ) : null
            )}

            {loadedCard && canManage && (
              <div className="mt-1 flex flex-col">
                <DrawerPropertyRow label="Runtime">
                  <MachineMenu
                    slot="connector-agent-runtime"
                    align="end"
                    className="-mr-2 max-w-[230px] text-[12.5px] font-medium"
                    value={runtime || undefined}
                    loading={targetsQuery.isPending || cloud.isLoading}
                    cloud={cloudOn}
                    computers={computers}
                    problem={placeProblem}
                    branch={
                      selectedProject?.repoUrl?.trim()
                        ? selectedProject.defaultBranch || "main"
                        : undefined
                    }
                    localWork={localWork}
                    onPick={setRuntime}
                    onAddDevice={targetsQuery.data ? () => setAddDeviceOpen(true) : undefined}
                  />
                </DrawerPropertyRow>
                {placeProblem && (
                  <PlaceProblem className="pb-1.5 text-right">{placeProblem}</PlaceProblem>
                )}

                <DrawerPropertyRow label="Project">
                  <ProjectPicker
                    projects={projects}
                    value={projectId}
                    noneValue={NO_PROJECT}
                    selectedProject={selectedProject}
                    targets={targetsQuery.isPending ? undefined : targets}
                    cloudEnabled={cloudOn}
                    triggerClassName="-mr-2 max-w-[230px] text-[12.5px]"
                    onSelect={(val) => setProjectId(val)}
                  />
                </DrawerPropertyRow>

                <DrawerPropertyRow label="Harness">
                  <Select
                    value={harness}
                    onValueChange={(v) => {
                      if (v) setHarness(v as HarnessId);
                    }}
                  >
                    <SelectTrigger
                      size="sm"
                      aria-label="Harness"
                      className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[210px] text-[12.5px]")}
                    >
                      <SelectValue className="min-w-0 justify-end">
                        <span className="flex min-w-0 items-center gap-1.5">
                          <HarnessLogo harness={harness} size={13} />
                          <span className="truncate">{HARNESS_META[harness]?.label ?? harness}</span>
                        </span>
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent align="end" className="flat-overlay">
                      {HARNESS_ORDER.map((h) => {
                        const installed = runtime === IN_CLOUD || isHarnessInstalled(selectedTarget, h);
                        return (
                          <SelectItem key={h} value={h} disabled={!installed}>
                            <span className="flex w-full items-center gap-1.5">
                              <HarnessLogo harness={h} size={13} />
                              <span>{HARNESS_META[h].label}</span>
                            </span>
                          </SelectItem>
                        );
                      })}
                    </SelectContent>
                  </Select>
                </DrawerPropertyRow>

                <DrawerPropertyRow label="Model">
                  <ModelPicker
                    harness={harness}
                    targetId={runtime === IN_CLOUD ? null : selectedTarget?.id ?? null}
                    modelKey={modelKey}
                    routeId={routeId}
                    effort="high"
                    fastMode={false}
                    className="-mr-2 max-w-[240px] text-[12.5px] hover:bg-secondary"
                    onSelectModel={(entry) => {
                      setModelKey(entry.key);
                      setRouteId(entry.routeId);
                    }}
                    onEffortChange={() => {}}
                    onFastModeChange={() => {}}
                  />
                </DrawerPropertyRow>
              </div>
            )}
          </section>

          <ConnectorConnectionSection
            connector={c}
            region={region}
            canManage={canManage}
            toggling={updateConnector.isPending}
            testing={testConnector.isPending}
            onToggleEnabled={toggleEnabled}
            onTest={runTest}
            onEditCredentials={() => setEditingCredentials(true)}
          />

          {c.kind === "lark" && (
            <section aria-label="Access" className="px-5 py-4">
              <h3 className={SECTION_HEADING}>Access</h3>
              <LarkAccessSection connector={c} compact />
            </section>
          )}
        </SideSheetBody>

        {canManage && (
          <footer
            data-slot="connector-agent-footer"
            className="flex shrink-0 items-center justify-between gap-2 border-t-[0.5px] border-border-1/75 bg-panel px-5 py-3 max-sm:pb-[calc(env(safe-area-inset-bottom)+0.75rem)]"
          >
            <Button
              type="button"
              variant="destructiveGhost"
              size="xs"
              className="-ml-2 h-7 rounded-[6px] px-2 text-caption font-normal"
              onClick={() => setConfirmDisconnect(true)}
            >
              <Unplug className="size-3.5" strokeWidth={1.75} />
              Disconnect
            </Button>
            {pendingPatch && (
              <Button
                type="button"
                variant="plate"
                size="sm"
                disabled={!canSaveAgent}
                onClick={handleSaveAgent}
              >
                {updateAgent.isPending ? "Saving…" : "Save changes"}
              </Button>
            )}
          </footer>
        )}
      </SettingsDrawerFrame>

      {editingCredentials && (
        <ConnectorDialog
          state={{ mode: "edit", connector: c }}
          onClose={() => setEditingCredentials(false)}
        />
      )}

      <Dialog open={confirmDisconnect} onOpenChange={setConfirmDisconnect}>
        <DialogContent className="sm:max-w-[400px] flat-overlay">
          <DialogHeader>
            <DialogTitle>Disconnect {botName}?</DialogTitle>
            <DialogDescription>
              Messages sent to {botName} in {cloudRegion} will stop reaching your managed agent. Historical conversations are kept.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              disabled={deleteConnector.isPending}
              onClick={handleDisconnect}
            >
              {deleteConnector.isPending ? "Disconnecting…" : "Disconnect"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />
    </>
  );
}
