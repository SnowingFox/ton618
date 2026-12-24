import * as React from "react";
import {
  useCaptains,
  useDevices,
  useIssues,
  useMachines,
  useThreadPRs,
  useThreadStreamStore,
  useThreads,
  useTargetFiles,
  useTargetSkills,
  useWorkspaceMembers,
  useWorkspaceStore,
  useAuthMe,
  type HarnessId,
} from "@ton618/core";
import { resolveWorkspaceFilesState } from "../thread/workspace-files-state";
import { formatRelativeTime, formatRelativeTimeAgo } from "../common/format";
import { formatPRLabel } from "../git/pr-refs";
import { collectThreadTasks, getSubagentDisplayName } from "../thread/transcript-model";
import {
  nameToken,
  splitPath,
  type MentionCategoryId,
  type MentionEntity,
} from "./mention-model";
import { mentionSlug, prNumberFromUrl } from "./mention-tokens";

/** "now", "5m ago" or a date, to stand after "active" or "Last seen". */
export function sinceLabel(iso: string): string {
  return formatRelativeTimeAgo(iso).replace("just now", "now");
}

export interface MentionSources {
  /** The menu is open. */
  open: boolean;
  /** Category drilled into, if any. */
  category: MentionCategoryId | null;
  /** Current text after `@`. */
  query: string;
  threadId?: string | null;
  targetId?: string;
  fileTargetId?: string;
  /** null: the thread's folder isn't known, so its files and skills aren't asked for. */
  cwd?: string | null;
  harness: HarnessId;
}

/**
 * Loads `@` menu entities. A category's data is only fetched while the menu is open and either
 * that category is drilled into or a search is typed, so a bare `@` costs nothing extra.
 */
export function useMentionEntities(src: MentionSources): {
  fileNotice?: string;
  entities: Partial<Record<MentionCategoryId, MentionEntity[]>>;
  loading: Partial<Record<MentionCategoryId, boolean>>;
} {
  const q = src.query.trim();
  const want = (c: MentionCategoryId) => src.open && (src.category === c || (src.category === null && q.length > 0));

  const workspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const me = useAuthMe({ enabled: want("people") });
  const wsId = workspaceId || me.data?.activeWorkspaceId || me.data?.workspaceId || undefined;
  const members = useWorkspaceMembers(wsId, { enabled: want("people"), staleTime: 60_000 });
  const captains = useCaptains({ enabled: want("captains"), staleTime: 30_000 });
  const threads = useThreads({ archived: false, limit: 200 }, { enabled: want("threads"), staleTime: 30_000 });
  const issues = useIssues({ status: "open", limit: 200 }, { enabled: want("issues"), staleTime: 30_000 });
  const prs = useThreadPRs(src.threadId ?? undefined, { enabled: Boolean(src.threadId) && want("prs") });
  const skills = useTargetSkills(src.targetId, src.cwd ?? undefined, src.harness, { enabled: Boolean(src.targetId) && src.cwd !== null && want("skills") });
  const machines = useMachines(undefined, { enabled: want("devices"), staleTime: 30_000 });
  const devices = useDevices({ enabled: want("devices"), staleTime: 30_000 });

  // Files: debounce the server search while typing.
  const [fileQuery, setFileQuery] = React.useState(q);
  React.useEffect(() => {
    const id = window.setTimeout(() => setFileQuery(q), 120);
    return () => window.clearTimeout(id);
  }, [q]);
  const files = useTargetFiles(src.fileTargetId, src.cwd ?? undefined, fileQuery || undefined, {
    enabled: Boolean(src.fileTargetId && src.cwd) && want("files") && fileQuery === q,
    threadId: src.threadId ?? undefined,
    retry: false,
    staleTime: 0,
    limit: 40,
  });

  const failure = resolveWorkspaceFilesState({ isCloud: false, error: files.error });
  const fileNotice = !want("files") ? undefined
    : !src.fileTargetId || !src.cwd ? "Workspace not ready."
    : failure?.kind === "asleep" ? "Workspace asleep. Send a message to wake it."
    : failure?.kind === "offline" ? "Your device is offline."
    : failure?.kind === "missing" ? "Workspace not ready."
    : failure ? "Couldn't load files. Reopen to retry." : undefined;

  // Only while the menu lists subagents: subscribed always, the composer re-rendered and rebuilt
  // every category on each stream event of the open thread (TON-147).
  const wantSubagents = want("subagents");
  const stream = useThreadStreamStore((s) =>
    wantSubagents && src.threadId ? s.threads[src.threadId] : undefined,
  );

  const entities = React.useMemo(() => {
    const out: Partial<Record<MentionCategoryId, MentionEntity[]>> = {};

    out.people = (members.data ?? []).map((m) => {
      // A short handle: GitHub login, else the email's local part, else the name.
      const handle = m.githubLogin || m.email.split("@")[0] || mentionSlug(m.name) || "someone";
      return {
        key: `people:${m.userId}`,
        category: "people",
        label: m.name || m.email,
        subtitle: m.email,
        token: handle,
        keywords: `${m.email} ${m.githubLogin ?? ""}`,
        attachment: {
          id: `person:${m.userId}`,
          kind: "person",
          name: m.name || m.email,
          ref: m.email,
          token: `person:${handle}`,
        },
        meta: { avatarUrl: m.avatarUrl, name: m.name || m.email },
      } satisfies MentionEntity;
    });

    // A captain is named by its slug (`@captain:ton618`), falling back to its code: also when
    // two captains share a slug, so a token always names one captain.
    const slugCount = new Map<string, number>();
    for (const c of captains.data ?? []) {
      const slug = mentionSlug(c.title || "");
      if (slug) slugCount.set(slug, (slugCount.get(slug) ?? 0) + 1);
    }
    out.captains = (captains.data ?? []).map((c) => {
      const slug = mentionSlug(c.title || "");
      const handle = (slug && slugCount.get(slug) === 1 ? slug : "") || c.code || c.id.slice(0, 8);
      return {
        key: `captains:${c.id}`,
        category: "captains",
        label: c.title || "Captain",
        subtitle: [
          `${c.crewCount ?? 0} in crew`,
          c.lastActivityAt ? `active ${sinceLabel(c.lastActivityAt)}` : "",
        ]
          .filter(Boolean)
          .join(", "),
        token: handle,
        keywords: `${c.code ?? ""} captain`,
        attachment: {
          id: `captain:${c.id}`,
          kind: "captain",
          name: c.title || "Captain",
          ref: c.code || c.id,
          token: `captain:${handle}`,
        },
        meta: { captainId: c.id, avatar: c.captainAvatar, name: c.title || "Captain" },
      } satisfies MentionEntity;
    });

    out.threads = (threads.data ?? [])
      .filter((t) => !t.isCaptain && t.id !== src.threadId)
      .map((t) => ({
        key: `threads:${t.id}`,
        category: "threads",
        label: t.title || "Untitled thread",
        subtitle: [t.code, t.status === "running" ? "running" : t.lastActivityAt ? formatRelativeTime(t.lastActivityAt) : ""]
          .filter(Boolean)
          .join(" · "),
        token: t.code || t.id.slice(0, 8),
        keywords: `${t.code ?? ""} ${t.branch ?? ""}`,
        attachment: {
          id: `thread:${t.id}`,
          kind: "thread",
          name: t.title || "Untitled thread",
          ref: t.code || t.id,
          token: `thread:${t.code || t.id.slice(0, 8)}`,
        },
        meta: { status: t.status },
      }) satisfies MentionEntity);

    out.issues = (issues.data ?? []).map((iss) => ({
      key: `issues:${iss.id}`,
      category: "issues",
      label: iss.title || iss.code,
      subtitle: [iss.code, iss.status.replace(/_/g, " ")].filter(Boolean).join(" · "),
      token: iss.code,
      keywords: iss.code,
      attachment: {
        id: `issue:${iss.id}`,
        kind: "issue",
        name: iss.title || iss.code,
        ref: iss.code,
        token: `issue:${iss.code}`,
      },
      meta: { status: iss.status },
    }) satisfies MentionEntity);

    const prList = [...(prs.data?.branchPr ? [prs.data.branchPr] : []), ...(prs.data?.pullRequests ?? [])];
    const seenPr = new Set<string>();
    out.prs = prList
      .filter((pr) => (seenPr.has(pr.url) ? false : (seenPr.add(pr.url), true)))
      .map((pr) => {
        const label = formatPRLabel(pr, false);
        return {
          key: `prs:${pr.url}`,
          category: "prs",
          label: pr.title || label,
          subtitle: `${label} · ${pr.isDraft ? "draft" : pr.state}`,
          token: String(pr.number ?? prNumberFromUrl(pr.url) ?? label.replace(/\s+/g, "")),
          keywords: `${label} ${pr.headBranch ?? ""} ${pr.number}`,
          attachment: {
            id: `pr:${pr.url}`,
            kind: "pr",
            name: label,
            ref: pr.url,
            token: `pr:${pr.number ?? prNumberFromUrl(pr.url) ?? label.replace(/\s+/g, "")}`,
          },
          meta: { state: pr.isDraft ? "draft" : pr.state },
        } satisfies MentionEntity;
      });

    out.skills = (skills.data ?? []).map((sk) => ({
      key: `skills:${sk.name}`,
      category: "skills",
      label: sk.name,
      subtitle: sk.description,
      token: sk.name,
      attachment: { id: `skill:${sk.name}`, kind: "skill", name: sk.name, path: sk.path },
    }));

    out.subagents = collectThreadTasks(stream)
      .filter((e) => e.task.kind === "subagent")
      .map((e, idx) => {
        const name = getSubagentDisplayName(e.task, idx);
        return {
          key: `subagents:${e.task.taskId}`,
          category: "subagents",
          label: name,
          subtitle: e.task.status,
          token: nameToken(name),
          attachment: {
            id: `subagent:${e.task.taskId}`,
            kind: "subagent",
            name,
            ref: e.task.taskId,
            token: `subagent:${mentionSlug(name) || e.task.taskId}`,
          },
          meta: { status: e.task.status },
        } satisfies MentionEntity;
      });

    const deviceRows: MentionEntity[] = [];
    for (const m of machines.data ?? []) {
      deviceRows.push({
        key: `devices:${m.id}`,
        category: "devices",
        label: m.name,
        subtitle: `Cloud · ${m.displayStatus ?? m.state}`,
        token: nameToken(m.name),
        keywords: "cloud machine",
        attachment: { id: `device:${m.id}`, kind: "device", name: m.name, ref: m.id, token: `device:${mentionSlug(m.name) || m.id}` },
        meta: { cloud: true },
      });
    }
    for (const d of devices.data ?? []) {
      if (d.revokedAt) continue;
      deviceRows.push({
        key: `devices:${d.nodeId}`,
        category: "devices",
        label: d.name || d.hostname,
        subtitle: d.online ? "Online" : d.lastSeenAt ? `Last seen ${sinceLabel(d.lastSeenAt)}` : "Offline",
        token: nameToken(d.name || d.hostname),
        keywords: `${d.hostname} ${d.os}`,
        attachment: {
          id: `device:${d.nodeId}`,
          kind: "device",
          name: d.name || d.hostname,
          ref: d.nodeId,
          token: `device:${mentionSlug(d.name || d.hostname) || d.nodeId}`,
        },
        meta: { cloud: false, online: d.online },
      });
    }
    out.devices = deviceRows;

    out.files = (fileNotice || fileQuery !== q ? [] : files.data ?? []).map((f) => {
      const { name, parent } = splitPath(f.path);
      return {
        key: `files:${f.path}`,
        category: "files",
        label: f.isDir ? `${name}/` : name,
        subtitle: parent || undefined,
        token: f.path,
        keywords: f.path,
        attachment: { id: `mention:${f.path}`, kind: "mention", name, path: f.path, token: `file:${f.path}` },
        meta: { isDir: f.isDir, name },
      } satisfies MentionEntity;
    });
    return out;
  }, [members.data, captains.data, threads.data, issues.data, prs.data, skills.data, stream, machines.data, devices.data, files.data, fileNotice, fileQuery, q, src.threadId]);

  return {
    entities,
    fileNotice,
    loading: {
      people: members.isLoading && want("people"),
      captains: captains.isLoading && want("captains"),
      threads: threads.isLoading && want("threads"),
      issues: issues.isLoading && want("issues"),
      prs: prs.isLoading && want("prs"),
      skills: skills.isLoading && want("skills"),
      devices: (machines.isLoading || devices.isLoading) && want("devices"),
      files: (fileQuery !== q || files.isLoading) && want("files"),
    },
  };
}
