import * as React from "react";
import {
  DEFAULT_MAX_CONCURRENT_CREW,
  MAX_CONCURRENT_CREW,
  useBotCard,
  useCaptains,
  useComposerStore,
  useCreateCaptain,
  useMachines,
  useModels,
  useProjects,
  useTargets,
  useUpdateCaptain,
  type BotConfig,
  type EffortLevel,
  type HarnessId,
  type Project,
  type ProjectPlace,
  type UpdateCaptainInput,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { undelivered } from "../common/undelivered-messages";
import { captainRoutePath, isPathnameForThread, useNavigation } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";
import { startPlace } from "../projects/project-access-model";
import { projectUnavailableReason } from "../projects/project-picker-model";
import { useProjectPlaces } from "../projects/use-project-places";
import { runtimePlace, runtimeValueFor } from "./captain-runtime-model";
import { useAvatarDraft } from "./use-avatar-draft";
import { changedCaptainFields } from "./captain-edit-patch";
import {
  MACHINE_PREFIX,
  NO_PROJECT,
  SAME_AS_CAPTAIN,
  TARGET_PREFIX,
  buildCreateCaptainInput,
  compatibleModel,
  isHarnessInstalled,
  projectPickPatch,
} from "./captain-dialog-model";
import { closeCaptainDialog, closeEditCaptainDialog } from "./captain-dialog-store";

export function useCaptainForm(captainId: string | null) {
  const nav = useNavigation();
  const afterAnswer = useAfterAnswer();
  const isEdit = captainId !== null;

  const captainsQuery = useCaptains({ enabled: isEdit });
  const listed = React.useMemo(
    () =>
      isEdit
        ? (captainsQuery.data ?? []).find((c) => c.id === captainId)
        : undefined,
    [captainsQuery.data, captainId, isEdit],
  );
  // The list covers only the busiest threads; a Captain missing from it loads by id (TON-333).
  const listMissed = isEdit && captainsQuery.isSuccess && !listed;
  // Always refetch on open and wait for that answer, so a cached pre-save copy never seeds the form.
  const cardQuery = useBotCard(listMissed ? captainId : null, { refetchOnMount: "always" });
  // Only a successful read from this open counts; a failed refetch never revives an older copy.
  const freshCard = cardQuery.isFetchedAfterMount && cardQuery.isSuccess && !cardQuery.isRefetchError;
  const existing = listed ?? (listMissed && freshCard ? cardQuery.data : undefined);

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

  // What the composers remember is only for a new captain: an edited one has its own project and
  // computer. Their "Cloud" isn't a computer a captain runs on, so it counts as no choice.
  const rememberedProjectId = isEdit ? undefined : composer.selectedProjectId;
  const rememberedTargetId =
    isEdit || composer.selectedTargetId === CLOUD_AUTO_TARGET_ID ? undefined : composer.selectedTargetId || undefined;
  const resolveInitialRuntime = React.useCallback(
    (targetId?: string) => runtimeValueFor(targetId, targets, machines),
    [targets, machines],
  );

  const [name, setNameValue] = React.useState(existing?.title ?? "");
  const [description, setDescriptionValue] = React.useState(
    existing?.captainDescription ?? "",
  );
  // Fields the person typed into before the edited Captain loaded keep their draft (TON-333).
  const touchedRef = React.useRef({ name: false, description: false });
  const setName = React.useCallback((value: string) => {
    touchedRef.current.name = true;
    setNameValue(value);
  }, []);
  const setDescription = React.useCallback((value: string) => {
    touchedRef.current.description = true;
    setDescriptionValue(value);
  }, []);
  const avatarDraft = useAvatarDraft(
    name,
    captainId ? { stored: existing?.captainAvatar, seed: captainId } : null,
  );
  const previewAvatar = avatarDraft.avatar;
  const [projectId, setProjectId] = React.useState<string>(
    existing?.projectId || rememberedProjectId || NO_PROJECT,
  );
  const [runtimeValue, setRuntimeValue] = React.useState<string>(() =>
    resolveInitialRuntime(
      existing?.targetId || rememberedTargetId,
    ),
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
    existing?.botConfig?.maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW,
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
  const [autoSaveUploadsToDrive, setAutoSaveUploadsToDrive] =
    React.useState<boolean>(
      existing?.botConfig?.autoSaveUploadsToDrive ?? true,
    );

  // Add project sub-dialog & edit-mode delete confirmation
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const projectTriggerRef = React.useRef<HTMLButtonElement>(null);

  // Hydrate once the edited captain loads (dialog may open before the query resolves).
  const hydratedRef = React.useRef(Boolean(existing));
  const [hydrated, setHydrated] = React.useState(Boolean(existing));
  React.useEffect(() => {
    if (!existing || hydratedRef.current) return;
    hydratedRef.current = true;
    setHydrated(true);
    if (!touchedRef.current.name) setNameValue(existing.title ?? "");
    if (!touchedRef.current.description) setDescriptionValue(existing.captainDescription ?? "");
    avatarDraft.hydrate({ stored: existing.captainAvatar, seed: existing.id });
    setProjectId(existing.projectId || NO_PROJECT);
    setRuntimeValue(resolveInitialRuntime(existing.targetId));
    setHarness(existing.harness);
    setModelKey(existing.modelKey);
    setRouteId(existing.routeId);
    if (existing.effort) setEffort(existing.effort as EffortLevel);
    setFastMode(Boolean(existing.fastMode));

    const cfg = existing.botConfig;
    if (cfg) {
      if (cfg.crewMachineId)
        setCrewRuntime(`${MACHINE_PREFIX}${cfg.crewMachineId}`);
      else if (cfg.crewTargetId)
        setCrewRuntime(`${TARGET_PREFIX}${cfg.crewTargetId}`);
      else setCrewRuntime(SAME_AS_CAPTAIN);
      setCrewHarness(cfg.crewHarness ?? SAME_AS_CAPTAIN);
      setCrewModelKey(cfg.crewModelKey ?? "");
      setCrewRouteId(cfg.crewRouteId ?? "");
      if (cfg.crewEffort) setCrewEffort(cfg.crewEffort as EffortLevel);
      setCrewEffortPinned(Boolean(cfg.crewEffort));
      if (typeof cfg.maxConcurrentCrew === "number" && cfg.maxConcurrentCrew > 0) {
        setMaxConcurrentCrew(cfg.maxConcurrentCrew);
      }
      if (cfg.branchPrefix !== undefined) setBranchPrefix(cfg.branchPrefix);
      setPrDefaultDraft(Boolean(cfg.prDefaultDraft));
      setAutoWakeOnCrewDone(cfg.autoWakeOnCrewDone ?? true);
      setAutoSaveUploadsToDrive(cfg.autoSaveUploadsToDrive ?? true);
    }
  }, [existing, resolveInitialRuntime]);

  // Default runtime once targets / machines load, and upgrade target -> machine if bound to a cloud machine.
  React.useEffect(() => {
    if (targets.length === 0 && machines.length === 0) return;
    if (!runtimeValue) {
      setRuntimeValue(
        resolveInitialRuntime(existing?.targetId || rememberedTargetId),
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
    rememberedTargetId,
    resolveInitialRuntime,
  ]);

  // Where the project may run (TON-369). A project that was just made may not be in the list yet.
  const places = useProjectPlaces(projectId === NO_PROJECT ? null : projectId);
  const selectedProject =
    projects.find((p) => p.id === projectId) ?? (places.project && !places.project.archived ? places.project : undefined);
  // Only once the list has loaded, so the hint never flashes while projects are loading.
  const noProjectsYet = projectsQuery.isSuccess && projects.length === 0;
  const projectTouchedRef = React.useRef(false);

  const selectedProjectUnavailable = selectedProject
    ? projectUnavailableReason(selectedProject, {
        targets: targetsQuery.isPending ? undefined : standaloneTargets,
        cloudEnabled: false,
        machines,
      })
    : undefined;

  // Never auto-select a broken/unusable remembered project when opening New Captain (TON-594).
  React.useEffect(() => {
    if (isEdit || projectTouchedRef.current || projectId === NO_PROJECT) return;
    if (selectedProjectUnavailable) {
      setProjectId(NO_PROJECT);
    }
  }, [isEdit, projectId, selectedProjectUnavailable]);

  const projectProblem =
    selectedProjectUnavailable ??
    (isEdit && projectId !== NO_PROJECT && places.state === "gone"
      ? "Its project isn't available"
      : undefined);

  const applyProject = (value: string, project?: Project) => {
    projectTouchedRef.current = true;
    const patch = projectPickPatch(
      project ?? projects.find((p) => p.id === value),
      value,
      { isEdit, runtimeTouched },
    );
    setProjectId(patch.projectId);
    if (patch.harness) setHarness(patch.harness);
    if (patch.runtimeTargetId)
      setRuntimeValue(resolveInitialRuntime(patch.runtimeTargetId));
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
      (m) =>
        m.key === crewModelKey && (!crewRouteId || m.routeId === crewRouteId),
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
    if (models.length === 0 || crewHarness !== SAME_AS_CAPTAIN || !crewModelKey)
      return;
    const current = models.find(
      (m) =>
        m.key === crewModelKey && (!crewRouteId || m.routeId === crewRouteId),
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
    selectedMachine?.projectId &&
    selectedProject &&
    selectedMachine.projectId !== selectedProject.id
      ? {
          machineProject:
            allProjects.find((p) => p.id === selectedMachine.projectId)?.name ??
            "another project",
          project: selectedProject.name,
          checkoutPath:
            selectedProject.machineCheckoutPath ||
            `/workspace/${selectedProject.name}`,
        }
      : null;

  const buildBotConfig = (): BotConfig => {
    const crewTargetId = crewRuntime.startsWith(TARGET_PREFIX)
      ? crewRuntime.slice(TARGET_PREFIX.length)
      : undefined;
    const crewMachineId = crewRuntime.startsWith(MACHINE_PREFIX)
      ? crewRuntime.slice(MACHINE_PREFIX.length)
      : undefined;
    const clampedMax = Math.min(
      MAX_CONCURRENT_CREW,
      Math.max(1, Math.round(maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW)),
    );

    return {
      ...(existing?.botConfig?.envVars
        ? { envVars: existing.botConfig.envVars }
        : {}),
      ...(existing?.botConfig?.workstream
        ? { workstream: existing.botConfig.workstream }
        : {}),
      ...(existing?.botConfig?.chatLayout
        ? { chatLayout: existing.botConfig.chatLayout }
        : {}),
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
      autoSaveUploadsToDrive,
    };
  };

  const trimmedName = name.trim();
  const pending = createCaptain.isPending || updateCaptain.isPending;
  // Don't block cloud machines before they're awake/probed.
  const harnessBlocked =
    !selectedMachineId && !isHarnessInstalled(selectedTarget, harness);
  // Edit waits for the stored record so a save never sends uninitialised settings (TON-333).
  const recordLoading = isEdit && !existing;
  const recordFailed = recordLoading && (captainsQuery.isError || cardQuery.isError);
  const retryRecord = () => void (listMissed ? cardQuery.refetch() : captainsQuery.refetch());
  // A stored or remembered computer that doesn't fit the project stays shown, as not valid, until the
  // person changes it (TON-369). A default that nobody chose fits from the start.
  // A new captain without the remembered project has none, and says so; an edited one keeps its own.
  const withoutProject = !isEdit && !selectedProject;
  const problemAt = (place: ProjectPlace) => (withoutProject ? undefined : places.problemAt(place));
  const problemOf = (value: string) =>
    !targetsQuery.isPending && !withoutProject ? places.choiceProblem(runtimePlace(value, targets)) : undefined;
  const runtimeProblem = problemOf(runtimeValue);
  const crewProblem = isEdit ? problemOf(crewRuntime) : undefined;
  const nothingChosen = !isEdit && !runtimeTouched && !rememberedTargetId;
  const fitting = nothingChosen && runtimeProblem
    ? startPlace({ project: selectedProject, devices: standaloneTargets, cloudEnabled: false }).target?.id
    : undefined;
  React.useEffect(() => {
    if (fitting) setRuntimeValue(`${TARGET_PREFIX}${fitting}`);
  }, [fitting]);
  React.useEffect(() => {
    if (crewProblem) setCrewSectionOpen(true);
  }, [crewProblem]);
  const canSubmit = trimmedName.length > 0 && !pending && !harnessBlocked && !recordLoading && !targetsQuery.isPending &&
    places.state !== "loading" && !runtimeProblem && !crewProblem;

  const buildEditPatch = (): UpdateCaptainInput => ({
    name: trimmedName,
    description: description.trim(),
    // Only the user's own avatar changes, never a previewed legacy body (TON-337).
    avatar: avatarDraft.changes,
    projectId: selectedProject?.id,
    targetId: selectedTargetId,
    machineId: selectedMachineId,
    harness,
    modelKey,
    routeId,
    effort,
    botConfig: buildBotConfig(),
  });
  // What the form held once it loaded the stored Captain; a save sends only what differs (TON-333).
  const editBaselineRef = React.useRef<UpdateCaptainInput | null>(null);
  React.useEffect(() => {
    if (!isEdit || !hydrated || editBaselineRef.current || !existing) return;
    // Text compares with the stored record, not the draft, so text typed before load is still sent.
    editBaselineRef.current = {
      ...buildEditPatch(),
      name: (existing.title ?? "").trim(),
      description: (existing.captainDescription ?? "").trim(),
      // The avatar baseline is "no change", so a pick made before load is still sent.
      avatar: undefined,
    };
  });

  const submit = (event?: React.FormEvent) => {
    event?.preventDefault();
    if (!canSubmit) return;

    const botConfig = buildBotConfig();

    if (isEdit && captainId) {
      updateCaptain.mutate(
        { id: captainId, patch: changedCaptainFields(editBaselineRef.current, buildEditPatch()) },
        {
          onSuccess: () => {
            toast.success("Captain updated");
            closeCaptainDialog();
          },
          onError: (err) =>
            toast.error(err.message || "Could not update Captain"),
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
          nav.push(captainRoutePath(card));
        },
        onError: (err) =>
          toast.error(err.message || "Could not create Captain"),
      },
    );
  };

  const demoteExisting = () => {
    if (!existing) return;
    updateCaptain.mutate(
      { id: existing.id, patch: { isCaptain: false } },
      {
        onSuccess: (card) => {
          toast.success("Demoted to thread", undelivered(card));
          closeCaptainDialog();
          if (isPathnameForThread(nav.pathname, existing.id)) {
            nav.push(`/threads/${existing.id}`);
          }
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const archiveExisting = () => {
    if (!existing) return;
    afterAnswer(updateCaptain.mutateAsync({ id: existing.id, patch: { archived: true } }), {
      done: (onPage, card) => {
        toast.success("Captain archived", undelivered(card));
        closeEditCaptainDialog(existing.id);
        if (onPage && isPathnameForThread(nav.pathname, existing.id)) nav.push("/fleet");
      },
      failed: (err) => toast.error(err.message),
    });
  };

  const crewSummaryHint = [
    crewRuntime === SAME_AS_CAPTAIN ? "Same runtime" : "Custom runtime",
    `Max ${Math.min(MAX_CONCURRENT_CREW, Math.max(1, Math.round(maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW)))}`,
    prDefaultDraft ? "Draft PRs" : null,
  ]
    .filter(Boolean)
    .join(" · ");

  return {
    isEdit,
    existing,
    projects,
    targets,
    targetsPending: targetsQuery.isPending,
    standaloneTargets,
    machines,
    name,
    setName,
    trimmedName,
    description,
    setDescription,
    avatarDraft,
    projectId,
    selectedProject,
    projectProblem,
    noProjectsYet,
    problemAt,
    runtimeProblem,
    crewProblem,
    applyProject,
    runtimeValue,
    setRuntimeValue,
    setRuntimeTouched,
    selectedMachineId,
    selectedTarget,
    machineProjectMismatch,
    harness,
    setHarness,
    modelKey,
    setModelKey,
    routeId,
    setRouteId,
    effort,
    setEffort,
    fastMode,
    setFastMode,
    crewSectionOpen,
    setCrewSectionOpen,
    crewSummaryHint,
    crewRuntime,
    setCrewRuntime,
    crewHarness,
    setCrewHarness,
    effectiveCrewHarness,
    crewModelKey,
    setCrewModelKey,
    crewRouteId,
    setCrewRouteId,
    crewModelInherited,
    crewEffort,
    setCrewEffort,
    crewEffortPinned,
    setCrewEffortPinned,
    effectiveCrewModelLabel,
    captainRuntimeLabel,
    maxConcurrentCrew,
    setMaxConcurrentCrew,
    branchPrefix,
    setBranchPrefix,
    prDefaultDraft,
    setPrDefaultDraft,
    autoWakeOnCrewDone,
    setAutoWakeOnCrewDone,
    autoSaveUploadsToDrive,
    setAutoSaveUploadsToDrive,
    addProjectOpen,
    setAddProjectOpen,
    projectTriggerRef,
    pending,
    harnessBlocked,
    recordLoading,
    recordFailed,
    retryRecord,
    canSubmit,
    submit,
    demoteExisting,
    archiveExisting,
  };
}
