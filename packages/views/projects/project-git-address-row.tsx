import * as React from "react";
import { isLocalFolder, useProjectGitAddress, useUpdateProject, type Project } from "@ton618/core";
import { AutoHeight, Button, DotGridLoader, Input, SettingsRow, cn } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import { parseGitHubReturn, stripGitHubReturn } from "../settings/integrations/integrations-model";
import { GitFixButton } from "./git-fix-button";
import { gitAddressView } from "./project-git-address-model";
import { projectNotice, projectNotices } from "./project-notices";

/** "Git address" in the project settings (TON-368): what the cloud clones, whether it can, and why
 * not. It saves on its own, because saving waits for the Git host. */
export function ProjectGitAddressRow({ project }: { project: Project }): React.JSX.Element {
  const saved = project.repoUrl ?? "";
  const state = useProjectGitAddress(project);
  const update = useUpdateProject();
  const [draft, setDraft] = React.useState(saved);
  React.useEffect(() => setDraft(saved), [saved]);

  // Back from GitHub: the row checks again by itself, a problem there is said here.
  const nav = useOptionalNavigation();
  const search = nav?.searchParams.toString() ?? "";
  React.useEffect(() => {
    const back = parseGitHubReturn(search);
    if (!nav || !back) return;
    nav.replace(`${nav.pathname}${stripGitHubReturn(`?${search}`)}`);
    if (back.kind === "error") projectNotice("error", back.message);
    else if (back.kind === "requested") projectNotice("success", "Installation requested. An owner of the organization has to approve it on GitHub.");
  }, [search, nav]);

  const dirtyRef = React.useRef(false);
  dirtyRef.current = draft.trim() !== saved;

  const canEdit = state.data?.canEdit === true; // unknown while loading or after an error
  const view = gitAddressView({ saved, draft, data: state.data, loadError: state.error, saveError: update.error });
  const busy = update.isPending;
  // A folder without a remote has nothing to check, so nothing is said. Every other answer that isn't good is.
  const quiet = isLocalFolder(project) && !state.error && state.data?.check.status === "no_remote" && !state.data.detected; // detected: another of its folders has none
  const save = (address: string) => {
    if (busy) return;
    setDraft(address);
    const notice = projectNotices();
    update.mutate(
      { id: project.id, patch: { repoUrl: address.trim() } },
      {
        onSuccess: (p) => {
          setDraft(p.repoUrl ?? ""); // the saved form, also when that is what the project had
          const note = p.gitCheck?.note ?? (project.onlyUserId && p.repoUrl && !saved ? `${p.name} can run in the cloud now. Still only you can open it` : undefined);
          notice.success(p.repoUrl ? "Git address saved" : "Git address removed", note, note ? 10_000 : undefined);
        },
      },
    );
  };

  // A project only this person sees stays on its device until its remote works. Checking again saves
  // it then, which opens the cloud. It uploads and shares nothing (TON-369).
  const recheck = async () => {
    const { data } = await state.refetch();
    if (project.onlyUserId && !saved && !dirtyRef.current && data?.check.ok && data.detected) save(data.detected);
  };

  return (
    <SettingsRow
      data-slot="project-git-address"
      title="Git address"
      stacked
      control={
        <div className="flex flex-col">
          <div className="flex items-center gap-2">
            <Input
              id="proj-git-address"
              aria-label="Git address"
              aria-describedby="proj-git-address-state"
              value={draft}
              readOnly={!canEdit || busy}
              spellCheck={false}
              autoCapitalize="off"
              autoCorrect="off"
              placeholder="https://github.com/owner/repository.git"
              onChange={(e) => {
                if (update.error) update.reset();
                setDraft(e.target.value);
              }}
              onKeyDown={(e) => {
                if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
                e.preventDefault(); // the page's own form saves the other fields
                if (view.canSave) save(draft);
              }}
              className="font-mono"
            />
            {state.data?.canEdit !== false && (
              <Button type="button" variant="outline" size="sm" disabled={!view.canSave || busy} onClick={() => save(draft)}>
                {busy && <DotGridLoader size={9} label="Checking the address" />}
                {view.clears ? "Remove" : "Save"}
              </Button>
            )}
          </div>
          <AutoHeight id="proj-git-address-state" role="status">
            {(view.line || view.offer) && !(quiet && !dirtyRef.current) && (
              <div className="flex min-h-8 flex-wrap items-center gap-x-2 gap-y-1 pt-2">
                <span className={cn("min-w-0 break-words text-caption", view.problem ? "text-foreground" : "text-muted-foreground-2")}>{view.line}</span>
                <span className="flex items-center gap-1">
                  {view.offer && !busy && (
                    <Button type="button" variant="outline" size="xs" title={view.offer} onClick={() => save(view.offer!)}>
                      Use the folder's remote
                    </Button>
                  )}
                  {view.fix && canEdit && <GitFixButton fix={view.fix} button={view.fixButton} address={view.fixAddress || draft || state.data?.detected} returnTo={`/projects/${project.id}?tab=settings`} />}
                  {view.canRecheck && (
                    <Button type="button" variant="ghost" size="xs" disabled={state.isFetching} onClick={() => void recheck()}>
                      {state.isFetching && <DotGridLoader size={8} label="Checking" />}
                      Check again
                    </Button>
                  )}
                </span>
              </div>
            )}
          </AutoHeight>
        </div>
      }
    />
  );
}
