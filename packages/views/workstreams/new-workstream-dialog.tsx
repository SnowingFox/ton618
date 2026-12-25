import * as React from "react";
import { Check, Cloud, Folder, Laptop, Search, Server, X } from "lucide-react";
import {
  projectPlaceProblem,
  useAuthMe,
  useBootstrap,
  useCloudConfig,
  useComposerStore,
  useCreateWorkstream,
  useMachines,
  useProjects,
  useTargets,
  useWorkspaceMembers,
  useWorkspaceStore,
  type EffortLevel,
  type ExecutionTarget,
  type Project,
  type HarnessId,
  type WorkspaceMember,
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
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { AvatarEditor } from "../captains/avatar-editor";
import { runtimePlace } from "../captains/captain-runtime-model";
import { useAvatarDraft } from "../captains/use-avatar-draft";
import { LocalWorkRow, useLocalWorkOffer } from "../cloud/local-work-offer";
import { ModelPicker } from "../model-picker/model-picker";
import { useNavigation, workstreamRoutePath } from "../navigation";
import { decisionPrimary } from "../outcomes/decision-primary";
import { AddProjectDialog, CLOUD_PROJECT_TARGET } from "../projects/add-project-dialog";
import { DEVICES_UNKNOWN, DEVICE_ONLY_HINT, startPlace } from "../projects/project-access-model";
import { ProjectPickerFooter, routeProjectPick } from "../projects/project-picker";
import { PHONE_SHEET } from "../settings/responsive";
import { closeNewWorkstreamDialog, useNewWorkstreamDialogOpen } from "./workstream-dialog-store";
import { WORKSTREAM_VISIBILITY, WorkstreamPreviewCanvas, type WorkstreamPreviewPerson } from "./workstream-preview-canvas";
import {
  NEW_WORKSTREAM_DIALOG_FRAME,
  NEW_WORKSTREAM_FORM_COLUMN,
  NEW_WORKSTREAM_FORM_LAYOUT,
  PREVIEW_VISIBILITY_FALLBACK,
} from "./workstream-preview-model";

const NO_PROJECT = "__no_project__";

const BARE_TRIGGER =
  "h-auto cursor-pointer justify-end gap-1.5 border-0 border-transparent bg-transparent px-2 py-1 text-caption font-normal text-muted-foreground-1 shadow-none transition-colors duration-150 hover:bg-secondary/65 hover:text-foreground data-[popup-open]:bg-secondary/65 focus-visible:border-transparent focus-visible:ring-1 focus-visible:ring-ring/40 [&>svg:last-child]:size-3.5 [&>svg:last-child]:text-muted-foreground-3";

/** Mounted once in the shell; opened with `openNewWorkstreamDialog()`. */
export function NewWorkstreamDialogHost(): React.JSX.Element {
  const open = useNewWorkstreamDialogOpen();
  return (
    <Dialog open={open} onOpenChange={(next) => !next && closeNewWorkstreamDialog()}>
      <DialogContent
        showCloseButton={false}
        className={cn(
          PHONE_SHEET,
          NEW_WORKSTREAM_DIALOG_FRAME,
        )}
      >
        {open && <NewWorkstreamForm />}
      </DialogContent>
    </Dialog>
  );
}

/**
 * Capy-style New Workstream dialog with the approved v4 form and a live architectural preview.
 */
export function NewWorkstreamForm(): React.JSX.Element {
  const nav = useNavigation();
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const workspaceId = activeWorkspaceId || me.data?.activeWorkspaceId || me.data?.workspaceId;
  const bootstrap = useBootstrap({ refetchOnMount: "always", refetchOnWindowFocus: "always" });
  // Creation uses the active workspace's policy, independently of the invited editors.
  const workspace = bootstrap.isSuccess && bootstrap.fetchStatus === "idle" ? bootstrap.data.workspace : undefined;
  const allowPrivate = workspace && workspace.id === workspaceId
    ? workspace.allowPrivateThreads
    : undefined;
  const visibility = allowPrivate === true ? "private" : allowPrivate === false ? "workspace" : "unknown";
  const membersQuery = useWorkspaceMembers(workspaceId, { staleTime: 60_000 });
  const cloud = useCloudConfig();
  const projects = (useProjects().data ?? []).filter((p) => !p.archived);
  const targetsQuery = useTargets();
  const targets = targetsQuery.data ?? [];
  const machines = useMachines().data ?? [];
  const composer = useComposerStore();
  const create = useCreateWorkstream();

  const [name, setName] = React.useState("");
  const [pickedRuntime, setPickedRuntime] = React.useState<"cloud" | string | null>(null);
  const [memberIds, setMemberIds] = React.useState<string[]>([]);
  const [peopleQuery, setPeopleQuery] = React.useState("");
  const [peopleFocused, setPeopleFocused] = React.useState(false);
  const [projectId, setProjectId] = React.useState<string>(NO_PROJECT);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const [createdProject, setCreatedProject] = React.useState<Project | null>(null);
  const projectTriggerRef = React.useRef<HTMLButtonElement>(null);
  const [harness, setHarness] = React.useState<HarnessId>(composer.harness);
  const [modelKey, setModelKey] = React.useState(composer.modelKey);
  const [routeId, setRouteId] = React.useState(composer.routeId);
  const [effort, setEffort] = React.useState<EffortLevel>(composer.effort);

  const activeMachines = React.useMemo(
    () => machines.filter((m) => m.state !== "deleted" && m.state !== "deleting"),
    [machines],
  );
  const deviceTargets = React.useMemo(
    () => targets.filter((t) => !t.machineId && t.kind !== "cloud"),
    [targets],
  );

  const cloudOn = cloud.data?.enabled ?? false;
  const cloudLoading = cloud.isLoading;

  const trimmedName = name.trim();
  const avatarDraft = useAvatarDraft(trimmedName || "workstream");
  const previewAvatar = avatarDraft.avatar;
  const selectedProject =
    projectId === NO_PROJECT
      ? undefined
      : (projects.find((p) => p.id === projectId) ??
        (createdProject && createdProject.id === projectId ? createdProject : undefined));
  // A project only you see takes nobody else in, and runs where the server lets it (TON-369).
  const onlyYou = Boolean(selectedProject?.onlyUserId);
  // Until the person picks a place: Cloud when the server has it, else a device, one that fits the project.
  const start = startPlace({
    project: selectedProject,
    devices: targetsQuery.data && deviceTargets,
    cloudEnabled: cloudLoading ? undefined : cloudOn,
  });
  const waiting = !pickedRuntime && Boolean(start.loading);
  const runtime = pickedRuntime ?? (start.target ? `target:${start.target.id}` : "cloud");
  const selectedMachine = runtime.startsWith("machine:")
    ? activeMachines.find((m) => m.id === runtime.slice("machine:".length))
    : undefined;
  const selectedTarget = runtime.startsWith("target:")
    ? deviceTargets.find((t) => t.id === runtime.slice("target:".length))
    : selectedMachine?.targetId
      ? targets.find((t) => t.id === selectedMachine.targetId)
      : undefined;
  const placeProblem = waiting
    ? targetsQuery.isError ? DEVICES_UNKNOWN : undefined
    : projectPlaceProblem(selectedProject, runtime === "cloud" ? "cloud" : (runtimePlace(runtime, targets) ?? {}));
  const cloudProblem = projectPlaceProblem(selectedProject, "cloud");
  const localWork = useLocalWorkOffer(selectedProject, !waiting && !placeProblem && cloudOn && runtime === "cloud");
  const canCreate = Boolean(trimmedName && !waiting && !placeProblem && (runtime === "cloud" ? cloudOn : selectedTarget) && !create.isPending && !(onlyYou && memberIds.length > 0));

  const others = React.useMemo(
    () => (membersQuery.data ?? []).filter((m) => m.userId !== viewerId),
    [membersQuery.data, viewerId],
  );
  const chosenSet = React.useMemo(() => new Set(memberIds), [memberIds]);
  const chosen = React.useMemo(
    () => memberIds.map((id) => others.find((m) => m.userId === id)).filter((m): m is WorkspaceMember => Boolean(m)),
    [memberIds, others],
  );
  const you: WorkspaceMember | undefined = membersQuery.data?.find((m) => m.userId === viewerId);
  const filteredOthers = React.useMemo(() => {
    const q = peopleQuery.trim().toLowerCase();
    return others.filter(
      (m) => !q || (m.name ?? "").toLowerCase().includes(q) || (m.email ?? "").toLowerCase().includes(q),
    );
  }, [others, peopleQuery]);

  const toggleMember = (id: string) => {
    setMemberIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const submit = (event?: React.FormEvent) => {
    event?.preventDefault();
    if (!canCreate) return;
    create.mutate(
      {
        name: trimmedName,
        avatar: previewAvatar,
        template: "custom",
        memberUserIds: memberIds,
        projectId: projectId === NO_PROJECT ? undefined : projectId,
        harness,
        modelKey,
        routeId,
        effort,
        runOn: runtime === "cloud" ? "cloud" : "target",
        carryLocal: localWork.carryLocal,
        targetId: runtime === "cloud" ? undefined : selectedTarget?.id,
        machineId: selectedMachine?.id,
      },
      {
        onSuccess: (detail) => {
          closeNewWorkstreamDialog();
          nav.push(workstreamRoutePath(detail.id));
          if (detail.startError) toast.error(`Created, but it couldn't start: ${detail.startError}`);
        },
        onError: (err) => toast.error(err.message || "Could not create the workstream"),
      },
    );
  };

  const runtimeTargetId = runtime === "cloud" ? null : (selectedTarget?.id ?? null);
  const showSearchResults = peopleFocused || peopleQuery.trim().length > 0;
  const editorCount = 1 + memberIds.length;
  const previewPeople = React.useMemo<WorkstreamPreviewPerson[]>(
    () => [
      {
        id: you?.userId || viewerId || "you",
        name: you?.name || me.data?.name || "You",
        avatarUrl: you?.avatarUrl || me.data?.avatarUrl,
      },
      ...chosen.map((member) => ({
        id: member.userId,
        name: member.name || member.email || "Collaborator",
        avatarUrl: member.avatarUrl,
      })),
    ],
    [chosen, me.data?.avatarUrl, me.data?.name, viewerId, you],
  );
  const runtimeLabel =
    runtime === "cloud" ? "Cloud" : selectedMachine?.name ?? selectedTarget?.name ?? "Device";
  const runtimeKind = runtime === "cloud" ? "cloud" : selectedTarget?.kind === "ssh" ? "ssh" : "device";

  return (
    <>
      <form
        onSubmit={submit}
        data-slot="new-workstream-form"
        className={NEW_WORKSTREAM_FORM_LAYOUT}
      >
        <DialogDescription className="sr-only">
          Create a workstream with a name, project, machine, model, and people.
        </DialogDescription>

        <WorkstreamPreviewCanvas
          name={trimmedName || "Untitled workstream"}
          avatar={previewAvatar}
          seed={trimmedName || "workstream"}
          people={previewPeople}
          visibility={visibility}
          runtimeLabel={waiting ? undefined : runtimeLabel}
          runtimeKind={runtimeKind}
          projectName={selectedProject?.name}
        />

        <div className={NEW_WORKSTREAM_FORM_COLUMN}>

        {/* Header: grid [title | close] */}
        <div
          data-slot="new-workstream-header"
          className="grid h-11 shrink-0 grid-cols-[1fr_auto] items-center gap-2 px-5 pt-2 max-sm:box-content max-sm:h-12 max-sm:border-b-[0.5px] max-sm:border-border-1 max-sm:px-4 max-sm:pt-[env(safe-area-inset-top)]"
        >
          <DialogTitle className="min-w-0 truncate text-label font-medium tracking-[-0.01em] text-foreground">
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

        {/* Body */}
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain">
          {/* Hero: centered 80px avatar + borderless centered name input */}
          <div className="flex shrink-0 flex-col items-center gap-3.5 px-5 pt-4 pb-5 max-sm:px-4">
            <AvatarEditor
              {...avatarDraft}
              name={trimmedName || "Workstream"}
              size={80}
            />
            <Input
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Name this workstream"
              aria-label="Workstream name"
              maxLength={80}
              className="h-9 w-full border-0 border-transparent bg-transparent text-center text-base font-medium tracking-[-0.015em] text-foreground shadow-none outline-none placeholder:text-muted-foreground-3 focus:border-transparent focus-visible:border-0 focus-visible:border-transparent focus-visible:shadow-none focus-visible:ring-0"
            />
          </div>

          {/* Hairline-divided rows */}
          <div className="flex flex-col divide-y-[0.5px] divide-border-1/80 border-t-[0.5px] border-border-1/80 px-5 max-sm:px-4">
            <DialogRow label="Project">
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
                  className={cn(BARE_TRIGGER, "-mr-2 max-w-[240px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <Folder className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                      <span className={cn("truncate", selectedProject && "text-foreground")}>
                        {selectedProject ? selectedProject.name : "No project"}
                      </span>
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

            <DialogRow label="Machine">
              <Select
                value={waiting ? null : runtime}
                onValueChange={(value) => {
                  if (!value) return;
                  setPickedRuntime(value);
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="Machine"
                  className={cn(BARE_TRIGGER, "-mr-2 max-w-[240px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    {waiting ? (
                      <Skeleton className="h-3 w-16 rounded-[3px]" />
                    ) : runtime === "cloud" ? (
                      <span className="flex min-w-0 items-center gap-1.5 text-foreground">
                        <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                        <span className="truncate">Cloud</span>
                      </span>
                    ) : (
                      <span className="flex min-w-0 items-center gap-1.5 text-foreground">
                        {selectedTarget?.kind === "ssh" ? (
                          <Server className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                        ) : (
                          <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                        )}
                        <span className="truncate">{selectedMachine?.name ?? selectedTarget?.name ?? "Device"}</span>
                      </span>
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  <SelectItem value="cloud" disabled={!cloudOn || Boolean(cloudProblem)}>
                    <span className="flex items-center gap-2">
                      <Cloud className="size-3.5" aria-hidden="true" />
                      Cloud{!cloudOn ? " · unavailable" : cloudProblem ? ` · ${DEVICE_ONLY_HINT.toLowerCase()}` : ""}
                    </span>
                  </SelectItem>
                  {activeMachines.map((machine) => (
                    <SelectItem key={machine.id} value={`machine:${machine.id}`} disabled={Boolean(projectPlaceProblem(selectedProject, { machineId: machine.id }))}>
                      <span className="flex items-center gap-2">
                        <Laptop className="size-3.5" aria-hidden="true" />
                        {machine.name}
                      </span>
                    </SelectItem>
                  ))}
                  {deviceTargets.map((target: ExecutionTarget) => (
                    <SelectItem key={target.id} value={`target:${target.id}`} disabled={Boolean(projectPlaceProblem(selectedProject, target))}>
                      <span className="flex items-center gap-2">
                        {target.kind === "ssh" ? (
                          <Server className="size-3.5" aria-hidden="true" />
                        ) : (
                          <Laptop className="size-3.5" aria-hidden="true" />
                        )}
                        {target.name}
                      </span>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </DialogRow>

            <LocalWorkRow offer={localWork} className="py-2" />

            <DialogRow label="Model">
              <ModelPicker
                harness={harness}
                targetId={runtimeTargetId}
                modelKey={modelKey}
                routeId={routeId}
                effort={effort}
                fastMode={false}
                className="-mr-2 max-w-[260px] text-caption hover:bg-secondary/65"
                onSelectModel={(entry) => {
                  setModelKey(entry.key);
                  setRouteId(entry.routeId);
                  if (entry.harnesses.length > 0 && !entry.harnesses.includes(harness)) {
                    setHarness(entry.harnesses[0]!);
                  }
                }}
                onEffortChange={setEffort}
                onFastModeChange={() => {}}
              />
            </DialogRow>

            {/* People: invite search + member list with Owner tag */}
            <div className="flex flex-col gap-2.5 py-3">
              <div className="flex items-center justify-between gap-3">
                <span className="text-label font-medium text-foreground">People</span>
                <span className="text-caption text-muted-foreground-2 tabular-nums" aria-live="polite">
                  <span className={PREVIEW_VISIBILITY_FALLBACK}>{WORKSTREAM_VISIBILITY[visibility].label} · </span>
                  {editorCount === 1 ? "1 editor" : `${editorCount} editors`}
                </span>
              </div>

              <div className="relative">
                <Search
                  aria-hidden="true"
                  className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground-3"
                />
                <Input
                  value={peopleQuery}
                  onChange={(e) => setPeopleQuery(e.target.value)}
                  onFocus={() => setPeopleFocused(true)}
                  onBlur={() => {
                    window.setTimeout(() => setPeopleFocused(false), 120);
                  }}
                  placeholder={onlyYou ? "Only you can open this project" : "Invite people"}
                  disabled={onlyYou}
                  aria-label="Invite people"
                  className="h-8 pl-8 text-caption"
                />
              </div>

              {showSearchResults && (
                <div
                  data-slot="workstream-people-search-results"
                  className="flex max-h-36 flex-col gap-0.5 overflow-y-auto rounded-md border-[0.5px] border-border-2 bg-popover p-1 shadow-plate"
                >
                  {membersQuery.isLoading && others.length === 0 ? (
                    <span className="px-2 py-1.5 text-micro text-muted-foreground-3">Loading members…</span>
                  ) : filteredOthers.length === 0 ? (
                    <span className="px-2 py-1.5 text-micro text-muted-foreground-3">
                      {others.length === 0 ? "Nobody else in this workspace yet." : "No matching people."}
                    </span>
                  ) : (
                    filteredOthers.map((member) => {
                      const picked = chosenSet.has(member.userId);
                      return (
                        <Button
                          key={member.userId}
                          type="button"
                          variant="ghost"
                          size="sm"
                          onMouseDown={(e) => e.preventDefault()}
                          onClick={() => {
                            toggleMember(member.userId);
                            setPeopleQuery("");
                          }}
                          className="h-8 w-full justify-start gap-2 px-2 text-left font-normal text-foreground"
                        >
                          <PersonAvatar url={member.avatarUrl} seed={member.userId} size={20} />
                          <span className="min-w-0 flex-1 truncate text-caption">
                            {member.name || member.email}
                          </span>
                          {picked && <Check className="size-3.5 shrink-0 text-foreground" aria-hidden="true" />}
                        </Button>
                      );
                    })
                  )}
                </div>
              )}

              <ul data-slot="workstream-people-list" className="flex flex-col gap-1 pt-0.5">
                <li className="flex min-h-8 items-center justify-between gap-2.5">
                  <span className="flex min-w-0 items-center gap-2.5">
                    <PersonAvatar
                      url={you?.avatarUrl || me.data?.avatarUrl}
                      seed={you?.userId || viewerId || "owner"}
                      size={24}
                    />
                    <span className="truncate text-caption font-medium text-foreground">
                      {you?.name || me.data?.name || "You"}
                    </span>
                  </span>
                  <span className="shrink-0 text-caption text-muted-foreground-2">Owner</span>
                </li>
                {chosen.map((member) => (
                  <li key={member.userId} className="flex min-h-8 items-center justify-between gap-2.5">
                    <span className="flex min-w-0 items-center gap-2.5">
                      <PersonAvatar url={member.avatarUrl} seed={member.userId} size={24} />
                      <span className="truncate text-caption text-foreground">
                        {member.name || member.email}
                      </span>
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={`Remove ${member.name || member.email}`}
                      onClick={() => toggleMember(member.userId)}
                      className="text-muted-foreground-3 hover:text-foreground"
                    >
                      <X className="size-3" aria-hidden="true" />
                    </Button>
                  </li>
                ))}
              </ul>
            </div>
          </div>
        </div>

        {/* Sticky footer: single right-aligned primary */}
        <div
          data-slot="new-workstream-footer"
          className="sticky bottom-0 flex shrink-0 items-center justify-end gap-3 border-t-[0.5px] border-border-1 bg-popover px-5 py-3 max-sm:px-4 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]"
        >
          {onlyYou && memberIds.length > 0 && (
            <span data-slot="workstream-create-note" className="mr-auto text-micro text-muted-foreground-2">
              Only you can open {selectedProject?.name}. Remove the others, or pick another project.
            </span>
          )}
          {placeProblem && (
            <span role="alert" data-slot="place-problem" className="mr-auto text-micro text-destructive">
              {placeProblem}.
            </span>
          )}
          {!waiting && !placeProblem && !cloudLoading && !cloudOn && runtime === "cloud" && (
            <span data-slot="workstream-create-note" className="mr-auto truncate text-micro text-muted-foreground-2">
              Cloud is off. Choose a device in Machine.
            </span>
          )}
          <Button type="submit" {...decisionPrimary} size="sm" disabled={!canCreate}>
            {create.isPending ? "Creating…" : "Create workstream"}
          </Button>
        </div>
        </div>
      </form>

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        defaultTargetId={runtime === "cloud" ? CLOUD_PROJECT_TARGET : selectedTarget?.id}
        finalFocus={projectTriggerRef}
        onCreated={(project) => {
          setCreatedProject(project);
          setProjectId(project.id);
        }}
      />
    </>
  );
}

function DialogRow({ label, children }: { label: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-h-11 items-center justify-between gap-3 py-1.5">
      <span className="shrink-0 text-label font-medium text-foreground">{label}</span>
      <div className="flex min-w-0 flex-1 justify-end">{children}</div>
    </div>
  );
}
