import * as React from "react";
import { Folder, FolderGit2 } from "lucide-react";
import { useComposerStore, type Project } from "@galaxia/core";
import { cn } from "@galaxia/ui";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { useNavigation } from "../navigation";

const PINNED_PROJECTS_STORAGE_KEY = "galaxia.projects.pinned";
const PINNED_PROJECTS_EVENT = "galaxia:pinned-projects-changed";

function readPinnedProjects(): string[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(PINNED_PROJECTS_STORAGE_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed)
      ? parsed.filter((v): v is string => typeof v === "string")
      : [];
  } catch {
    return [];
  }
}

/**
 * Persisted set of pinned project IDs synchronized across the sidebar,
 * project hover cards, and `/projects` overview.
 */
export function usePinnedProjects() {
  const [pinnedIds, setPinnedIds] = React.useState<string[]>(readPinnedProjects);

  React.useEffect(() => {
    const sync = () => setPinnedIds(readPinnedProjects());
    window.addEventListener(PINNED_PROJECTS_EVENT, sync);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener(PINNED_PROJECTS_EVENT, sync);
      window.removeEventListener("storage", sync);
    };
  }, []);

  const togglePin = React.useCallback((projectId: string) => {
    const current = readPinnedProjects();
    const exists = current.includes(projectId);
    const next = exists
      ? current.filter((id) => id !== projectId)
      : [projectId, ...current];
    try {
      window.localStorage.setItem(
        PINNED_PROJECTS_STORAGE_KEY,
        JSON.stringify(next),
      );
    } catch {
      // ignore storage quota errors
    }
    setPinnedIds(next);
    window.dispatchEvent(new Event(PINNED_PROJECTS_EVENT));
  }, []);

  const pinnedSet = React.useMemo(() => new Set(pinnedIds), [pinnedIds]);

  return {
    pinnedIds,
    pinnedSet,
    isPinned: (id: string) => pinnedSet.has(id),
    togglePin,
  };
}

/**
 * Hook that pre-binds composer state to a project and opens `/new`. `{ cloud: true }` (or a
 * cloud project, whose targetId is empty) starts it on a new cloud machine instead of the
 * project's device.
 */
export function useLaunchProjectThread(onAfterNavigate?: () => void) {
  const nav = useNavigation();
  const setSelectedProjectId = useComposerStore((s) => s.setSelectedProjectId);
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  const setSelectedBranch = useComposerStore((s) => s.setSelectedBranch);
  const setHarness = useComposerStore((s) => s.setHarness);
  const setModel = useComposerStore((s) => s.setModel);

  return React.useCallback(
    (project: Project, opts?: { cloud?: boolean }) => {
      setSelectedProjectId(project.id);
      setSelectedTargetId(
        opts?.cloud || !project.targetId ? CLOUD_AUTO_TARGET_ID : project.targetId,
      );
      setSelectedBranch(project.defaultBranch ?? null);
      if (project.defaultHarness) {
        setHarness(project.defaultHarness);
      }
      if (project.defaultModelKey && project.defaultRouteId) {
        setModel(project.defaultModelKey, project.defaultRouteId);
      }
      nav.push("/new");
      onAfterNavigate?.();
    },
    [
      nav,
      onAfterNavigate,
      setHarness,
      setModel,
      setSelectedBranch,
      setSelectedProjectId,
      setSelectedTargetId,
    ],
  );
}

export function stripMarkdownInline(raw: string): string {
  return raw
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/[*_`~]/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

export function projectInitial(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "P";
  const first = Array.from(trimmed)[0] ?? "P";
  return first.toUpperCase();
}

export function authorInitials(name: string | undefined): string {
  const parts = (name ?? "").trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  if (parts.length === 1) return parts[0]!.slice(0, 2).toUpperCase();
  return (parts[0]![0]! + parts[parts.length - 1]![0]!).toUpperCase();
}

/** Compact age string for commit rows: `14h`, `55m`, `3d`, `now`. */
export function formatCompactAge(iso: string | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return "now";
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h`;
  const days = Math.floor(hrs / 24);
  if (days < 30) return `${days}d`;
  const months = Math.floor(days / 30);
  if (months < 12) return `${months}mo`;
  return `${Math.floor(months / 12)}y`;
}

/** Readable "Active 55m ago" label for project cards. */
export function formatActiveAgo(iso: string | undefined): string {
  const age = formatCompactAge(iso);
  if (!age) return "";
  if (age === "now") return "Active just now";
  return `Active ${age} ago`;
}

/** Infer Shiki language identifier from a relative file path. */
export function detectCodeLanguage(filePath: string): string | undefined {
  const lower = filePath.toLowerCase();
  const base = lower.split("/").pop() ?? lower;
  if (base === "dockerfile" || base.startsWith("dockerfile.")) return "dockerfile";
  if (base === "makefile") return "bash";
  const ext = base.includes(".") ? base.split(".").pop() : "";
  switch (ext) {
    case "ts":
    case "mts":
    case "cts":
      return "typescript";
    case "tsx":
      return "tsx";
    case "js":
    case "mjs":
    case "cjs":
      return "javascript";
    case "jsx":
      return "jsx";
    case "go":
      return "go";
    case "py":
      return "python";
    case "rs":
      return "rust";
    case "json":
      return "json";
    case "jsonc":
      return "jsonc";
    case "yml":
    case "yaml":
      return "yaml";
    case "toml":
      return "toml";
    case "sql":
      return "sql";
    case "sh":
    case "bash":
    case "zsh":
      return "bash";
    case "md":
    case "mdx":
      return "markdown";
    case "html":
    case "htm":
      return "html";
    case "css":
      return "css";
    case "c":
    case "h":
      return "c";
    case "cc":
    case "cpp":
    case "hpp":
      return "cpp";
    case "java":
      return "java";
    case "rb":
      return "ruby";
    case "kt":
      return "kotlin";
    case "graphql":
    case "gql":
      return "graphql";
    case "diff":
    case "patch":
      return "diff";
    default:
      return undefined;
  }
}

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export interface ProjectMonogramProps {
  name: string;
  color?: string;
  size?: "xs" | "sm" | "md" | "lg";
  className?: string;
}

const MONOGRAM_SIZES: Record<NonNullable<ProjectMonogramProps["size"]>, string> = {
  xs: "size-5 rounded text-[10px]",
  sm: "size-7 rounded-md text-micro",
  md: "size-9 rounded-[var(--radius-card)] text-label",
  lg: "size-12 rounded-xl text-title-sm",
};

/**
 * Rounded-square monogram tile for a project.
 */
export function ProjectMonogram({
  name,
  color,
  size = "md",
  className,
}: ProjectMonogramProps): React.JSX.Element {
  const customStyle = color
    ? {
        backgroundColor: `color-mix(in oklch, ${color} 14%, transparent)`,
        borderColor: `color-mix(in oklch, ${color} 28%, transparent)`,
        color,
      }
    : undefined;

  return (
    <span
      data-slot="project-monogram"
      style={customStyle}
      className={cn(
        "inline-flex shrink-0 items-center justify-center border-[0.5px] border-border-1 bg-secondary/80 font-semibold tracking-tight text-muted-foreground-1 select-none",
        MONOGRAM_SIZES[size],
        className,
      )}
    >
      {projectInitial(name)}
    </span>
  );
}

/**
 * Flat project glyph (TON-161, owner follow-up 2): a plain folder (or repo folder) icon in the
 * project's colour when it has one, muted otherwise. No boxed letter tile.
 */
export function ProjectGlyph({
  project,
  size = 14,
  className,
}: {
  project: Pick<Project, "repoUrl" | "color">;
  size?: number;
  className?: string;
}): React.JSX.Element {
  const Icon = project.repoUrl?.trim() ? FolderGit2 : Folder;
  return (
    <Icon
      aria-hidden="true"
      data-slot="project-glyph"
      strokeWidth={1.75}
      style={{ width: size, height: size, color: project.color || undefined }}
      className={cn("shrink-0", !project.color && "text-muted-foreground-1", className)}
    />
  );
}
