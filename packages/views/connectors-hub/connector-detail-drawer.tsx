import * as React from "react";
import {
  ExternalLink,
  MessageSquare,
  Pencil,
  Settings2,
  Unplug,
  Zap,
} from "lucide-react";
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
  Skeleton,
  Switch,
  TextShimmer,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { FLAT_SELECT_TRIGGER, NO_PROJECT, isHarnessInstalled } from "../captains/captain-dialog-model";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { useLocalWorkOffer } from "../cloud/local-work-offer";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { FactRow, SettingsDrawer, SettingsDrawerFooter, SettingsDrawerHeader, SettingsGroup } from "../common/settings-drawer";
import { AddDeviceDialog } from "../machines/devices-section";
import { ModelPicker } from "../model-picker/model-picker";
import { captainRoutePath, useNavigation } from "../navigation";
import { IN_CLOUD, MachineMenu, menuComputer } from "../projects/machine-menu";
import { PlaceProblem } from "../projects/place-problem";
import { ProjectPicker } from "../projects/project-picker";
import { ConnectorDialog } from "../settings/connectors/connector-dialog";
import { LarkAccessSection } from "../settings/connectors/lark-access";
import { larkBotChatUrl, larkConsoleUrl, larkRegionLabel } from "../settings/connectors/lark-integration-model";
import { CopyButton } from "../settings/connectors/lark-qr-setup";
import { StatusDot } from "../settings/settings-page-header";
import {
  defaultConnectorRuntime,
  diffConnectorAgentPatch,
  isConnectorRuntimeReady,
} from "./connector-agent-patch";
import {
  connectorStatusSummary,
  type ConnectorWithAgentMeta,
  type ResolvedConnectorAgent,
} from "./connectors-hub-model";
import { useUpdateConnectorAgent } from "./use-connector-agents";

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
  const appId = c.lark?.appId ?? "";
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

  return (
    <>
      <SettingsDrawer
        label={`${botName} connector settings`}
        onClose={onClose}
        header={
          <SettingsDrawerHeader
            badge={
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
                <LarkLogo size={16} />
              </span>
            }
            title={botName}
          >
            <span className="flex items-center gap-1.5 text-caption text-muted-foreground-2">
              {busy ? <DotGridLoader size={8} /> : <StatusDot tone={summary.tone} />}
              {busy ? (
                <TextShimmer tone="tertiary">{summary.label}</TextShimmer>
              ) : (
                <span className={cn(summary.phase === "error" && "text-destructive")}>{summary.label}</span>
              )}
              <span className="text-muted-foreground-3">· {cloudRegion}</span>
            </span>
          </SettingsDrawerHeader>
        }
        footer={
          pendingPatch && canManage ? (
            <SettingsDrawerFooter slot="connector-agent-footer">
              <Button
                type="button"
                variant="plate"
                size="sm"
                disabled={!canSaveAgent}
                onClick={handleSaveAgent}
              >
                {updateAgent.isPending ? "Saving…" : "Save changes"}
              </Button>
            </SettingsDrawerFooter>
          ) : undefined
        }
      >
        <SettingsGroup label="Managed agent">
          <div className="flex items-center gap-3 px-4 py-3">
            {agent ? (
              <CaptainAvatar avatar={agent.avatar} name={agent.title} seed={agent.id} size={32} />
            ) : (
              <span className="size-8 shrink-0 rounded-lg bg-secondary" />
            )}
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-label font-medium text-foreground">
                {agent?.title || "No agent bound"}
              </span>
              <span className="truncate text-caption text-muted-foreground-2">
                Managed agent · Hidden from sidebar
              </span>
            </div>
            {agent && (
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => {
                    onClose();
                    nav.push(captainRoutePath({ id: agent.id }));
                  }}
                >
                  <MessageSquare className="size-3" strokeWidth={1.55} />
                  Open
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Open agent settings"
                  onClick={() => openCaptainSettings(agent.id, "general")}
                >
                  <Settings2 className="size-3.5" strokeWidth={1.55} />
                </Button>
              </div>
            )}
          </div>

          {canManage && agents.length > 0 && (
            <FactRow label="Bound agent">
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
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[220px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span className="truncate">{agent?.title || "Select agent"}</span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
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
            </FactRow>
          )}

          {agent && canManage && !loadedCard && (
            agentsError ? (
              <div className="flex items-center justify-between gap-3 px-4 py-3 text-caption text-muted-foreground-2">
                <span>Couldn’t load agent settings.</span>
                {onRetryAgents && (
                  <Button type="button" variant="outline" size="xs" onClick={onRetryAgents}>
                    Retry
                  </Button>
                )}
              </div>
            ) : agentsLoading ? (
              <div aria-hidden="true" className="flex flex-col gap-2 px-4 py-3">
                {[1, 2, 3, 4].map((i) => (
                  <div key={i} className="flex h-8 items-center justify-between">
                    <Skeleton className="h-3 w-16" />
                    <Skeleton className="h-3.5 w-28" />
                  </div>
                ))}
              </div>
            ) : null
          )}

          {loadedCard && canManage && (
            <>
              <div className="flex flex-col">
                <FactRow label="Runtime">
                  <MachineMenu
                    slot="connector-agent-runtime"
                    align="end"
                    className="-mr-2 max-w-[220px] font-normal"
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
                </FactRow>
                {placeProblem && (
                  <PlaceProblem className="px-4 pb-2.5 text-right">{placeProblem}</PlaceProblem>
                )}
              </div>

              <FactRow label="Project">
                <ProjectPicker
                  projects={projects}
                  value={projectId}
                  noneValue={NO_PROJECT}
                  selectedProject={selectedProject}
                  targets={targetsQuery.isPending ? undefined : targets}
                  cloudEnabled={cloudOn}
                  triggerClassName="-mr-2 max-w-[220px]"
                  onSelect={(val) => setProjectId(val)}
                />
              </FactRow>

              <FactRow label="Harness">
                <Select
                  value={harness}
                  onValueChange={(v) => {
                    if (v) setHarness(v as HarnessId);
                  }}
                >
                  <SelectTrigger
                    size="sm"
                    aria-label="Harness"
                    className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[200px]")}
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
              </FactRow>

              <FactRow label="Model">
                <ModelPicker
                  harness={harness}
                  targetId={runtime === IN_CLOUD ? null : selectedTarget?.id ?? null}
                  modelKey={modelKey}
                  routeId={routeId}
                  effort="high"
                  fastMode={false}
                  className="-mr-2 max-w-[230px] text-caption hover:bg-secondary/65"
                  onSelectModel={(entry) => {
                    setModelKey(entry.key);
                    setRouteId(entry.routeId);
                  }}
                  onEffortChange={() => {}}
                  onFastModeChange={() => {}}
                />
              </FactRow>
            </>
          )}
        </SettingsGroup>

        <SettingsGroup label="Connection">
          <FactRow label="Enabled">
            <Switch
              aria-label={c.enabled ? "Pause connector" : "Resume connector"}
              checked={c.enabled}
              disabled={!canManage || updateConnector.isPending}
              onCheckedChange={(checked) => toggleEnabled(Boolean(checked))}
            />
          </FactRow>

          {appId && (
            <FactRow label="App ID">
              <span className="font-mono text-caption text-muted-foreground-1">{appId}</span>
              <CopyButton text={appId} label="Copy App ID" />
            </FactRow>
          )}

          {typeof c.conversationCount === "number" && (
            <FactRow label="Conversations">
              <span className="tabular-nums">{c.conversationCount}</span>
            </FactRow>
          )}

          {(c.lastError || c.notice) && (
            <div className="px-4 py-2.5 text-caption">
              <p className={c.lastError ? "text-destructive" : "text-muted-foreground-2"}>
                {c.lastError || c.notice}
              </p>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2 px-4 py-3">
            {canManage && (
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={testConnector.isPending}
                onClick={runTest}
              >
                <Zap className="size-3" strokeWidth={1.55} />
                {testConnector.isPending ? "Testing…" : "Test"}
              </Button>
            )}
            {c.kind === "lark" && appId && (
              <a
                href={larkBotChatUrl(region, appId)}
                target="_blank"
                rel="noreferrer"
                className={buttonVariants({ variant: "outline", size: "xs" })}
              >
                <MessageSquare className="size-3" strokeWidth={1.55} />
                Open in {cloudRegion}
              </a>
            )}
            {c.kind === "lark" && appId && (
              <a
                href={larkConsoleUrl(region, appId)}
                target="_blank"
                rel="noreferrer"
                className="inline-flex h-6 items-center gap-1 rounded-md px-2 text-caption text-muted-foreground-2 transition-colors hover:bg-secondary/70 hover:text-foreground"
              >
                Console
                <ExternalLink className="size-3" strokeWidth={1.55} />
              </a>
            )}
            {canManage && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setEditingCredentials(true)}
              >
                <Pencil className="size-3" strokeWidth={1.55} />
                Credentials
              </Button>
            )}
          </div>
        </SettingsGroup>

        {c.kind === "lark" && (
          <SettingsGroup label="Access">
            <LarkAccessSection connector={c} />
          </SettingsGroup>
        )}

        {canManage && (
          <SettingsGroup label="Danger zone">
            <div className="flex items-center justify-between gap-4 px-4 py-3">
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-label font-medium text-foreground">Disconnect connector</span>
                <span className="text-caption text-muted-foreground-2">
                  Stops receiving messages from {cloudRegion}. Past threads remain intact.
                </span>
              </div>
              <Button
                type="button"
                variant="destructiveGhost"
                size="xs"
                onClick={() => setConfirmDisconnect(true)}
              >
                <Unplug className="size-3" strokeWidth={1.55} />
                Disconnect
              </Button>
            </div>
          </SettingsGroup>
        )}
      </SettingsDrawer>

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
