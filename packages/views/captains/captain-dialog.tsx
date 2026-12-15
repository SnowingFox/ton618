import * as React from "react";
import {
  AlertTriangle,
  Check,
  ChevronRight,
  Cloud,
  ImagePlus,
  Laptop,
  Plus,
  RotateCcw,
  Server,
  Shuffle,
  X,
} from "lucide-react";
import {
  MAX_CONCURRENT_CREW,
  useCaptains,
  useComposerStore,
  useCreateCaptain,
  useDeleteBot,
  useMachines,
  useModels,
  useProjects,
  useTargets,
  useUpdateCaptain,
  type BotConfig,
  type CaptainAvatar as CaptainAvatarValue,
  type CreateCaptainInput,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type Project,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  HarnessLogo,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  Switch,
  cn,
  toast,
  ModelLogo,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { machineStatusMeta } from "../machines/machine-model";
import { NewMachineDialog } from "../machines/new-machine-dialog";
import { ModelPicker } from "../model-picker/model-picker";
import { useNavigation } from "../navigation";
import { AddProjectDialog } from "../projects/add-project-dialog";
import {
  NoProjectsHint,
  ProjectPickerFooter,
  routeProjectPick,
} from "../projects/project-picker";
import { PHONE_SHEET } from "../settings/responsive";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  defaultCaptainAvatar,
} from "./captain-avatar";
import { PIXEL_FACES } from "./pixel-faces";
import {
  closeCaptainDialog,
  useCaptainDialogState,
} from "./captain-dialog-store";

const NO_PROJECT = "__none__";
const SAME_AS_CAPTAIN = "__same__";
const TARGET_PREFIX = "target:";
const MACHINE_PREFIX = "machine:";
const DESCRIPTION_MAX = 280;

const FLAT_SELECT_TRIGGER =
  "cursor-pointer justify-end gap-1.5 border-transparent bg-transparent px-2 py-0 text-caption font-medium text-foreground transition-colors duration-150 hover:bg-secondary/65 data-[popup-open]:bg-secondary/65 focus-visible:border-transparent focus-visible:ring-1 focus-visible:ring-ring/40 [&>svg:last-child]:size-3 [&>svg:last-child]:text-muted-foreground-3";

export function buildCreateCaptainInput(params: {
  name: string;
  description: string;
  avatar: CaptainAvatarValue;
  projectId?: string;
  targetId?: string;
  machineId?: string;
  cwd?: string;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  permissionMode: string;
  botConfig: BotConfig;
}): CreateCaptainInput {
  return {
    name: params.name.trim(),
    description: params.description.trim() || undefined,
    avatar: params.avatar,
    projectId: params.projectId,
    targetId: params.targetId,
    machineId: params.machineId,
    cwd: params.projectId ? undefined : params.cwd,
    harness: params.harness,
    modelKey: params.modelKey || undefined,
    routeId: params.routeId || undefined,
    effort: params.effort,
    fastMode: params.fastMode,
    permissionMode: params.permissionMode,
    soul: undefined,
    crewRules: undefined,
    botConfig: params.botConfig,
  };
}

/** What picking a project changes in the form: the project, its harness, and the runtime
 * (only for a new captain whose runtime the user hasn't chosen). A project created from
 * the picker goes through the same path, so it behaves exactly like picking it. */
export function projectPickPatch(
  project: Pick<Project, "id" | "defaultHarness" | "targetId"> | undefined,
  value: string,
  opts: { isEdit: boolean; runtimeTouched: boolean },
): { projectId: string; harness?: HarnessId; runtimeTargetId?: string } {
  return {
    projectId: value,
    harness: project?.defaultHarness || undefined,
    runtimeTargetId:
      !opts.isEdit && !opts.runtimeTouched && project?.targetId ? project.targetId : undefined,
  };
}

/* -------------------------------------------------------------------------- */
/* Avatar editor popover (pixel faces + background swatches + shuffle)        */
/* -------------------------------------------------------------------------- */

function pickOther<T>(items: readonly T[], current: (item: T) => boolean): T {
  const pool = items.filter((item) => !current(item));
  const from = pool.length > 0 ? pool : items;
  return from[Math.floor(Math.random() * from.length)]!;
}

export function AvatarEditor({
  avatar,
  name,
  onChange,
}: {
  avatar: CaptainAvatarValue;
  name: string;
  onChange: (next: CaptainAvatarValue) => void;
}): React.JSX.Element {
  // A legacy preset/emoji avatar stays the preview until a face is picked.
  const background = avatar.background || CAPTAIN_BACKGROUNDS[0]!.value;

  const shuffle = () => {
    const face = pickOther(
      PIXEL_FACES,
      (f) => avatar.kind === "pixel" && avatar.value === f.id,
    );
    const bg = pickOther(CAPTAIN_BACKGROUNDS, (b) => b.value === avatar.background);
    onChange({ kind: "pixel", value: face.id, background: bg.value });
  };

  return (
    <Popover>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label="Change avatar"
            className="group/avatar relative cursor-pointer rounded-[18px] transition-transform duration-150 outline-none hover:scale-[1.02] active:scale-[0.98] focus-visible:ring-2 focus-visible:ring-ring/50 motion-reduce:transform-none"
          />
        }
      >
        <CaptainAvatar avatar={avatar} name={name || "Captain"} size={72} />
        <span className="absolute -right-1 -bottom-1 grid size-6 place-items-center rounded-full border-[0.5px] border-border-2 bg-popover text-muted-foreground-2 shadow-plate transition-colors duration-150 group-hover/avatar:border-border-3 group-hover/avatar:text-foreground">
          <ImagePlus className="size-3" aria-hidden="true" />
        </span>
      </PopoverTrigger>
      <PopoverContent align="center" className="w-80 gap-2 p-2 flat-overlay">
        <div className="flex h-6 items-center justify-between gap-2 pl-1">
          <span className="text-micro text-muted-foreground-2">Face</span>
          <Button type="button" variant="ghost" size="xs" onClick={shuffle}>
            <Shuffle aria-hidden="true" />
            Shuffle
          </Button>
        </div>
        <div role="radiogroup" aria-label="Face" className="grid grid-cols-8 gap-1">
          {PIXEL_FACES.map((face) => {
            const selected = avatar.kind === "pixel" && avatar.value === face.id;
            return (
              <button
                key={face.id}
                type="button"
                role="radio"
                aria-checked={selected}
                title={face.label}
                onClick={() =>
                  onChange({ kind: "pixel", value: face.id, background })
                }
                className={cn(
                  "grid aspect-square cursor-pointer place-items-center rounded-md transition-colors duration-150 outline-none hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring/40",
                  selected && "bg-secondary-hover ring-1 ring-ring/45",
                )}
              >
                <CaptainAvatar
                  avatar={{ kind: "pixel", value: face.id, background }}
                  name={face.label}
                  size={28}
                />
              </button>
            );
          })}
        </div>

        <div className="flex flex-col gap-1.5 border-t-[0.5px] border-border-1 pt-2">
          <span className="pl-1 text-micro text-muted-foreground-2">Background</span>
          <div role="radiogroup" aria-label="Background" className="grid grid-cols-8 gap-1">
            {CAPTAIN_BACKGROUNDS.map((bg) => {
              const selected = avatar.background === bg.value;
              return (
                <button
                  key={bg.id}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  title={bg.label}
                  aria-label={bg.label}
                  onClick={() => onChange({ ...avatar, background: bg.value })}
                  className="grid h-6 cursor-pointer place-items-center rounded-md transition-colors duration-150 outline-none hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring/40"
                >
                  <span
                    className={cn(
                      "size-4 rounded-[4px] shadow-[inset_0_0_0_0.5px_oklch(0%_0_0/0.16)] transition-transform duration-150",
                      selected && "ring-2 ring-foreground/60 ring-offset-1 ring-offset-popover",
                    )}
                    style={{ background: bg.value }}
                  />
                </button>
              );
            })}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* Row primitive (hairline-divided min-h-11 rows, label left, control right)  */
/* -------------------------------------------------------------------------- */

function DialogRow({
  label,
  hint,
  children,
  align = "center",
}: {
  label: string;
  hint?: React.ReactNode;
  children: React.ReactNode;
  align?: "center" | "start";
}): React.JSX.Element {
  return (
    <div
      className={cn(
        "flex min-h-11 justify-between gap-4 py-1.5",
        align === "center" ? "items-center" : "items-start",
      )}
    >
      <div className={cn("flex shrink-0 flex-col", align === "start" && "pt-1.5")}>
        <span className="text-label font-medium text-foreground">{label}</span>
        {typeof hint === "string" ? (
          <span className="text-micro text-muted-foreground-2">{hint}</span>
        ) : (
          hint
        )}
      </div>
      <div className="flex min-w-0 flex-1 justify-end">{children}</div>
    </div>
  );
}

function TargetIcon({ kind }: { kind: ExecutionTarget["kind"] }) {
  return kind === "local" ? (
    <Laptop className="size-3.5 shrink-0 text-muted-foreground-1" aria-hidden="true" />
  ) : (
    <Server className="size-3.5 shrink-0 text-muted-foreground-1" aria-hidden="true" />
  );
}

function isHarnessInstalled(
  target: ExecutionTarget | undefined,
  harness: HarnessId,
): boolean {
  if (!target) return true;
  const probes = Array.isArray(target.harnesses) ? target.harnesses : [];
  if (probes.length === 0) return true; // not probed yet — don't block
  return probes.some((p) => p.harness === harness && p.installed);
}

function compatibleModel(
  models: ModelCatalogEntry[],
  harness: HarnessId,
): ModelCatalogEntry | undefined {
  // Prefer a model whose route can run; with none, the catalog default (it errors at run time).
  const compatible = models.filter((m) => m.harnesses.includes(harness) && !m.signedOut);
  const runnable = compatible.filter((m) => !m.unavailable);
  const pool = runnable.length > 0 ? runnable : compatible;
  return pool.find((m) => m.featured && !m.older) ?? pool.find((m) => !m.older) ?? pool[0];
}

/* -------------------------------------------------------------------------- */
/* Dialog                                                                      */
/* -------------------------------------------------------------------------- */

/** Mounted once in the shell; opened through `openNewCaptainDialog()` / `openEditCaptainDialog()`. */
export function CaptainDialogHost(): React.JSX.Element {
  const state = useCaptainDialogState();
  // Remount the form for each open so state starts fresh.
  const formKey = state.open
    ? state.mode === "edit"
      ? `edit:${state.captainId}`
      : "create"
    : "closed";

  return (
    <Dialog
      open={state.open}
      onOpenChange={(open) => {
        if (!open) closeCaptainDialog();
      }}
    >
      <DialogContent
        showCloseButton={false}
        className={cn(PHONE_SHEET, "gap-0 overflow-hidden p-0 flat-overlay sm:max-w-[440px]")}
      >
        {state.open && (
          <CaptainForm
            key={formKey}
            captainId={state.mode === "edit" ? state.captainId : null}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

export function CaptainForm({
  captainId,
}: {
  captainId: string | null;
}): React.JSX.Element {
  const nav = useNavigation();
  const isEdit = captainId !== null;
  const crewPanelId = React.useId();

  const captainsQuery = useCaptains({ enabled: isEdit });
  const existing = React.useMemo(
    () =>
      isEdit
        ? (captainsQuery.data ?? []).find((c) => c.id === captainId)
        : undefined,
    [captainsQuery.data, captainId, isEdit],
  );

  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const machinesQuery = useMachines();
  const modelsQuery = useModels();

  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);
  const targets = targetsQuery.data ?? [];
  const standaloneTargets = React.useMemo(
    () => targets.filter((t) => !t.machineId),
    [targets],
  );
  const machines = React.useMemo(
    () =>
      (machinesQuery.data ?? []).filter(
        (m) => m.state !== "deleted" && m.state !== "deleting",
      ),
    [machinesQuery.data],
  );
  const models = modelsQuery.data ?? [];

  const composer = useComposerStore();

  const createCaptain = useCreateCaptain();
  const updateCaptain = useUpdateCaptain();
  const deleteBot = useDeleteBot();

  const resolveInitialRuntime = React.useCallback(
    (targetIdCandidate?: string): string => {
      if (targetIdCandidate) {
        const t = targets.find((item) => item.id === targetIdCandidate);
        if (t?.machineId) return `${MACHINE_PREFIX}${t.machineId}`;
        const m = machines.find((item) => item.targetId === targetIdCandidate);
        if (m) return `${MACHINE_PREFIX}${m.id}`;
        return `${TARGET_PREFIX}${targetIdCandidate}`;
      }
      const def =
        standaloneTargets.find((t) => t.isDefault) ??
        standaloneTargets[0] ??
        targets[0];
      if (def) {
        return def.machineId
          ? `${MACHINE_PREFIX}${def.machineId}`
          : `${TARGET_PREFIX}${def.id}`;
      }
      if (machines[0]) return `${MACHINE_PREFIX}${machines[0].id}`;
      return "";
    },
    [targets, standaloneTargets, machines],
  );

  const [name, setName] = React.useState(existing?.title ?? "");
  const [description, setDescription] = React.useState(
    existing?.captainDescription ?? "",
  );
  const [avatar, setAvatar] = React.useState<CaptainAvatarValue | null>(
    existing?.captainAvatar ?? null,
  );
  const [projectId, setProjectId] = React.useState<string>(
    existing?.projectId || composer.selectedProjectId || NO_PROJECT,
  );
  const [runtimeValue, setRuntimeValue] = React.useState<string>(() =>
    resolveInitialRuntime(existing?.targetId || composer.selectedTargetId || undefined),
  );
  const [runtimeTouched, setRuntimeTouched] = React.useState(false);

  const [harness, setHarness] = React.useState<HarnessId>(
    existing?.harness ?? composer.harness,
  );
  const [modelKey, setModelKey] = React.useState(
    existing?.modelKey ?? composer.modelKey,
  );
  const [routeId, setRouteId] = React.useState(
    existing?.routeId ?? composer.routeId,
  );
  const [effort, setEffort] = React.useState<EffortLevel>(
    (existing?.effort as EffortLevel | undefined) ?? composer.effort,
  );
  const [fastMode, setFastMode] = React.useState(
    existing?.fastMode ?? composer.fastMode,
  );

  // Edit-mode collapsible Crew & Environment section
  const [crewSectionOpen, setCrewSectionOpen] = React.useState(false);
  const [crewRuntime, setCrewRuntime] = React.useState<string>(() => {
    const cfg = existing?.botConfig;
    if (cfg?.crewMachineId) return `${MACHINE_PREFIX}${cfg.crewMachineId}`;
    if (cfg?.crewTargetId) return `${TARGET_PREFIX}${cfg.crewTargetId}`;
    return SAME_AS_CAPTAIN;
  });
  const [crewHarness, setCrewHarness] = React.useState<
    HarnessId | typeof SAME_AS_CAPTAIN
  >(existing?.botConfig?.crewHarness ?? SAME_AS_CAPTAIN);
  const [crewModelKey, setCrewModelKey] = React.useState(
    existing?.botConfig?.crewModelKey ?? "",
  );
  const [crewRouteId, setCrewRouteId] = React.useState(
    existing?.botConfig?.crewRouteId ?? "",
  );
  const [crewEffort, setCrewEffort] = React.useState<EffortLevel>(
    (existing?.botConfig?.crewEffort as EffortLevel | undefined) ?? "high",
  );
  // Crew effort is pinned independently of the crew model (empty = the captain's effort).
  const [crewEffortPinned, setCrewEffortPinned] = React.useState<boolean>(
    Boolean(existing?.botConfig?.crewEffort),
  );
  const [maxConcurrentCrew, setMaxConcurrentCrew] = React.useState<number>(
    existing?.botConfig?.maxConcurrentCrew ?? MAX_CONCURRENT_CREW,
  );
  const [branchPrefix, setBranchPrefix] = React.useState<string>(
    existing?.botConfig?.branchPrefix ?? "ton618",
  );
  const [prDefaultDraft, setPrDefaultDraft] = React.useState<boolean>(
    Boolean(existing?.botConfig?.prDefaultDraft),
  );
  const [autoWakeOnCrewDone, setAutoWakeOnCrewDone] = React.useState<boolean>(
    existing?.botConfig?.autoWakeOnCrewDone ?? true,
  );

  // New cloud machine / Add project sub-dialogs & edit-mode delete confirmation
  const [newMachineOpen, setNewMachineOpen] = React.useState(false);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const projectTriggerRef = React.useRef<HTMLButtonElement>(null);
  const [confirmDelete, setConfirmDelete] = React.useState(false);

  // Hydrate once the edited captain loads (dialog may open before the query resolves).
  const hydratedRef = React.useRef(Boolean(existing));
  React.useEffect(() => {
    if (!existing || hydratedRef.current) return;
    hydratedRef.current = true;
    setName(existing.title ?? "");
    setDescription(existing.captainDescription ?? "");
    setAvatar(existing.captainAvatar ?? null);
    setProjectId(existing.projectId || NO_PROJECT);
    setRuntimeValue(resolveInitialRuntime(existing.targetId));
    setHarness(existing.harness);
    setModelKey(existing.modelKey);
    setRouteId(existing.routeId);
    if (existing.effort) setEffort(existing.effort as EffortLevel);
    setFastMode(Boolean(existing.fastMode));

    const cfg = existing.botConfig;
    if (cfg) {
      if (cfg.crewMachineId) setCrewRuntime(`${MACHINE_PREFIX}${cfg.crewMachineId}`);
      else if (cfg.crewTargetId) setCrewRuntime(`${TARGET_PREFIX}${cfg.crewTargetId}`);
      else setCrewRuntime(SAME_AS_CAPTAIN);
      setCrewHarness(cfg.crewHarness ?? SAME_AS_CAPTAIN);
      setCrewModelKey(cfg.crewModelKey ?? "");
      setCrewRouteId(cfg.crewRouteId ?? "");
      if (cfg.crewEffort) setCrewEffort(cfg.crewEffort as EffortLevel);
      setCrewEffortPinned(Boolean(cfg.crewEffort));
      if (typeof cfg.maxConcurrentCrew === "number") {
        setMaxConcurrentCrew(cfg.maxConcurrentCrew);
      }
      if (cfg.branchPrefix !== undefined) setBranchPrefix(cfg.branchPrefix);
      setPrDefaultDraft(Boolean(cfg.prDefaultDraft));
      setAutoWakeOnCrewDone(cfg.autoWakeOnCrewDone ?? true);
    }
  }, [existing, resolveInitialRuntime]);

  // Default runtime once targets / machines load, and upgrade target -> machine if bound to a cloud machine.
  React.useEffect(() => {
    if (targets.length === 0 && machines.length === 0) return;
    if (!runtimeValue) {
      setRuntimeValue(
        resolveInitialRuntime(existing?.targetId || composer.selectedTargetId || undefined),
      );
      return;
    }
    if (!runtimeTouched && runtimeValue.startsWith(TARGET_PREFIX)) {
      const rawTargetId = runtimeValue.slice(TARGET_PREFIX.length);
      const t = targets.find((item) => item.id === rawTargetId);
      const machineId =
        t?.machineId ?? machines.find((m) => m.targetId === rawTargetId)?.id;
      if (machineId) {
        setRuntimeValue(`${MACHINE_PREFIX}${machineId}`);
      }
    }
  }, [
    runtimeValue,
    runtimeTouched,
    targets,
    machines,
    existing?.targetId,
    composer.selectedTargetId,
    resolveInitialRuntime,
  ]);

  const selectedProject = projects.find((p) => p.id === projectId);
  // Only once the list has loaded, so the hint never flashes while projects are loading.
  const noProjectsYet = projectsQuery.isSuccess && projects.length === 0;

  const applyProject = (value: string, project?: Project) => {
    const patch = projectPickPatch(
      project ?? projects.find((p) => p.id === value),
      value,
      { isEdit, runtimeTouched },
    );
    setProjectId(patch.projectId);
    if (patch.harness) setHarness(patch.harness);
    if (patch.runtimeTargetId) setRuntimeValue(resolveInitialRuntime(patch.runtimeTargetId));
  };

  const selectedMachineId = runtimeValue.startsWith(MACHINE_PREFIX)
    ? runtimeValue.slice(MACHINE_PREFIX.length)
    : undefined;
  const selectedTargetId = runtimeValue.startsWith(TARGET_PREFIX)
    ? runtimeValue.slice(TARGET_PREFIX.length)
    : undefined;
  const selectedMachine = selectedMachineId
    ? machines.find((m) => m.id === selectedMachineId)
    : undefined;
  const selectedTarget = selectedTargetId
    ? targets.find((t) => t.id === selectedTargetId)
    : selectedMachine?.targetId
      ? targets.find((t) => t.id === selectedMachine.targetId)
      : undefined;

  // Keep the captain model compatible with the selected harness.
  React.useEffect(() => {
    if (models.length === 0) return;
    const current = models.find(
      (m) => m.key === modelKey && (!routeId || m.routeId === routeId),
    );
    if (current && current.harnesses.includes(harness)) return;
    const next = compatibleModel(models, harness);
    if (next) {
      setModelKey(next.key);
      setRouteId(next.routeId);
    }
  }, [harness, models, modelKey, routeId]);

  const effectiveCrewHarness: HarnessId =
    crewHarness === SAME_AS_CAPTAIN ? harness : crewHarness;

  // Keep crew model compatible when a custom crew harness is selected.
  React.useEffect(() => {
    if (models.length === 0 || crewHarness === SAME_AS_CAPTAIN) return;
    const current = models.find(
      (m) => m.key === crewModelKey && (!crewRouteId || m.routeId === crewRouteId),
    );
    if (current && current.harnesses.includes(effectiveCrewHarness)) return;
    const next = compatibleModel(models, effectiveCrewHarness);
    if (next) {
      setCrewModelKey(next.key);
      setCrewRouteId(next.routeId);
    }
  }, [crewHarness, effectiveCrewHarness, models, crewModelKey, crewRouteId]);

  // A crew model pinned while inheriting the harness must stay usable with the captain's
  // harness; when it no longer is, fall back to inheriting the captain's model.
  React.useEffect(() => {
    if (models.length === 0 || crewHarness !== SAME_AS_CAPTAIN || !crewModelKey) return;
    const current = models.find(
      (m) => m.key === crewModelKey && (!crewRouteId || m.routeId === crewRouteId),
    );
    if (current && !current.harnesses.includes(harness)) {
      setCrewModelKey("");
      setCrewRouteId("");
    }
  }, [crewHarness, harness, models, crewModelKey, crewRouteId]);

  // Crew model inherits the captain's model when unset (empty = inherit, server-side too).
  const crewModelInherited = !crewModelKey;
  const findModel = (key: string, route: string) =>
    models.find((m) => m.key === key && (!route || m.routeId === route)) ??
    models.find((m) => m.key === key);
  const captainModelLabel =
    findModel(modelKey, routeId)?.name ?? (modelKey || "the captain's model");
  const effectiveCrewModelLabel = crewModelInherited
    ? captainModelLabel
    : (findModel(crewModelKey, crewRouteId)?.name ?? crewModelKey);
  const captainRuntimeLabel =
    selectedMachine?.name ?? selectedTarget?.name ?? "the captain's runtime";

  // Project <-> runtime: a cloud machine made for another project still works; the
  // captain's project is checked out next to it.
  const allProjects = projectsQuery.data ?? [];
  const machineProjectMismatch =
    selectedMachine?.projectId && selectedProject && selectedMachine.projectId !== selectedProject.id
      ? {
          machineProject:
            allProjects.find((p) => p.id === selectedMachine.projectId)?.name ?? "another project",
          project: selectedProject.name,
          checkoutPath:
            selectedProject.machineCheckoutPath || `/workspace/${selectedProject.name}`,
        }
      : null;

  const renderRuntimeTriggerLabel = (
    value: string,
    sameFallback?: string,
  ): React.ReactNode => {
    if (value === SAME_AS_CAPTAIN) return sameFallback ?? "Same as captain";
    if (value.startsWith(MACHINE_PREFIX)) {
      const m = machines.find((item) => item.id === value.slice(MACHINE_PREFIX.length));
      if (!m) return "Cloud machine";
      const meta = machineStatusMeta(m);
      return (
        <span className="flex min-w-0 items-center gap-1.5">
          <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" aria-hidden="true" />
          <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
          <span className="truncate">{m.name}</span>
        </span>
      );
    }
    if (value.startsWith(TARGET_PREFIX)) {
      const t = targets.find((item) => item.id === value.slice(TARGET_PREFIX.length));
      if (!t) return "Select runtime";
      return (
        <span className="flex min-w-0 items-center gap-1.5">
          <TargetIcon kind={t.kind} />
          <span className="truncate">{t.name}</span>
        </span>
      );
    }
    return <span className="font-normal text-muted-foreground-2">Select runtime</span>;
  };

  const buildBotConfig = (): BotConfig => {
    const crewTargetId = crewRuntime.startsWith(TARGET_PREFIX)
      ? crewRuntime.slice(TARGET_PREFIX.length)
      : undefined;
    const crewMachineId = crewRuntime.startsWith(MACHINE_PREFIX)
      ? crewRuntime.slice(MACHINE_PREFIX.length)
      : undefined;
    const clampedMax = Math.min(MAX_CONCURRENT_CREW, Math.max(1, Math.round(maxConcurrentCrew || MAX_CONCURRENT_CREW)));

    return {
      ...(existing?.botConfig?.envVars ? { envVars: existing.botConfig.envVars } : {}),
      crewTargetId,
      crewMachineId,
      crewHarness: crewHarness === SAME_AS_CAPTAIN ? undefined : crewHarness,
      crewModelKey:
        crewHarness === SAME_AS_CAPTAIN && !crewModelKey
          ? undefined
          : crewModelKey || undefined,
      crewRouteId:
        crewHarness === SAME_AS_CAPTAIN && !crewRouteId
          ? undefined
          : crewRouteId || undefined,
      crewEffort: crewEffortPinned ? crewEffort : undefined,
      maxConcurrentCrew: clampedMax,
      branchPrefix: branchPrefix.trim() || "ton618",
      prDefaultDraft,
      autoWakeOnCrewDone,
    };
  };

  // Edit mode seeds the default with the captain id, like every other avatar of this captain.
  const previewAvatar =
    avatar ?? defaultCaptainAvatar((isEdit && captainId) || name || "captain");
  const trimmedName = name.trim();
  const pending =
    createCaptain.isPending || updateCaptain.isPending || deleteBot.isPending;
  // Don't block cloud machines before they're awake/probed.
  const harnessBlocked =
    !selectedMachineId && !isHarnessInstalled(selectedTarget, harness);
  const canSubmit = trimmedName.length > 0 && !pending && !harnessBlocked;

  const submit = (event?: React.FormEvent) => {
    event?.preventDefault();
    if (!canSubmit) return;

    const botConfig = buildBotConfig();

    if (isEdit && captainId) {
      updateCaptain.mutate(
        {
          id: captainId,
          patch: {
            name: trimmedName,
            description: description.trim(),
            avatar: previewAvatar,
            projectId: selectedProject?.id,
            targetId: selectedTargetId,
            machineId: selectedMachineId,
            harness,
            modelKey,
            routeId,
            effort,
            botConfig,
          },
        },
        {
          onSuccess: () => {
            toast.success("Captain updated");
            closeCaptainDialog();
          },
          onError: (err) => toast.error(err.message || "Could not update Captain"),
        },
      );
      return;
    }

    createCaptain.mutate(
      buildCreateCaptainInput({
        name: trimmedName,
        description,
        avatar: previewAvatar,
        projectId: selectedProject?.id,
        targetId: selectedTargetId,
        machineId: selectedMachineId,
        cwd: selectedTarget?.defaultCwd,
        harness,
        modelKey,
        routeId,
        effort,
        fastMode,
        permissionMode: composer.permissionMode,
        botConfig,
      }),
      {
        onSuccess: (card) => {
          toast.success("Captain created", { description: card.title });
          closeCaptainDialog();
          nav.push(`/bots/${card.id}`);
        },
        onError: (err) => toast.error(err.message || "Could not create Captain"),
      },
    );
  };

  const crewSummaryHint = [
    crewRuntime === SAME_AS_CAPTAIN ? "Same runtime" : "Custom runtime",
    `Max ${Math.min(MAX_CONCURRENT_CREW, Math.max(1, Math.round(maxConcurrentCrew || MAX_CONCURRENT_CREW)))}`,
    prDefaultDraft ? "Draft PRs" : null,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <>
      <form
        onSubmit={submit}
        className="flex max-h-[calc(100dvh-2rem)] flex-col max-sm:h-full max-sm:max-h-none"
      >
        {/* Modal top bar (desktop + mobile safe-area sheet) */}
        <div
          data-slot="captain-dialog-header"
          className="flex h-11 shrink-0 items-center justify-between gap-2 px-5 pt-2 max-sm:box-content max-sm:h-12 max-sm:border-b-[0.5px] max-sm:border-border-1 max-sm:px-4 max-sm:pt-[env(safe-area-inset-top)]"
        >
          <DialogTitle className="min-w-0 truncate text-[15px] font-medium tracking-[-0.01em] text-foreground">
            {isEdit ? "Edit Captain" : "New Captain"}
          </DialogTitle>
          <DialogClose
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Close"
                className="-mr-1.5 text-muted-foreground-2 transition-colors duration-150 hover:bg-secondary/70 hover:text-foreground"
              />
            }
          >
            <X className="size-4" aria-hidden="true" />
          </DialogClose>
        </div>

        <DialogDescription className="sr-only">
          {isEdit
            ? "Update your Captain's name, description, project, runtime, harness, model, and crew settings."
            : "Create a new Captain with its name, description, project, runtime, harness, and model."}
        </DialogDescription>

        <div className="flex min-h-0 flex-col max-sm:flex-1 max-sm:overflow-y-auto max-sm:overscroll-contain">
          {/* Hero: centered pixel face + name */}
          <div
            data-slot="captain-dialog-hero"
            className="flex shrink-0 flex-col items-center gap-3 px-5 pt-3 pb-5 max-sm:px-4"
          >
            <AvatarEditor
              avatar={previewAvatar}
              name={trimmedName}
              onChange={setAvatar}
            />
            <input
              autoFocus={!isEdit}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Captain"
              aria-label="Captain name"
              maxLength={60}
              className="h-9 w-full bg-transparent text-center text-[22px] font-medium tracking-[-0.015em] text-foreground outline-none placeholder:text-muted-foreground-3"
            />
          </div>

          {/* Essential fields */}
          <div className="flex min-h-0 flex-col divide-y-[0.5px] divide-border-1/80 overflow-y-auto border-t-[0.5px] border-border-1/80 px-5 max-sm:overflow-visible max-sm:px-4">
            <DialogRow label="Description" hint="What it's for" align="start">
              <textarea
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                    e.preventDefault();
                    submit();
                  }
                }}
                maxLength={DESCRIPTION_MAX}
                rows={2}
                aria-label="Description"
                placeholder="e.g. Keep CI green and triage flaky tests"
                className="-mr-2 min-h-[48px] w-full resize-none rounded-md bg-transparent px-2 py-1.5 text-right text-caption leading-[18px] text-foreground transition-colors duration-150 outline-none placeholder:text-muted-foreground-3 hover:bg-secondary/45 focus:bg-secondary/55"
              />
            </DialogRow>

            <DialogRow
              label="Project"
              hint={
                noProjectsYet ? (
                  // 14px leading keeps the row at its 44px height with the hint.
                  <NoProjectsHint
                    className="leading-[14px]"
                    onAdd={() => setAddProjectOpen(true)}
                  />
                ) : undefined
              }
            >
              <Select
                value={projectId}
                onValueChange={(v) =>
                  routeProjectPick(v, {
                    onPick: (value) => applyProject(value),
                    onAdd: () => setAddProjectOpen(true),
                  })
                }
              >
                <SelectTrigger
                  ref={projectTriggerRef}
                  size="sm"
                  aria-label="Project"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[230px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span
                      className={cn(
                        "truncate",
                        !selectedProject && "font-normal text-muted-foreground-2",
                      )}
                    >
                      {selectedProject ? selectedProject.name : "No project"}
                    </span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  <SelectItem value={NO_PROJECT}>No project</SelectItem>
                  {projects.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                  <ProjectPickerFooter />
                </SelectContent>
              </Select>
            </DialogRow>

            {/* Runtime: Local / SSH targets + Cloud Machines + flat "+" button */}
            <div className="flex flex-col">
              <DialogRow label="Runtime">
                <div className="-mr-1.5 flex min-w-0 items-center justify-end gap-0.5">
                  <Select
                    value={runtimeValue}
                    onValueChange={(v) => {
                      if (!v) return;
                      setRuntimeValue(v);
                      setRuntimeTouched(true);
                    }}
                  >
                    <SelectTrigger
                      size="sm"
                      aria-label="Runtime"
                      className={cn(FLAT_SELECT_TRIGGER, "max-w-[205px]")}
                    >
                      <SelectValue className="min-w-0 justify-end">
                        {renderRuntimeTriggerLabel(runtimeValue)}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent align="end" className="flat-overlay">
                      {standaloneTargets.length > 0 && (
                        <SelectGroup>
                          <SelectLabel>Local &amp; SSH</SelectLabel>
                          {standaloneTargets.map((t) => (
                            <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`}>
                              <span className="flex min-w-0 items-center gap-1.5">
                                <span
                                  className={cn(
                                    "size-1.5 shrink-0 rounded-full",
                                    t.status === "online"
                                      ? "bg-success"
                                      : t.status === "error"
                                        ? "bg-destructive"
                                        : "bg-muted-foreground-3",
                                  )}
                                />
                                <TargetIcon kind={t.kind} />
                                <span className="truncate">{t.name}</span>
                              </span>
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      )}

                      {machines.length > 0 && (
                        <SelectGroup>
                          <SelectLabel>Cloud machines</SelectLabel>
                          {machines.map((m) => {
                            const meta = machineStatusMeta(m);
                            return (
                              <SelectItem key={m.id} value={`${MACHINE_PREFIX}${m.id}`}>
                                <span className="flex min-w-0 items-center gap-1.5">
                                  <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                                  <span
                                    className={cn(
                                      "size-1.5 shrink-0 rounded-full",
                                      meta.dotClass,
                                    )}
                                  />
                                  <span className="truncate">{m.name}</span>
                                  <span className="ml-auto shrink-0 text-[10.5px] text-muted-foreground-3">
                                    {meta.label}
                                  </span>
                                </span>
                              </SelectItem>
                            );
                          })}
                        </SelectGroup>
                      )}
                    </SelectContent>
                  </Select>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    title="New cloud machine"
                    aria-label="New cloud machine"
                    onClick={() => setNewMachineOpen(true)}
                    className="size-7 text-muted-foreground-2 transition-colors duration-150 hover:bg-secondary/65 hover:text-foreground"
                  >
                    <Plus className="size-3.5" aria-hidden="true" />
                  </Button>
                </div>
              </DialogRow>
              {machineProjectMismatch && (
                <p
                  data-slot="captain-runtime-project-warning"
                  className="mb-2.5 flex items-start gap-2 rounded-md bg-warning-subtle px-2.5 py-2 text-caption text-warning-fg"
                >
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                  <span className="min-w-0 leading-[17px]">
                    This machine was created for {machineProjectMismatch.machineProject};{" "}
                    {machineProjectMismatch.project} will be checked out at{" "}
                    <span className="font-mono text-[11px] break-all">
                      {machineProjectMismatch.checkoutPath}
                    </span>
                  </span>
                </p>
              )}
            </div>

            <DialogRow label="Harness">
              <Select
                value={harness}
                onValueChange={(v) => {
                  if (v) setHarness(v as HarnessId);
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="Harness"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[230px]")}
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
                    const installed =
                      Boolean(selectedMachineId) || isHarnessInstalled(selectedTarget, h);
                    return (
                      <SelectItem key={h} value={h} disabled={!installed}>
                        <span className="flex w-full items-center gap-1.5">
                          <HarnessLogo harness={h} size={13} />
                          <span>{HARNESS_META[h].label}</span>
                          {!installed && (
                            <span className="ml-auto text-micro text-muted-foreground-3">
                              Not installed
                            </span>
                          )}
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
            </DialogRow>

            <DialogRow label="Model">
              <ModelPicker
                harness={harness}
                targetId={selectedTarget?.id ?? null}
                modelKey={modelKey}
                routeId={routeId}
                effort={effort}
                fastMode={fastMode}
                className="-mr-2 max-w-[250px] hover:bg-secondary/65"
                onSelectModel={(entry) => {
                  setModelKey(entry.key);
                  setRouteId(entry.routeId);
                }}
                onEffortChange={setEffort}
                onFastModeChange={setFastMode}
              />
            </DialogRow>

            {/* Edit-mode collapsible Crew & Environment defaults */}
            {isEdit && (
              <div data-slot="crew-environment-section" className="py-2">
                <button
                  type="button"
                  aria-expanded={crewSectionOpen}
                  aria-controls={crewPanelId}
                  onClick={() => setCrewSectionOpen((v) => !v)}
                  className="-mx-2 flex w-[calc(100%+1rem)] cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left transition-colors duration-150 outline-none hover:bg-secondary/50 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  <span className="flex items-center gap-1.5 text-label font-medium text-foreground">
                    <ChevronRight
                      aria-hidden="true"
                      className={cn(
                        "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                        crewSectionOpen && "rotate-90",
                      )}
                    />
                    <span>Crew &amp; Environment</span>
                  </span>
                  <span className="truncate text-micro text-muted-foreground-3 tabular-nums">
                    {crewSummaryHint}
                  </span>
                </button>
                <div
                  id={crewPanelId}
                  className="ton-collapse-grid"
                  data-open={crewSectionOpen ? "true" : "false"}
                  aria-hidden={!crewSectionOpen || undefined}
                  inert={!crewSectionOpen || undefined}
                >
                  <div>
                    <div className="mt-1.5 mb-0.5 flex flex-col divide-y-[0.5px] divide-border-1/70 rounded-lg border-[0.5px] border-border-1/80 bg-section/60 px-3 py-0.5">
                      <div className="flex flex-col">
                        <DialogRow label="Crew runtime">
                          <Select
                            value={crewRuntime}
                            onValueChange={(v) => v && setCrewRuntime(v)}
                          >
                            <SelectTrigger
                              size="sm"
                              aria-label="Crew runtime"
                              className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[190px]")}
                            >
                              <SelectValue className="min-w-0 justify-end">
                                {renderRuntimeTriggerLabel(crewRuntime, "Same as captain")}
                              </SelectValue>
                            </SelectTrigger>
                            <SelectContent align="end" className="flat-overlay">
                              <SelectItem value={SAME_AS_CAPTAIN}>Same as captain</SelectItem>
                              {standaloneTargets.length > 0 && (
                                <SelectGroup>
                                  <SelectLabel>Local &amp; SSH</SelectLabel>
                                  {standaloneTargets.map((t) => (
                                    <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`}>
                                      <span className="flex min-w-0 items-center gap-1.5">
                                        <TargetIcon kind={t.kind} />
                                        <span className="truncate">{t.name}</span>
                                      </span>
                                    </SelectItem>
                                  ))}
                                </SelectGroup>
                              )}
                              {machines.length > 0 && (
                                <SelectGroup>
                                  <SelectLabel>Cloud machines</SelectLabel>
                                  {machines.map((m) => {
                                    const meta = machineStatusMeta(m);
                                    return (
                                      <SelectItem
                                        key={m.id}
                                        value={`${MACHINE_PREFIX}${m.id}`}
                                      >
                                        <span className="flex min-w-0 items-center gap-1.5">
                                          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                                          <span
                                            className={cn(
                                              "size-1.5 shrink-0 rounded-full",
                                              meta.dotClass,
                                            )}
                                          />
                                          <span className="truncate">{m.name}</span>
                                        </span>
                                      </SelectItem>
                                    );
                                  })}
                                </SelectGroup>
                              )}
                            </SelectContent>
                          </Select>
                        </DialogRow>
                        {crewRuntime === SAME_AS_CAPTAIN && (
                          <p
                            data-slot="crew-inherit-hint"
                            className="-mt-1 truncate pb-1.5 text-micro text-muted-foreground-2"
                            title={`Crew run on ${captainRuntimeLabel} with ${effectiveCrewModelLabel}`}
                          >
                            Crew run on {captainRuntimeLabel} with{" "}
                            <ModelLogo
                              model={`${crewModelInherited ? modelKey : crewModelKey} ${effectiveCrewModelLabel}`}
                              size={11}
                              mono
                              className="inline-block -translate-y-px align-middle"
                            />{" "}
                            {effectiveCrewModelLabel}
                          </p>
                        )}
                      </div>

                      <DialogRow label="Crew harness">
                        <Select
                          value={crewHarness}
                          onValueChange={(v) => {
                            if (!v) return;
                            setCrewHarness(v as HarnessId | typeof SAME_AS_CAPTAIN);
                            if (v === SAME_AS_CAPTAIN) {
                              setCrewModelKey("");
                              setCrewRouteId("");
                            }
                          }}
                        >
                          <SelectTrigger
                            size="sm"
                            aria-label="Crew harness"
                            className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[190px]")}
                          >
                            <SelectValue className="min-w-0 justify-end">
                              {crewHarness === SAME_AS_CAPTAIN ? (
                                "Same as captain"
                              ) : (
                                <span className="flex min-w-0 items-center gap-1.5">
                                  <HarnessLogo harness={crewHarness} size={13} />
                                  <span className="truncate">
                                    {HARNESS_META[crewHarness]?.label ?? crewHarness}
                                  </span>
                                </span>
                              )}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectContent align="end" className="flat-overlay">
                            <SelectItem value={SAME_AS_CAPTAIN}>Same as captain</SelectItem>
                            {HARNESS_ORDER.map((h) => (
                              <SelectItem key={h} value={h}>
                                <span className="flex items-center gap-1.5">
                                  <HarnessLogo harness={h} size={13} />
                                  <span>{HARNESS_META[h].label}</span>
                                </span>
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </DialogRow>

                      <DialogRow
                        label="Crew model"
                        hint={crewModelInherited ? "Same as captain" : "Custom"}
                      >
                        <div className="flex min-w-0 items-center justify-end gap-1">
                          {/* Left of the picker, so the picker stays flush right like Model above. */}
                          {!crewModelInherited && crewHarness === SAME_AS_CAPTAIN && (
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              title="Same as captain"
                              aria-label="Use the captain's model for crew"
                              onClick={() => {
                                setCrewModelKey("");
                                setCrewRouteId("");
                              }}
                            >
                              <RotateCcw className="size-3" />
                            </Button>
                          )}
                          <ModelPicker
                            harness={effectiveCrewHarness}
                            targetId={selectedTarget?.id ?? null}
                            modelKey={crewModelKey || modelKey}
                            routeId={crewModelKey ? crewRouteId : routeId}
                            effort={crewEffortPinned ? crewEffort : effort}
                            fastMode={false}
                            className={cn(
                              "-mr-2 max-w-[200px] hover:bg-secondary/65",
                              crewModelInherited && "text-muted-foreground-1",
                            )}
                            onSelectModel={(entry) => {
                              // Picking a model pins the model only; effort stays as it is.
                              setCrewModelKey(entry.key);
                              setCrewRouteId(entry.routeId);
                            }}
                            onEffortChange={(next) => {
                              // Changing effort pins effort only; the model keeps following the captain.
                              setCrewEffort(next);
                              setCrewEffortPinned(true);
                            }}
                            onFastModeChange={() => {}}
                          />
                        </div>
                      </DialogRow>

                      <DialogRow label="Max concurrent crew">
                        <Input
                          type="number"
                          min={1}
                          max={MAX_CONCURRENT_CREW}
                          value={maxConcurrentCrew}
                          onChange={(e) => {
                            const val = Number.parseInt(e.target.value, 10);
                            setMaxConcurrentCrew(Number.isFinite(val) ? val : 1);
                          }}
                          className="h-7 w-16 border-[0.5px] border-border-2/70 bg-transparent px-2 text-right font-mono text-caption tabular-nums transition-colors duration-150 hover:border-border-3 focus-visible:bg-card"
                        />
                      </DialogRow>

                      <DialogRow label="Branch prefix">
                        <Input
                          value={branchPrefix}
                          onChange={(e) => setBranchPrefix(e.target.value)}
                          placeholder="ton618"
                          className="h-7 w-[140px] border-[0.5px] border-border-2/70 bg-transparent px-2 text-right font-mono text-micro transition-colors duration-150 hover:border-border-3 focus-visible:bg-card"
                        />
                      </DialogRow>

                      <DialogRow label="Draft PRs" hint="Open crew PRs as drafts">
                        <Switch
                          size="sm"
                          checked={prDefaultDraft}
                          onCheckedChange={setPrDefaultDraft}
                        />
                      </DialogRow>

                      <DialogRow
                        label="Auto-wake on crew finish"
                        hint="Resume captain when a crew run settles"
                      >
                        <Switch
                          size="sm"
                          checked={autoWakeOnCrewDone}
                          onCheckedChange={setAutoWakeOnCrewDone}
                        />
                      </DialogRow>
                    </div>
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>

        <div
          data-slot="captain-dialog-footer"
          className={cn(
            "flex shrink-0 items-center gap-2 px-5 py-3.5 max-sm:border-t-[0.5px] max-sm:border-border-1/70 max-sm:px-4 max-sm:pb-[max(0.875rem,env(safe-area-inset-bottom))]",
            isEdit && "border-t-[0.5px] border-border-1/60",
          )}
        >
          {harnessBlocked ? (
            <span className="min-w-0 truncate text-micro text-muted-foreground-2">
              {HARNESS_META[harness]?.label ?? harness} isn’t installed on this runtime
            </span>
          ) : isEdit && existing ? (
            confirmDelete ? (
              <div className="flex items-center gap-1.5">
                <Button
                  type="button"
                  variant="destructive"
                  size="xs"
                  disabled={deleteBot.isPending}
                  onClick={() =>
                    deleteBot.mutate(existing.id, {
                      onSuccess: () => {
                        toast.success("Captain deleted");
                        closeCaptainDialog();
                        if (nav.pathname === `/bots/${existing.id}`) nav.push("/fleet");
                      },
                      onError: (err) =>
                        toast.error(err.message || "Could not delete Captain"),
                    })
                  }
                >
                  {deleteBot.isPending ? "Deleting…" : "Confirm delete"}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => setConfirmDelete(false)}
                >
                  Cancel
                </Button>
              </div>
            ) : (
              <div className="flex items-center gap-0.5">
                <button
                  type="button"
                  disabled={pending}
                  onClick={() =>
                    updateCaptain.mutate(
                      { id: existing.id, patch: { isCaptain: false } },
                      {
                        onSuccess: () => {
                          toast.success("Demoted to thread");
                          closeCaptainDialog();
                          if (nav.pathname === `/bots/${existing.id}`) {
                            nav.push(`/threads/${existing.id}`);
                          }
                        },
                        onError: (err) => toast.error(err.message),
                      },
                    )
                  }
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 transition-colors duration-150 hover:bg-secondary hover:text-foreground disabled:opacity-50"
                >
                  Demote
                </button>
                <button
                  type="button"
                  disabled={pending}
                  onClick={() =>
                    updateCaptain.mutate(
                      { id: existing.id, patch: { archived: true } },
                      {
                        onSuccess: () => {
                          toast.success("Captain archived");
                          closeCaptainDialog();
                          if (nav.pathname === `/bots/${existing.id}`) nav.push("/fleet");
                        },
                        onError: (err) => toast.error(err.message),
                      },
                    )
                  }
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 transition-colors duration-150 hover:bg-secondary hover:text-foreground disabled:opacity-50"
                >
                  Archive
                </button>
                <button
                  type="button"
                  disabled={pending}
                  onClick={() => setConfirmDelete(true)}
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-destructive/85 transition-colors duration-150 hover:bg-destructive-soft/50 hover:text-destructive disabled:opacity-50"
                >
                  Delete
                </button>
              </div>
            )
          ) : null}

          <div className="ml-auto flex shrink-0 items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={closeCaptainDialog}
            >
              Cancel
            </Button>
            <Button type="submit" size="sm" disabled={!canSubmit}>
              {pending ? (
                isEdit ? "Saving…" : "Creating…"
              ) : (
                <>
                  <Check className="size-3.5" aria-hidden="true" />
                  {isEdit ? "Save" : "Create Captain"}
                </>
              )}
            </Button>
          </div>
        </div>
      </form>

      <NewMachineDialog
        open={newMachineOpen}
        onOpenChange={setNewMachineOpen}
        defaultProjectId={selectedProject?.id}
        onCreated={(machine) => {
          setRuntimeValue(`${MACHINE_PREFIX}${machine.id}`);
          setRuntimeTouched(true);
        }}
      />

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        defaultTargetId={selectedTarget?.id}
        finalFocus={projectTriggerRef}
        onCreated={(project) => applyProject(project.id, project)}
      />
    </>
  );
}
