import * as React from "react";
import { Search } from "lucide-react";
import { Button, DotGridLoader, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { PaletteInput, ROW, SkeletonRows, useCursor, useScrollActive } from "./new-project-palette";
import { NewProjectFooter, TAB_BODY, TabAction, useSkeletonCount } from "./new-project-tabs";

export interface Repository {
  /** "acme/web" */
  fullName: string;
  name: string;
  owner: string;
  cloneUrl: string;
  defaultBranch?: string;
  updatedAt?: string;
}

/** The repositories of a code provider: find one, say who it is for, create. The same for every provider. */
export function RepositoryTab({ icon, repositories, loading, failed, onRetry, action, find, scope, pending, blocked, onCreate }: {
  icon: React.ReactNode;
  repositories: readonly Repository[];
  loading: boolean;
  failed?: boolean;
  onRetry?: () => void;
  /** What the person has to do first. Then it is all that stands there. */
  action?: { label: string; run: () => void; pending?: boolean };
  /** Reads an address or a full name that was typed or pasted. */
  find?: (typed: string) => Repository | null;
  scope: React.ReactNode;
  pending: boolean;
  /** There is no place for a new project now. */
  blocked?: boolean;
  onCreate: (repository: Repository) => void;
}): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const rows = React.useMemo(() => {
    const typed = find?.(query);
    const words = (typed?.fullName ?? query).trim().toLowerCase();
    const listed = repositories.filter((r) => r.fullName.toLowerCase().includes(words));
    const known = typed && listed.some((r) => r.fullName.toLowerCase() === words);
    return [...(typed && !known ? [typed] : []), ...listed.slice(0, 200)];
  }, [repositories, query, find]);
  const cursor = useCursor(rows.length, query);
  const listRef = React.useRef<HTMLDivElement>(null);
  useScrollActive(listRef, cursor.active);
  const skeletons = useSkeletonCount(!loading && !failed && !action, rows.length);
  if (action) {
    return (
      <TabAction>
        <Button variant="primary" size="sm" disabled={action.pending} onClick={action.run}>
          {icon} {action.label}
        </Button>
      </TabAction>
    );
  }
  const picked = loading ? undefined : rows[cursor.active];
  const create = () => picked && !pending && !blocked && onCreate(picked);
  return (
    <>
      <PaletteInput
        bare
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        readOnly={pending}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") cursor.move(e.key === "ArrowDown" ? 1 : -1);
          else if (e.key === "Enter" && !e.nativeEvent.isComposing) create();
          else return;
          e.preventDefault();
        }}
        placeholder="Search repositories"
        aria-label="Search repositories"
      />
      <div ref={listRef} role="listbox" aria-label="Repositories" className={TAB_BODY}>
        {loading ? (
          <SkeletonRows count={skeletons} />
        ) : failed ? (
          <div className="flex flex-1 items-center justify-center">
            <Button variant="outline" size="sm" onClick={onRetry}>Try again</Button>
          </div>
        ) : rows.length === 0 ? (
          <p className="px-3 py-4 text-caption text-muted-foreground-2">No repositories</p>
        ) : (
          rows.map((repo, i) => (
            <div
              key={repo.fullName}
              role="option"
              aria-selected={cursor.active === i}
              data-index={i}
              onClick={() => !pending && cursor.setActive(i)}
              className={cn(ROW, "shrink-0", cursor.active === i ? "bg-popover-hover" : "hover:bg-row-hover")}
            >
              <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-2 [&_svg]:size-3.5">{icon}</span>
              <span className="min-w-0 flex-1 truncate text-foreground">{repo.fullName}</span>
              <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{formatRelativeTime(repo.updatedAt)}</span>
            </div>
          ))
        )}
      </div>
      <NewProjectFooter scope={scope}>
        <Button variant="primary" size="sm" disabled={!picked || pending || blocked} onClick={create}>
          {pending && <DotGridLoader size={9} label="Creating project" />}
          Create
        </Button>
      </NewProjectFooter>
    </>
  );
}
