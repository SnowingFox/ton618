import * as React from "react";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { PlaceProblem } from "../projects/place-problem";
import { DEVICES_UNKNOWN, PROJECT_GONE, newThreadVisibility, pickedProject, startPlace, staysOnComputer } from "../projects/project-access-model";
import { isAway } from "../devboxes/devbox-utils";
import { IN_CLOUD, MachineMenu, OnlyYouLock, menuComputer } from "../projects/machine-menu";
import {
  Check,
  ChevronDown,
  Cloud,
  Container,
  Folder,
  FolderGit2,
  GitBranch,
  GitFork,
  Laptop,
  Lock,
  MonitorSmartphone,
  Plus,
  Server,
  Settings2,
  Sliders,
  Sparkles,
  Users,
  X,
} from "lucide-react";
import {
  withClipboardRanges,
  EMPTY_ATTACHMENTS,
  boxOf,
  draftAt,
  mapTyped,
  newThreadDraftKey,
  projectPlaceProblem,
  useBootstrap,
  useComposerStore,
  useCloudConfig,
  useCreateThread,
  useGitHostTokens,
  useModels,
  useProjects,
  useShellStore,
  useTargetGit,
  useTargets,
  useWorkspaceStore,
  withoutSent,
  type ExecutionTarget,
  type ModelCatalogEntry,
  type Project,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  PixelStarfield,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  Ton618Mark,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { isOfficialSelection } from "../billing/credits-model";
import { ComposerCreditsNotice } from "../billing/credits-notice";
import {
  FundingSheet,
  useFundingGate,
  type FundingNeed,
} from "../billing/funding-sheet";
import { HARNESS_META, compactPath } from "../common/format";
import {
  findModelEntry,
  isModelSelectable,
  pickCompatibleModel,
} from "../model-picker/model-compat";
import { ComposerCard } from "../composer/composer-card";
import {
  hasLeadingPlanToken,
  prependLeadingPlanToken,
  stripLeadingPlanToken,
  type ComposerSubmitMeta,
} from "../composer/composer-logic";
import { useNavigation } from "../navigation";
import { BranchPicker, type BranchPickerSelection } from "../git/branch-picker";
import { AddDeviceDialog } from "../machines/devices-section";
import { AddProjectDialog } from "../projects/add-project-dialog";
import { ComposerProjectPicker } from "../projects/composer-project-picker";
import { projectCwdOnTarget, targetForPickedProject, threadCreateCwd, userCloudReadinessForProject } from "../projects/new-project-model";
import { TopBar } from "../shell/topbar";
import { useLocalWorkOffer } from "../cloud/local-work-offer";
import { useCloudModel } from "./use-cloud-model";


export function HomePage(): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const cloudConfigQuery = useCloudConfig();
  const modelsQuery = useModels();
  const createThread = useCreateThread();
  const fundingGate = useFundingGate();

  // Each workspace keeps its own new-thread draft (and attachments), so text typed here
  // never follows you into another workspace (F8).
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const draftKey = newThreadDraftKey(
    activeWorkspaceId || bootstrapQuery.data?.workspace?.id,
  );
  React.useEffect(() => {
    useComposerStore.getState().claimLegacyNewThreadDraft(draftKey);
  }, [draftKey]);
  const typed = useComposerStore((s) => boxOf(draftAt(s, draftKey)).typed);
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const editDraft = useComposerStore((s) => s.editDraft);
  const harness = useComposerStore((s) => s.harness);
  const setHarness = useComposerStore((s) => s.setHarness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  const setModel = useComposerStore((s) => s.setModel);
  const effort = useComposerStore((s) => s.effort);
  const setEffort = useComposerStore((s) => s.setEffort);
  const fastMode = useComposerStore((s) => s.fastMode);
  const setFastMode = useComposerStore((s) => s.setFastMode);
  const planMode = useComposerStore((s) => s.planMode);
  const setPlanMode = useComposerStore((s) => s.setPlanMode);
  const permissionMode = useComposerStore((s) => s.permissionMode);
  const setPermissionMode = useComposerStore((s) => s.setPermissionMode);
  const favorites = useComposerStore((s) => s.favorites);
  const attachments = useComposerStore(
    (s) => s.attachmentsByThread[draftKey] ?? EMPTY_ATTACHMENTS,
  );
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const selectedProjectId = useComposerStore((s) => s.selectedProjectId);
  const setSelectedProjectId = useComposerStore((s) => s.setSelectedProjectId);
  const selectedTargetId = useComposerStore((s) => s.selectedTargetId);
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  const selectedBranch = useComposerStore((s) => s.selectedBranch);
  const setSelectedBranch = useComposerStore((s) => s.setSelectedBranch);

  const welcomeDismissed = useShellStore((s) => s.welcomeDismissed);
  const setWelcomeDismissed = useShellStore((s) => s.setWelcomeDismissed);

  const [createWorktree, setCreateWorktree] = React.useState(false);
  const [branchPickerOpen, setBranchPickerOpen] = React.useState(false);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);
  const [visibilityChoice, setVisibilityChoice] = React.useState<
    "workspace" | "private" | null
  >(null);
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [fundingNeeds, setFundingNeeds] = React.useState<FundingNeed[]>([
    "machine",
  ]);
  const pendingSubmitRef = React.useRef<{
    text: string;
    meta?: ComposerSubmitMeta;
  } | null>(null);

  const workspace = bootstrapQuery.data?.workspace;
  const allowPrivateThreads = workspace?.allowPrivateThreads !== false;

  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);
  const allTargets = targetsQuery.data ?? [];
  // Devices only: the cloud target is virtual and cloud machines are operator-only (TON-204).
  const targets = allTargets.filter((t) => !t.machineId && t.kind !== "docker" && t.kind !== "cloud");
  const defaultLocalTarget = targets.find((t) => t.isDefault) ?? targets[0];
  const models = modelsQuery.data ?? [];

  const cloudConfig = cloudConfigQuery.data;
  const cloudEnabled = Boolean(cloudConfig?.enabled);

  const { project: selectedProject, state: projectState } = pickedProject(selectedProjectId, projectsQuery);
  const projectKnown = projectState === "none" || projectState === "ready";
  const onlyYou = Boolean(selectedProject?.onlyUserId); // its threads are always private
  const threadVisibility = newThreadVisibility(selectedProject, workspace, visibilityChoice);

  // Cloud (a sandbox per thread, TON-204) is the default when the server has it and no device
  // was explicitly chosen. Size comes from the project's setup (no picker here).
  const place = startPlace({
    project: selectedProject,
    projectKnown,
    choice: selectedTargetId,
    devices: targetsQuery.data && targets,
    cloudEnabled: cloudConfigQuery.isLoading ? undefined : cloudEnabled,
  });
  const { onCloud: isCloudAuto, target: activeTarget, chosen: deviceChosen, problem: placeProblem, loading: placeLoading = false } = place;

  // A project lives on one or more of my machines, each with its own path (TON-161). On a
  // machine where it isn't checked out yet the target's default folder stands in (a repo project
  // is cloned or found there by the server on first run).
  const projectPathOnActiveTarget = projectCwdOnTarget(selectedProject, activeTarget?.id);
  const effectiveCwd = isCloudAuto
    ? ""
    : projectPathOnActiveTarget ||
      activeTarget?.defaultCwd ||
      "";
  const gitQuery = useTargetGit(activeTarget?.id, effectiveCwd, {
    enabled: !isCloudAuto && Boolean(activeTarget?.id && effectiveCwd),
  });

  // Plain folders (no git) get no branch and no worktree option at all.
  const isFolder = !isCloudAuto && gitQuery.data?.isRepo === false;
  const folderName = effectiveCwd
    ? effectiveCwd.replace(/\/+$/, "").split("/").pop() || effectiveCwd
    : "";
  const currentBranch = isFolder
    ? ""
    : selectedBranch ||
      gitQuery.data?.branch ||
      selectedProject?.defaultBranch ||
      "main";

  const onOneComputer = staysOnComputer(selectedProject);
  const localWork = useLocalWorkOffer(selectedProject, isCloudAuto);
  const offline = isAway(activeTarget) || localWork.away;
  const cloudBranch = selectedProject?.repoUrl?.trim() ? selectedProject.defaultBranch || "main" : undefined;
  useCloudModel({ onCloud: isCloudAuto, models, harness, modelKey, routeId, setModel });
  const selectedModelEntry = findModelEntry(models, modelKey, routeId);
  const usesOfficialSelected = isOfficialSelection(
    routeId,
    modelKey,
    selectedModelEntry?.routeKind,
  );

  const gitHostTokens = useGitHostTokens({ retry: false, staleTime: 30_000 }).data;
  const handleSelectProject = (project: Project | null, meta?: { cloudReady?: boolean }) => {
    if (!project) { setSelectedProjectId(null); setSelectedBranch(null); return; }
    setSelectedProjectId(project.id);
    const cloudReady = meta?.cloudReady ?? userCloudReadinessForProject(project, gitHostTokens);
    const next = targetForPickedProject(project, { onCloud: isCloudAuto, targetId: activeTarget?.id }, CLOUD_AUTO_TARGET_ID, { cloudReady, fallbackDeviceId: defaultLocalTarget?.id });
    if (next) setSelectedTargetId(next);
    else if (cloudReady === false && isCloudAuto) toast.message("This repository is set up for devices only — select a device or enable Cloud access in Git host settings.");
    setSelectedBranch(project.defaultBranch ?? null);
    if (project.defaultHarness) {
      setHarness(project.defaultHarness);
    }
    if (project.defaultModelKey && project.defaultRouteId) {
      setModel(project.defaultModelKey, project.defaultRouteId);
    }
  };

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModel(entry.key, entry.routeId);
  };

  const selectTarget = (target: ExecutionTarget) => {
    setSelectedTargetId(target.id);
  };

  const submitThread = React.useCallback(
    async (
      text: string,
      meta?: ComposerSubmitMeta,
      opts?: { skipFundingCheck?: boolean },
    ) => {
      if (!projectKnown) {
        if (projectState === "gone") toast.error(PROJECT_GONE);
        return;
      }
      if (placeLoading) {
        if (targetsQuery.isError) toast.error(DEVICES_UNKNOWN);
        return;
      }
      if (placeProblem) {
        toast.error(placeProblem);
        return;
      }
      if (offline) return; // the chip says so, and the text stays
      if (!isCloudAuto && !activeTarget) {
        toast.error("No machine available. Add one on the Devices page first.");
        return;
      }

      // Strict harness compatibility: never send e.g. a DeepSeek route to Codex.
      const current = findModelEntry(models, modelKey, routeId);
      const resolvedModel =
        current && isModelSelectable(current, harness)
          ? current
          : pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);
      if (models.length > 0 && !resolvedModel) {
        toast.error(
          `No model available for ${HARNESS_META[harness].label}. Add one in Settings → Models.`,
        );
        return;
      }
      if (
        resolvedModel &&
        (resolvedModel.key !== modelKey || resolvedModel.routeId !== routeId)
      ) {
        setModel(resolvedModel.key, resolvedModel.routeId);
      }

      const runsOnCloud = isCloudAuto;
      const usesOfficialModel = isOfficialSelection(
        resolvedModel?.routeId ?? routeId,
        resolvedModel?.key ?? modelKey,
        resolvedModel?.routeKind,
      );

      if (!opts?.skipFundingCheck) {
        const needs = fundingGate.checkFunding({
          runsOnCloud,
          usesOfficialModel,
        });
        if (needs.length > 0) {
          pendingSubmitRef.current = { text, meta };
          setFundingNeeds(needs);
          setFundingOpen(true);
          return;
        }
      }

      const skillAttachments = (meta?.skills ?? []).map((sk) => ({
        id: `skill:${sk.name}`,
        kind: "skill" as const,
        name: sk.name,
        path: sk.path,
      }));
      const outgoingAttachments = withClipboardRanges(text, meta?.pasted, [
        ...attachments.filter((a) => a.kind !== "skill"),
        ...skillAttachments,
      ]);

      const initialMessage =
        text ||
        (attachments.some((a) => a.kind === "image")
          ? "See attached image."
          : attachments.length > 0
            ? "See attached file."
            : "");

      const effectivePlanMode = meta?.planMode ?? false;

      const sent = draftAt(useComposerStore.getState(), draftKey);
      try {
        const thread = await createThread.mutateAsync({
          projectId: selectedProject?.id,
          runOn: isCloudAuto ? "cloud" : "target",
          ...localWork.input,
          targetId: isCloudAuto ? undefined : activeTarget?.id,
          visibility: threadVisibility,
          // A repo project off its home machine sends no cwd: the server uses the recorded
          // checkout there or clones it (TON-161).
          cwd: isCloudAuto
            ? undefined
            : threadCreateCwd(selectedProject, activeTarget?.id, effectiveCwd),
          branch: isCloudAuto
            ? selectedProject?.defaultBranch || undefined
            : currentBranch || undefined,
          createWorktree: !isCloudAuto && !onOneComputer && createWorktree && !isFolder,
          harness,
          modelKey: resolvedModel?.key || modelKey || "claude-sonnet-4-5",
          routeId: resolvedModel?.routeId || routeId || "default",
          effort,
          fastMode,
          planMode: effectivePlanMode,
          permissionMode,
          initialMessage,
          attachments:
            outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
        });
        pendingSubmitRef.current = null;
        // What was written while it was created stays.
        editDraft(draftKey, (now) => withoutSent(now, sent));
        for (const { id } of attachments) removeAttachment(id, draftKey);
        setPlanMode(false);
        nav.push(`/threads/${thread.id}`);
      } catch (err) {
        toast.error(
          err instanceof Error ? err.message : "Couldn't create thread",
        );
      }
    },
    [
      activeTarget,
      attachments,
      createThread,
      createWorktree,
      currentBranch,
      draftKey,
      editDraft,
      effectiveCwd,
      effort,
      fastMode,
      favorites,
      fundingGate,
      harness,
      isCloudAuto,
      isFolder,
      localWork.input,
      onOneComputer,
      modelKey,
      models,
      nav,
      offline,
      permissionMode,
      placeLoading,
      placeProblem,
      projectKnown,
      projectState,
      removeAttachment,
      routeId,
      selectedProject?.defaultBranch,
      selectedProject?.id,
      setModel,
      setPlanMode,
      targetsQuery.isError,
      threadVisibility,
    ],
  );

  const handleSubmit = (text: string, meta?: ComposerSubmitMeta) => {
    void submitThread(text, meta);
  };

  return (
    <div
      data-slot="home-page"
      className="relative flex min-h-0 flex-1 flex-col overflow-hidden [background-image:var(--gradient-panel-air)]"
    >
      <PixelStarfield />
      <TopBar transparent bordered={false} className="relative z-10" />

      <div className="relative z-10 flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-2.5 sm:px-4">
        <div className="flex w-full max-w-[712px] flex-col pb-[6dvh] sm:pb-[10dvh]">
          {/* Halftone pixel Ton618 hero mark */}
          <div className="mb-3.5 flex flex-col items-center gap-1.5 text-center sm:mb-5 sm:gap-2">
            <Ton618Mark
              size={44}
              className="text-foreground/90 transition-opacity"
            />
            {!welcomeDismissed && (
              <p className="text-caption text-muted-foreground-2">
                What are we building today?
              </p>
            )}
          </div>

          {/* Top Selector Strip */}
          <div className="flex min-h-8 flex-wrap items-center gap-1 px-0.5 pb-1.5 sm:gap-1.5 sm:px-1">
            {/* ProjectSelect */}
            <ComposerProjectPicker
              projects={projects}
              selected={selectedProject}
              unknown={projectKnown ? undefined : projectState === "gone" ? "gone" : "loading"}
              targets={targetsQuery.isPending ? undefined : targets}
              cloudEnabled={cloudEnabled}
              activeTargetId={isCloudAuto ? undefined : activeTarget?.id}
              activeTargetName={activeTarget?.name}
              onSelect={handleSelectProject}
              onNew={() => setAddProjectOpen(true)}
              onManage={() => nav.push("/projects")}
            />

            <MachineMenu
              slot="target-select"
              className="max-w-[205px] sm:max-w-[250px]"
              value={isCloudAuto ? IN_CLOUD : activeTarget?.id}
              loading={(placeLoading || projectState === "loading") && !deviceChosen}
              cloud={cloudEnabled}
              computers={targets.map((t) => menuComputer(t, selectedProject))}
              fixed={onOneComputer}
              problem={placeProblem}
              branch={cloudBranch}
              localWork={localWork}
              onPick={(value) => setSelectedTargetId(value === IN_CLOUD ? CLOUD_AUTO_TARGET_ID : value)}
              onAddDevice={targetsQuery.data && (() => setAddDeviceOpen(true))}
            />

            {/* Right-aligned Visibility toggle + RepoBranchSelect */}
            <div className="ml-auto flex items-center gap-1">
              {onlyYou && <OnlyYouLock />}
              {allowPrivateThreads && !onlyYou && (
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type="button"
                        data-slot="thread-visibility-toggle"
                        aria-pressed={threadVisibility === "private"}
                        onClick={() =>
                          setVisibilityChoice(
                            threadVisibility === "private"
                              ? "workspace"
                              : "private",
                          )
                        }
                        className={cn(
                          "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium transition-colors outline-none",
                          threadVisibility === "private"
                            ? "bg-secondary text-foreground"
                            : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                        )}
                      />
                    }
                  >
                    {threadVisibility === "private" ? (
                      <>
                        <Lock className="size-3.5 shrink-0" />
                        <span>Private</span>
                      </>
                    ) : (
                      <>
                        <Users className="size-3.5 shrink-0 text-muted-foreground-2" />
                        <span>Team</span>
                      </>
                    )}
                  </TooltipTrigger>
                  <TooltipContent side="top">
                    {threadVisibility === "private"
                      ? "Private thread — only visible to you"
                      : "Team thread — visible to workspace members"}
                  </TooltipContent>
                </Tooltip>
              )}

              {isCloudAuto && cloudBranch && (
                <span data-slot="branch-select" className="inline-flex h-7 min-w-0 items-center gap-1.5 rounded-md px-2 font-mono text-caption font-medium text-muted-foreground-1">
                  <GitBranch aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="max-w-[110px] truncate sm:max-w-[140px]">{cloudBranch}</span>
                </span>
              )}
              {!isCloudAuto && !onOneComputer && (
                isFolder ? (
                  <span
                    data-slot="branch-select"
                    title={`${effectiveCwd} is not a git repository`}
                    className="inline-flex h-7 max-w-[200px] items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-1"
                  >
                    <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span className="truncate">Folder · {folderName}</span>
                  </span>
                ) : (
                  <Popover open={branchPickerOpen} onOpenChange={setBranchPickerOpen}>
                    <PopoverTrigger
                      render={
                        <button
                          type="button"
                          data-slot="branch-select"
                          className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 font-mono text-caption font-medium text-muted-foreground-1 transition-colors outline-none hover:bg-secondary hover:text-foreground"
                        />
                      }
                    >
                      {createWorktree ? (
                        <GitFork className="size-3.5 text-primary-ink" />
                      ) : (
                        <GitBranch className="size-3.5 text-muted-foreground-2" />
                      )}
                      <span className="max-w-[110px] truncate sm:max-w-[140px]">
                        {currentBranch}
                      </span>
                      {createWorktree && (
                        <span className="rounded-sm bg-primary-soft px-1 py-px text-[10px] text-primary-ink">
                          worktree
                        </span>
                      )}
                      <ChevronDown className="size-3 text-muted-foreground-2" />
                    </PopoverTrigger>

                    <PopoverContent align="end" sideOffset={6} className="w-80 gap-0 overflow-hidden p-0">
                      <BranchPicker
                        targetId={activeTarget?.id}
                        cwd={effectiveCwd}
                        currentBranch={currentBranch}
                        context="new-thread"
                        onSelect={(sel: BranchPickerSelection) => {
                          setSelectedBranch(sel.branch);
                          setCreateWorktree(sel.mode === "worktree");
                          setBranchPickerOpen(false);
                        }}
                      />
                    </PopoverContent>
                  </Popover>
                )
              )}
            </div>
          </div>

          {/* Credits only where they matter: an Official model or Cloud on a server
              that bills them, and the workspace can't pay (TON-92). */}
          <ComposerCreditsNotice
            className="mb-2"
            usesOfficialModel={usesOfficialSelected}
            runsOnCloud={isCloudAuto}
            onUseLocal={
              defaultLocalTarget ? () => selectTarget(defaultLocalTarget) : undefined
            }
          />

          <PlaceProblem className="mb-2 px-1">{placeProblem}</PlaceProblem>
          {/* Shared Composer Card */}
          <ComposerCard
            draftKey={draftKey}
            onSubmit={handleSubmit}
            onClear={() => {
              clearDraft(draftKey);
              clearAttachments(draftKey);
            }}
            isSubmitting={createThread.isPending || offline || Boolean(placeProblem) || projectState === "loading" || (placeLoading && !targetsQuery.isError)}
            target={activeTarget}
            cwd={effectiveCwd}
            harness={harness}
            onHarnessChange={setHarness}
            modelKey={modelKey}
            routeId={routeId}
            onSelectModel={handleSelectModel}
            effort={effort}
            onEffortChange={setEffort}
            fastMode={fastMode}
            onFastModeChange={setFastMode}
            planMode={planMode}
            onPlanModeChange={setPlanMode}
            permissionMode={permissionMode}
            onPermissionModeChange={setPermissionMode}
            attachments={attachments}
            onAddAttachment={(att) => addAttachment(att, draftKey)}
            onRemoveAttachment={(id) => removeAttachment(id, draftKey)}
            autoFocus
          />

          {/* Dismissible Welcome Pills */}
          {!welcomeDismissed && (
            <div className="mt-3 flex flex-wrap items-center justify-center gap-1.5 px-1 sm:mt-4">
              {projects.length > 0 ? (
                <>
                  {projects.slice(0, 4).map((project) => (
                    <button
                      key={project.id}
                      type="button"
                      onClick={() => handleSelectProject(project)}
                      className={cn(
                        "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 text-caption shadow-plate backdrop-blur-[2px] transition-colors",
                        selectedProject?.id === project.id
                          ? "border-primary/35 bg-primary-soft text-primary-ink"
                          : "border-border-2 bg-card/85 text-muted-foreground-1 hover:border-border-3 hover:bg-card hover:text-foreground",
                      )}
                    >
                      <FolderGit2 className="size-3" />
                      <span className="max-w-[140px] truncate">
                        {project.name}
                      </span>
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={() => {
                      const planned = hasLeadingPlanToken(typed);
                      const change = planned ? stripLeadingPlanToken : prependLeadingPlanToken;
                      editDraft(draftKey, (d) => mapTyped(d, change));
                      setPlanMode(!planned);
                    }}
                    className={cn(
                      "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 text-caption shadow-plate backdrop-blur-[2px] transition-colors",
                      hasLeadingPlanToken(typed)
                        ? "border-primary/35 bg-primary-soft text-primary-ink"
                        : "border-border-2 bg-card/85 text-muted-foreground-1 hover:border-border-3 hover:bg-card hover:text-foreground",
                    )}
                  >
                    <Sparkles className="size-3" />
                    <span>Start in Plan Mode</span>
                  </button>
                </>
              ) : (
                <>
                  <button
                    type="button"
                    onClick={() => setAddProjectOpen(true)}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Plus className="size-3" />
                    <span>Add project</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/devices")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Server className="size-3" />
                    <span>Connect SSH Devbox</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/settings/models")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Sliders className="size-3" />
                    <span>Configure Magpie / Models</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      editDraft(draftKey, (d) => mapTyped(d, prependLeadingPlanToken));
                      setPlanMode(true);
                    }}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Sparkles className="size-3" />
                    <span>Start in Plan Mode</span>
                  </button>
                </>
              )}

              <button
                type="button"
                onClick={() => setWelcomeDismissed(true)}
                aria-label="Dismiss suggestions"
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-full text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-muted-foreground-1"
              >
                <X className="size-3" />
              </button>
            </div>
          )}
        </div>
      </div>

      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        defaultTargetId={activeTarget?.id ?? defaultLocalTarget?.id}
        onCreated={(project) => handleSelectProject(project)}
      />

      <FundingSheet
        open={fundingOpen}
        onOpenChange={(open) => {
          setFundingOpen(open);
          if (!open) pendingSubmitRef.current = null;
        }}
        needs={fundingNeeds}
        returnUrl="/new"
        onFunded={() => {
          void cloudConfigQuery.refetch();
          const pending = pendingSubmitRef.current;
          pendingSubmitRef.current = null;
          if (pending) {
            void submitThread(pending.text, pending.meta, {
              skipFundingCheck: true,
            });
          }
        }}
        onSwitchToLocal={
          defaultLocalTarget
            ? () => {
                selectTarget(defaultLocalTarget);
                pendingSubmitRef.current = null;
                toast.success(`Switched to ${defaultLocalTarget.name}`);
              }
            : undefined
        }
      />
    </div>
  );
}
