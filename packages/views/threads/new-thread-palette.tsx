import * as React from "react";
import { ChevronDown, ChevronRight, Cloud, GitBranch, Laptop } from "lucide-react";
import {
  withClipboardRanges,
  messageOf,
  newThreadDraftKey,
  projectPlaceProblem,
  useBootstrap,
  useCloudConfig,
  useComposerStore,
  useCreateThread,
  useModels,
  useProjects,
  useTargets,
  useWorkspaceStore,
  withoutSent,
  type ExecutionTarget,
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
  Textarea,
  cn,
  toast,
} from "@ton618/ui";
import { LocalWorkRow, useLocalWorkOffer } from "../cloud/local-work-offer";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { PastedCards, UnsavedDraftNote } from "../composer/pasted-card";
import { usePastedDraft } from "../composer/use-pasted-draft";
import { useStableCallback } from "../composer/use-stable-callback";
import { PlaceProblem } from "../projects/place-problem";
import { DEVICES_UNKNOWN, DEVICE_ONLY_HINT, PROJECT_GONE, pickedProject, startPlace } from "../projects/project-access-model";
import { getDevboxSubtitle, isMachineTarget } from "../devboxes/devbox-utils";
import { findModelEntry, isModelSelectable, pickCompatibleModel } from "../model-picker/model-compat";
import { useNavigation } from "../navigation";
import { ProjectGlyph } from "../projects/project-ui";
import {
  machineSubtitleForProject,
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
  const { draft, typed, cards, edit, setTyped, ...pasted } = usePastedDraft(draftKey);
  const inputRef = React.useRef<HTMLTextAreaElement>(null);
  const showAsText = useStableCallback((id: string) => {
    pasted.showAsText(id);
    // At once: the clicked button goes away, and the dialog would take the focus.
    inputRef.current?.focus();
    // The caret once the text is in the box, so that it stands behind it and in view.
    window.requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.setSelectionRange(el.value.length, el.value.length);
      el.scrollTop = el.scrollHeight;
    });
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
  const cloudProblem = projectPlaceProblem(project, "cloud");
  const localWork = useLocalWorkOffer(project, onCloud);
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

  const pickTarget = (next: ExecutionTarget | "cloud") => {
    setSelectedTargetId(next === "cloud" ? CLOUD_AUTO_TARGET_ID : next.id);
  };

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
    const resolved = model;
    if (resolved && (resolved.key !== modelKey || resolved.routeId !== routeId)) {
      setModel(resolved.key, resolved.routeId);
    }
    const cwdOnTarget = projectCwdOnTarget(project, target?.id) || target?.defaultCwd || "";
    try {
      const thread = await createThread.mutateAsync({
        projectId: project?.id,
        runOn: onCloud ? "cloud" : "target",
        carryLocal: localWork.carryLocal,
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

      <div className="flex flex-wrap items-center gap-2 px-4 pt-3 empty:hidden">
        <PastedCards cards={cards} onShowAsText={showAsText} onRemove={pasted.removeCard} />
        {pasted.unsaved && <UnsavedDraftNote />}
      </div>

      <Textarea
        ref={inputRef}
        autoFocus
        value={typed}
        onChange={(e) => setTyped(e.target.value, e.target.selectionStart)}
        onPaste={pasted.onPaste}
        onKeyDown={(e) => {
          pasted.onKeyDown(e);
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            void start();
          }
        }}
        placeholder="Ask anything"
        aria-label="Message"
        rows={4}
        className="block field-sizing-fixed min-h-28 w-full flex-1 resize-none rounded-none border-0 bg-transparent px-4 py-3 text-label text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 max-sm:min-h-40"
      />

      <PlaceProblem className="px-4 pb-1.5">{placeProblem}</PlaceProblem>
      {!placeProblem && <LocalWorkRow offer={localWork} className="px-4 pb-1.5" />}
      {/* Where it runs: machine, branch, model. */}
      <div className="flex min-w-0 flex-wrap items-center gap-1 px-3 pb-2 text-caption text-muted-foreground-1">
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Pressable
                data-slot="palette-machine"
                className="inline-flex h-7 min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 transition-colors outline-none hover:bg-row-hover hover:text-foreground"
              />
            }
          >
            {onCloud ? <Cloud className="size-3.5 shrink-0" /> : <Laptop className="size-3.5 shrink-0" />}
            {(placeLoading || projectState === "loading") && !deviceChosen ? (
              <Skeleton className="h-3 w-16 rounded-[3px]" />
            ) : (
            <span className="max-w-[200px] truncate">
              {onCloud ? "Cloud" : target?.name ?? "Machine"}
              {!onCloud && project && projectCwdOnTarget(project, target?.id) ? (
                <span className="text-muted-foreground-3"> · {machineSubtitleForProject(project, target!.id)}</span>
              ) : null}
            </span>
            )}
            {!onCloud && target && (
              <span
                aria-label={target.status}
                className={cn("size-1.5 shrink-0 rounded-full", target.status === "online" ? "bg-success" : "bg-muted-foreground-3")}
              />
            )}
            <ChevronDown className="size-3 shrink-0 text-muted-foreground-3" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-64 flat-overlay">
            <DropdownMenuLabel>Run in</DropdownMenuLabel>
            {cloudEnabled && !cloudProblem ? (
              <DropdownMenuItem data-slot="palette-cloud" onClick={() => pickTarget("cloud")}>
                <Cloud className="size-3.5" />
                <span className="flex-1">Cloud</span>
                {(cloudConfigQuery.data?.running ?? 0) > 0 && (
                  <span className="text-micro text-muted-foreground-3 tabular-nums">
                    {cloudConfigQuery.data?.running} running
                  </span>
                )}
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem disabled data-slot="palette-cloud-off" className="text-muted-foreground-2">
                <Cloud className="size-3.5" />
                <span className="flex-1">Cloud</span>
                <span className="text-micro text-muted-foreground-3">{cloudEnabled ? DEVICE_ONLY_HINT : "not set up"}</span>
              </DropdownMenuItem>
            )}
            {devices.map((t) => (
              <DropdownMenuItem key={t.id} disabled={Boolean(projectPlaceProblem(project, t))} onClick={() => pickTarget(t)}>
                <Laptop className="size-3.5" />
                <span className="min-w-0 flex-1 truncate">{t.name}</span>
                <span className="max-w-[45%] truncate text-micro text-muted-foreground-3">
                  {machineSubtitleForProject(project, t.id) ?? getDevboxSubtitle(t)}
                </span>
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
        {branch && (
          <span className="inline-flex h-7 min-w-0 items-center gap-1.5 px-1.5 font-mono" data-slot="palette-branch">
            <GitBranch className="size-3.5 shrink-0" />
            <span className="max-w-[140px] truncate">{branch}</span>
          </span>
        )}
        <span className="ml-auto inline-flex h-7 min-w-0 items-center px-1.5" data-slot="palette-model">
          {model ? <ModelName name={model.name || model.key} size={11} /> : <span className="text-muted-foreground-3">No model</span>}
        </span>
      </div>

      <div className="flex h-11 shrink-0 items-center justify-end gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2">
        <span className="inline-flex items-center gap-1.5">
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
