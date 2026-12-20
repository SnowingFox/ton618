import * as React from "react";
import { Check, ChevronRight, Cloud, Laptop, UserPlus, X } from "lucide-react";
import {
  useAuthMe,
  useCloudConfig,
  useComposerStore,
  useCreateWorkstream,
  useMachines,
  useProjects,
  useTargets,
  useWorkspaceMembers,
  type CaptainAvatar as CaptainAvatarValue,
  type EffortLevel,
  type HarnessId,
  type WorkspaceMember,
  type ExecutionTarget,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { AvatarEditor } from "../captains/captain-dialog";
import { CaptainAvatar, defaultCaptainAvatar } from "../captains/captain-avatar";
import { ModelPicker } from "../model-picker/model-picker";
import { useNavigation } from "../navigation";
import { decisionPrimary } from "../outcomes/decision-primary";
import { AddProjectDialog, CLOUD_PROJECT_TARGET } from "../projects/add-project-dialog";
import { ProjectPickerFooter, routeProjectPick } from "../projects/project-picker";
import { PHONE_SHEET } from "../settings/responsive";
import { closeNewWorkstreamDialog, useNewWorkstreamDialogOpen } from "./workstream-dialog-store";
import { MemberSearchList } from "./workstream-members";

const NO_PROJECT = "__no_project__";

/** Mounted once in the shell; opened with `openNewWorkstreamDialog()`. */
export function NewWorkstreamDialogHost(): React.JSX.Element {
  const open = useNewWorkstreamDialogOpen();
  return (
    <Dialog open={open} onOpenChange={(next) => !next && closeNewWorkstreamDialog()}>
      <DialogContent
        showCloseButton={false}
        className={cn(PHONE_SHEET, "gap-0 overflow-hidden p-0 flat-overlay sm:max-w-[820px]")}
      >
        {open && <NewWorkstreamForm />}
      </DialogContent>
    </Dialog>
  );
}

/**
 * New Workstream (TON-228): only the Custom template for now. One step: name + icon, runtime,
 * who's in it, and the models under Advanced.
 */
export function NewWorkstreamForm(): React.JSX.Element {
  const nav = useNavigation();
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const workspaceId = me.data?.activeWorkspaceId || me.data?.workspaceId;
  const membersQuery = useWorkspaceMembers(workspaceId, { staleTime: 60_000 });
  const cloud = useCloudConfig();
  const projects = (useProjects().data ?? []).filter((p) => !p.archived);
  const targets = useTargets().data ?? [];
  const machines = useMachines().data ?? [];
  const composer = useComposerStore();
  const create = useCreateWorkstream();

  const [name, setName] = React.useState("");
  const [runtime, setRuntime] = React.useState<"cloud" | string>("cloud");
  const [avatar, setAvatar] = React.useState<CaptainAvatarValue | null>(null);
  const [memberIds, setMemberIds] = React.useState<string[]>([]);
  const [projectId, setProjectId] = React.useState<string>(NO_PROJECT);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const [createdProject, setCreatedProject] = React.useState<{ id: string; name: string } | null>(null);
  const projectTriggerRef = React.useRef<HTMLButtonElement>(null);
  const [advancedOpen, setAdvancedOpen] = React.useState(false);
  const [harness, setHarness] = React.useState<HarnessId>(composer.harness);
  const [modelKey, setModelKey] = React.useState(composer.modelKey);
  const [routeId, setRouteId] = React.useState(composer.routeId);
  const [effort, setEffort] = React.useState<EffortLevel>(composer.effort);
  const [sameForAgents, setSameForAgents] = React.useState(true);
  const [agentModelKey, setAgentModelKey] = React.useState(composer.modelKey);
  const [agentRouteId, setAgentRouteId] = React.useState(composer.routeId);
  const [agentEffort, setAgentEffort] = React.useState<EffortLevel>(composer.effort);
  const advancedId = React.useId();

  const trimmedName = name.trim();
  const previewAvatar = avatar ?? defaultCaptainAvatar(trimmedName || "workstream");
  const cloudOn = cloud.data?.enabled ?? false;
  const cloudLoading = cloud.isLoading;
  const selectedProject =
    projectId === NO_PROJECT
      ? undefined
      : (projects.find((p) => p.id === projectId) ??
        (createdProject && createdProject.id === projectId ? createdProject : undefined));
  const selectedMachine = runtime.startsWith("machine:") ? machines.find((machine) => machine.id === runtime.slice("machine:".length)) : undefined;
  const selectedTarget = runtime.startsWith("target:") ? targets.find((target) => target.id === runtime.slice("target:".length)) : selectedMachine?.targetId ? targets.find((target) => target.id === selectedMachine.targetId) : undefined;
  const canCreate = Boolean(trimmedName && (runtime === "cloud" ? cloudOn : selectedTarget) && !create.isPending);

  const others = React.useMemo(
    () => (membersQuery.data ?? []).filter((m) => m.userId !== viewerId),
    [membersQuery.data, viewerId],
  );
  const chosen = React.useMemo(
    () => memberIds.map((id) => others.find((m) => m.userId === id)).filter((m): m is WorkspaceMember => Boolean(m)),
    [memberIds, others],
  );
  const you: WorkspaceMember | undefined = membersQuery.data?.find((m) => m.userId === viewerId);

  const submit = (event?: React.FormEvent) => {
    event?.preventDefault();
    if (!canCreate) return;
    create.mutate(
      {
        name: trimmedName,
        avatar: previewAvatar,
        // The server still needs an initial message. Seed it from the name while setup stays focused.
        goal: trimmedName,
        template: "custom",
        memberUserIds: memberIds,
        projectId: projectId === NO_PROJECT ? undefined : projectId,
        harness,
        modelKey,
        routeId,
        effort,
        agentModel: sameForAgents ? undefined : { harness, modelKey: agentModelKey, routeId: agentRouteId, effort: agentEffort },
        runOn: runtime === "cloud" ? "cloud" : "target",
        targetId: runtime === "cloud" ? undefined : selectedTarget?.id,
        machineId: selectedMachine?.id,
      },
      {
        onSuccess: (detail) => {
          closeNewWorkstreamDialog();
          nav.push(`/bots/${detail.id}`);
          // Created, but the first turn couldn't start (for example, an unavailable model).
          if (detail.startError) toast.error(`Created, but it couldn't start: ${detail.startError}`);
        },
        onError: (err) => toast.error(err.message || "Could not create the workstream"),
      },
    );
  };

  return (
    <>
    <form onSubmit={submit} className="flex max-h-[calc(100dvh-2rem)] min-h-0 flex-col max-sm:h-full max-sm:max-h-none">
      <DialogDescription className="sr-only">
        Create a workstream: a shared captain that the people you invite chat with, running on your selected runtime.
      </DialogDescription>
      <div className="flex min-h-0 flex-1">
        {/* Left: a quiet dotted canvas with a live preview of the room */}
        <WorkstreamPreview
          name={trimmedName || "Untitled workstream"}
          avatar={previewAvatar}
          seed={trimmedName || "workstream"}
          you={you}
          youFallbackName={me.data?.name}
          youFallbackAvatar={me.data?.avatarUrl}
          members={chosen}
          runtimeLabel={runtime === "cloud" ? "Cloud" : selectedMachine?.name ?? selectedTarget?.name ?? "Device"}
        />

        {/* Right: the form */}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          <div className="flex h-11 shrink-0 items-center justify-between gap-2 px-5 pt-2 max-sm:box-content max-sm:h-12 max-sm:border-b-[0.5px] max-sm:border-border-1 max-sm:px-4 max-sm:pt-[env(safe-area-inset-top)]">
            <DialogTitle className="min-w-0 truncate font-mono text-[12px] tracking-[0.02em] text-muted-foreground-2">
              New Workstream
            </DialogTitle>
            <DialogClose
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label="Close"
                  className="-mr-1.5 text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground"
                />
              }
            >
              <X className="size-4" aria-hidden="true" />
            </DialogClose>
          </div>

          <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto overscroll-contain px-5 pt-2 pb-5 max-sm:px-4">
            {/* Template: only Custom for now */}
            <div className="flex items-center gap-3">
              <AvatarEditor avatar={previewAvatar} name={trimmedName} onChange={setAvatar} size={44} />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Input
                  autoFocus
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="Name this workstream"
                  aria-label="Workstream name"
                  maxLength={80}
                  className="h-8 w-full border-0 bg-transparent px-0 text-[20px] font-medium tracking-[-0.015em] text-foreground shadow-none outline-none placeholder:text-muted-foreground-3 focus-visible:ring-0"
                />
                <span className="text-micro text-muted-foreground-3">Custom · set it up from scratch</span>
              </div>
            </div>

            <Field label="Where it runs">
              <Select value={runtime} onValueChange={(value) => value && setRuntime(value)}>
                <SelectTrigger aria-label="Where it runs" className="w-full justify-start border-border-2 bg-section/60 px-3">
                  <SelectValue>
                    {runtime === "cloud" ? <span className="flex items-center gap-2"><Cloud className="size-3.5" />Cloud</span> : <span className="flex items-center gap-2"><Laptop className="size-3.5" />{selectedMachine?.name ?? selectedTarget?.name ?? "Device"}</span>}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="cloud" disabled={!cloudOn}><span className="flex items-center gap-2"><Cloud className="size-3.5" />Cloud{!cloudOn ? " · unavailable" : ""}</span></SelectItem>
                  {machines.filter((machine) => machine.state !== "deleted" && machine.state !== "deleting").map((machine) => <SelectItem key={machine.id} value={`machine:${machine.id}`}><span className="flex items-center gap-2"><Laptop className="size-3.5" />{machine.name}</span></SelectItem>)}
                  {targets.filter((target) => !target.machineId && target.kind !== "cloud").map((target: ExecutionTarget) => <SelectItem key={target.id} value={`target:${target.id}`}><span className="flex items-center gap-2"><Laptop className="size-3.5" />{target.name}</span></SelectItem>)}
                </SelectContent>
              </Select>
              <div className="mt-2 flex items-center gap-2 text-micro text-muted-foreground-2">
                <span className="shrink-0">Project</span>
                <Select
                  value={projectId}
                  onValueChange={(value) =>
                    routeProjectPick(value, {
                      onPick: setProjectId,
                      onAdd: () => setAddProjectOpen(true),
                    })
                  }
                >
                  <SelectTrigger
                    ref={projectTriggerRef}
                    size="sm"
                    aria-label="Project"
                    className="h-7 min-w-0 flex-1 border-border-2 bg-transparent text-caption"
                  >
                    <SelectValue>
                      <span className={cn("truncate", !selectedProject && "text-muted-foreground-2")}>
                        {selectedProject ? selectedProject.name : "No project"}
                      </span>
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent align="start">
                    <SelectItem value={NO_PROJECT}>No project</SelectItem>
                    {projects.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name}
                      </SelectItem>
                    ))}
                    <ProjectPickerFooter />
                  </SelectContent>
                </Select>
              </div>
            </Field>

            <Field label="People" hint={chosen.length === 0 ? "Only you, until you invite someone" : undefined}>
              <PeoplePicker
                others={others}
                chosen={memberIds}
                onChange={setMemberIds}
                loading={membersQuery.isLoading}
                you={you}
                youFallbackName={me.data?.name}
              />
            </Field>

            {/* Advanced: models */}
            <div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-expanded={advancedOpen}
                aria-controls={advancedId}
                onClick={() => setAdvancedOpen((v) => !v)}
                className="-mx-1 inline-flex h-7 cursor-pointer items-center gap-1 rounded-md px-1 text-caption font-medium text-foreground/85 outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                Advanced
                <ChevronRight
                  aria-hidden="true"
                  className={cn("size-3.5 text-muted-foreground-2 transition-transform duration-150 motion-reduce:transition-none", advancedOpen && "rotate-90")}
                />
              </Button>
              <div
                id={advancedId}
                className="ton-collapse-grid"
                data-open={advancedOpen ? "true" : "false"}
                aria-hidden={!advancedOpen || undefined}
                inert={!advancedOpen || undefined}
              >
                <div>
                  <div className="mt-2 flex flex-col gap-3 rounded-lg border-[0.5px] border-border-1 bg-section/50 p-3">
                    <ModelRow label="Captain model">
                      <ModelPicker
                        harness={harness}
                        targetId={null}
                        modelKey={modelKey}
                        routeId={routeId}
                        effort={effort}
                        fastMode={false}
                        className="-mr-2 max-w-[240px] hover:bg-secondary/65"
                        onSelectModel={(entry) => {
                          setModelKey(entry.key);
                          setRouteId(entry.routeId);
                          if (entry.harnesses.length > 0 && !entry.harnesses.includes(harness)) setHarness(entry.harnesses[0]!);
                        }}
                        onEffortChange={setEffort}
                        onFastModeChange={() => {}}
                      />
                    </ModelRow>
                    <label className="flex cursor-pointer items-center justify-between gap-3">
                      <span className="text-caption text-foreground/90">Use the same model for crew</span>
                      <Switch checked={sameForAgents} onCheckedChange={setSameForAgents} aria-label="Use the same model for crew" />
                    </label>
                    <ModelRow label="Crew model" muted={sameForAgents}>
                      <ModelPicker
                        harness={harness}
                        targetId={null}
                        modelKey={sameForAgents ? modelKey : agentModelKey}
                        routeId={sameForAgents ? routeId : agentRouteId}
                        effort={sameForAgents ? effort : agentEffort}
                        fastMode={false}
                        disabled={sameForAgents}
                        className="-mr-2 max-w-[240px] hover:bg-secondary/65"
                        onSelectModel={(entry) => {
                          setAgentModelKey(entry.key);
                          setAgentRouteId(entry.routeId);
                        }}
                        onEffortChange={setAgentEffort}
                        onFastModeChange={() => {}}
                      />
                    </ModelRow>
                    <p className="text-micro text-muted-foreground-3">
                      Cloud machines use your configured routes or API keys, never a subscription sign-in.
                    </p>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-3 border-t-[0.5px] border-border-1 px-5 py-3 max-sm:px-4 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
            <span
              data-slot="workstream-create-note"
              className={cn(
                "min-w-0 flex-1 text-micro text-muted-foreground-3",
                // The Cloud-off reason always shows (it explains the disabled button); the
                // plain hint gives way to the buttons on phones.
                !cloudLoading && !cloudOn && runtime === "cloud" ? "line-clamp-2" : "truncate max-sm:hidden",
              )}
            >
              {!cloudLoading && !cloudOn && runtime === "cloud"
                ? "Cloud is off. Choose a device or ask an admin to turn Cloud on."
                : "Your workstream is ready for its first message."}
            </span>
            <Button type="button" variant="ghost" size="sm" className="max-sm:ml-auto" onClick={closeNewWorkstreamDialog}>
              Cancel
            </Button>
            <Button type="submit" {...decisionPrimary} size="sm" disabled={!canCreate}>
              {create.isPending ? (
                "Starting…"
              ) : (
                <>
                  <Check className="size-3.5" aria-hidden="true" />
                  Start workstream
                </>
              )}
            </Button>
          </div>
        </div>
      </div>
    </form>
    <AddProjectDialog
      open={addProjectOpen}
      onOpenChange={setAddProjectOpen}
      defaultTargetId={runtime === "cloud" ? CLOUD_PROJECT_TARGET : selectedTarget?.id}
      finalFocus={projectTriggerRef}
      onCreated={(project) => {
        setCreatedProject({ id: project.id, name: project.name });
        setProjectId(project.id);
      }}
    />
    </>
  );
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-3">
        <span className="text-label font-medium text-foreground">{label}</span>
        {hint && <span className="truncate text-micro text-muted-foreground-3">{hint}</span>}
      </div>
      {children}
    </div>
  );
}

function ModelRow({ label, muted, children }: { label: string; muted?: boolean; children: React.ReactNode }) {
  return (
    <div className={cn("flex min-h-8 items-center justify-between gap-3", muted && "opacity-55")}>
      <span className="font-mono text-[11px] tracking-[0.04em] text-muted-foreground-2 uppercase">{label}</span>
      {children}
    </div>
  );
}

/** Who's in it: you (always), plus the people picked from the workspace. */
function PeoplePicker({
  others,
  chosen,
  onChange,
  loading,
  you,
  youFallbackName,
}: {
  others: readonly WorkspaceMember[];
  chosen: readonly string[];
  onChange: (ids: string[]) => void;
  loading: boolean;
  you?: WorkspaceMember;
  youFallbackName?: string;
}) {
  const [open, setOpen] = React.useState(false);
  const picked = new Set(chosen);
  const toggle = (id: string) => onChange(picked.has(id) ? chosen.filter((x) => x !== id) : [...chosen, id]);

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <PersonChip name={`${you?.name || youFallbackName || "You"} (you)`} avatarUrl={you?.avatarUrl} seed={you?.userId} />
      {chosen.map((id) => {
        const m = others.find((x) => x.userId === id);
        if (!m) return null;
        return <PersonChip key={id} name={m.name || m.email} avatarUrl={m.avatarUrl} seed={m.userId} onRemove={() => toggle(id)} />;
      })}
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          render={
            <Button type="button" variant="ghost" size="xs" disabled={loading && others.length === 0} className="text-muted-foreground-1" />
          }
        >
          <UserPlus aria-hidden="true" />
          Invite
        </PopoverTrigger>
        <PopoverContent align="start" className="w-72 gap-1 p-1.5 flat-overlay">
          <MemberSearchList members={others} picked={picked} onToggle={toggle} />
        </PopoverContent>
      </Popover>
    </div>
  );
}

function PersonChip({ name, avatarUrl, seed, onRemove }: { name: string; avatarUrl?: string; seed?: string; onRemove?: () => void }) {
  return (
    <span className="animate-rise-in inline-flex h-7 max-w-[220px] items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card pr-1 pl-1 text-caption text-foreground">
      <PersonAvatar url={avatarUrl} seed={seed} size={20} />
      <span className={cn("truncate", !onRemove && "pr-1.5")}>{name}</span>
      {onRemove && (
        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          onClick={onRemove}
          aria-label={`Remove ${name}`}
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3" />
        </Button>
      )}
    </span>
  );
}

/**
 * The left canvas: a dotted field with the room taking shape: the captain in the middle, the
 * people above it, and the selected runtime below. Decorative; hidden on phones.
 */
function WorkstreamPreview({
  name,
  avatar,
  seed,
  you,
  youFallbackName,
  youFallbackAvatar,
  members,
  runtimeLabel,
}: {
  name: string;
  avatar: CaptainAvatarValue;
  seed: string;
  you?: WorkspaceMember;
  youFallbackName?: string;
  youFallbackAvatar?: string;
  members: readonly WorkspaceMember[];
  runtimeLabel: string;
}) {
  const people = [
    { id: you?.userId || "you", name: you?.name || youFallbackName || "You", avatarUrl: you?.avatarUrl || youFallbackAvatar },
    ...members.map((m) => ({ id: m.userId, name: m.name || m.email, avatarUrl: m.avatarUrl })),
  ];
  const shown = people.slice(0, 5);
  const extra = people.length - shown.length;
  return (
    <div
      aria-hidden="true"
      data-slot="workstream-preview"
      className="relative hidden w-[300px] shrink-0 border-r-[0.5px] border-border-1 bg-section/60 bg-[radial-gradient(circle,var(--color-border-2)_1px,transparent_1.2px)] bg-[length:14px_14px] sm:block"
    >
      <span className="absolute top-4 left-4 rounded-md border-[0.5px] border-border-2 bg-card px-2 py-0.5 font-mono text-[11px] text-muted-foreground-2">
        {runtimeLabel}
      </span>
      <div className="absolute inset-0 flex flex-col items-center justify-center gap-0">
        {/* People */}
        <div className="flex items-center gap-2">
          {shown.map((p) => (
            <span key={p.id} className="animate-rise-in flex flex-col items-center gap-1">
              <PersonAvatar url={p.avatarUrl} seed={p.id} size={28} className="ring-2 ring-section" />
            </span>
          ))}
          {extra > 0 && (
            <span className="grid size-7 place-items-center rounded-full bg-card text-[11px] text-muted-foreground-2 ring-[0.5px] ring-border-2">+{extra}</span>
          )}
        </div>
        <span className="h-7 border-l border-dashed border-border-3" />
        {/* The captain */}
        <div className="flex max-w-[220px] items-center gap-2 rounded-xl border-[0.5px] border-border-2 bg-card px-2.5 py-2 shadow-plate">
          <CaptainAvatar avatar={avatar} name={name} seed={seed} size={28} />
          <span className="min-w-0 truncate text-caption font-medium text-foreground">{name}</span>
        </div>
        <span className="h-7 border-l border-dashed border-border-3" />
        {/* Crew on the selected runtime */}
        <div className="flex items-center gap-1.5">
          {[0, 1, 2].map((i) => (
            <span key={i} className="h-6 w-10 rounded-md border-[0.5px] border-dashed border-border-3 bg-card/60" />
          ))}
        </div>
        <span className="mt-2 text-[11px] text-muted-foreground-3">crew on {runtimeLabel}</span>
      </div>
      <span className="absolute bottom-4 left-4 inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-dashed border-border-3 bg-card/80 px-2 py-1 text-[11px] text-muted-foreground-2">
        {people.length === 1 ? "Private · only you" : `Shared · ${people.length} people`}
      </span>
    </div>
  );
}
