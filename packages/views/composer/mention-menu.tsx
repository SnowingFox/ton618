import * as React from "react";
import {
  ChevronRight,
  CircleDot,
  Cloud,
  Crown,
  FileText,
  GitPullRequest,
  ListTree,
  Laptop,
  MessageSquare,
  Sparkles,
  Users,
} from "lucide-react";
import {
  Button, FolderTypeIcon, Skeleton, cn } from "@ton618/ui";
import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { CaptainAvatar } from "../captains/captain-avatar";
import { fileIconForName } from "../thread/file-workspace";
import { ThreadGlyph } from "../entities/thread-glyph";
import { IssueStatusGlyph } from "../entities/entity-chips";
import {
  MENTION_CATEGORIES,
  type MentionCategoryId,
  type MentionEntity,
  type MentionRow,
} from "./mention-model";

const CATEGORY_ICONS: Record<MentionCategoryId, React.ComponentType<{ className?: string; strokeWidth?: number }>> = {
  people: Users,
  captains: Crown,
  threads: MessageSquare,
  issues: CircleDot,
  prs: GitPullRequest,
  skills: Sparkles,
  subagents: ListTree,
  devices: Laptop,
  files: FileText,
};

function CategoryIcon({ id }: { id: MentionCategoryId }): React.JSX.Element {
  const Icon = CATEGORY_ICONS[id];
  return <Icon strokeWidth={1.6} className="size-3.5 shrink-0 text-muted-foreground-1" />;
}

function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "?";
  return (words.length === 1 ? words[0]!.slice(0, 1) : `${words[0]![0]}${words[1]![0]}`).toUpperCase();
}

function EntityIcon({ entity }: { entity: MentionEntity }): React.JSX.Element {
  const meta = entity.meta ?? {};
  switch (entity.category) {
    case "people": {
      const url = typeof meta.avatarUrl === "string" ? meta.avatarUrl : undefined;
      return url ? (
        <img src={url} alt="" className="size-4 shrink-0 rounded-full object-cover" />
      ) : (
        <span className="grid size-4 shrink-0 place-items-center rounded-full bg-secondary text-[8px] font-semibold text-muted-foreground-1">
          {initials(String(meta.name ?? entity.label))}
        </span>
      );
    }
    case "captains":
      return (
        <CaptainAvatar
          avatar={meta.avatar as CaptainAvatarValue | undefined}
          name={String(meta.name ?? entity.label)}
          seed={String(meta.captainId ?? entity.key)}
          size={16}
        />
      );
    case "files":
      return meta.isDir ? (
        <FolderTypeIcon className="size-4" />
      ) : (
        <span className="inline-flex size-4 shrink-0 items-center justify-center [&_svg]:size-4">
          {fileIconForName(String(meta.name ?? entity.label))}
        </span>
      );
    case "threads":
      return (
        <ThreadGlyph
          threadId={entity.key.startsWith("threads:") ? entity.key.slice("threads:".length) : undefined}
          status={typeof meta.status === "string" ? meta.status : undefined}
          size={16}
          className="text-muted-foreground-1"
        />
      );
    case "issues":
      return (
        <span className="inline-flex size-4 shrink-0 items-center justify-center">
          <IssueStatusGlyph status={typeof meta.status === "string" ? meta.status : "todo"} size={14} />
        </span>
      );
    case "devices": {
      const Icon = meta.cloud ? Cloud : Laptop;
      return <Icon strokeWidth={1.75} className="size-4 shrink-0 text-muted-foreground-1" />;
    }
    case "prs":
      return (
        <GitPullRequest
          strokeWidth={1.75}
          className={cn(
            "size-4 shrink-0",
            meta.state === "merged"
              ? "text-purple-600 dark:text-purple-400"
              : meta.state === "closed"
                ? "text-destructive"
                : meta.state === "draft"
                  ? "text-muted-foreground-2"
                  : "text-success",
          )}
        />
      );
    default:
      return <CategoryIcon id={entity.category} />;
  }
}

export interface MentionMenuProps {
  rows: readonly MentionRow[];
  /** Category drilled into (shows a back header), or null at the root. */
  category: MentionCategoryId | null;
  highlighted: number;
  loading: boolean;
  onHighlight: (index: number) => void;
  onSelectRow: (row: MentionRow) => void;
  onBack: () => void;
}

/** Categorized `@` menu above the composer: categories, a drilled-in list, or a global search. */
export function MentionMenu({
  rows,
  category,
  highlighted,
  loading,
  onHighlight,
  onSelectRow,
  onBack,
}: MentionMenuProps): React.JSX.Element {
  const listRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-mention-idx="${highlighted}"]`);
    el?.scrollIntoView({ block: "nearest" });
  }, [highlighted]);
  const current = category ? MENTION_CATEGORIES.find((c) => c.id === category) : undefined;

  return (
    <div
      data-slot="composer-mention-menu"
      className="absolute right-0 bottom-full left-0 z-30 mb-2 flex max-h-[min(420px,55vh)] flex-col overflow-hidden rounded-[var(--radius-overlay)] border-[0.5px] border-[var(--card-hairline)] bg-popover flat-overlay sm:right-auto sm:w-[360px]"
    >
      {current && (
        <Button variant="ghost"
          type="button"
          onMouseDown={(e) => {
            e.preventDefault();
            onBack();
          }}
          className="flex h-8 shrink-0 cursor-pointer items-center gap-1.5 border-b-[0.5px] border-border-1 px-3 text-left text-micro font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          <ChevronRight className="size-3 rotate-180" />
          <span>{current.label}</span>
        </Button>
      )}
      <div ref={listRef} role="listbox" className="no-scrollbar min-h-0 flex-1 overflow-y-auto p-1">
        {rows.map((row, idx) => {
          const active = idx === highlighted;
          const header =
            row.kind === "entity" && row.section && (idx === 0 || rows[idx - 1]?.kind !== "entity" || (rows[idx - 1] as { section?: string }).section !== row.section)
              ? row.section
              : row.kind === "category" && idx > 0 && rows[idx - 1]?.kind === "entity" && (rows[idx - 1] as { section?: string }).section
                ? "divider"
                : null;
          const rowKey = row.kind === "category" ? `cat:${row.category.id}` : row.entity.key;
          const common = {
            type: "button" as const,
            role: "option",
            "aria-selected": active,
            "data-mention-idx": idx,
            onMouseEnter: () => onHighlight(idx),
            onMouseDown: (e: React.MouseEvent) => {
              e.preventDefault();
              onSelectRow(row);
            },
            className: cn(
              "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left outline-none transition-colors",
              active ? "bg-popover-hover" : "",
            ),
          };
          const headerNode =
            header === "divider" ? (
              <div key={`hdr-${idx}`} className="mx-2 my-1 h-px bg-border-1" />
            ) : header ? (
              <div key={`hdr-${idx}`} className="px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground-3">
                {header}
              </div>
            ) : null;
          if (row.kind === "category") {
            return (
              <React.Fragment key={rowKey}>
              {headerNode}
              <Button variant="ghost" {...common}>
                <CategoryIcon id={row.category.id} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-[13px] leading-[18px] text-foreground">{row.category.label}</span>
                  <span className="truncate text-[12px] leading-4 text-muted-foreground-2">{row.category.description}</span>
                </span>
                <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
              </Button>
              </React.Fragment>
            );
          }
          const e = row.entity;
          return (
            <React.Fragment key={rowKey}>
            {headerNode}
            <Button variant="ghost" {...common}>
              <EntityIcon entity={e} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-[13px] leading-[18px] text-foreground">{e.label}</span>
                {e.subtitle && <span className="truncate text-[12px] leading-4 text-muted-foreground-2">{e.subtitle}</span>}
              </span>
            </Button>
            </React.Fragment>
          );
        })}
        {loading && (
          <div className="flex flex-col gap-0.5" aria-hidden="true">
            {Array.from({ length: rows.length > 0 ? 1 : 3 }, (_, i) => (
              <div key={i} className="flex items-center gap-2.5 px-2 py-1.5">
                <Skeleton className="size-5 shrink-0 rounded-full" />
                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <Skeleton className="h-3 w-32 rounded-[3px]" />
                  <Skeleton className="h-2.5 w-48 rounded-[3px]" />
                </div>
              </div>
            ))}
          </div>
        )}
        {!loading && rows.length === 0 && (
          <p className="px-2 py-3 text-caption text-muted-foreground-3">
            {category ? `No ${current?.label.toLowerCase() ?? "matches"} found.` : "No matches."}
          </p>
        )}
      </div>
    </div>
  );
}
