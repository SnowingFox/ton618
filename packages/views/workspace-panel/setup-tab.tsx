import * as React from "react";
import {
  Archive,
  ArrowDownLeft,
  Check,
  Cloud,
  Laptop,
  Pencil,
  Play,
  Plus,
  RotateCw,
  Save,
  Server,
  Trash2,
} from "lucide-react";
import {
  MAX_CONCURRENT_CREW,
  useBotFile,
  useBotMemory,
  useCaptains,
  useDeleteBot,
  useMachines,
  useModels,
  useSaveBotFile,
  useTargets,
  useUpdateCaptain,
  useWakeMachine,
  type BotConfig,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type Thread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  HarnessLogo,
  Input,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Switch,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";
import { BotMemoryNotesList } from "../captains/bot-soul-panel";
import { BotMessagingCardSkeleton, BotMessagingSummary } from "./bot-messaging-card";
import { larkMessagingCardState } from "../settings/connectors/lark-integration-model";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openEditCaptainDialog } from "../captains/captain-dialog-store";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import {
  isMachineAsleep,
  machineStatusMeta,
  resolveDisplayStatus,
} from "../machines/machine-model";
import { ModelPicker } from "../model-picker/model-picker";
import { useNavigation } from "../navigation";

export interface SetupTabProps {
  botId: string;
  thread?: Thread;
  onOpenEditDialog?: () => void;
  onDeleted?: () => void;
  onDemoted?: () => void;
  className?: string;
  /**
   * Render one section only (Captain settings › Environment shows "runtime"). Default: the whole
   * Setup tab.
   */
  only?: "runtime";
}

const SAME_AS_BOT = "__same__";
const TARGET_PREFIX = "target:";
const MACHINE_PREFIX = "machine:";

type InstructionFile = "SOUL.md" | "CREW.md" | "NOTES.md" | "MEMORY.md";
const INSTRUCTION_FILES: readonly InstructionFile[] = [
  "SOUL.md",
  "CREW.md",
  "NOTES.md",
  "MEMORY.md",
];

interface EnvEntry {
  id: string;
  key: string;
  value: string;
}

function recordToEnvEntries(env: Record<string, string> | undefined): EnvEntry[] {
  if (!env) return [];
  return Object.entries(env).map(([key, value], idx) => ({
    id: `env-${idx}-${key}`,
    key,
    value,
  }));
}

function envEntriesToRecord(entries: readonly EnvEntry[]): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  let count = 0;
  for (const row of entries) {
    const k = row.key.trim();
    if (!k) continue;
    out[k] = row.value;
    count += 1;
  }
  return count > 0 ? out : undefined;
}

function TargetGlyph({ kind }: { kind: ExecutionTarget["kind"] }): React.JSX.Element {
  return kind === "local" ? (
    <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
  ) : (
    <Server className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
  );
}

function SetupFieldRow({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-h-9 items-center justify-between gap-3 py-1.5">
      <div className="flex min-w-0 flex-col">
        <span className="text-caption font-medium text-foreground">{label}</span>
        {hint && (
          <span className="text-[10.5px] leading-3.5 text-muted-foreground-3">
            {hint}
          </span>
        )}
      </div>
      <div className="flex shrink-0 items-center justify-end gap-1.5">{children}</div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Instructions & Memory Inline Tabbed Editor                                 */
/* -------------------------------------------------------------------------- */

export function InstructionsMemoryCard({ botId }: { botId: string }): React.JSX.Element {
  const [activeFile, setActiveFile] = React.useState<InstructionFile>("SOUL.md");
  const fileQuery = useBotFile(botId, activeFile);
  const memoryQuery = useBotMemory(botId, { enabled: activeFile === "MEMORY.md" });
  const saveFile = useSaveBotFile();

  const [draft, setDraft] = React.useState("");
  const [dirty, setDirty] = React.useState(false);

  React.useEffect(() => {
    setDirty(false);
  }, [activeFile, botId]);

  React.useEffect(() => {
    if (fileQuery.data && !dirty) {
      setDraft(fileQuery.data.content);
    }
  }, [fileQuery.data, dirty]);

  const handleSave = () => {
    saveFile.mutate(
      { botId, path: activeFile, content: draft },
      {
        onSuccess: () => {
          setDirty(false);
          toast.success(`${activeFile} saved`);
        },
        onError: (err) => toast.error(err.message || `Couldn't save ${activeFile}`),
      },
    );
  };

  const memory = memoryQuery.data;
  const overLineCap = memory ? memory.lineCount > memory.lineCap : false;

  return (
    <section
      data-slot="setup-instructions-card"
      className="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-micro font-medium text-muted-foreground-1">
          Instructions &amp; Memory
        </span>
        {activeFile === "MEMORY.md" && memory && (
          <span
            className={cn(
              "font-mono text-[10.5px] tabular-nums",
              overLineCap ? "text-foreground" : "text-muted-foreground-3",
            )}
          >
            {memory.lineCount} / {memory.lineCap} lines
          </span>
        )}
      </div>

      {/* Tab strip */}
      <div className="grid grid-cols-4 gap-0.5 rounded-md bg-secondary p-0.5">
        {INSTRUCTION_FILES.map((file) => (
          <button
            key={file}
            type="button"
            aria-pressed={activeFile === file}
            onClick={() => setActiveFile(file)}
            className={cn(
              "h-6 cursor-pointer truncate rounded-[4px] px-1 font-mono text-[10.5px] font-medium transition-colors",
              activeFile === file
                ? "bg-popover text-foreground shadow-plate"
                : "text-muted-foreground-1 hover:text-foreground",
            )}
          >
            {file}
          </button>
        ))}
      </div>

      {fileQuery.isLoading ? (
        <Skeleton className="h-[152px] w-full rounded-md" />
      ) : fileQuery.error && !fileQuery.data ? (
        <div className="flex flex-col gap-2 rounded-md border-[0.5px] border-dashed border-border-2 p-2.5">
          <p className="text-micro text-muted-foreground-2">
            {fileQuery.error.message || `Couldn't load ${activeFile}.`}
          </p>
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="self-start"
            onClick={() => void fileQuery.refetch()}
          >
            <RotateCw className="size-3" />
            Retry
          </Button>
        </div>
      ) : (
        <div className="flex flex-col gap-1.5">
          <Textarea
            value={draft}
            spellCheck={false}
            onChange={(e) => {
              setDraft(e.target.value);
              setDirty(e.target.value !== (fileQuery.data?.content ?? ""));
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && dirty) {
                e.preventDefault();
                handleSave();
              }
            }}
            aria-label={activeFile}
            placeholder={
              activeFile === "CREW.md"
                ? "Shared engineering & PR rules injected into every crew thread…"
                : activeFile === "NOTES.md"
                  ? "Scratchpad and running notes for this bot…"
                  : `Edit ${activeFile}…`
            }
            className="min-h-[144px] max-h-[320px] resize-y font-mono text-micro leading-[17px]"
          />
          <div className="flex items-center justify-between gap-2">
            <span className="text-[10.5px] text-muted-foreground-3">
              {dirty ? "Unsaved changes · ⌘Enter to save" : "Synced with bot home"}
            </span>
            <div className="flex items-center gap-1.5">
              {dirty && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setDraft(fileQuery.data?.content ?? "");
                    setDirty(false);
                  }}
                >
                  Revert
                </Button>
              )}
              <Button variant="plate"
                type="button"
                size="xs"
                disabled={!dirty || saveFile.isPending}
                onClick={handleSave}
              >
                <Save className="size-3" />
                <span>{saveFile.isPending ? "Saving…" : "Save"}</span>
              </Button>
            </div>
          </div>
        </div>
      )}

      {activeFile === "MEMORY.md" && (
        <div className="flex flex-col gap-1.5 border-t-[0.5px] border-border-1 pt-2">
          <div className="flex items-center justify-between text-micro text-muted-foreground-2">
            <span className="font-mono font-medium text-foreground/85">memory/</span>
            {memory && (
              <span className="tabular-nums text-muted-foreground-3">
                {memory.notes.length} note{memory.notes.length === 1 ? "" : "s"}
              </span>
            )}
          </div>
          <BotMemoryNotesList
            notes={memory?.notes}
            loading={memoryQuery.isLoading || !memory}
          />
        </div>
      )}
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Setup Tab                                                                  */
/* -------------------------------------------------------------------------- */

export function SetupTab({
  botId,
  thread,
  onOpenEditDialog,
  onDeleted,
  onDemoted,
  className,
  only,
}: SetupTabProps): React.JSX.Element {
  const nav = useNavigation();
  const captainsQuery = useCaptains();
  const targetsQuery = useTargets();
  const machinesQuery = useMachines();
  const modelsQuery = useModels();

  const updateCaptain = useUpdateCaptain();
  const deleteBot = useDeleteBot();
  const wakeMachine = useWakeMachine();

  const card = (captainsQuery.data ?? []).find((c) => c.id === botId);
  const bot = thread ?? card;
  const messagingState = larkMessagingCardState(thread, Boolean(card), captainsQuery.isLoading);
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
    bot?.botConfig?.maxConcurrentCrew ?? MAX_CONCURRENT_CREW,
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
  const [envEntries, setEnvEntries] = React.useState<EnvEntry[]>(() =>
    recordToEnvEntries(bot?.botConfig?.envVars),
  );
  const [dirty, setDirty] = React.useState(false);

  const [confirmDemote, setConfirmDemote] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);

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
    setMaxConcurrentCrew(bot.botConfig?.maxConcurrentCrew ?? MAX_CONCURRENT_CREW);
    setBranchPrefix(bot.botConfig?.branchPrefix ?? "ton618");
    setPrDefaultDraft(Boolean(bot.botConfig?.prDefaultDraft));
    setAutoWakeOnCrewDone(bot.botConfig?.autoWakeOnCrewDone ?? true);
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

  const renderRuntimeLabel = (value: string, sameLabel?: string): React.ReactNode => {
    if (value === SAME_AS_BOT) return sameLabel ?? "Same as bot";
    if (value.startsWith(MACHINE_PREFIX)) {
      const m = machines.find((item) => item.id === value.slice(MACHINE_PREFIX.length));
      if (!m) return "Cloud machine";
      const meta = machineStatusMeta(m);
      return (
        <span className="flex min-w-0 items-center gap-1.5">
          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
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
          <TargetGlyph kind={t.kind} />
          <span className="truncate">{t.name}</span>
        </span>
      );
    }
    return "Select runtime";
  };

  const handleSaveRuntimeConfig = () => {
    const clampedMax = Math.min(MAX_CONCURRENT_CREW, Math.max(1, Math.round(maxConcurrentCrew || MAX_CONCURRENT_CREW)));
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

  const name = card?.title || thread?.title || "Captain";
  const avatar = card?.captainAvatar ?? thread?.captainAvatar;
  const mission = card?.captainDescription ?? thread?.captainDescription;

  const loadingConfig =
    (!bot && captainsQuery.isLoading) || targetsQuery.isLoading;

  const crewPickerTargetId = crewRuntime.startsWith(TARGET_PREFIX)
    ? crewRuntime.slice(TARGET_PREFIX.length)
    : botRuntime.startsWith(TARGET_PREFIX)
      ? botRuntime.slice(TARGET_PREFIX.length)
      : bot?.targetId ?? null;

  return (
    <div
      data-slot="workspace-setup-tab"
      className={cn("flex flex-col gap-3 px-3 py-3", className)}
    >
      {/* 1. Bot Identity Header */}
      {!only && (
      <section className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3">
        {!bot && captainsQuery.isLoading ? (
          <div className="flex w-full items-start gap-2.5" aria-hidden="true">
            <Skeleton className="size-9 shrink-0 rounded-lg" />
            <div className="flex flex-1 flex-col gap-1.5">
              <Skeleton className="h-4 w-28 rounded-[3px]" />
              <Skeleton className="h-3 w-full rounded-[3px]" />
            </div>
          </div>
        ) : (
          <>
            <CaptainAvatar avatar={avatar} name={name} seed={bot?.id ?? botId} size={36} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex items-center gap-1.5">
                <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
                  {name}
                </span>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() =>
                    onOpenEditDialog ? onOpenEditDialog() : openEditCaptainDialog(botId)
                  }
                >
                  <Pencil className="size-3" />
                  <span>Edit</span>
                </Button>
              </div>
              <p className="line-clamp-2 text-micro text-muted-foreground-2">
                {mission || "No description yet."}
              </p>
            </div>
          </>
        )}
      </section>
      )}

      {/* 2. Runtime & Crew Defaults */}
      <section
        data-slot="setup-runtime-card"
        className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
      >
        <div className="flex items-center justify-between pb-1">
          <span className="text-micro font-medium text-muted-foreground-1">
            Runtime &amp; Crew Defaults
          </span>
          {activeBotMachine && activeBotMachineMeta && activeBotMachineStatus && (
            <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground-2">
              {activeBotMachineStatus === "waking" ||
              activeBotMachineStatus === "starting" ? (
                <DotGridLoader size={9} label={activeBotMachineMeta.label} />
              ) : (
                <span
                  className={cn(
                    "size-1.5 rounded-full",
                    activeBotMachineMeta.dotClass,
                  )}
                />
              )}
              <span>{activeBotMachineMeta.label}</span>
              {(isMachineAsleep(activeBotMachineStatus) ||
                activeBotMachineStatus === "error") && (
                <button
                  type="button"
                  disabled={wakeMachine.isPending}
                  onClick={() =>
                    wakeMachine.mutate(activeBotMachine.id, {
                      onSuccess: () =>
                        toast.success(`Waking ${activeBotMachine.name}`),
                      onError: (err) => toast.error(err.message),
                    })
                  }
                  className="inline-flex h-5 cursor-pointer items-center gap-0.5 rounded-sm border-[0.5px] border-border-2 bg-button px-1.5 text-[10.5px] font-medium text-foreground hover:bg-button-hover disabled:opacity-50"
                >
                  <Play className="size-2.5 fill-current" />
                  <span>Wake</span>
                </button>
              )}
            </span>
          )}
        </div>

        {loadingConfig ? (
          <div className="flex flex-col gap-2 py-1" aria-hidden="true">
            {Array.from({ length: 6 }, (_, i) => (
              <div key={i} className="flex items-center justify-between gap-3">
                <Skeleton className="h-3.5 w-24 rounded-[3px]" />
                <Skeleton className="h-7 w-36 rounded-md" />
              </div>
            ))}
          </div>
        ) : (
          <div className="flex flex-col divide-y-[0.5px] divide-border-1/70">
            <SetupFieldRow label="Captain runtime">
              <Select
                value={botRuntime}
                onValueChange={(v) => {
                  if (!v) return;
                  setBotRuntime(v);
                  setDirty(true);
                }}
              >
                <SelectTrigger size="sm" className="w-[180px]">
                  <SelectValue>{renderRuntimeLabel(botRuntime)}</SelectValue>
                </SelectTrigger>
                <SelectContent className="flat-overlay">
                  {standaloneTargets.length > 0 && (
                    <SelectGroup>
                      <SelectLabel>Local &amp; SSH</SelectLabel>
                      {standaloneTargets.map((t) => (
                        <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`}>
                          <span className="flex min-w-0 items-center gap-1.5">
                            <TargetGlyph kind={t.kind} />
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
                              <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
                              <span className="truncate">{m.name}</span>
                            </span>
                          </SelectItem>
                        );
                      })}
                    </SelectGroup>
                  )}
                </SelectContent>
              </Select>
            </SetupFieldRow>

            <SetupFieldRow label="Crew placement">
              <Select
                value={crewRuntime}
                onValueChange={(v) => {
                  if (!v) return;
                  setCrewRuntime(v);
                  setDirty(true);
                }}
              >
                <SelectTrigger size="sm" className="w-[180px]">
                  <SelectValue>
                    {renderRuntimeLabel(crewRuntime, "Same as bot")}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent className="flat-overlay">
                  <SelectItem value={SAME_AS_BOT}>Same as bot</SelectItem>
                  {standaloneTargets.length > 0 && (
                    <SelectGroup>
                      <SelectLabel>Local &amp; SSH</SelectLabel>
                      {standaloneTargets.map((t) => (
                        <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`}>
                          <span className="flex min-w-0 items-center gap-1.5">
                            <TargetGlyph kind={t.kind} />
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
                              <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
                              <span className="truncate">{m.name}</span>
                            </span>
                          </SelectItem>
                        );
                      })}
                    </SelectGroup>
                  )}
                </SelectContent>
              </Select>
            </SetupFieldRow>

            <SetupFieldRow label="Crew harness">
              <Select
                value={crewHarness}
                onValueChange={(v) => {
                  if (!v) return;
                  setCrewHarness(v as HarnessId);
                  setCrewHarnessPinned(true);
                  setDirty(true);
                }}
              >
                <SelectTrigger size="sm" className="w-[180px]">
                  <SelectValue>
                    <span className="flex items-center gap-1.5">
                      <HarnessLogo harness={crewHarness} size={13} />
                      <span>{HARNESS_META[crewHarness]?.label ?? crewHarness}</span>
                    </span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent className="flat-overlay">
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
            </SetupFieldRow>

            <SetupFieldRow label="Crew model">
              <ModelPicker
                harness={crewHarness}
                targetId={crewPickerTargetId}
                modelKey={crewModelKey}
                routeId={crewRouteId}
                effort={crewEffort}
                fastMode={false}
                onSelectModel={(entry) => {
                  setCrewModelKey(entry.key);
                  setCrewRouteId(entry.routeId);
                  setCrewModelPinned(true);
                  setDirty(true);
                }}
                onEffortChange={(next) => {
                  setCrewEffort(next);
                  setCrewEffortPinned(true);
                  setDirty(true);
                }}
                onFastModeChange={() => {}}
              />
            </SetupFieldRow>

            <SetupFieldRow label="Max concurrent crew">
              <Input
                type="number"
                min={1}
                max={MAX_CONCURRENT_CREW}
                value={maxConcurrentCrew}
                onChange={(e) => {
                  const val = Number.parseInt(e.target.value, 10);
                  setMaxConcurrentCrew(Number.isFinite(val) ? val : 1);
                  setDirty(true);
                }}
                className="h-7 w-20 text-right font-mono text-caption tabular-nums"
              />
            </SetupFieldRow>

            <SetupFieldRow label="Branch prefix">
              <Input
                value={branchPrefix}
                onChange={(e) => {
                  setBranchPrefix(e.target.value);
                  setDirty(true);
                }}
                placeholder="ton618"
                className="h-7 w-[150px] font-mono text-micro"
              />
            </SetupFieldRow>

            <SetupFieldRow label="Open PRs as draft">
              <Switch
                size="sm"
                checked={prDefaultDraft}
                onCheckedChange={(checked) => {
                  setPrDefaultDraft(checked);
                  setDirty(true);
                }}
              />
            </SetupFieldRow>

            <SetupFieldRow label="Auto-wake on crew finish">
              <Switch
                size="sm"
                checked={autoWakeOnCrewDone}
                onCheckedChange={(checked) => {
                  setAutoWakeOnCrewDone(checked);
                  setDirty(true);
                }}
              />
            </SetupFieldRow>

            {/* Non-secret Environment Variables */}
            <div className="flex flex-col gap-1.5 pt-2">
              <div className="flex items-center justify-between gap-2">
                <div className="flex flex-col">
                  <span className="text-caption font-medium text-foreground">
                    Environment variables
                  </span>
                  <span className="text-[10.5px] text-muted-foreground-3">
                    Non-secret defaults passed to crew runs
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => {
                    setEnvEntries((prev) => [
                      ...prev,
                      { id: `env-${Date.now()}-${prev.length}`, key: "", value: "" },
                    ]);
                    setDirty(true);
                  }}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
                >
                  <Plus className="size-3" />
                  <span>Add</span>
                </button>
              </div>

              {envEntries.length > 0 && (
                <div className="flex flex-col gap-1">
                  {envEntries.map((row) => (
                    <div key={row.id} className="flex items-center gap-1">
                      <Input
                        value={row.key}
                        onChange={(e) => {
                          const v = e.target.value;
                          setEnvEntries((prev) =>
                            prev.map((item) =>
                              item.id === row.id ? { ...item, key: v } : item,
                            ),
                          );
                          setDirty(true);
                        }}
                        placeholder="KEY"
                        aria-label="Variable name"
                        className="h-7 w-[42%] font-mono text-[11px]"
                      />
                      <Input
                        value={row.value}
                        onChange={(e) => {
                          const v = e.target.value;
                          setEnvEntries((prev) =>
                            prev.map((item) =>
                              item.id === row.id ? { ...item, value: v } : item,
                            ),
                          );
                          setDirty(true);
                        }}
                        placeholder="value"
                        aria-label="Variable value"
                        className="h-7 min-w-0 flex-1 font-mono text-[11px]"
                      />
                      <button
                        type="button"
                        aria-label="Remove variable"
                        onClick={() => {
                          setEnvEntries((prev) =>
                            prev.filter((item) => item.id !== row.id),
                          );
                          setDirty(true);
                        }}
                        className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
                      >
                        <Trash2 className="size-3" />
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        {dirty && (
          <div className="mt-2 flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 pt-2.5">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => {
                hydratedBotRef.current = null;
                setDirty(false);
              }}
            >
              Reset
            </Button>
            <Button variant="plate"
              type="button"
              size="xs"
              disabled={updateCaptain.isPending}
              onClick={handleSaveRuntimeConfig}
            >
              <Check className="size-3" />
              <span>{updateCaptain.isPending ? "Saving…" : "Save defaults"}</span>
            </Button>
          </div>
        )}
      </section>

      {/* 3. Messaging (Feishu / Lark): lives in Captain settings › Lark; this is a shortcut. */}
      {!only && messagingState === "show" ? (
        <BotMessagingSummary botId={botId} />
      ) : !only && messagingState === "loading" ? (
        <BotMessagingCardSkeleton />
      ) : null}

      {/* 4. Instructions & Memory */}
      {!only && <InstructionsMemoryCard botId={botId} />}

      {/* 5. Lifecycle Footer Card */}
      {!only && (
      <section
        data-slot="setup-lifecycle-card"
        className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 p-3"
      >
        <span className="text-micro font-medium text-muted-foreground-2">
          Lifecycle
        </span>
        <div className="flex flex-wrap items-center gap-1.5">
          {confirmDemote ? (
            <div className="flex items-center gap-1">
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={updateCaptain.isPending}
                onClick={() =>
                  updateCaptain.mutate(
                    { id: botId, patch: { isCaptain: false } },
                    {
                      onSuccess: () => {
                        toast.success("Demoted to thread");
                        setConfirmDemote(false);
                        if (onDemoted) onDemoted();
                        else nav.push(`/threads/${botId}`);
                      },
                      onError: (err) =>
                        toast.error(err.message || "Couldn't demote bot"),
                    },
                  )
                }
              >
                Confirm demote
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setConfirmDemote(false)}
              >
                Cancel
              </Button>
            </div>
          ) : (
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() => {
                setConfirmDelete(false);
                setConfirmDemote(true);
              }}
            >
              <ArrowDownLeft className="size-3" />
              <span>Demote to thread</span>
            </Button>
          )}

          <Button
            type="button"
            variant="outline"
            size="xs"
            disabled={updateCaptain.isPending}
            onClick={() =>
              updateCaptain.mutate(
                { id: botId, patch: { archived: true } },
                {
                  onSuccess: () => {
                    toast.success("Captain archived");
                    if (onDeleted) onDeleted();
                    else nav.push("/fleet");
                  },
                  onError: (err) => toast.error(err.message || "Couldn't archive captain"),
                },
              )
            }
          >
            <Archive className="size-3" />
            <span>Archive</span>
          </Button>

          {confirmDelete ? (
            <div className="ml-auto flex items-center gap-1">
              <Button
                type="button"
                variant="destructive"
                size="xs"
                disabled={deleteBot.isPending}
                onClick={() =>
                  deleteBot.mutate(botId, {
                    onSuccess: () => {
                      toast.success("Captain deleted");
                      if (onDeleted) onDeleted();
                      else nav.push("/fleet");
                    },
                    onError: (err) =>
                      toast.error(err.message || "Couldn't delete bot"),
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
            <Button
              type="button"
              variant="destructiveGhost"
              size="xs"
              className="ml-auto"
              onClick={() => {
                setConfirmDemote(false);
                setConfirmDelete(true);
              }}
            >
              <Trash2 className="size-3" />
              <span>Delete bot</span>
            </Button>
          )}
        </div>
      </section>
      )}
    </div>
  );
}
