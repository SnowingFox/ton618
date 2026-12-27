import * as React from "react";
import {
  ADMIN_ONLY_HINT,
  sameScope,
  sharedWorkUnsaved,
  useAskAboutSharedWork,
  useAuthMe,
  useCanChangeWorkspaceConfig,
  useCloudConfig,
  useCodeProvider,
  useDeleteProject,
  useProjectDeletion,
  useUpdateProject,
  type HarnessId,
  type Project,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  HarnessLogo,
  Input,
  Pressable,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Textarea,
  cn,
} from "@ton618/ui";
import { AdminOnlyNote } from "../common/admin-only-note";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { useStartDeletion, type DeletionAttempt } from "../common/deletion-attempt";
import { ProjectAccessRow } from "./project-access-row";
import { DELETE_PROJECT_HINT, whatGoesWithProject } from "./project-deletion-model";
import { ProjectGitAddressRow } from "./project-git-address-row";
import { projectNotice, projectNotices } from "./project-notices";

const ACCENT_SWATCHES = [
  "",
  "#2563eb",
  "#0f766e",
  "#7c3aed",
  "#d97706",
  "#dc2626",
  "#059669",
];

/** A form field's draft. It follows the saved value when that changes, and only then: saving the Git
 * address, or a change somebody else made to another field, leaves what is typed here alone. */
function useSavedDraft<T extends string>(saved: T): [T, (next: T) => void] {
  const [draft, setDraft] = React.useState(saved);
  React.useEffect(() => setDraft(saved), [saved]);
  return [draft, setDraft];
}

export interface ProjectSettingsTabProps {
  project: Project;
  onDeleted: () => void;
}

export function ProjectSettingsTab({
  project,
  onDeleted,
}: ProjectSettingsTabProps): React.JSX.Element {
  const updateProject = useUpdateProject();
  const codeProvider = useCodeProvider();
  const deleteProject = useDeleteProject();
  const askAboutSharedWork = useAskAboutSharedWork();
  const startDeletion = useStartDeletion();
  // TON-126: harness, instructions, setup script and delete affect every member's agents here.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();
  // Admins may always delete it, and so may the person of a personal project, which no admin sees. Whoever made a workspace
  // project may while nobody else uses it: the server says whether (TON-526).
  const person = useAuthMe().data?.userId;
  const always = isAdmin || Boolean(project.onlyUserId);
  const madeIt = !always && Boolean(person) && project.createdByUserId === person;
  const deletion = useProjectDeletion(project.id, always || madeIt);
  const canDelete = deletion.data?.allowed ?? always; // an older server has no answer for an admin
  const deletionUnknown = !always && deletion.isPending;
  const cloud = useCloudConfig({ enabled: always || madeIt }).data;

  const [name, setName] = useSavedDraft(project.name);
  const [description, setDescription] = useSavedDraft(project.description ?? "");
  const [defaultBranch, setDefaultBranch] = useSavedDraft(project.defaultBranch ?? "");
  const [defaultHarness, setDefaultHarness] = useSavedDraft<HarnessId>(project.defaultHarness ?? "claude-code");
  const [setupScript, setSetupScript] = useSavedDraft(project.setupScript ?? "");
  const [instructions, setInstructions] = useSavedDraft(project.instructions ?? "");
  const [color, setColor] = useSavedDraft(project.color ?? "");
  const [askedAt, setAskedAt] = React.useState(0); // when the question before a deletion was opened, 0 = it isn't
  const setConfirmDeleteOpen = (open: boolean) => setAskedAt(open ? Date.now() : 0);
  const confirmDeleteOpen = askedAt > 0;
  React.useEffect(() => {
    if (!canDelete) setAskedAt(0); // the row says why
  }, [canDelete]);
  const question = React.useRef<HTMLDivElement>(null);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      projectNotice("error", "Project name is required");
      return;
    }
    const notice = projectNotices();
    updateProject.mutate(
      {
        id: project.id,
        patch: {
          name: name.trim(),
          description: description.trim(),
          defaultBranch: defaultBranch.trim(),
          color,
          ...(isAdmin ? { defaultHarness, setupScript, instructions } : {}),
        },
      },
      {
        onSuccess: () => notice.success("Project settings saved"),
        onError: notice.failed,
      },
    );
  };

  /** `save`: the person chose to save the work in a shared sandbox first. `from`: the refusal that they acted on. */
  const handleDelete = async (attempt: DeletionAttempt = startDeletion(), stillHere = sameScope(), save = false, from?: number): Promise<void> => {
    if (!stillHere()) return;
    try {
      await deleteProject.mutateAsync({ id: project.id, save });
    } catch (err) {
      if (!stillHere()) return;
      const work = sharedWorkUnsaved(err);
      const text = (err as Error).message;
      if (!work) return projectNotice("error", text);
      setConfirmDeleteOpen(false);
      const asks = attempt.isLatest() && attempt.isOnPage() &&
        askAboutSharedWork({ work, what: "project", problem: save ? text : undefined, retry: (again, at) => handleDelete(attempt, stillHere, again, at) }, from);
      // A late answer asks nothing where the person is by now, and its text can name what they no longer see.
      if (!asks) projectNotice("error", `Project "${project.name}" wasn't deleted: work in a shared sandbox isn't saved.`);
      return;
    }
    if (!stillHere()) return;
    setConfirmDeleteOpen(false);
    projectNotice("success", `Deleted project "${project.name}"`);
    if (attempt.isOnPage()) onDeleted();
  };

  return (
    <div className="flex flex-col gap-6">
      <form onSubmit={handleSave} className="flex flex-col gap-6">
        <SettingsSection
          title="General"
          description="Identity, repository branch, and default coding agent."
        >
          <SettingsCard>
            <SettingsRow
              title="Name"
              description="Displayed in navigation, project cards, and thread headers."
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <Input
                  id="proj-name"
                  aria-label="Name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  className="w-full sm:w-64"
                />
              }
            />
            {(codeProvider.loading || codeProvider.failed || codeProvider.provider) && <ProjectGitAddressRow project={project} />}
            <ProjectAccessRow project={project} />
            <SettingsRow
              title="Default branch"
              description="Base branch used when creating new threads or worktrees."
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <Input
                  id="proj-branch"
                  aria-label="Default branch"
                  value={defaultBranch}
                  onChange={(e) => setDefaultBranch(e.target.value)}
                  placeholder="main"
                  className="w-full font-mono sm:w-64"
                />
              }
            />
            <SettingsRow
              title="Description"
              description="Short summary shown in project cards and hover previews."
              stacked
              control={
                <Input
                  id="proj-desc"
                  aria-label="Description"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder="Short summary shown in project cards and hover previews"
                />
              }
            />
            <SettingsRow
              title="Default harness"
              description={
                isAdmin
                  ? "Pre-selected coding agent for new threads in this project."
                  : <>Pre-selected coding agent for new threads in this project. <span className="text-muted-foreground-3">{ADMIN_ONLY_HINT}.</span></>
              }
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <div className="inline-flex w-fit rounded-md bg-secondary p-0.5">
                  {HARNESS_ORDER.map((h) => {
                    const active = defaultHarness === h;
                    return (
                      <Pressable
                        key={h}
                        type="button"
                        aria-pressed={active}
                        disabled={!isAdmin}
                        onClick={() => setDefaultHarness(h)}
                        className={cn(
                          "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-default",
                          !isAdmin && !active
                            ? "opacity-50 disabled:opacity-50"
                            : "disabled:opacity-100",
                          active
                            ? "bg-card text-foreground shadow-plate"
                            : "text-muted-foreground-1 hover:text-foreground",
                        )}
                      >
                        <HarnessLogo harness={h} size={13} />
                        <span>{HARNESS_META[h].label}</span>
                      </Pressable>
                    );
                  })}
                </div>
              }
            />
            <SettingsRow
              title="Monogram accent"
              description="Subtle tint applied to the project badge."
              control={
                <div className="flex items-center gap-2">
                  {ACCENT_SWATCHES.map((swatch) => {
                    const selected = color === swatch;
                    return (
                      <Pressable
                        key={swatch || "neutral"}
                        type="button"
                        aria-label={swatch ? `Color ${swatch}` : "Neutral"}
                        aria-pressed={selected}
                        onClick={() => setColor(swatch)}
                        style={swatch ? { backgroundColor: swatch } : undefined}
                        className={cn(
                          "size-5 cursor-pointer rounded-full border-[0.5px] transition-transform outline-none focus-visible:ring-0",
                          !swatch && "bg-secondary",
                          selected
                            ? "scale-110 border-transparent ring-2 ring-foreground/65 ring-offset-2 ring-offset-card"
                            : "border-border-2 hover:scale-105",
                        )}
                      />
                    );
                  })}
                </div>
              }
            />
          </SettingsCard>
        </SettingsSection>

        <SettingsSection
          title="Context & environment"
          description="Instructions and bootstrap commands applied to new threads."
        >
          <SettingsCard>
            <SettingsRow
              title="System instructions"
              description="Optional conventions injected into every thread in this project."
              stacked
              control={
                <Textarea
                  id="proj-instructions"
                  aria-label="System instructions"
                  rows={4}
                  readOnly={!isAdmin}
                  disabled={!isAdmin}
                  value={instructions}
                  onChange={(e) => setInstructions(e.target.value)}
                  placeholder="Optional conventions injected into every thread in this project..."
                />
              }
            />
            <SettingsRow
              title="Setup script"
              description="Optional shell command run when initializing a new worktree."
              stacked
              control={
                <Textarea
                  id="proj-setup"
                  aria-label="Setup script"
                  rows={2}
                  readOnly={!isAdmin}
                  disabled={!isAdmin}
                  value={setupScript}
                  onChange={(e) => setSetupScript(e.target.value)}
                  placeholder="Optional shell command run when initializing a new worktree..."
                  className="font-mono text-caption"
                />
              }
            />
            <div className="flex items-center justify-between gap-3 px-4 py-3">
              {isAdmin ? <span /> : <AdminOnlyNote />}
              <Button variant="plate" type="submit" size="sm" disabled={updateProject.isPending}>
                {updateProject.isPending ? "Saving..." : "Save changes"}
              </Button>
            </div>
          </SettingsCard>
        </SettingsSection>
      </form>

      {(always || madeIt) && (
        <SettingsSection title="Danger zone">
          <SettingsCard>
            <SettingsRow
              title="Delete project"
              description={canDelete ? DELETE_PROJECT_HINT : (
                <div className="grid grid-cols-[minmax(0,1fr)] *:col-start-1 *:row-start-1">
                  <span aria-hidden className="invisible">{DELETE_PROJECT_HINT}</span>
                  {deletionUnknown
                    ? <Skeleton className="my-1 h-3 w-full max-w-80 rounded-[3px]" />
                    : <span>{deletion.data?.reason ?? "Couldn't check whether other people use this project"}.</span>}
                </div>
              )}
              control={
                <Button
                  type="button"
                  variant="destructiveGhost"
                  size="sm"
                  disabled={!canDelete || deleteProject.isPending}
                  onClick={() => {
                    setConfirmDeleteOpen(true);
                    void deletion.refetch();
                  }}
                >
                  Delete project
                </Button>
              }
            />
          </SettingsCard>
        </SettingsSection>
      )}

      <Dialog open={confirmDeleteOpen} onOpenChange={setConfirmDeleteOpen}>
        <DialogContent ref={question} initialFocus={question}>
          <DialogHeader>
            <DialogTitle>Delete {project.name}?</DialogTitle>
            <DialogDescription>
              {whatGoesWithProject(
                deletion.dataUpdatedAt >= askedAt ? deletion.data : undefined,
                cloud?.enabled ? cloud.limits.pausedRetentionSeconds : undefined,
              )}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              disabled={!canDelete || deleteProject.isPending}
              onClick={() => handleDelete()}
            >
              {deleteProject.isPending ? "Deleting…" : "Delete project"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
