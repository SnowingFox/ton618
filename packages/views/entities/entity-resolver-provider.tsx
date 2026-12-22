import * as React from "react";
import {
  useBotPRs,
  useFleetSummary,
  useIssues,
  useProjectPRs,
  useProjects,
  useTargets,
  useThreadPRs,
  useThreads,
  type ExecutionTarget,
  type FleetThreadStatus,
  type Issue,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import {
  MarkdownEntityResolverProvider,
  type MarkdownEntityResolver,
  type ParsedEntityRef,
} from "@ton618/ui";
import { threadRoutePath, useOptionalNavigation } from "../navigation";
import { useIsMobile } from "../composer/use-is-mobile";
import { openCrewBeside, opensBesideCaptain } from "./open-crew-beside";
import {
  IssueEntityChip,
  PREntityChip,
  ThreadEntityChip,
  type IssueAssigneeInfo,
} from "./entity-chips";

export interface ThreadEntityResolverProviderProps {
  projectId?: string;
  captainId?: string;
  threadId?: string;
  repoPRs?: readonly PullRequestInfo[];
  onSelectIssue?: (issue: Issue) => void;
  children: React.ReactNode;
}

type ThreadEntry = Thread | FleetThreadStatus;

function entryThreadId(entry: ThreadEntry): string {
  return "threadId" in entry ? entry.threadId : entry.id;
}

function entryIsCaptain(entry: ThreadEntry): boolean {
  return "isCaptain" in entry ? Boolean(entry.isCaptain) : false;
}

function shortRepoFromFull(fullRepo: string | undefined): string | undefined {
  if (!fullRepo) return undefined;
  const slash = fullRepo.lastIndexOf("/");
  return slash >= 0 && slash < fullRepo.length - 1
    ? fullRepo.slice(slash + 1)
    : fullRepo;
}

export interface EntityLookupMaps {
  issuesByCode: Map<string, Issue>;
  issuesByThreadId: Map<string, Issue[]>;
  threadsByCode: Map<string, ThreadEntry>;
  threadsById: Map<string, ThreadEntry>;
  threadsByIdPrefix: Map<string, ThreadEntry | null>;
  allThreads: ThreadEntry[];
  prsByKey: Map<string, PullRequestInfo>;
  prsByNumber: Map<number, PullRequestInfo>;
  projectsById: Map<string, Project>;
  targetsById: Map<string, ExecutionTarget>;
}

export function buildEntityLookupMaps({
  projectIssues,
  workspaceIssues,
  threads,
  fleetThreads,
  captains,
  prs,
  projects,
  targets,
}: {
  projectIssues?: readonly Issue[];
  workspaceIssues?: readonly Issue[];
  threads?: readonly Thread[];
  fleetThreads?: readonly FleetThreadStatus[];
  captains?: readonly Thread[];
  prs?: readonly PullRequestInfo[];
  projects?: readonly Project[];
  targets?: readonly ExecutionTarget[];
}): EntityLookupMaps {
  const issuesByCode = new Map<string, Issue>();
  const issuesById = new Map<string, Issue>();

  // Workspace issues first, then project-scoped issues take precedence on code collisions.
  for (const issue of workspaceIssues ?? []) {
    if (issue.code) issuesByCode.set(issue.code.trim().toUpperCase(), issue);
    issuesById.set(issue.id, issue);
  }
  for (const issue of projectIssues ?? []) {
    if (issue.code) issuesByCode.set(issue.code.trim().toUpperCase(), issue);
    issuesById.set(issue.id, issue);
  }

  const issuesByThreadId = new Map<string, Issue[]>();
  const addIssueToThread = (tid: string, issue: Issue) => {
    let list = issuesByThreadId.get(tid);
    if (!list) {
      list = [];
      issuesByThreadId.set(tid, list);
    }
    if (!list.some((existing) => existing.id === issue.id)) {
      list.push(issue);
    }
  };
  for (const issue of issuesById.values()) {
    if (issue.assignedThreadId) {
      addIssueToThread(issue.assignedThreadId, issue);
    }
    for (const link of issue.links ?? []) {
      if (link.kind === "thread" && link.threadId) {
        addIssueToThread(link.threadId, issue);
      }
    }
  }

  // Merge threads, live fleet statuses, and captain cards into a unified index.
  const mergedById = new Map<string, ThreadEntry>();
  const fleetById = new Map<string, FleetThreadStatus>();
  for (const ft of fleetThreads ?? []) {
    fleetById.set(ft.threadId, ft);
    mergedById.set(ft.threadId, ft);
  }
  for (const t of threads ?? []) {
    const live = fleetById.get(t.id);
    mergedById.set(
      t.id,
      live
        ? {
            ...t,
            status: live.status,
            code: t.code || live.code,
          }
        : t,
    );
  }
  for (const cap of captains ?? []) {
    const live = fleetById.get(cap.id);
    mergedById.set(cap.id, {
      ...cap,
      isCaptain: true,
      status: live?.status ?? cap.status,
      code: cap.code || live?.code,
    });
  }

  const threadsByCode = new Map<string, ThreadEntry>();
  const threadsById = new Map<string, ThreadEntry>();
  const threadsByIdPrefix = new Map<string, ThreadEntry | null>();
  const allThreads = Array.from(mergedById.values());

  for (const entry of allThreads) {
    const id = entryThreadId(entry);
    const idLower = id.toLowerCase();
    threadsById.set(id, entry);
    threadsById.set(idLower, entry);
    if (entry.code?.trim()) {
      threadsByCode.set(entry.code.trim().toUpperCase(), entry);
    }
    const maxLen = Math.min(12, idLower.length);
    for (let len = 6; len <= maxLen; len += 1) {
      const prefix = idLower.slice(0, len);
      const existing = threadsByIdPrefix.get(prefix);
      if (existing === undefined) {
        threadsByIdPrefix.set(prefix, entry);
      } else if (existing !== null && entryThreadId(existing) !== id) {
        threadsByIdPrefix.set(prefix, null);
      }
    }
  }

  const prsByKey = new Map<string, PullRequestInfo>();
  const prsByNumber = new Map<number, PullRequestInfo>();
  for (const pr of prs ?? []) {
    if (!pr || !pr.number) continue;
    if (pr.fullRepo) {
      prsByKey.set(`${pr.fullRepo.toLowerCase()}#${pr.number}`, pr);
    }
    const shortRepo = pr.repo || shortRepoFromFull(pr.fullRepo);
    if (shortRepo) {
      const shortKey = `${shortRepo.toLowerCase()}#${pr.number}`;
      if (!prsByKey.has(shortKey)) {
        prsByKey.set(shortKey, pr);
      }
    }
    if (!prsByNumber.has(pr.number)) {
      prsByNumber.set(pr.number, pr);
    }
  }

  const projectsById = new Map<string, Project>();
  for (const project of projects ?? []) {
    projectsById.set(project.id, project);
  }

  const targetsById = new Map<string, ExecutionTarget>();
  for (const target of targets ?? []) {
    targetsById.set(target.id, target);
  }

  return {
    issuesByCode,
    issuesByThreadId,
    threadsByCode,
    threadsById,
    threadsByIdPrefix,
    allThreads,
    prsByKey,
    prsByNumber,
    projectsById,
    targetsById,
  };
}

export function lookupThreadRef(
  maps: EntityLookupMaps,
  rawId: string,
): ThreadEntry | null {
  const trimmed = rawId.trim();
  if (!trimmed) return null;

  const byCode = maps.threadsByCode.get(trimmed.toUpperCase());
  if (byCode) return byCode;

  const byExact =
    maps.threadsById.get(trimmed) ?? maps.threadsById.get(trimmed.toLowerCase());
  if (byExact) return byExact;

  const lower = trimmed.toLowerCase();
  if (lower.length < 4) return null;

  if (lower.length >= 6 && lower.length <= 12) {
    const byPrefix = maps.threadsByIdPrefix.get(lower);
    if (byPrefix) return byPrefix;
    if (byPrefix === null) return null;
  }

  let matched: ThreadEntry | null = null;
  for (const candidate of maps.allThreads) {
    if (entryThreadId(candidate).toLowerCase().startsWith(lower)) {
      if (matched) return null; // Ambiguous prefix
      matched = candidate;
    }
  }
  return matched;
}

export function lookupPullRequestRef(
  maps: EntityLookupMaps,
  ref: ParsedEntityRef,
): PullRequestInfo | null {
  if (ref.number === undefined) return null;

  if (ref.owner && ref.repo) {
    const fullKey = `${ref.owner}/${ref.repo}#${ref.number}`.toLowerCase();
    const byFull = maps.prsByKey.get(fullKey);
    if (byFull) return byFull;

    const shortKey = `${ref.repo}#${ref.number}`.toLowerCase();
    const byShort = maps.prsByKey.get(shortKey);
    if (
      byShort &&
      (!byShort.fullRepo ||
        byShort.fullRepo.toLowerCase() ===
          `${ref.owner}/${ref.repo}`.toLowerCase())
    ) {
      return byShort;
    }

    if (ref.url) {
      return {
        number: ref.number,
        repo: ref.repo,
        fullRepo: `${ref.owner}/${ref.repo}`,
        url: ref.url,
        state: "open",
      };
    }
    return null;
  }

  if (ref.repo) {
    return maps.prsByKey.get(`${ref.repo}#${ref.number}`.toLowerCase()) ?? null;
  }

  // Standalone `#N` only resolves when present in `prsByNumber`.
  return maps.prsByNumber.get(ref.number) ?? null;
}

export function resolveIssueAssignee(
  maps: EntityLookupMaps,
  issue: Issue,
): IssueAssigneeInfo | undefined {
  if (issue.assignedThreadId) {
    const assigned = maps.threadsById.get(issue.assignedThreadId);
    if (assigned) {
      const id = entryThreadId(assigned);
      const isCaptain = entryIsCaptain(assigned);
      return {
        id,
        name:
          assigned.title?.trim() ||
          assigned.code?.trim() ||
          (id.length > 8 ? id.slice(0, 8) : id),
        isCaptain,
        avatar: "captainAvatar" in assigned ? assigned.captainAvatar : undefined,
        code: assigned.code,
      };
    }
  }
  if (issue.captainId) {
    const captain = maps.threadsById.get(issue.captainId);
    if (captain) {
      return {
        id: entryThreadId(captain),
        name: captain.title?.trim() || captain.code?.trim() || "Captain",
        isCaptain: true,
        avatar: "captainAvatar" in captain ? captain.captainAvatar : undefined,
        code: captain.code,
      };
    }
  }
  return undefined;
}

/**
 * Resolves inline markdown entity references (issues, threads, pull requests)
 * against live workspace caches and renders interactive chips with hover cards.
 */
export function ThreadEntityResolverProvider({
  projectId,
  captainId,
  threadId,
  repoPRs,
  onSelectIssue,
  children,
}: ThreadEntityResolverProviderProps): React.JSX.Element {
  const nav = useOptionalNavigation();

  const projectIssuesQuery = useIssues(
    projectId ? { projectId } : undefined,
    { staleTime: 30_000 },
  );
  const workspaceIssuesQuery = useIssues(undefined, {
    enabled: Boolean(projectId),
    staleTime: 30_000,
  });
  const threadsQuery = useThreads(
    { archived: false, limit: 200 },
    { staleTime: 30_000 },
  );
  const fleetQuery = useFleetSummary({ staleTime: 10_000 });
  const projectsQuery = useProjects({ staleTime: 60_000 });
  const targetsQuery = useTargets({ staleTime: 60_000 });

  const threadPRsQuery = useThreadPRs(threadId, {
    enabled: Boolean(threadId && repoPRs === undefined),
  });
  const projectPRsQuery = useProjectPRs(projectId, {
    enabled: Boolean(projectId && repoPRs === undefined && !threadId),
  });
  const botPRsQuery = useBotPRs(captainId, {
    enabled: Boolean(captainId && repoPRs === undefined && !threadId && !projectId),
  });

  const combinedPRs = React.useMemo<readonly PullRequestInfo[]>(() => {
    if (repoPRs !== undefined) return repoPRs;
    const list: PullRequestInfo[] = [];
    if (threadPRsQuery.data?.branchPr) list.push(threadPRsQuery.data.branchPr);
    if (threadPRsQuery.data?.pullRequests) list.push(...threadPRsQuery.data.pullRequests);
    if (projectPRsQuery.data?.pullRequests) list.push(...projectPRsQuery.data.pullRequests);
    if (botPRsQuery.data?.pullRequests) list.push(...botPRsQuery.data.pullRequests);
    return list;
  }, [
    repoPRs,
    threadPRsQuery.data,
    projectPRsQuery.data,
    botPRsQuery.data,
  ]);

  const maps = React.useMemo(
    () =>
      buildEntityLookupMaps({
        projectIssues: projectIssuesQuery.data,
        workspaceIssues: workspaceIssuesQuery.data,
        threads: threadsQuery.data,
        fleetThreads: fleetQuery.data?.threads,
        captains: fleetQuery.data?.captains,
        prs: combinedPRs,
        projects: projectsQuery.data,
        targets: targetsQuery.data,
      }),
    [
      projectIssuesQuery.data,
      workspaceIssuesQuery.data,
      threadsQuery.data,
      fleetQuery.data?.threads,
      fleetQuery.data?.captains,
      combinedPRs,
      projectsQuery.data,
      targetsQuery.data,
    ],
  );

  // Keep callback identity stable even when callers pass inline handlers.
  const onSelectIssueRef = React.useRef(onSelectIssue);
  onSelectIssueRef.current = onSelectIssue;
  const hasOnSelectIssue = Boolean(onSelectIssue);
  const stableSelectIssue = React.useMemo(
    () =>
      hasOnSelectIssue
        ? (issue: Issue) => {
            onSelectIssueRef.current?.(issue);
          }
        : undefined,
    [hasOnSelectIssue],
  );

  const resolveThreadCode = React.useCallback(
    (tid: string) => maps.threadsById.get(tid)?.code,
    [maps],
  );

  const isPhone = useIsMobile();
  const handleNavigateThread = React.useCallback(
    (tid: string, isCaptainHint?: boolean) => {
      if (!nav) return;
      const entry = maps.threadsById.get(tid);
      if (captainId && opensBesideCaptain({ pageThreadId: threadId, captainId, threadCaptainId: entry?.captainId, isPhone })) {
        openCrewBeside(captainId, tid);
        return;
      }
      const isCaptain =
        isCaptainHint !== undefined
          ? isCaptainHint
          : entry
            ? entryIsCaptain(entry)
            : false;
      const captainKind =
        entry && "captainKind" in entry ? entry.captainKind : undefined;
      nav.push(threadRoutePath({ id: tid, isCaptain, captainKind }));
    },
    [maps, nav, isPhone, threadId, captainId],
  );

  const resolveEntity = React.useCallback<MarkdownEntityResolver>(
    (ref) => {
      if (ref.kind === "issue") {
        const issue = maps.issuesByCode.get(ref.id.trim().toUpperCase());
        if (!issue) return null;
        return (
          <IssueEntityChip
            issue={issue}
            assignee={resolveIssueAssignee(maps, issue)}
            onSelectIssue={stableSelectIssue}
            onNavigateThread={handleNavigateThread}
            resolveThreadCode={resolveThreadCode}
          />
        );
      }

      if (ref.kind === "thread") {
        const entry = lookupThreadRef(maps, ref.id);
        if (!entry) return null;
        const id = entryThreadId(entry);
        const projectName = entry.projectId
          ? maps.projectsById.get(entry.projectId)?.name
          : undefined;
        const target = entry.targetId
          ? maps.targetsById.get(entry.targetId)
          : undefined;
        const linkedIssues = maps.issuesByThreadId.get(id);
        const codeLabel =
          entry.code?.trim() ||
          (/^TH-\d+$/i.test(ref.id) ? ref.id.toUpperCase() : undefined);

        return (
          <ThreadEntityChip
            thread={entry}
            codeLabel={codeLabel}
            issues={linkedIssues}
            projectName={projectName}
            target={target}
            onNavigateThread={handleNavigateThread}
            onSelectIssue={stableSelectIssue}
          />
        );
      }

      if (ref.kind === "pr") {
        const pr = lookupPullRequestRef(maps, ref);
        if (!pr) return null;
        return <PREntityChip pr={pr} />;
      }

      return null;
    },
    [maps, stableSelectIssue, handleNavigateThread, resolveThreadCode],
  );

  return (
    <MarkdownEntityResolverProvider resolveEntity={resolveEntity}>
      {children}
    </MarkdownEntityResolverProvider>
  );
}
