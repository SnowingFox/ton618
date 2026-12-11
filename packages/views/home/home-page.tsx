import * as React from "react";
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
  Plus,
  Server,
  Sliders,
  Sparkles,
  X,
} from "lucide-react";
import {
  EMPTY_ATTACHMENTS,
  NEW_THREAD_DRAFT_KEY,
  useComposerStore,
  useCreateThread,
  useMachines,
  useModels,
  useProjects,
  useShellStore,
  useTargetGit,
  useTargets,
  type ExecutionTarget,
  type MachineView,
  type ModelCatalogEntry,
  type Project,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Ton618Mark,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, compactPath } from "../common/format";
import {
  findModelEntry,
  isModelCompatible,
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
import { isMachineAwake, resolveDisplayStatus } from "../machines/machine-model";
import { MachineStatusDot, MachineStatusLabel } from "../machines/machine-status";
import { NewMachineDialog } from "../machines/new-machine-dialog";
import { AddProjectDialog } from "../projects/add-project-dialog";
import { TopBar } from "../shell/topbar";

function TargetKindIcon({
  kind,
  className,
}: {
  kind: ExecutionTarget["kind"];
  className?: string;
}): React.JSX.Element {
  switch (kind) {
    case "ssh":
      return <Server className={className} />;
    case "docker":
      return <Container className={className} />;
    case "local":
    default:
      return <Laptop className={className} />;
  }
}

function targetStatusDotClass(status: ExecutionTarget["status"]): string {
  switch (status) {
    case "online":
      return "bg-success";
    case "probing":
      return "animate-pulse bg-muted-foreground-2";
    case "error":
      return "bg-destructive";
    case "offline":
    case "unknown":
    default:
      return "bg-muted-foreground-3";
  }
}

export function HomePage(): React.JSX.Element {
  const nav = useNavigation();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const machinesQuery = useMachines();
  const modelsQuery = useModels();
  const createThread = useCreateThread();

  const draft = useComposerStore(
    (s) => s.draftsByThread[NEW_THREAD_DRAFT_KEY] ?? "",
  );
  const setDraft = useComposerStore((s) => s.setDraft);
  const clearDraft = useComposerStore((s) => s.clearDraft);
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
    (s) => s.attachmentsByThread[NEW_THREAD_DRAFT_KEY] ?? EMPTY_ATTACHMENTS,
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
  const [newMachineOpen, setNewMachineOpen] = React.useState(false);
  // A machine picked before its execution target exists (just created) is tracked by id.
  const [machineChoice, setMachineChoice] = React.useState<string | null>(null);

  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);
  const allTargets = targetsQuery.data ?? [];
  // Cloud machines are listed from /machines (with their lifecycle); devboxes are Local + SSH only.
  const targets = allTargets.filter((t) => !t.machineId && t.kind !== "docker");
  const machines = (machinesQuery.data ?? []).filter((m) => !m.optimistic);
  const models = modelsQuery.data ?? [];

  const selectedMachine = React.useMemo<MachineView | undefined>(() => {
    if (machineChoice) {
      const chosen = machines.find((m) => m.id === machineChoice);
      if (chosen) return chosen;
    }
    if (!selectedTargetId) return undefined;
    const target = allTargets.find((t) => t.id === selectedTargetId);
    return target?.machineId
      ? machines.find((m) => m.id === target.machineId)
      : machines.find((m) => m.targetId === selectedTargetId);
  }, [allTargets, machineChoice, machines, selectedTargetId]);
  const machineTarget = selectedMachine?.targetId
    ? allTargets.find((t) => t.id === selectedMachine.targetId)
    : undefined;
  // Git on a sleeping machine would wake nothing and just fail: only ask while it is awake.
  const machineAwake = selectedMachine
    ? isMachineAwake(resolveDisplayStatus(selectedMachine))
    : false;

  const selectedProject = React.useMemo(
    () => projects.find((p) => p.id === selectedProjectId) ?? null,
    [projects, selectedProjectId],
  );

  // Auto-resolve target: machine -> selected -> project's target -> default target -> first target
  const activeTarget = React.useMemo(() => {
    if (selectedMachine) return machineTarget;
    if (selectedTargetId) {
      const exact = targets.find((t) => t.id === selectedTargetId);
      if (exact) return exact;
    }
    if (selectedProject) {
      const projTarget = targets.find((t) => t.id === selectedProject.targetId);
      if (projTarget) return projTarget;
    }
    return targets.find((t) => t.isDefault) ?? targets[0];
  }, [targets, selectedTargetId, selectedProject, selectedMachine, machineTarget]);

  // Initial / harness-compatible model selection is handled inside ComposerCard
  // (pickCompatibleModel), so a model the harness can't run is never submitted.

  // A project's cwd is a path on the project's own target. On any other target (e.g. a
  // Cloud Devbox picked for a local project) it doesn't exist, so use that target's default.
  const projectOnActiveTarget = Boolean(
    selectedProject && activeTarget && selectedProject.targetId === activeTarget.id,
  );
  const effectiveCwd =
    (projectOnActiveTarget ? selectedProject?.cwd : "") ||
    activeTarget?.defaultCwd ||
    "";
  const gitQuery = useTargetGit(activeTarget?.id, effectiveCwd, {
    enabled: Boolean(activeTarget?.id && effectiveCwd) && (!selectedMachine || machineAwake),
  });

  // Plain folders (no git) get no branch and no worktree option at all.
  const isFolder = gitQuery.data?.isRepo === false;
  const folderName = effectiveCwd
    ? effectiveCwd.replace(/\/+$/, "").split("/").pop() || effectiveCwd
    : "";
  const currentBranch = isFolder
    ? ""
    : selectedBranch ||
      gitQuery.data?.branch ||
      selectedProject?.defaultBranch ||
      "main";

  const handleSelectProject = (project: Project | null) => {
    if (!project) {
      setSelectedProjectId(null);
      setSelectedBranch(null);
      return;
    }
    setSelectedProjectId(project.id);
    if (!selectedMachine) setSelectedTargetId(project.targetId);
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
    setMachineChoice(null);
    setSelectedTargetId(target.id);
  };

  const selectMachine = (machine: Pick<MachineView, "id" | "targetId">) => {
    setMachineChoice(machine.id);
    setSelectedTargetId(machine.targetId ?? null);
  };

  const handleSubmit = (text: string, meta?: ComposerSubmitMeta) => {
    if (!activeTarget && !selectedMachine) {
      toast.error("No machine available. Add one on the Machines page first.");
      return;
    }

    // Strict harness compatibility: never send e.g. a DeepSeek route to Codex.
    const current = findModelEntry(models, modelKey, routeId);
    const resolvedModel =
      current && isModelCompatible(current, harness)
        ? current
        : pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);
    if (models.length > 0 && !resolvedModel) {
      toast.error(`No model available for ${HARNESS_META[harness].label}. Add one in Settings → Models.`);
      return;
    }
    if (resolvedModel && (resolvedModel.key !== modelKey || resolvedModel.routeId !== routeId)) {
      setModel(resolvedModel.key, resolvedModel.routeId);
    }

    const skillAttachments = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill" as const,
      name: sk.name,
      path: sk.path,
    }));
    const outgoingAttachments = [
      ...attachments.filter((a) => a.kind !== "skill"),
      ...skillAttachments,
    ];

    const initialMessage =
      text.trim() ||
      (attachments.some((a) => a.kind === "image")
        ? "See attached image."
        : attachments.length > 0
          ? "See attached file."
          : "");

    const effectivePlanMode = meta?.planMode ?? false;

    createThread.mutate(
      {
        projectId: selectedProject?.id,
        targetId: activeTarget?.id,
        // A sleeping machine is fine: it wakes when the first turn starts.
        machineId: selectedMachine?.id,
        cwd: effectiveCwd || undefined,
        branch: currentBranch || undefined,
        createWorktree: createWorktree && !isFolder,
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
      },
      {
        onSuccess: (thread) => {
          clearDraft(NEW_THREAD_DRAFT_KEY);
          clearAttachments(NEW_THREAD_DRAFT_KEY);
          setPlanMode(false);
          nav.push(`/threads/${thread.id}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <div
      data-slot="home-page"
      className="flex min-h-0 flex-1 flex-col [background-image:var(--gradient-panel-air)]"
    >
      <TopBar transparent bordered={false} />

      <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-2.5 sm:px-4">
        <div className="flex w-full max-w-[712px] flex-col pb-[6dvh] sm:pb-[10dvh]">
          {/* Subtle pixel Ton618 mark */}
          <div className="mb-3.5 flex flex-col items-center gap-1.5 text-center sm:mb-5 sm:gap-2">
            <Ton618Mark
              size={28}
              className="text-foreground/85 transition-opacity"
            />
            {!welcomeDismissed && (
              <p className="text-caption text-muted-foreground-2">
                What are we building today?
              </p>
            )}
          </div>

          {/* Top Selector Strip */}
          <div className="flex min-h-8 flex-wrap items-center gap-1 px-1 pb-1.5 sm:gap-2 sm:px-3">
            {/* ProjectSelect */}
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <button
                    type="button"
                    data-slot="project-select"
                    className="inline-flex h-7 max-w-[165px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground sm:max-w-[220px]"
                  />
                }
              >
                <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-1" />
                <span className="truncate">
                  {selectedProject ? selectedProject.name : "No project"}
                </span>
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
              </DropdownMenuTrigger>

              <DropdownMenuContent align="start" className="w-64">
                <DropdownMenuLabel>Project</DropdownMenuLabel>
                <DropdownMenuItem onClick={() => handleSelectProject(null)}>
                  <span className="flex-1 text-muted-foreground-1">
                    No project (target default dir)
                  </span>
                  {!selectedProject && <Check className="size-3.5 text-primary" />}
                </DropdownMenuItem>

                {projects.length > 0 && <DropdownMenuSeparator />}

                {projects.map((project) => (
                  <DropdownMenuItem
                    key={project.id}
                    onClick={() => handleSelectProject(project)}
                    className="flex items-start gap-2"
                  >
                    <FolderGit2 className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate font-medium text-foreground">
                        {project.name}
                      </span>
                      <span className="truncate font-mono text-[10px] text-muted-foreground-2">
                        {compactPath(project.cwd)}
                      </span>
                    </div>
                    {selectedProject?.id === project.id && (
                      <Check className="mt-0.5 size-3.5 shrink-0 text-primary" />
                    )}
                  </DropdownMenuItem>
                ))}

                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => setAddProjectOpen(true)}>
                  <Plus className="size-3.5 text-primary" />
                  <span className="font-medium text-primary-ink">
                    Add project
                  </span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            {/* TargetSelect */}
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <button
                    type="button"
                    data-slot="target-select"
                    className="inline-flex h-7 max-w-[165px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground sm:max-w-[220px]"
                  />
                }
              >
                {selectedMachine ? (
                  <>
                    <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" />
                    <span className="truncate">{selectedMachine.name}</span>
                    <MachineStatusDot machine={selectedMachine} />
                  </>
                ) : activeTarget ? (
                  <>
                    <TargetKindIcon
                      kind={activeTarget.kind}
                      className="size-3.5 shrink-0 text-muted-foreground-1"
                    />
                    <span className="truncate">{activeTarget.name}</span>
                    <span
                      data-slot="target-status-dot"
                      aria-label={activeTarget.status}
                      className={cn(
                        "size-1.5 shrink-0 rounded-full",
                        targetStatusDotClass(activeTarget.status),
                      )}
                    />
                  </>
                ) : (
                  <>
                    <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span className="text-muted-foreground-2">
                      Select target
                    </span>
                  </>
                )}
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
              </DropdownMenuTrigger>

              <DropdownMenuContent align="start" className="w-72">
                <DropdownMenuLabel>Cloud machines</DropdownMenuLabel>
                {machines.map((machine) => (
                  <DropdownMenuItem
                    key={machine.id}
                    onClick={() => selectMachine(machine)}
                    className="flex items-start gap-2"
                  >
                    <Cloud className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate font-medium text-foreground">
                        {machine.name}
                      </span>
                      <MachineStatusLabel
                        machine={machine}
                        className="text-[10px] text-muted-foreground-2"
                      />
                    </div>
                    {selectedMachine?.id === machine.id && (
                      <Check className="mt-0.5 size-3.5 shrink-0 text-primary" />
                    )}
                  </DropdownMenuItem>
                ))}
                <DropdownMenuItem onClick={() => setNewMachineOpen(true)}>
                  <Plus className="size-3.5 text-muted-foreground-1" />
                  <span className="text-foreground">New cloud machine…</span>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuLabel>Local &amp; SSH</DropdownMenuLabel>
                {targets.map((target) => (
                  <DropdownMenuItem
                    key={target.id}
                    onClick={() => selectTarget(target)}
                    className="flex items-start gap-2"
                  >
                    <TargetKindIcon
                      kind={target.kind}
                      className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1"
                    />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="flex items-center gap-1.5 font-medium text-foreground">
                        <span className="truncate">{target.name}</span>
                        <span
                          aria-label={target.status}
                          className={cn(
                            "size-1.5 shrink-0 rounded-full",
                            targetStatusDotClass(target.status),
                          )}
                        />
                      </span>
                      <span className="truncate font-mono text-[10px] text-muted-foreground-2">
                        {target.kind === "ssh"
                          ? target.ssh?.hostAlias || target.ssh?.host
                          : target.kind === "docker"
                            ? target.docker?.containerName ||
                              target.docker?.image
                            : compactPath(target.defaultCwd) || "Local machine"}
                      </span>
                    </div>
                    {!selectedMachine && activeTarget?.id === target.id && (
                      <Check className="mt-0.5 size-3.5 shrink-0 text-primary" />
                    )}
                  </DropdownMenuItem>
                ))}
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => nav.push("/machines")}>
                  <Plus className="size-3.5 text-primary" />
                  <span className="font-medium text-primary-ink">
                    Manage machines
                  </span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            {/* Right-aligned RepoBranchSelect + Worktree Toggle */}
            <div className="ml-auto flex items-center gap-1">
              {isFolder ? (
                <span
                  data-slot="branch-select"
                  title={`${effectiveCwd} is not a git repository`}
                  className="inline-flex h-7 max-w-[200px] items-center gap-1.5 rounded-md px-2 text-micro font-medium text-muted-foreground-1"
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
                      className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 font-mono text-micro font-medium text-muted-foreground-1 transition-colors outline-none hover:bg-secondary hover:text-foreground"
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
              )}
            </div>
          </div>

          {/* Shared Composer Card */}
          <ComposerCard
            value={draft}
            onChange={(val) => setDraft(NEW_THREAD_DRAFT_KEY, val)}
            onSubmit={handleSubmit}
            onClear={() => {
              clearDraft(NEW_THREAD_DRAFT_KEY);
              clearAttachments(NEW_THREAD_DRAFT_KEY);
            }}
            isSubmitting={createThread.isPending}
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
            onAddAttachment={(att) => addAttachment(att, NEW_THREAD_DRAFT_KEY)}
            onRemoveAttachment={(id) => removeAttachment(id, NEW_THREAD_DRAFT_KEY)}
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
                        "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border px-2.5 text-caption transition-colors",
                        selectedProject?.id === project.id
                          ? "border-primary/35 bg-primary-soft text-primary-ink"
                          : "border-border-1 bg-card/70 text-muted-foreground-1 hover:border-border-2 hover:bg-card hover:text-foreground",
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
                      const next = hasLeadingPlanToken(draft)
                        ? stripLeadingPlanToken(draft)
                        : prependLeadingPlanToken(draft);
                      setDraft(NEW_THREAD_DRAFT_KEY, next);
                      setPlanMode(hasLeadingPlanToken(next));
                    }}
                    className={cn(
                      "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border px-2.5 text-caption transition-colors",
                      hasLeadingPlanToken(draft)
                        ? "border-primary/35 bg-primary-soft text-primary-ink"
                        : "border-border-1 bg-card/70 text-muted-foreground-1 hover:border-border-2 hover:bg-card hover:text-foreground",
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
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-border-1 bg-card/70 px-2.5 text-caption text-muted-foreground-1 transition-colors hover:border-border-2 hover:bg-card hover:text-foreground"
                  >
                    <Plus className="size-3" />
                    <span>Add project</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/machines")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-border-1 bg-card/70 px-2.5 text-caption text-muted-foreground-1 transition-colors hover:border-border-2 hover:bg-card hover:text-foreground"
                  >
                    <Server className="size-3" />
                    <span>Connect SSH Devbox</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/settings/models")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-border-1 bg-card/70 px-2.5 text-caption text-muted-foreground-1 transition-colors hover:border-border-2 hover:bg-card hover:text-foreground"
                  >
                    <Sliders className="size-3" />
                    <span>Configure Magpie / Models</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      const next = prependLeadingPlanToken(draft);
                      setDraft(NEW_THREAD_DRAFT_KEY, next);
                      setPlanMode(true);
                    }}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-border-1 bg-card/70 px-2.5 text-caption text-muted-foreground-1 transition-colors hover:border-border-2 hover:bg-card hover:text-foreground"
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

      <NewMachineDialog
        open={newMachineOpen}
        onOpenChange={setNewMachineOpen}
        defaultProjectId={selectedProject?.id}
        onCreated={selectMachine}
      />

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        defaultTargetId={activeTarget?.id}
        onCreated={(project) => handleSelectProject(project)}
      />
    </div>
  );
}
