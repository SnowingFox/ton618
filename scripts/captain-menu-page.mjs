// The real app with invented captains, for the ⋯ menu of a captain and its deletion (TON-498). No live API.
import { LATE_ANSWER } from "./late-answer.mjs";
import { openPage } from "./projects-page-data.mjs";

export async function buildApp() {
  const app = await Bun.build({
    entrypoints: ["./packages/views/web-app.tsx"], target: "browser", format: "esm", define: { "process.env.NODE_ENV": '"production"' },
    plugins: [{ name: "mounted", setup(build) {
      build.onLoad({ filter: /\/views\/web-app\.tsx$/ }, async ({ path }) => ({
        loader: "tsx",
        // window.otherTab: a new router under the app, as when the desktop app shows another tab
        // window.goTo: a link of the app to any address, also one that nothing on the page links to
        contents: (await Bun.file(path).text()).replace("<AppearanceSync />", "<AppearanceSync /><GoTo />").replace("<BrowserRouter>", "<BrowserRouter key={useTab()}>") + '\nimport {useNavigate} from "react-router-dom";function useTab(){const [tab,open]=React.useState(0);window.otherTab=()=>open(tab+1);return tab}function GoTo(){window.goTo=useNavigate();return null}import {createRoot} from "react-dom/client";createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid"/>);',
      }));
    } }],
  });
  if (!app.success) throw new AggregateError(app.logs);
  return LATE_ANSWER + await app.outputs.find((x) => x.path.endsWith(".js")).text();
}

const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const base = { workspaceId: "ws", targetId: "mac", harness: "claude-code", modelKey: "claude-opus-5-5", routeId: "r", effort: "high", cwd: "/Users/lee/dev/storefront", createdByUserId: "u", permissionMode: "default", visibility: "workspace", status: "idle", createdAt: ago(9000), updatedAt: ago(5) };
export const captain = (id, title, minutes, more) => ({ ...base, id, code: `TH-${id.length + minutes}`, title, isCaptain: true, captainKind: "", pinned: false, archived: false, unread: false, crewCount: 0, openCrewCount: 0, needsYou: false, lastActivityAt: ago(minutes), ...more });
export const crew = (id, captainId, status) => ({ ...base, id, title: `Crew ${id}`, captainId, crewOfCaptain: true, status, archived: false, lastActivityAt: ago(3) });

export const CAPTAINS = [
  captain("shop", "Storefront", 2, { needsYou: true, crewCount: 3, openCrewCount: 2, preview: "Checkout is ready to look at" }),
  captain("docs", "Handbook", 50, { preview: "Two pages are left" }),
  captain("ops", "Release desk", 480, { preview: "Nothing to release today" }),
];
export const CREW = [crew("c1", "shop", "running"), crew("c2", "shop", "awaiting_question"), crew("c3", "shop", "idle")];

export function world({ me = "u", role = "member", captains = CAPTAINS, threads = CREW } = {}) {
  const user = { userId: me, name: "Lee Park", kind: "user", role, onboardedAt: ago(9000), activeWorkspaceId: "ws", workspaces: [{ id: "ws", role, name: "Acme", kind: "team" }] };
  const data = {
    "/api/auth/whoami": user, "/api/auth/me": user, "/api/auth/providers": { localMode: false }, "/api/workspaces": user.workspaces,
    "/api/bootstrap": { user: { id: me }, workspace: user.workspaces[0] }, "/api/cloud": { enabled: true, sizes: [], limits: {} },
    "/api/targets": [{ id: "mac", nodeId: "n", kind: "local", status: "online", name: "MacBook Pro" }, { id: "studio", nodeId: "n2", kind: "ssh", status: "online", name: "Studio server" }],
    "/api/workspaces/ws/members": [{ userId: "u", name: "Lee Park", email: "lee@example.com", role: "member" }, { userId: "noa", name: "Noa Weiss", email: "noa@example.com", role: "member" }],
  };
  const refresh = () => {
    const rows = [...captains, ...threads];
    data["/api/captains"] = captains;
    data["/api/threads"] = rows;
    data["/api/fleet/summary"] = { threads: rows.map((t) => ({ threadId: t.id, title: t.title, status: t.status, harness: t.harness, captainId: t.captainId, activeTasksCount: 0, needsAttention: false, liveActive: t.status === "running", lastActivityAt: t.lastActivityAt, totalCostUsd: 0 })), captains, activeTasks: [], totalThreads: rows.length, workingCount: 1, waitingCount: 1, needsAttentionCount: 0, idleCount: 1 };
    for (const t of rows) data[`/api/threads/${t.id}`] = { thread: t, latestSeq: 1, totalTurns: 1, turns: [{ id: `turn-${t.id}`, threadId: t.id, userMessage: `Hello ${t.title}`, senderUserId: "u", harness: t.harness, modelKey: t.modelKey, routeId: t.routeId, status: "completed", startedAt: ago(60), completedAt: ago(59) }], blocks: [] };
  };
  refresh();
  for (const { id } of captains) {
    Object.assign(data, {
      [`/api/captains/${id}/crew`]: threads.filter((t) => t.captainId === id),
      [`/api/captains/${id}/memory`]: { entries: [], counts: { active: 0 } },
      [`/api/drive/${id}/summary`]: { fileCount: 0, folderCount: 0, recent: [] },
      [`/api/bots/${id}/integrations`]: { providers: [] },
      [`/api/bots/${id}/prs`]: { pullRequests: [] },
    });
  }
  return {
    data,
    remove(id) {
      delete data[`/api/threads/${id}`];
      captains = captains.filter((c) => c.id !== id);
      threads = threads.filter((t) => t.captainId !== id);
      refresh();
    },
    patch(id, change) {
      captains = captains.map((c) => (c.id === id ? { ...c, ...change } : c));
      threads = threads.map((t) => (t.id === id ? { ...t, ...change } : t));
      refresh();
      return [...captains, ...threads].find((t) => t.id === id);
    },
  };
}

/** Opens the app at `path`. `onDelete` decides about a deletion; without it, the captain goes. `onPatch` can refuse a change. `waiting`: messages that an archived thread, or the crew of a captain that ends, had not read. */
export async function openApp(browser, { script, css, path = "/captains/shop", server = world(), onDelete, onPatch, waiting = 0, sockets, ...page } = {}) {
  const calls = [];
  const opened = await openPage(browser, { script, css, path, data: server.data, sockets, ...page, onRequest: async ({ method, path: url, body }) => {
    const [, , root, id, action] = url.split("/");
    if (method === "DELETE") {
      calls.push(`DELETE ${url}`);
      const answer = await onDelete?.(id);
      if (answer) return answer;
      server.remove(id);
      return waiting ? { status: 200, json: { undeliveredMessages: waiting } } : { status: 204 };
    }
    if (method === "PATCH" && (root === "threads" || root === "captains" || root === "bots")) {
      calls.push(`PATCH ${JSON.stringify(body)}`);
      const refused = onPatch?.(id);
      if (refused) return refused;
      return { json: { ...server.patch(id, body), ...(waiting && (body.archived || body.isCaptain === false) ? { undeliveredMessages: waiting } : {}) } };
    }
    if (method === "POST" && (action === "unread" || action === "read")) {
      calls.push(action);
      server.patch(id, { unread: action === "unread" });
      return { json: { id, unread: action === "unread" } };
    }
    if (root === "threads" && !action && !server.data[url]) return { status: 404, json: { code: "not_found", message: "thread not found" } };
    if (/\/(git|context|prs|status)$/.test(url) && !server.data[url]) return { status: 404, json: { code: "not_found", message: "Not available" } };
    return undefined;
  } });
  return { ...opened, calls, server };
}

export const rowOf = (page, title) => page.locator('[data-slot="sidebar-captains"] [class*="group/captain"]').filter({ hasText: title });
export const buttonOf = (page, title) => page.getByRole("button", { name: `Actions for ${title}`, exact: true });
export const menuOf = (page) => page.locator('[data-slot="thread-actions-menu"]');
/** The rows of the open menu, as a person reads them. */
export const menuRows = (page) => menuOf(page).locator('[role="menuitem"]').allInnerTexts().then((rows) => rows.map((r) => r.replace(/\s+/g, " ").trim()));
