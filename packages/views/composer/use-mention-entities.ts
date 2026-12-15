import * as React from "react";
import {
  useCaptains,
  useDevices,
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
import { formatRelativeTime } from "../common/format";
import { formatPRLabel } from "../git/pr-refs";
import { collectThreadTasks, getSubagentDisplayName } from "../thread/transcript-model";
import {
  nameToken,
  splitPath,
  type MentionCategoryId,
  type MentionEntity,
} from "./mention-model";

export interface MentionSources {
  /** The menu is open. */
  open: boolean;
  /** Category drilled into, if any. */
  category: MentionCategoryId | null;
  /** Current text after `@`. */
  query: string;
  threadId?: string | null;
  targetId?: string;
  cwd?: string;
  harness: HarnessId;
}

/**
 * Loads `@` menu entities. A category's data is only fetched while the menu is open and either
 * that category is drilled into or a search is typed, so a bare `@` costs nothing extra.
 */
export function useMentionEntities(src: MentionSources): {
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
  const prs = useThreadPRs(src.threadId ?? undefined, { enabled: Boolean(src.threadId) && want("prs") });
  const skills = useTargetSkills(src.targetId, src.cwd, src.harness, { enabled: Boolean(src.targetId) && want("skills") });
  const machines = useMachines(undefined, { enabled: want("devices"), staleTime: 30_000 });
  const devices = useDevices({ enabled: want("devices"), staleTime: 30_000 });

  // Files: debounce the server search while typing.
  const [fileQuery, setFileQuery] = React.useState(q);
  React.useEffect(() => {
    const id = window.setTimeout(() => setFileQuery(q), 120);
    return () => window.clearTimeout(id);
  }, [q]);
  const files = useTargetFiles(src.targetId, src.cwd, fileQuery || undefined, {
    enabled: Boolean(src.targetId && src.cwd) && want("files"),
    limit: 40,
  });

  // Only while the menu lists subagents: subscribed always, the composer re-rendered and rebuilt
  // every category on each stream event of the open thread (TON-147).
  const wantSubagents = want("subagents");
  const stream = useThreadStreamStore((s) =>
    wantSubagents && src.threadId ? s.threads[src.threadId] : undefined,
  );

  const entities = React.useMemo(() => {
    const out: Partial<Record<MentionCategoryId, MentionEntity[]>> = {};

    out.people = (members.data ?? []).map((m) => ({
      key: `people:${m.userId}`,
      category: "people",
      label: m.name || m.email,
      subtitle: m.email,
      token: nameToken(m.name || m.email.split("@")[0] || "someone"),
      keywords: `${m.email} ${m.githubLogin ?? ""}`,
      attachment: { id: `person:${m.userId}`, kind: "person", name: m.name || m.email, ref: m.email },
      meta: { avatarUrl: m.avatarUrl, name: m.name || m.email },
    }));

    out.captains = (captains.data ?? []).map((c) => ({
      key: `captains:${c.id}`,
      category: "captains",
      label: c.title || "Captain",
      subtitle: [
        `${c.crewCount ?? 0} in crew`,
        c.lastActivityAt ? `active ${formatRelativeTime(c.lastActivityAt)} ago` : "",
      ]
        .filter(Boolean)
        .join(", "),
      token: c.code || nameToken(c.title || "Captain"),
      keywords: `${c.code ?? ""} captain`,
      attachment: { id: `captain:${c.id}`, kind: "captain", name: c.title || "Captain", ref: c.code || c.id },
      meta: { captainId: c.id, avatar: c.captainAvatar, name: c.title || "Captain" },
    }));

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
        attachment: { id: `thread:${t.id}`, kind: "thread", name: t.title || "Untitled thread", ref: t.code || t.id },
        meta: { status: t.status },
      }));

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
          token: label.replace(/\s+/g, ""),
          keywords: `${label} ${pr.headBranch ?? ""} ${pr.number}`,
          attachment: { id: `pr:${pr.url}`, kind: "pr", name: label, ref: pr.url },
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
          attachment: { id: `subagent:${e.task.taskId}`, kind: "subagent", name, ref: e.task.taskId },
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
        attachment: { id: `device:${m.id}`, kind: "device", name: m.name, ref: m.id },
        meta: { cloud: true },
      });
    }
    for (const d of devices.data ?? []) {
      if (d.revokedAt) continue;
      deviceRows.push({
        key: `devices:${d.nodeId}`,
        category: "devices",
        label: d.name || d.hostname,
        subtitle: d.online ? "Online" : d.lastSeenAt ? `Last seen ${formatRelativeTime(d.lastSeenAt)} ago` : "Offline",
        token: nameToken(d.name || d.hostname),
        keywords: `${d.hostname} ${d.os}`,
        attachment: { id: `device:${d.nodeId}`, kind: "device", name: d.name || d.hostname, ref: d.nodeId },
        meta: { cloud: false, online: d.online },
      });
    }
    out.devices = deviceRows;

    out.files = (files.data ?? []).map((f) => {
      const { name, parent } = splitPath(f.path);
      return {
        key: `files:${f.path}`,
        category: "files",
        label: f.isDir ? `${name}/` : name,
        subtitle: parent || undefined,
        token: f.path,
        keywords: f.path,
        attachment: { id: `mention:${f.path}`, kind: "mention", name, path: f.path },
        meta: { isDir: f.isDir, name },
      } satisfies MentionEntity;
    });
    return out;
  }, [members.data, captains.data, threads.data, prs.data, skills.data, stream, machines.data, devices.data, files.data, src.threadId]);

  return {
    entities,
    loading: {
      people: members.isLoading && want("people"),
      captains: captains.isLoading && want("captains"),
      threads: threads.isLoading && want("threads"),
      prs: prs.isLoading && want("prs"),
      skills: skills.isLoading && want("skills"),
      devices: (machines.isLoading || devices.isLoading) && want("devices"),
      files: files.isLoading && want("files"),
    },
  };
}
