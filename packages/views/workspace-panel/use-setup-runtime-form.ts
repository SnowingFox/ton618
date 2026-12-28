import * as React from "react";
import {
  DEFAULT_MAX_CONCURRENT_CREW,
  MAX_CONCURRENT_CREW,
  useMachines,
  useModels,
  useTargets,
  useUpdateCaptain,
  useWakeMachine,
  type BotConfig,
  type EffortLevel,
  type HarnessId,
  type Thread,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { MACHINE_PREFIX, TARGET_PREFIX, runtimePlace } from "../captains/captain-runtime-model";
import { useProjectPlaces } from "../projects/use-project-places";
import {
  machineStatusMeta,
  resolveDisplayStatus,
} from "../machines/machine-model";
import {
  envEntriesToRecord,
  recordToEnvEntries,
  type EnvEntry,
} from "./setup-env-vars-editor";

export const SAME_AS_BOT = "__same__";
export { MACHINE_PREFIX, TARGET_PREFIX };

export function useSetupRuntimeForm(botId: string, bot?: Thread) {
  const targetsQuery = useTargets();
  const machinesQuery = useMachines();
  const modelsQuery = useModels();

  const updateCaptain = useUpdateCaptain();
  const wakeMachine = useWakeMachine();

  const targets = targetsQuery.data ?? [];
  const machines = React.useMemo(
    () =>
      (machinesQuery.data ?? []).filter(
        (m) => m.state !== "deleted" && m.state !== "deleting",
      ),
    [machinesQuery.data],
  );
  const models = modelsQuery.data ?? [];
  const standaloneTargets = React.useMemo(
    () => targets.filter((t) => !t.machineId),
    [targets],
  );

  // Resolve current bot runtime into encoded `target:<id>` or `machine:<id>`
  const initialBotRuntime = React.useMemo(() => {
    if (!bot) return "";
    const boundTarget = targets.find((t) => t.id === bot.targetId);
    if (boundTarget?.machineId) return `${MACHINE_PREFIX}${boundTarget.machineId}`;
    const byMachineTarget = machines.find((m) => m.targetId && m.targetId === bot.targetId);
    if (byMachineTarget) return `${MACHINE_PREFIX}${byMachineTarget.id}`;
    return bot.targetId ? `${TARGET_PREFIX}${bot.targetId}` : "";
  }, [bot, targets, machines]);

  const initialCrewRuntime = React.useMemo(() => {
    const cfg = bot?.botConfig;
    if (cfg?.crewMachineId) return `${MACHINE_PREFIX}${cfg.crewMachineId}`;
    if (cfg?.crewTargetId) return `${TARGET_PREFIX}${cfg.crewTargetId}`;
    return SAME_AS_BOT;
  }, [bot?.botConfig]);

  const [botRuntime, setBotRuntime] = React.useState(initialBotRuntime);
  const [crewRuntime, setCrewRuntime] = React.useState(initialCrewRuntime);
  // Crew harness/model/effort left unset in botConfig inherit from the captain itself
  // (server: request > botConfig.crew* > the captain thread > project). Only values the
  // owner picks here are pinned; saving never copies the captain's current values.
  const [crewHarnessPinned, setCrewHarnessPinned] = React.useState<boolean>(
    Boolean(bot?.botConfig?.crewHarness),
  );
  const [crewModelPinned, setCrewModelPinned] = React.useState<boolean>(
    Boolean(bot?.botConfig?.crewModelKey),
  );
  // Effort is pinned on its own (server: botConfig.crewEffort, else the captain's effort).
  const [crewEffortPinned, setCrewEffortPinned] = React.useState<boolean>(
    Boolean(bot?.botConfig?.crewEffort),
  );
  const [crewHarness, setCrewHarness] = React.useState<HarnessId>(
    bot?.botConfig?.crewHarness ?? bot?.harness ?? "claude-code",
  );
  const [crewModelKey, setCrewModelKey] = React.useState(
    bot?.botConfig?.crewModelKey ?? bot?.modelKey ?? "",
  );
  const [crewRouteId, setCrewRouteId] = React.useState(
    bot?.botConfig?.crewRouteId ?? bot?.routeId ?? "",
  );
  const [crewEffort, setCrewEffort] = React.useState<EffortLevel>(
    (bot?.botConfig?.crewEffort as EffortLevel | undefined) ?? bot?.effort ?? "high",
  );
  const [maxConcurrentCrew, setMaxConcurrentCrew] = React.useState<number>(
    bot?.botConfig?.maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW,
  );
  const [branchPrefix, setBranchPrefix] = React.useState<string>(
    bot?.botConfig?.branchPrefix ?? "ton618",
  );
  const [prDefaultDraft, setPrDefaultDraft] = React.useState<boolean>(
    Boolean(bot?.botConfig?.prDefaultDraft),
  );
  const [autoWakeOnCrewDone, setAutoWakeOnCrewDone] = React.useState<boolean>(
    bot?.botConfig?.autoWakeOnCrewDone ?? true,
  );
  const [autoSaveUploadsToDrive, setAutoSaveUploadsToDrive] = React.useState<boolean>(
    bot?.botConfig?.autoSaveUploadsToDrive ?? true,
  );
  const [envEntries, setEnvEntries] = React.useState<EnvEntry[]>(() =>
    recordToEnvEntries(bot?.botConfig?.envVars),
  );
  const [dirty, setDirty] = React.useState(false);

  // Sync form when botId changes or data first hydrates.
  const hydratedBotRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!bot) return;
    if (hydratedBotRef.current === bot.id && dirty) return;
    hydratedBotRef.current = bot.id;
    setBotRuntime(initialBotRuntime);
    setCrewRuntime(initialCrewRuntime);
    setCrewHarnessPinned(Boolean(bot.botConfig?.crewHarness));
    setCrewModelPinned(Boolean(bot.botConfig?.crewModelKey));
    setCrewEffortPinned(Boolean(bot.botConfig?.crewEffort));
    setCrewHarness(bot.botConfig?.crewHarness ?? bot.harness);
    setCrewModelKey(bot.botConfig?.crewModelKey ?? bot.modelKey);
    setCrewRouteId(bot.botConfig?.crewRouteId ?? bot.routeId);
    setCrewEffort(
      (bot.botConfig?.crewEffort as EffortLevel | undefined) ?? bot.effort ?? "high",
    );
    setMaxConcurrentCrew(bot.botConfig?.maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW);
    setBranchPrefix(bot.botConfig?.branchPrefix ?? "ton618");
    setPrDefaultDraft(Boolean(bot.botConfig?.prDefaultDraft));
    setAutoWakeOnCrewDone(bot.botConfig?.autoWakeOnCrewDone ?? true);
    setAutoSaveUploadsToDrive(bot.botConfig?.autoSaveUploadsToDrive ?? true);
    setEnvEntries(recordToEnvEntries(bot.botConfig?.envVars));
    setDirty(false);
  }, [bot, initialBotRuntime, initialCrewRuntime, dirty]);

  // Keep crew model compatible when switching crew harness.
  React.useEffect(() => {
    if (models.length === 0 || (!crewHarnessPinned && !crewModelPinned)) return;
    const current = models.find(
      (m) => m.key === crewModelKey && (!crewRouteId || m.routeId === crewRouteId),
    );
    if (current && current.harnesses.includes(crewHarness)) return;
    const fallback =
      models.find((m) => m.harnesses.includes(crewHarness) && m.featured) ??
      models.find((m) => m.harnesses.includes(crewHarness));
    if (fallback) {
      setCrewModelKey(fallback.key);
      setCrewRouteId(fallback.routeId);
    }
  }, [crewHarness, models, crewModelKey, crewRouteId, crewHarnessPinned, crewModelPinned]);

  const activeBotMachine = botRuntime.startsWith(MACHINE_PREFIX)
    ? machines.find((m) => m.id === botRuntime.slice(MACHINE_PREFIX.length))
    : undefined;
  const activeBotMachineStatus = activeBotMachine
    ? resolveDisplayStatus(activeBotMachine)
    : undefined;
  const activeBotMachineMeta = activeBotMachine
    ? machineStatusMeta(activeBotMachine)
    : undefined;

  const crewPickerTargetId = crewRuntime.startsWith(TARGET_PREFIX)
    ? crewRuntime.slice(TARGET_PREFIX.length)
    : botRuntime.startsWith(TARGET_PREFIX)
      ? botRuntime.slice(TARGET_PREFIX.length)
      : bot?.targetId ?? null;

  // Where the captain's project may run (TON-369): a computer that doesn't fit has to be changed first.
  const places = useProjectPlaces(bot?.projectId);
  const botProblem = !targetsQuery.isPending ? places.choiceProblem(runtimePlace(botRuntime, targets)) : undefined;
  const crewProblem = !targetsQuery.isPending ? places.choiceProblem(runtimePlace(crewRuntime, targets)) : undefined;
  const canSave =
    !updateCaptain.isPending && !targetsQuery.isPending && places.state !== "loading" && places.state !== "gone" && !botProblem && !crewProblem;

  const saveRuntimeConfig = () => {
    if (!canSave) return;
    const clampedMax = Math.min(
      MAX_CONCURRENT_CREW,
      Math.max(1, Math.round(maxConcurrentCrew || DEFAULT_MAX_CONCURRENT_CREW)),
    );
    const botTargetId = botRuntime.startsWith(TARGET_PREFIX)
      ? botRuntime.slice(TARGET_PREFIX.length)
      : undefined;
    const botMachineId = botRuntime.startsWith(MACHINE_PREFIX)
      ? botRuntime.slice(MACHINE_PREFIX.length)
      : undefined;

    const crewTargetId = crewRuntime.startsWith(TARGET_PREFIX)
      ? crewRuntime.slice(TARGET_PREFIX.length)
      : undefined;
    const crewMachineId = crewRuntime.startsWith(MACHINE_PREFIX)
      ? crewRuntime.slice(MACHINE_PREFIX.length)
      : undefined;

    const nextConfig: BotConfig = {
      ...(bot?.botConfig?.chatLayout ? { chatLayout: bot.botConfig.chatLayout } : {}),
      ...(bot?.botConfig?.workstream ? { workstream: bot.botConfig.workstream } : {}),
      crewTargetId,
      crewMachineId,
      crewHarness: crewHarnessPinned ? crewHarness : undefined,
      crewModelKey: crewModelPinned ? crewModelKey || undefined : undefined,
      crewRouteId: crewModelPinned ? crewRouteId || undefined : undefined,
      crewEffort: crewEffortPinned ? crewEffort : undefined,
      maxConcurrentCrew: clampedMax,
      branchPrefix: branchPrefix.trim() || undefined,
      prDefaultDraft,
      autoWakeOnCrewDone,
      autoSaveUploadsToDrive,
      envVars: envEntriesToRecord(envEntries),
    };

    updateCaptain.mutate(
      {
        id: botId,
        patch: {
          targetId: botTargetId,
          machineId: botMachineId,
          botConfig: nextConfig,
        },
      },
      {
        onSuccess: () => {
          setDirty(false);
          toast.success("Captain settings saved");
        },
        onError: (err) => toast.error(err.message || "Couldn't save settings"),
      },
    );
  };

  const resetForm = () => {
    hydratedBotRef.current = null;
    setDirty(false);
  };

  return {
    targets,
    machines,
    standaloneTargets,
    targetsLoading: targetsQuery.isLoading,
    botRuntime,
    crewRuntime,
    crewHarness,
    crewModelKey,
    crewRouteId,
    crewEffort,
    maxConcurrentCrew,
    branchPrefix,
    prDefaultDraft,
    autoWakeOnCrewDone,
    autoSaveUploadsToDrive,
    envEntries,
    dirty,
    saving: updateCaptain.isPending,
    problemAt: places.problemAt,
    botProblem,
    crewProblem,
    canSave,
    wakingMachine: wakeMachine.isPending,
    activeBotMachine,
    activeBotMachineStatus,
    activeBotMachineMeta,
    crewPickerTargetId,
    setBotRuntime: (next: string) => {
      setBotRuntime(next);
      setDirty(true);
    },
    setCrewRuntime: (next: string) => {
      setCrewRuntime(next);
      setDirty(true);
    },
    selectCrewHarness: (next: HarnessId) => {
      setCrewHarness(next);
      setCrewHarnessPinned(true);
      setDirty(true);
    },
    selectCrewModel: (key: string, routeId: string) => {
      setCrewModelKey(key);
      setCrewRouteId(routeId);
      setCrewModelPinned(true);
      setDirty(true);
    },
    selectCrewEffort: (next: EffortLevel) => {
      setCrewEffort(next);
      setCrewEffortPinned(true);
      setDirty(true);
    },
    setMaxConcurrentCrew: (val: number) => {
      setMaxConcurrentCrew(val);
      setDirty(true);
    },
    setBranchPrefix: (val: string) => {
      setBranchPrefix(val);
      setDirty(true);
    },
    setPrDefaultDraft: (checked: boolean) => {
      setPrDefaultDraft(checked);
      setDirty(true);
    },
    setAutoWakeOnCrewDone: (checked: boolean) => {
      setAutoWakeOnCrewDone(checked);
      setDirty(true);
    },
    setAutoSaveUploadsToDrive: (checked: boolean) => {
      setAutoSaveUploadsToDrive(checked);
      setDirty(true);
    },
    addEnvEntry: () => {
      setEnvEntries((prev) => [
        ...prev,
        { id: `env-${Date.now()}-${prev.length}`, key: "", value: "" },
      ]);
      setDirty(true);
    },
    updateEnvKey: (id: string, key: string) => {
      setEnvEntries((prev) =>
        prev.map((item) => (item.id === id ? { ...item, key } : item)),
      );
      setDirty(true);
    },
    updateEnvValue: (id: string, value: string) => {
      setEnvEntries((prev) =>
        prev.map((item) => (item.id === id ? { ...item, value } : item)),
      );
      setDirty(true);
    },
    removeEnvEntry: (id: string) => {
      setEnvEntries((prev) => prev.filter((item) => item.id !== id));
      setDirty(true);
    },
    wakeActiveMachine: () => {
      if (!activeBotMachine) return;
      wakeMachine.mutate(activeBotMachine.id, {
        onSuccess: () => toast.success(`Waking ${activeBotMachine.name}`),
        onError: (err) => toast.error(err.message),
      });
    },
    resetForm,
    saveRuntimeConfig,
  };
}
