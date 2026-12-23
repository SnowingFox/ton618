import type { MemberProject, Project } from "@ton618/core";
import { compareProjectsStable } from "../shell/sidebar-grouping";
import { projectLocations, projectSourceLabel } from "./new-project-model";

export interface ProjectStats {
  threadCount: number;
  workingCount: number;
  lastActivityAt: string;
}

export function buildStats(projects: readonly Project[], threads: readonly { projectId?: string; archived?: boolean; status: string; lastActivityAt: string }[]) {
  const stats = new Map<string, ProjectStats>();
  for (const p of projects) stats.set(p.id, { threadCount: 0, workingCount: 0, lastActivityAt: p.updatedAt });
  for (const t of threads) {
    if (t.archived || !t.projectId) continue;
    const s = stats.get(t.projectId);
    if (!s) continue;
    s.threadCount += 1;
    if (t.status === "running") s.workingCount += 1;
    if ((Date.parse(t.lastActivityAt) || 0) > (Date.parse(s.lastActivityAt) || 0)) s.lastActivityAt = t.lastActivityAt;
  }
  return stats;
}

/** Pinned first, then the stable sidebar order (sortOrder, then creation). */
export function orderProjects(projects: readonly Project[], pinned: ReadonlySet<string>): Project[] {
  return [...projects].sort((a, b) => {
    const ap = pinned.has(a.id);
    const bp = pinned.has(b.id);
    if (ap !== bp) return ap ? -1 : 1;
    return compareProjectsStable(a, b);
  });
}

const includes = (q: string, ...terms: (string | undefined)[]): boolean =>
  terms.join("\n").toLowerCase().includes(q.trim().toLowerCase());

export function matchesProject(p: Project, q: string, targetName: (id: string) => string | undefined): boolean {
  return includes(
    q,
    p.name,
    p.description,
    p.repoUrl,
    p.cwd,
    ...projectLocations(p).flatMap((l) => [l.path, targetName(l.targetId)]),
    ...(p.folders ?? []).flatMap((f) => [f.name, ...f.paths.map((x) => x.path)]),
  );
}

export const matchesMemberProject = (p: MemberProject, q: string): boolean =>
  includes(q, p.name, p.person.name, p.repoUrl, p.machine);

/** Where the code comes from: "acme/web", "Folder", "3 folders", "acme/web + 2 folders" (TON-194). */
export function projectSourceText(project: Pick<Project, "repoUrl" | "folders">): string {
  const src = projectSourceLabel(project);
  const extra = (project.folders ?? []).filter((f) => !f.primary).length;
  if (extra === 0) return src.text;
  return src.kind === "folder" ? `${extra + 1} folders` : `${src.text} + ${extra} ${extra === 1 ? "folder" : "folders"}`;
}

export const PROJECT_SCOPES = ["All", "Your projects", "Workspace", "Members"] as const;
export type ProjectListScope = (typeof PROJECT_SCOPES)[number];

export interface ProjectSections {
  yours: Project[];
  workspace: Project[];
  members: MemberProject[];
}

/** The page's sections. A project of one person that the list holds is always the caller's own. */
export function projectSections(projects: readonly Project[], members: readonly MemberProject[], scope: ProjectListScope): ProjectSections {
  const shows = (s: ProjectListScope) => scope === "All" || scope === s;
  return {
    yours: shows("Your projects") ? projects.filter((p) => p.onlyUserId) : [],
    workspace: shows("Workspace") ? projects.filter((p) => !p.onlyUserId) : [],
    members: shows("Members") ? [...members] : [],
  };
}
