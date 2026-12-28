import * as React from "react";
import { ArrowLeft, MessageSquare, X } from "lucide-react";
import {
  projectPlaceProblem,
  useCloudConfig,
  useComposerStore,
  useCreateConnector,
  useModels,
  useProjects,
  useTargets,
  type CaptainCard,
  type HarnessId,
  type LarkDomain,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  LarkLogo,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { DialogRow, NO_PROJECT, compatibleModel } from "../captains/captain-dialog-model";
import { useAvatarDraft } from "../captains/use-avatar-draft";
import { useLocalWorkOffer } from "../cloud/local-work-offer";
import { submitOnModEnter } from "../common/mod-enter-submit";
import { AddDeviceDialog } from "../machines/devices-section";
import { captainRoutePath, useNavigation } from "../navigation";
import { IN_CLOUD, menuComputer } from "../projects/machine-menu";
import { startPlace } from "../projects/project-access-model";
import {
  ChatLink,
  ConnectedMoment,
  RegionSegmented,
  StepIndicator,
} from "../settings/connectors/lark-connect-dialog";
import { larkRegionLabel } from "../settings/connectors/lark-integration-model";
import { LarkQrScan, useLarkQrSetup } from "../settings/connectors/lark-qr-setup";
import { PHONE_SHEET } from "../settings/responsive";
import { AddConnectorAgentFields, type ConnectorAgentMode } from "./add-connector-agent-fields";
import { RuntimeBadge } from "./connector-row";
import { useCreateConnectorAgent, useManagedConnectorAgents } from "./use-connector-agents";

type Step = "configure" | "scan" | "manual" | "done";

export function AddConnectorDialog({
  open,
  initialAgentId,
  onOpenChange,
}: {
  open: boolean;
  initialAgentId?: string | null;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        className={cn(PHONE_SHEET, "gap-0 overflow-hidden p-0 flat-overlay sm:max-w-[460px]")}
      >
        {open && (
          <AddConnectorBody
            key={initialAgentId ?? "new"}
            initialAgentId={initialAgentId ?? null}
            onClose={() => onOpenChange(false)}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function AddConnectorBody({
  initialAgentId,
  onClose,
}: {
  initialAgentId: string | null;
  onClose: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const cloud = useCloudConfig();
  const targetsQuery = useTargets();
  const projectsQuery = useProjects();
  const modelsQuery = useModels();
  const agentsQuery = useManagedConnectorAgents();
  const composer = useComposerStore();
  const createAgent = useCreateConnectorAgent();
  const createConnector = useCreateConnector();
  const setup = useLarkQrSetup();

  const existingAgents = agentsQuery.data;
  const targets = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !t.machineId && t.kind !== "cloud"),
    [targetsQuery.data],
  );
  const projects = React.useMemo(
    () => (projectsQuery.data ?? []).filter((p) => !p.archived),
    [projectsQuery.data],
  );
  const models = modelsQuery.data ?? [];
  const cloudOn = cloud.data?.enabled ?? false;
  const cloudLoading = cloud.isLoading;

  const [step, setStep] = React.useState<Step>("configure");
  const [agentMode, setAgentMode] = React.useState<ConnectorAgentMode>(
    initialAgentId ? "existing" : "create",
  );
  const [selectedAgentId, setSelectedAgentId] = React.useState<string>(initialAgentId ?? "");
  const [createdAgent, setCreatedAgent] = React.useState<CaptainCard | null>(null);

  const [agentName, setAgentName] = React.useState("");
  const avatarDraft = useAvatarDraft(agentName, null);
  const [projectId, setProjectId] = React.useState<string>(NO_PROJECT);
  const [pickedRuntime, setPickedRuntime] = React.useState<string | null>(null);
  const [harness, setHarness] = React.useState<HarnessId>(composer.harness);
  const [modelKey, setModelKey] = React.useState(composer.modelKey);
  const [routeId, setRouteId] = React.useState(composer.routeId);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);

  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [manualName, setManualName] = React.useState("");
  const [manualAppId, setManualAppId] = React.useState("");
  const [manualAppSecret, setManualAppSecret] = React.useState("");
  const [manualDoneBotName, setManualDoneBotName] = React.useState("");

  React.useEffect(() => {
    if (agentMode === "existing" && !selectedAgentId && existingAgents.length > 0) {
      setSelectedAgentId(existingAgents[0]!.id);
    }
  }, [agentMode, selectedAgentId, existingAgents]);

  const selectedProject = React.useMemo(
    () => (projectId === NO_PROJECT ? undefined : projects.find((p) => p.id === projectId)),
    [projectId, projects],
  );
  const start = startPlace({
    project: selectedProject,
    devices: targets,
    cloudEnabled: cloudLoading ? undefined : cloudOn,
  });
  const waiting = targetsQuery.isPending || cloudLoading;
  const runtime = pickedRuntime ?? (cloudOn ? IN_CLOUD : start.target ? start.target.id : "");
  const computers = React.useMemo(
    () => targets.map((t) => menuComputer(t, selectedProject, t.id)),
    [targets, selectedProject],
  );
  const selectedTarget =
    runtime === IN_CLOUD ? undefined : targets.find((t) => t.id === runtime);
  const placeProblem = selectedProject
    ? projectPlaceProblem(selectedProject, runtime === IN_CLOUD ? "cloud" : selectedTarget ?? {})
    : undefined;
  const localWork = useLocalWorkOffer(
    selectedProject,
    Boolean(!waiting && !placeProblem && cloudOn && runtime === IN_CLOUD),
  );

  React.useEffect(() => {
    if (models.length === 0) return;
    const current = models.find((m) => m.key === modelKey);
    if (current && current.harnesses.includes(harness)) return;
    const fallback = compatibleModel(models, harness);
    if (fallback) {
      setModelKey(fallback.key);
      setRouteId(fallback.routeId);
    }
  }, [harness, modelKey, models]);

  React.useEffect(() => {
    if (step === "scan" && setup.phase === "success") {
      setStep("done");
    }
  }, [step, setup.phase]);

  const chosenExistingAgent = existingAgents.find((a) => a.id === selectedAgentId) ?? createdAgent;
  const effectiveAgentName =
    agentMode === "existing"
      ? chosenExistingAgent?.title || "Managed agent"
      : agentName.trim() || "Connector Agent";

  const canContinue =
    agentMode === "existing"
      ? Boolean(chosenExistingAgent) && !createAgent.isPending
      : Boolean(
          agentName.trim() &&
            !waiting &&
            !placeProblem &&
            (runtime === IN_CLOUD ? cloudOn : Boolean(selectedTarget)) &&
            !createAgent.isPending,
        );

  const ensureAgent = async (): Promise<CaptainCard | null> => {
    if (agentMode === "existing") return chosenExistingAgent ?? null;
    if (createdAgent) return createdAgent;
    try {
      const card = await createAgent.mutateAsync({
        name: agentName.trim(),
        avatar: avatarDraft.avatar,
        captainKind: "connector",
        runOn: runtime === IN_CLOUD ? "cloud" : "target",
        targetId: runtime === IN_CLOUD ? undefined : selectedTarget?.id,
        projectId: projectId === NO_PROJECT ? undefined : projectId,
        harness,
        modelKey: modelKey || undefined,
        routeId: routeId || undefined,
      });
      setCreatedAgent(card);
      setSelectedAgentId(card.id);
      return card;
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Could not create managed agent");
      return null;
    }
  };

  const handleStartQr = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!canContinue) return;
    const agent = await ensureAgent();
    if (!agent) return;
    setStep("scan");
    setup.start({ region, botId: agent.id });
  };

  const handleManualConnect = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmedAppId = manualAppId.trim();
    const trimmedSecret = manualAppSecret.trim();
    if (!trimmedAppId || !trimmedSecret) {
      toast.error("App ID and App Secret are required");
      return;
    }
    const agent = await ensureAgent();
    if (!agent) return;
    const connectorName = manualName.trim() || `${larkRegionLabel(region)} · ${agent.title || "Agent"}`;
    createConnector.mutate(
      {
        kind: "lark",
        scope: "bot",
        name: connectorName,
        botId: agent.id,
        enabled: true,
        lark: { domain: region, appId: trimmedAppId, appSecret: trimmedSecret, createdVia: "manual" },
      },
      {
        onSuccess: (created) => {
          setManualDoneBotName(created.lark?.botName || created.name || connectorName);
          setStep("done");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const boundAgentId = createdAgent?.id || chosenExistingAgent?.id || "";
  const session = setup.session;
  const doneBotName =
    session?.botName || session?.connector?.lark?.botName || session?.connector?.name || manualDoneBotName || "Your bot";
  const doneAppId = session?.appId || session?.connector?.lark?.appId || manualAppId.trim();
  const doneRegion = session?.region ?? region;

  return (
    <>
      <div className="flex max-h-[calc(100dvh-2rem)] flex-col max-sm:h-full max-sm:max-h-none">
        <div className="flex h-11 shrink-0 items-center justify-between gap-2 px-5 pt-2 max-sm:h-12 max-sm:border-b-[0.5px] max-sm:border-border-1 max-sm:px-4">
          <div className="flex items-center gap-2.5">
            <DialogTitle className="min-w-0 truncate text-label font-medium tracking-[-0.01em] text-foreground">
              {step === "done"
                ? "Connector ready"
                : step === "manual"
                  ? `Connect existing ${larkRegionLabel(region)} app`
                  : step === "scan"
                    ? `Scan in ${larkRegionLabel(region)}`
                    : "Add connector"}
            </DialogTitle>
            {step !== "done" && <StepIndicator current={step === "configure" ? 1 : 2} total={2} />}
          </div>
          <DialogClose
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Close"
                onClick={() => setup.stop()}
                className="-mr-1.5 text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground"
              />
            }
          >
            <X className="size-4" strokeWidth={1.6} aria-hidden="true" />
          </DialogClose>
        </div>

        <DialogDescription className="sr-only">
          Bind a Feishu or Lark connector to a new or existing managed agent and choose Cloud or your device.
        </DialogDescription>

        {step === "configure" && (
          <form onSubmit={handleStartQr} onKeyDown={submitOnModEnter} className="flex min-h-0 flex-1 flex-col">
            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-5 pt-2 pb-3 max-sm:px-4">
              <AddConnectorAgentFields
                agentMode={agentMode}
                onAgentModeChange={setAgentMode}
                existingAgents={existingAgents}
                selectedAgentId={selectedAgentId}
                onSelectAgentId={setSelectedAgentId}
                agentName={agentName}
                onAgentNameChange={setAgentName}
                avatarDraft={avatarDraft}
                runtime={runtime}
                waitingRuntime={waiting}
                cloudOn={cloudOn}
                computers={computers}
                selectedTarget={selectedTarget}
                placeProblem={placeProblem}
                localWork={localWork}
                onPickRuntime={setPickedRuntime}
                onAddDevice={targetsQuery.data ? () => setAddDeviceOpen(true) : undefined}
                projects={projects}
                projectId={projectId}
                selectedProject={selectedProject}
                targetsPending={targetsQuery.isPending}
                targets={targets}
                onSelectProject={setProjectId}
                harness={harness}
                onSelectHarness={setHarness}
                modelKey={modelKey}
                routeId={routeId}
                onSelectModel={(key, rId) => {
                  setModelKey(key);
                  setRouteId(rId);
                }}
              />
              <div className="mt-1 border-t-[0.5px] border-border-1/80">
                <DialogRow label="Platform">
                  <div className="flex items-center gap-2">
                    <LarkLogo size={14} className="shrink-0" />
                    <RegionSegmented value={region} onChange={setRegion} />
                  </div>
                </DialogRow>
              </div>
            </div>

            <div className="flex shrink-0 items-center justify-between gap-2 border-t-[0.5px] border-border-1 px-5 py-3 max-sm:px-4">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ml-2 text-muted-foreground-2 hover:text-foreground"
                disabled={!canContinue}
                onClick={() => setStep("manual")}
              >
                Use an existing app
              </Button>
              <div className="flex items-center gap-2.5">
                <span className="hidden text-micro text-muted-foreground-3 sm:inline">⌘↵</span>
                <Button type="submit" variant="primary" size="sm" disabled={!canContinue}>
                  {createAgent.isPending ? "Creating…" : "Continue with QR"}
                </Button>
              </div>
            </div>
          </form>
        )}

        {step === "scan" && (
          <div className="flex flex-col">
            <div className="flex flex-col items-center gap-3 px-5 pt-3 pb-4">
              <div className="inline-flex items-center gap-1.5 rounded-md bg-section px-2.5 py-1 text-caption text-muted-foreground-1">
                <CaptainAvatar
                  avatar={createdAgent?.captainAvatar ?? chosenExistingAgent?.captainAvatar}
                  name={effectiveAgentName}
                  seed={boundAgentId || "agent"}
                  size={16}
                />
                <span className="max-w-[200px] truncate font-medium text-foreground">
                  {effectiveAgentName}
                </span>
                <span className="text-muted-foreground-3">·</span>
                <RuntimeBadge
                  runOn={createdAgent?.runOn ?? chosenExistingAgent?.runOn ?? (runtime === IN_CLOUD ? "cloud" : "target")}
                  targetName={createdAgent?.targetName ?? chosenExistingAgent?.targetName ?? selectedTarget?.name}
                />
              </div>
              <LarkQrScan
                region={region}
                setup={setup}
                onRetry={() => {
                  if (boundAgentId) setup.start({ region, botId: boundAgentId });
                }}
              />
            </div>
            <div className="flex items-center justify-between border-t-[0.5px] border-border-1 px-5 py-3">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ml-2 text-muted-foreground-1"
                onClick={() => {
                  setup.stop();
                  setStep("configure");
                }}
              >
                <ArrowLeft className="size-3.5" strokeWidth={1.6} />
                Back
              </Button>
              <span className="text-micro text-muted-foreground-3">Esc to close</span>
            </div>
          </div>
        )}

        {step === "manual" && (
          <form onSubmit={handleManualConnect} onKeyDown={submitOnModEnter} className="flex flex-col">
            <div className="flex flex-col gap-3 px-5 pt-3 pb-4">
              <p className="text-caption text-muted-foreground-2">
                Connect an existing {larkRegionLabel(region)} custom app with Bot capability and long-connection event delivery.
              </p>
              <div className="flex flex-col gap-1.5">
                <label htmlFor="connector-manual-name" className="text-caption font-medium text-foreground">
                  Bot name <span className="font-normal text-muted-foreground-3">(optional)</span>
                </label>
                <Input
                  id="connector-manual-name"
                  value={manualName}
                  onChange={(e) => setManualName(e.target.value)}
                  placeholder={`${larkRegionLabel(region)} Bot`}
                  className="h-8 text-caption"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label htmlFor="connector-manual-appid" className="text-caption font-medium text-foreground">
                  App ID
                </label>
                <Input
                  id="connector-manual-appid"
                  autoFocus
                  value={manualAppId}
                  onChange={(e) => setManualAppId(e.target.value)}
                  placeholder="cli_a1b2c3d4e5f6"
                  className="h-8 font-mono text-caption"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label htmlFor="connector-manual-secret" className="text-caption font-medium text-foreground">
                  App Secret
                </label>
                <Input
                  id="connector-manual-secret"
                  type="password"
                  value={manualAppSecret}
                  onChange={(e) => setManualAppSecret(e.target.value)}
                  placeholder="••••••••••••••••"
                  className="h-8 font-mono text-caption"
                />
              </div>
            </div>
            <div className="flex items-center justify-between border-t-[0.5px] border-border-1 px-5 py-3">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ml-2 text-muted-foreground-1"
                onClick={() => setStep("configure")}
              >
                <ArrowLeft className="size-3.5" strokeWidth={1.6} />
                Back
              </Button>
              <Button
                type="submit"
                variant="primary"
                size="sm"
                disabled={
                  !manualAppId.trim() ||
                  !manualAppSecret.trim() ||
                  createAgent.isPending ||
                  createConnector.isPending
                }
              >
                {createAgent.isPending || createConnector.isPending ? "Connecting…" : "Connect"}
              </Button>
            </div>
          </form>
        )}

        {step === "done" && (
          <div className="flex flex-col">
            <div className="px-5 pt-2 pb-5">
              <ConnectedMoment botName={doneBotName} captainName={effectiveAgentName} />
            </div>
            <div className="flex items-center justify-end gap-2 border-t-[0.5px] border-border-1 px-5 py-3">
              {boundAgentId && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    onClose();
                    nav.push(captainRoutePath({ id: boundAgentId }));
                  }}
                >
                  <MessageSquare className="size-3.5" strokeWidth={1.55} />
                  Open agent
                </Button>
              )}
              {doneAppId && <ChatLink region={doneRegion} appId={doneAppId} onOpen={onClose} />}
              <Button type="button" variant="primary" size="sm" onClick={onClose}>
                Done
              </Button>
            </div>
          </div>
        )}
      </div>

      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />
    </>
  );
}
