import * as React from "react";
import { ChevronRight, GitBranch } from "lucide-react";
import {
  withClipboardRanges,
  messageOf,
  newThreadDraftKey,
  useBootstrap,
  useCloudConfig,
  useComposerStore,
  useCreateThread,
  useModels,
  useProjects,
  useTargets,
  useWorkspaceStore,
  withoutSent,
  type Project,
} from "@ton618/core";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Kbd,
  ModelName,
  Pressable,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { useLocalWorkOffer } from "../cloud/local-work-offer";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { resolveModelProviderLogo } from "../common/format";
import { InlinePasteTextarea } from "../composer/inline-paste-chip";
import { UnsavedDraftNote } from "../composer/pasted-card";
import { useInputCaret, usePastedDraft } from "../composer/use-pasted-draft";
import { useStableCallback } from "../composer/use-stable-callback";
import { deviceTargetId } from "../machines/device-pairing";
import { AddDeviceDialog } from "../machines/devices-section";
import { IN_CLOUD, MachineMenu, OnlyYouLock, menuComputer } from "../projects/machine-menu";
import { DEVICES_UNKNOWN, PROJECT_GONE, pickedProject, startPlace, staysOnComputer } from "../projects/project-access-model";
import { isAway, isMachineTarget } from "../devboxes/devbox-utils";
import { findModelEntry, isModelSelectable, pickCompatibleModel } from "../model-picker/model-compat";
import { useNavigation } from "../navigation";
import { ProjectGlyph } from "../projects/project-ui";
import {
  projectCwdOnTarget,
  targetForPickedProject,
  threadCreateCwd,
} from "../projects/new-project-model";
import { PHONE_SHEET } from "../settings/responsive";

/**
 * New thread palette (TON-161, owner follow-up 2): the "+" on the Threads page opens a centered
 * palette instead of leaving the page. Breadcrumb "project › New thread", one input, a quiet
 * footer with where it runs (Cloud or a device; no size picker, TON-204), branch and model, and
 * ↵ Start / Esc Close. It reads and writes the
 * same composer choices as the home composer (project, machine, branch, model), so the two never
 * disagree. Funding checks, attachments and slash commands stay on the full composer (/new).
 */

export const NEW_THREAD_PALETTE_EVENT = "ton618:new-thread-palette";

/**
 * Opens the palette from anywhere (the Threads page "+", a shortcut). `projectId` preselects a
 * project (e.g. the Threads page's Project filter); otherwise the composer's choice stays.
 */
export function openNewThreadPalette(options?: { projectId?: string }): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent(NEW_THREAD_PALETTE_EVENT, { detail: options ?? {} }));
}

export function NewThreadPalette(): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [initialProjectId, setInitialProjectId] = React.useState<string | undefined>();
  React.useEffect(() => {
    const onOpen = (e: Event) => {
      setInitialProjectId((e as CustomEvent<{ projectId?: string }>).detail?.projectId);
      setOpen(true);
    };
    window.addEventListener(NEW_THREAD_PALETTE_EVENT, onOpen);
    return () => window.removeEventListener(NEW_THREAD_PALETTE_EVENT, onOpen);
  }, []);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent
        showCloseButton={false}
        data-slot="new-thread-palette"
        className={cn(
          "top-[18%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-[620px]",
          "data-[ending-style]:translate-y-0 data-[starting-style]:translate-y-0",
          PHONE_SHEET,
        )}
      >
        <DialogTitle className="sr-only">New thread</DialogTitle>
        <DialogDescription className="sr-only">Start a thread in the chosen project.</DialogDescription>
        {open && <NewThreadPaletteBody initialProjectId={initialProjectId} onClose={() => setOpen(false)} />}
      </DialogContent>
    </Dialog>
  );
}

function NewThreadPaletteBody({
  initialProjectId,
  onClose,
}: {
  initialProjectId?: string;
  onClose: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const cloudConfigQuery = useCloudConfig();
  const modelsQuery = useModels();
  const createThread = useCreateThread();
  // Cloud only when the server says it's on (never while unknown, never after a failed fetch).
  const cloudEnabled = cloudConfigQuery.data?.enabled === true;
  const cloudLoading = cloudConfigQuery.isLoading;

  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const draftKey = newThreadDraftKey(activeWorkspaceId || bootstrapQuery.data?.workspace?.id);
  const { draft, display, pasteTokens, edit, setDisplay, ...pasted } = usePastedDraft(draftKey);
  const inputRef = React.useRef<HTMLTextAreaElement>(null);
  const { focusAt, clearPending } = useInputCaret(inputRef, display);
  const showAsText = useStableCallback((id: string) => {
    const caretAfter = pasted.showAsText(id);
    focusAt(caretAfter);
  });
  const removePaste = useStableCallback((id: string) => {
    const caretAfter = pasted.removeCard(id);
    focusAt(caretAfter);
  });
  const harness = useComposerStore((s) => s.harness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  const setModel = useComposerStore((s) => s.setModel);
  const effort = useComposerStore((s) => s.effort);
  const fastMode = useComposerStore((s) => s.fastMode);
  const permissionMode = useComposerStore((s) => s.permissionMode);
  const favorites = useComposerStore((s) => s.favorites);
  const selectedProjectId = useComposerStore((s) => s.selectedProjectId);
  const setSelectedProjectId = useComposerStore((s) => s.setSelectedProjectId);
  const selectedTargetId = useComposerStore((s) => s.selectedTargetId);
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  const selectedBranch = useComposerStore((s) => s.selectedBranch);
  const setSelectedBranch = useComposerStore((s) => s.setSelectedBranch);

  const projects = React.useMemo(() => (projectsQuery.data ?? []).filter((p) => !p.archived), [projectsQuery.data]);
  const devices = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t) && t.kind !== "docker" && t.kind !== "cloud"),
    [targetsQuery.data],
  );
  const models = modelsQuery.data ?? [];
  // A project handed in by the opener (the Threads page's Project filter) wins once, on open.
  const [initial, setInitial] = React.useState(initialProjectId);
  const { project, state: projectState } = pickedProject(initial ?? selectedProjectId, projectsQuery);
  const projectKnown = projectState === "none" || projectState === "ready";
  // Cloud when chosen (or nothing chosen) and the server has it; else the default device.
  const { onCloud, target, chosen: deviceChosen, problem: placeProblem, loading: placeLoading } = startPlace({
    project,
    projectKnown,
    choice: selectedTargetId,
    devices: targetsQuery.data && devices,
    cloudEnabled: cloudLoading ? undefined : cloudEnabled,
  });
  const onOneComputer = staysOnComputer(project);
  const localWork = useLocalWorkOffer(project, onCloud);
  const cantStart = isAway(target) || localWork.away || Boolean(placeProblem);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);
  const branch = selectedBranch || project?.defaultBranch || "";
  // The model a send would use: the chosen one when it fits the harness, else the same pick the
  // composer makes (so a fresh session still shows a real model, not an empty chip).
  const current = findModelEntry(models, modelKey, routeId);
  const model =
    current && isModelSelectable(current, harness)
      ? current
      : pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);

  const pickProject = (next: Project | null) => {
    setInitial(undefined);
    setSelectedProjectId(next?.id ?? null);
    setSelectedBranch(next?.defaultBranch ?? null);
    if (!next) return;
    const t = targetForPickedProject(next, { onCloud, targetId: target?.id }, CLOUD_AUTO_TARGET_ID);
    if (t) setSelectedTargetId(t);
  };
  React.useEffect(() => {
    if (initial && project) pickProject(project);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initial, project]);

  const start = async () => {
    const { text, pasted: parts } = messageOf(draft);
    if (!text || !pasted.checkComplete() || createThread.isPending) return;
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
    if (cantStart) return; // offline: the chip says so, and the text stays
    const resolved = model;
    if (resolved && (resolved.key !== modelKey || resolved.routeId !== routeId)) {
      setModel(resolved.key, resolved.routeId);
    }
    const cwdOnTarget = projectCwdOnTarget(project, target?.id) || target?.defaultCwd || "";
    try {
      const thread = await createThread.mutateAsync({
        projectId: project?.id,
        runOn: onCloud ? "cloud" : "target",
        ...localWork.input,
        targetId: onCloud ? undefined : target?.id,
        cwd: onCloud ? undefined : threadCreateCwd(project, target?.id, cwdOnTarget),
        branch: branch || undefined,
        harness,
        modelKey: resolved?.key || modelKey,
        routeId: resolved?.routeId || routeId,
        effort,
        fastMode,
        planMode: false,
        permissionMode,
        initialMessage: text,
        attachments: parts.length ? withClipboardRanges(text, parts) : undefined,
      });
      // What was written while it was created stays.
      edit((now) => withoutSent(now, draft));
      onClose();
      nav.push(`/threads/${thread.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Couldn't start the thread");
    }
  };

  return (
    <div className="flex min-h-0 flex-col max-sm:flex-1">
      {/* Breadcrumb: project › New thread */}
      <div className="flex h-11 shrink-0 items-center gap-1.5 border-b-[0.5px] border-border-1 px-4 text-caption">
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Pressable
                data-slot="palette-project"
                className="-ml-1.5 inline-flex h-7 min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-muted-foreground-1 transition-colors outline-none hover:bg-row-hover hover:text-foreground"
              />
            }
          >
            {project ? <ProjectGlyph project={project} size={13} /> : null}
            {projectState === "loading" ? (
              <Skeleton className="h-3 w-20 rounded-[3px]" />
            ) : (
              <span className="max-w-[180px] truncate">{project?.name ?? (projectState === "gone" ? "Pick a project" : "No project")}</span>
            )}
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56 flat-overlay">
            <DropdownMenuLabel>Project</DropdownMenuLabel>
            {projects.map((p) => (
              <DropdownMenuItem key={p.id} onClick={() => pickProject(p)}>
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
              </DropdownMenuItem>
            ))}
            {projects.length > 0 && <DropdownMenuSeparator />}
            <DropdownMenuItem onClick={() => pickProject(null)}>No project</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <ChevronRight className="size-3 shrink-0 text-muted-foreground-3" />
        <span className="text-foreground">New thread</span>
      </div>

      {pasted.unsaved && (
        <div className="flex flex-wrap items-center gap-2 px-4 pt-3">
          <UnsavedDraftNote />
        </div>
      )}

      <InlinePasteTextarea
        inputRef={inputRef}
        autoFocus
        value={display}
        pasteTokens={pasteTokens}
        onChange={(next, caret) => {
          clearPending();
          const restored = setDisplay(next, caret);
          if (restored !== undefined) focusAt(restored);
        }}
        onCopy={pasted.onCopy}
        onCut={(e) => {
          const caretAfter = pasted.onCut(e);
          if (caretAfter !== undefined) focusAt(caretAfter);
        }}
        onPaste={(e) => {
          const caretAfter = pasted.onPaste(e);
          if (caretAfter !== undefined) focusAt(caretAfter);
        }}
        onKeyDown={(e) => {
          const undoCaret = pasted.onKeyDown(e);
          if (undoCaret !== undefined) focusAt(undoCaret);
          if (e.defaultPrevented) return;
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            void start();
          }
        }}
        onExpandPaste={showAsText}
        onRemovePaste={removePaste}
        placeholder="Ask anything"
        ariaLabel="Message"
        rows={4}
        backdropClassName="px-4 py-3 text-label"
        className="block field-sizing-fixed min-h-28 w-full flex-1 resize-none rounded-none border-0 bg-transparent px-4 py-3 text-label text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 max-sm:min-h-40"
      />

      {/* Where it runs: machine, branch, model. */}
      <div className="flex min-w-0 flex-wrap items-center gap-1 px-3 pb-2 text-caption text-muted-foreground-1">
        <MachineMenu
          slot="palette-machine"
          className="max-w-[230px] px-1.5 font-normal"
          value={onCloud ? IN_CLOUD : target?.id}
          loading={(placeLoading || projectState === "loading") && !deviceChosen}
          cloud={cloudEnabled}
          computers={devices.map((t) => menuComputer(t, project))}
          fixed={onOneComputer}
          problem={placeProblem}
          branch={project?.repoUrl?.trim() ? branch || "main" : undefined}
          localWork={localWork}
          onPick={(value) => setSelectedTargetId(value === IN_CLOUD ? CLOUD_AUTO_TARGET_ID : value)}
          onAddDevice={targetsQuery.data && (() => setAddDeviceOpen(true))}
        />
        <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} onStartThread={(device) => setSelectedTargetId(deviceTargetId(device))} />
        {branch && !onOneComputer && (
          <span className="inline-flex h-7 min-w-0 items-center gap-1.5 px-1.5 font-mono" data-slot="palette-branch">
            <GitBranch className="size-3.5 shrink-0" />
            <span className="max-w-[140px] truncate">{branch}</span>
          </span>
        )}
        {project?.onlyUserId && <OnlyYouLock className="ml-auto px-1.5" />}
        <span className={cn("inline-flex h-7 min-w-0 items-center px-1.5", !project?.onlyUserId && "ml-auto")} data-slot="palette-model">
          {model ? <ModelName name={model.name || model.key} maker={resolveModelProviderLogo(model)} size={11} /> : <span className="text-muted-foreground-3">No model</span>}
        </span>
      </div>

      <div className="flex h-11 shrink-0 items-center justify-end gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2">
        <span aria-disabled={cantStart || undefined} className={cn("inline-flex items-center gap-1.5", cantStart && "opacity-50")}>
          <Kbd>↵</Kbd>
          <span>{createThread.isPending ? "Starting…" : projectState === "loading" ? "Loading the project…" : placeLoading && !targetsQuery.isError ? "Loading…" : "Start"}</span>
        </span>
        <span className="inline-flex items-center gap-1.5 max-sm:hidden">
          <Kbd>Esc</Kbd>
          <span>Close</span>
        </span>
      </div>
    </div>
  );
}
