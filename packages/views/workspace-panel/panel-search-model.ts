import { previewQueryKeys, queryKeys, safeHttpUrl, type FlowDetail, type IssueDetail, type PullRequestInfo, type SandboxPreview, type Thread, type ThreadDetail, type useCore } from "@ton618/core";
import { parseFlowTabId, parseIssueTabId, parseSideTabId, isDesktopTabId } from "./panel-tab-ids";
import { DOCUMENT_PLACE, parseDocumentTabId } from "./document-tab-ids";
import { parsePreviewTabId } from "./preview-tab-ids";
import { parseShellTabId } from "./shell-tab-ids";
import { deriveShellTabLabel } from "./shell-model";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

export type SearchScope = "all" | "threads" | "views";

export type PanelSearchItem = { key: string; label: string; detail?: string; open: () => void };

export function panelSearchItems({ query, scope, views, prs, threads, threadId, openThread, openUrl }: {
  query: string;
  scope: SearchScope;
  views: readonly PanelSearchItem[];
  prs: readonly PullRequestInfo[];
  threads: readonly Thread[];
  threadId: string;
  openThread: (thread: Thread) => void;
  openUrl: (url: string) => void;
}): PanelSearchItem[] {
  const terms = query.toLowerCase().trim().split(/\s+/);
  const matches = (text: string) => terms.every((term) => text.toLowerCase().includes(term));
  const results: PanelSearchItem[] = [];
  if (scope !== "threads") {
    results.push(...views.filter((v) => matches(`${v.label} ${v.detail ?? ""}`)));
  }
  if (scope === "views") return results;
  if (scope === "all") {
    const seen = new Set<string>();
    for (const pr of prs) {
      const url = safeHttpUrl(pr.url);
      const label = `#${pr.number} ${pr.title || pr.headBranch || "Pull request"}`;
      const detail = pr.fullRepo || pr.repo;
      if (!url || seen.has(url) || !matches(`${label} ${detail ?? ""} ${pr.headBranch ?? ""}`)) continue;
      seen.add(url);
      results.push({ key: `pr:${url}`, label, detail, open: () => openUrl(url) });
    }
  }
  for (const thread of threads) {
    if (thread.id === threadId || thread.archived || !matches(`${thread.code ?? ""} ${thread.title} ${thread.id}`)) continue;
    results.push({ key: `thread:${thread.id}`, label: thread.title || "Untitled thread", detail: thread.code, open: () => openThread(thread) });
  }
  return results;
}

/** Reuse details already fetched for the labels in the strip. No lookups outside this workspace. */
export function dynamicTabLabel(tab: WorkspacePanelTabId, client: ReturnType<typeof useCore>["queryClient"]): string | null {
  const doc = parseDocumentTabId(tab);
  if (doc) return doc.kind === "file" ? doc.path : `${doc.path} (${DOCUMENT_PLACE[doc.kind]})`;
  const issueId = parseIssueTabId(tab);
  if (issueId) {
    const issue = client.getQueryData<IssueDetail>(queryKeys.issues.detail(issueId))?.issue;
    return issue ? `${issue.code} ${issue.title}` : `Issue ${issueId}`;
  }
  const flowId = parseFlowTabId(tab);
  if (flowId) {
    const flow = client.getQueryData<FlowDetail>(queryKeys.flows.detail(flowId))?.flow;
    return flow ? `${flow.code} ${flow.title}` : `Flow ${flowId}`;
  }
  const threadId = parseSideTabId(tab);
  if (threadId) {
    const thread = client.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId))?.thread;
    return thread ? `${thread.code ?? "Thread"} ${thread.title}` : "Side thread";
  }
  const previewId = parsePreviewTabId(tab);
  if (previewId) return client.getQueryData<SandboxPreview>(previewQueryKeys.detail(previewId))?.title || "Preview";
  const shell = parseShellTabId(tab);
  if (shell) return deriveShellTabLabel(shell.instance);
  return isDesktopTabId(tab) ? "Desktop" : null;
}
