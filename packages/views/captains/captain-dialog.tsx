import * as React from "react";
import { Check, ImagePlus, Laptop, Server, X } from "lucide-react";
import {
  useCaptains,
  useComposerStore,
  useCreateCaptain,
  useModels,
  useProjects,
  useTargets,
  useUpdateCaptain,
  type CaptainAvatar as CaptainAvatarValue,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  HarnessLogo,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { ModelPicker } from "../model-picker/model-picker";
import { useNavigation } from "../navigation";
import { PHONE_SHEET } from "../settings/responsive";
import {
  CAPTAIN_BACKGROUNDS,
  CAPTAIN_EMOJIS,
  CAPTAIN_PRESET_GLYPHS,
  CaptainAvatar,
  defaultCaptainAvatar,
} from "./captain-avatar";
import {
  closeCaptainDialog,
  useCaptainDialogState,
} from "./captain-dialog-store";

const NO_PROJECT = "__none__";
const DESCRIPTION_MAX = 280;

/** A new bot's SOUL.md, the way the server seeds it: its name, then its description. */
function starterSoulText(name: string, description: string): string {
  const n = name.trim() || "Bot";
  const body =
    description.trim() ||
    `Describe ${n} here: what it is for, how it talks, and what it must never do.`;
  return `# ${n}\n\n${body}\n`;
}

/* -------------------------------------------------------------------------- */
/* Avatar editor popover (Presets | Emojis + background swatches)             */
/* -------------------------------------------------------------------------- */

function AvatarEditor({
  avatar,
  name,
  onChange,
}: {
  avatar: CaptainAvatarValue;
  name: string;
  onChange: (next: CaptainAvatarValue) => void;
}): React.JSX.Element {
  const [tab, setTab] = React.useState<"preset" | "emoji">(
    avatar.kind === "emoji" ? "emoji" : "preset",
  );

  return (
    <Popover>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label="Change avatar"
            className="group/avatar relative cursor-pointer rounded-[18px] outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        }
      >
        <CaptainAvatar avatar={avatar} name={name || "Bot"} size={72} />
        <span className="absolute -right-1 -bottom-1 grid size-6 place-items-center rounded-full border border-border-2 bg-popover text-muted-foreground-1 shadow-plate transition-colors group-hover/avatar:text-foreground">
          <ImagePlus className="size-3" aria-hidden="true" />
        </span>
      </PopoverTrigger>
      <PopoverContent align="center" className="w-80 gap-2 p-2">
        <div className="flex items-center gap-1 rounded-md bg-secondary p-0.5">
          {(
            [
              { id: "preset", label: "Presets" },
              { id: "emoji", label: "Emojis" },
            ] as const
          ).map((t) => (
            <button
              key={t.id}
              type="button"
              onClick={() => setTab(t.id)}
              className={cn(
                "h-6 flex-1 cursor-pointer rounded-[5px] text-caption font-medium transition-colors",
                tab === t.id
                  ? "bg-popover text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              {t.label}
            </button>
          ))}
        </div>

        {tab === "preset" ? (
          <div className="grid grid-cols-8 gap-1">
            {CAPTAIN_PRESET_GLYPHS.map((g) => {
              const Icon = g.icon;
              const selected = avatar.kind !== "emoji" && avatar.value === g.id;
              return (
                <button
                  key={g.id}
                  type="button"
                  title={g.label}
                  onClick={() =>
                    onChange({ ...avatar, kind: "preset", value: g.id })
                  }
                  className={cn(
                    "grid aspect-square cursor-pointer place-items-center rounded-md text-foreground/80 transition-colors hover:bg-secondary",
                    selected && "bg-secondary-hover text-foreground ring-1 ring-border-3",
                  )}
                >
                  <Icon className="size-4" aria-hidden="true" />
                </button>
              );
            })}
          </div>
        ) : (
          <div className="grid max-h-44 grid-cols-8 gap-1 overflow-y-auto">
            {CAPTAIN_EMOJIS.map((e) => {
              const selected = avatar.kind === "emoji" && avatar.value === e;
              return (
                <button
                  key={e}
                  type="button"
                  onClick={() => onChange({ ...avatar, kind: "emoji", value: e })}
                  className={cn(
                    "grid aspect-square cursor-pointer place-items-center rounded-md text-[17px] transition-colors hover:bg-secondary",
                    selected && "bg-secondary-hover ring-1 ring-border-3",
                  )}
                >
                  {e}
                </button>
              );
            })}
          </div>
        )}

        <div className="flex items-center justify-between gap-2 border-t border-border-1 pt-2">
          <span className="text-micro text-muted-foreground-2">Background</span>
          <div className="flex items-center gap-1">
            {CAPTAIN_BACKGROUNDS.map((bg) => {
              const selected = avatar.background === bg.value;
              return (
                <button
                  key={bg.id}
                  type="button"
                  title={bg.label}
                  aria-label={bg.label}
                  onClick={() => onChange({ ...avatar, background: bg.value })}
                  className={cn(
                    "grid size-4 cursor-pointer place-items-center rounded-[4px] border border-border-2 transition-transform hover:scale-110",
                    selected && "ring-2 ring-foreground/60 ring-offset-1 ring-offset-popover",
                  )}
                  style={{ background: bg.value }}
                />
              );
            })}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* Row primitive (divided min-h-11 rows, label left, control right)           */
/* -------------------------------------------------------------------------- */

function DialogRow({
  label,
  hint,
  children,
  align = "center",
}: {
  label: string;
  hint?: string;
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
        {hint && <span className="text-micro text-muted-foreground-2">{hint}</span>}
      </div>
      <div className="flex min-w-0 flex-1 justify-end">{children}</div>
    </div>
  );
}

function TargetIcon({ kind }: { kind: ExecutionTarget["kind"] }) {
  return kind === "local" ? (
    <Laptop className="size-3.5 text-muted-foreground-1" aria-hidden="true" />
  ) : (
    <Server className="size-3.5 text-muted-foreground-1" aria-hidden="true" />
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
  return (
    models.find((m) => m.harnesses.includes(harness) && m.featured) ??
    models.find((m) => m.harnesses.includes(harness))
  );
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
        className={cn(PHONE_SHEET, "gap-0 p-0 sm:max-w-[440px]")}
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

function CaptainForm({
  captainId,
}: {
  captainId: string | null;
}): React.JSX.Element {
  const nav = useNavigation();
  const isEdit = captainId !== null;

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
  const modelsQuery = useModels();
  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);
  const targets = targetsQuery.data ?? [];
  const models = modelsQuery.data ?? [];

  const composer = useComposerStore();

  const createCaptain = useCreateCaptain();
  const updateCaptain = useUpdateCaptain();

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
  const [targetId, setTargetId] = React.useState<string>(
    existing?.targetId ||
      composer.selectedTargetId ||
      targets.find((t) => t.isDefault)?.id ||
      targets[0]?.id ||
      "",
  );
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
  const [initialMessage, setInitialMessage] = React.useState("");
  // SOUL.md for a new bot: follows the name and description until the user edits it.
  const [soulDraft, setSoulDraft] = React.useState<string | null>(null);
  const soul = soulDraft ?? starterSoulText(name, description);

  // Hydrate once the edited bot loads (dialog may open before the query resolves).
  const hydratedRef = React.useRef(Boolean(existing));
  React.useEffect(() => {
    if (!existing || hydratedRef.current) return;
    hydratedRef.current = true;
    setName(existing.title ?? "");
    setDescription(existing.captainDescription ?? "");
    setAvatar(existing.captainAvatar ?? null);
    setHarness(existing.harness);
    setModelKey(existing.modelKey);
    setRouteId(existing.routeId);
    if (existing.effort) setEffort(existing.effort as EffortLevel);
    setFastMode(Boolean(existing.fastMode));
  }, [existing]);

  // Default target once targets load.
  React.useEffect(() => {
    if (targetId || targets.length === 0) return;
    setTargetId(targets.find((t) => t.isDefault)?.id ?? targets[0]!.id);
  }, [targets, targetId]);

  const selectedProject = projects.find((p) => p.id === projectId);
  const effectiveTargetId = selectedProject?.targetId ?? targetId;
  const selectedTarget = targets.find((t) => t.id === effectiveTargetId);

  // Keep the model compatible with the harness (strict; never fall back to all models).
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

  const previewAvatar = avatar ?? defaultCaptainAvatar(name || "captain");
  const trimmedName = name.trim();
  const pending = createCaptain.isPending || updateCaptain.isPending;
  const harnessBlocked = !isHarnessInstalled(selectedTarget, harness);
  const canSubmit = trimmedName.length > 0 && !pending && !harnessBlocked;

  const submit = (event?: React.FormEvent) => {
    event?.preventDefault();
    if (!canSubmit) return;

    if (isEdit && captainId) {
      updateCaptain.mutate(
        {
          id: captainId,
          patch: {
            name: trimmedName,
            description: description.trim(),
            avatar: previewAvatar,
            harness,
            modelKey,
            routeId,
            effort,
          },
        },
        {
          onSuccess: () => {
            toast.success("Bot updated");
            closeCaptainDialog();
          },
          onError: (err) => toast.error(err.message || "Could not update Bot"),
        },
      );
      return;
    }

    createCaptain.mutate(
      {
        name: trimmedName,
        description: description.trim() || undefined,
        avatar: previewAvatar,
        projectId: selectedProject?.id,
        targetId: effectiveTargetId || undefined,
        cwd: selectedProject ? undefined : selectedTarget?.defaultCwd,
        harness,
        modelKey: modelKey || undefined,
        routeId: routeId || undefined,
        effort,
        fastMode,
        permissionMode: composer.permissionMode,
        initialMessage: initialMessage.trim() || undefined,
        soul: soul.trim() ? soul : undefined,
      },
      {
        onSuccess: (card) => {
          toast.success("Bot created", { description: card.title });
          closeCaptainDialog();
          nav.push(`/bots/${card.id}`);
        },
        onError: (err) => toast.error(err.message || "Could not create Bot"),
      },
    );
  };

  return (
    <form
      onSubmit={submit}
      className="flex max-h-[calc(100dvh-4rem)] flex-col max-sm:h-full max-sm:max-h-none"
    >
      {/* Phones: full-screen sheet with its own title bar + close */}
      <div className="box-content flex h-12 shrink-0 items-center gap-1 border-b border-border-1 px-2 pt-[env(safe-area-inset-top)] sm:hidden">
        <DialogClose
          render={
            <Button type="button" variant="ghost" size="icon-sm" aria-label="Close" />
          }
        >
          <X className="size-4" />
        </DialogClose>
        <span aria-hidden="true" className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
          {isEdit ? "Edit Bot" : "New Bot"}
        </span>
      </div>

      <div className="flex min-h-0 flex-col max-sm:flex-1 max-sm:overflow-y-auto max-sm:overscroll-contain">
      <div className="flex flex-col items-center gap-3 px-6 pt-6 pb-3 max-sm:px-4">
        <AvatarEditor
          avatar={previewAvatar}
          name={trimmedName}
          onChange={setAvatar}
        />
        <DialogTitle className="sr-only">
          {isEdit ? "Edit Bot" : "New Bot"}
        </DialogTitle>
        <input
          autoFocus={!isEdit}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Name your Bot"
          aria-label="Name"
          maxLength={60}
          className="h-9 w-full bg-transparent text-center text-[20px] font-medium tracking-[-0.01em] text-foreground outline-none placeholder:text-muted-foreground-3"
        />
        <DialogDescription className="-mt-1 text-center text-caption text-muted-foreground-2">
          A bot is a persistent coordinator with its own soul and memory. It
          hands code to crew threads and tells you what needs you.
        </DialogDescription>
      </div>

      <div className="flex min-h-0 flex-col divide-y divide-border-1 overflow-y-auto border-t border-border-1 px-6 max-sm:overflow-visible max-sm:px-4">
        <DialogRow label="Description" hint="What it's for" align="start">
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxLength={DESCRIPTION_MAX}
            rows={2}
            placeholder="e.g. Keep CI green and triage flaky tests"
            className="min-h-[52px] w-full resize-none rounded-md bg-transparent px-0 py-1.5 text-right text-caption leading-[18px] text-foreground outline-none placeholder:text-muted-foreground-3"
          />
        </DialogRow>

        {!isEdit && (
          <DialogRow label="Project">
            <Select
              value={projectId}
              onValueChange={(v) => {
                if (!v) return;
                setProjectId(v);
                const proj = projects.find((p) => p.id === v);
                if (proj?.defaultHarness) setHarness(proj.defaultHarness);
              }}
            >
              <SelectTrigger size="sm" className="max-w-[220px] min-w-[160px]">
                <SelectValue>
                  {selectedProject ? selectedProject.name : "No project"}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_PROJECT}>No project</SelectItem>
                {projects.map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </DialogRow>
        )}

        {!isEdit && (
          <DialogRow label="Runtime" hint={selectedProject ? "From project" : "Where it runs"}>
            <Select
              value={effectiveTargetId}
              disabled={Boolean(selectedProject)}
              onValueChange={(v) => {
                if (v) setTargetId(v);
              }}
            >
              <SelectTrigger size="sm" className="max-w-[220px] min-w-[160px]">
                <SelectValue>
                  <span className="flex min-w-0 items-center gap-1.5">
                    {selectedTarget && <TargetIcon kind={selectedTarget.kind} />}
                    <span className="truncate">
                      {selectedTarget?.name ?? "Select runtime"}
                    </span>
                  </span>
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {targets.map((t) => (
                  <SelectItem key={t.id} value={t.id}>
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
                      <span className="truncate">{t.name}</span>
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </DialogRow>
        )}

        <DialogRow label="Harness">
          <Select
            value={harness}
            onValueChange={(v) => {
              if (v) setHarness(v as HarnessId);
            }}
          >
            <SelectTrigger size="sm" className="max-w-[220px] min-w-[160px]">
              <SelectValue>
                <span className="flex items-center gap-1.5">
                  <HarnessLogo harness={harness} size={13} />
                  {HARNESS_META[harness]?.label ?? harness}
                </span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {HARNESS_ORDER.map((h) => {
                const installed = isHarnessInstalled(selectedTarget, h);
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
            targetId={effectiveTargetId || null}
            modelKey={modelKey}
            routeId={routeId}
            effort={effort}
            fastMode={fastMode}
            onSelectModel={(entry) => {
              setModelKey(entry.key);
              setRouteId(entry.routeId);
            }}
            onEffortChange={setEffort}
            onFastModeChange={setFastMode}
          />
        </DialogRow>

        {!isEdit && (
          <div className="flex flex-col gap-1.5 py-2.5">
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-label font-medium text-foreground">SOUL.md</span>
              <span className="text-micro text-muted-foreground-2">
                Who it is, how it talks, what it must never do
              </span>
            </div>
            <textarea
              value={soul}
              onChange={(e) => setSoulDraft(e.target.value)}
              rows={5}
              spellCheck={false}
              aria-label="SOUL.md"
              className="min-h-[104px] w-full resize-y rounded-md border border-border-1 bg-card/60 px-2.5 py-2 font-mono text-caption leading-[18px] text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
            />
            <span className="text-micro text-muted-foreground-3">
              The bot rewrites this after your first exchange; edit it any time from its page.
            </span>
          </div>
        )}

        {!isEdit && (
          <DialogRow label="First message" hint="Optional" align="start">
            <textarea
              value={initialMessage}
              onChange={(e) => setInitialMessage(e.target.value)}
              rows={2}
              placeholder="Kick it off, e.g. “Survey open threads and tell me what’s blocked”"
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  submit();
                }
              }}
              className="min-h-[52px] w-full max-sm:min-h-[72px] resize-none rounded-md bg-transparent px-0 py-1.5 text-right text-caption leading-[18px] text-foreground outline-none placeholder:text-muted-foreground-3"
            />
          </DialogRow>
        )}
      </div>
      </div>

      <div className="flex shrink-0 items-center gap-2 border-t border-border-1 px-4 py-3 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
        {harnessBlocked ? (
          <span className="min-w-0 truncate text-micro text-muted-foreground-2">
            {HARNESS_META[harness]?.label ?? harness} isn’t installed on this runtime
          </span>
        ) : isEdit && existing ? (
          <button
            type="button"
            onClick={() =>
              updateCaptain.mutate(
                { id: existing.id, patch: { archived: true } },
                {
                  onSuccess: () => {
                    toast.success("Bot archived");
                    closeCaptainDialog();
                    if (nav.pathname === `/bots/${existing.id}`) nav.push("/fleet");
                  },
                  onError: (err) => toast.error(err.message),
                },
              )
            }
            className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
          >
            Archive
          </button>
        ) : null}
        <div className="ml-auto flex items-center gap-2">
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
                {isEdit ? "Save" : "Create Bot"}
              </>
            )}
          </Button>
        </div>
      </div>
    </form>
  );
}
