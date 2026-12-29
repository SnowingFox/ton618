import * as React from "react";
import { Columns2, FileText, Rows2, WrapText } from "lucide-react";
import { useTargetGit, useThemeStore, useUpdatePreferences, type ThreadFolder } from "@ton618/core";
import { Button, Skeleton } from "@ton618/ui";
import { buildReviewFiles } from "../thread/git-diff-model";
import { DiffPatchViewer } from "../thread/git-diff-patch-viewer";
import { NoFolderState, WorkspaceFilesStateView, refreshInFolder } from "../thread/workspace-files-availability";
import { resolveWorkspaceFilesState } from "../thread/workspace-files-state";
import { DocumentAction, DocumentHeader } from "./document-header";

/** What changed in one file, in a tab of its own. */
export function DiffDocument({ targetId, folder, path, rootName, onFolder, onOpenFile }: {
  targetId?: string;
  folder: ThreadFolder;
  path: string;
  rootName: string;
  onFolder: (folder: string) => void;
  onOpenFile: () => void;
}): React.JSX.Element {
  const git = useTargetGit(targetId, folder.cwd, { threadId: folder.threadId, enabled: Boolean(targetId && folder.cwd) });
  const diffView = useThemeStore((s) => s.diffView);
  const setDiffView = useThemeStore((s) => s.setDiffView);
  const savePreferences = useUpdatePreferences();
  const [wrap, setWrap] = React.useState(true);
  const change = React.useMemo(() => buildReviewFiles(git.data?.files ?? [], git.data?.diffs ?? []).find((f) => f.path === path), [git.data, path]);
  const failed = resolveWorkspaceFilesState({ isCloud: false, error: folder.error ?? (git.data ? null : git.error) });
  const split = diffView === "split";
  const setView = (view: "split" | "unified") => {
    setDiffView(view);
    savePreferences.mutate({ diffView: view });
  };

  let body: React.ReactNode;
  if (failed) body = <WorkspaceFilesStateView subject="Changes" state={failed} onRetry={refreshInFolder(folder, git.refetch)} />;
  else if (folder.byServer && !folder.cwd && !folder.isLoading) body = <NoFolderState folder={folder} />;
  else if (!git.data) {
    body = <div aria-hidden="true" className="flex flex-col gap-2 p-4">{[70, 45, 82, 60, 38].map((w) => <Skeleton key={w} className="h-3.5" style={{ width: `${w}%` }} />)}</div>;
  } else if (!change) {
    body = (
      <div className="flex flex-col items-center gap-2 px-6 py-12 text-center text-caption text-muted-foreground-2">
        No changes left in this file.
        <Button variant="ghost" size="xs" onClick={onOpenFile}>Open file</Button>
      </div>
    );
  } else body = <DiffPatchViewer filePath={path} patch={change.patch} mode={split ? "split" : "unified"} wrap={wrap} />;

  return (
    <div data-slot="diff-document" className="flex min-h-0 flex-1 flex-col">
      <DocumentHeader root={rootName} path={path} onFolder={onFolder}>
        {change && (
          <span className="mr-1 shrink-0 text-[11.5px] tabular-nums"><span className="text-diff-add">+{change.additions}</span> <span className="text-diff-del">−{change.deletions}</span></span>
        )}
        <DocumentAction label={split ? "One column" : "Side by side"} icon={split ? Rows2 : Columns2} onClick={() => setView(split ? "unified" : "split")} />
        <DocumentAction label="Wrap lines" icon={WrapText} active={wrap} onClick={() => setWrap(!wrap)} />
        <DocumentAction label="Open file" icon={FileText} onClick={onOpenFile} />
      </DocumentHeader>
      <div className="min-h-0 flex-1 overflow-auto">{body}</div>
    </div>
  );
}
