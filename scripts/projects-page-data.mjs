// Invented projects, people and computers for the Projects page in a real browser (TON-408).
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const anywhere = { anyDevice: true, cloud: true, machines: true };
const own = (name) => ({ anyDevice: true, cloud: true, machines: false, why: `${name} is only yours` });
const onlyOn = (name, id) => ({ anyDevice: false, devices: [id], cloud: false, machines: false, why: `${name} runs only on its device until its Git address works. Check it again in the project's settings` });
const project = (id, name, more) => ({
  id, name, targetId: "", cwd: "", createdAt: ago(60 * 24 * 30), updatedAt: ago(60 * 24 * 3), sortOrder: 1, machineCheckoutPath: `/workspace/${name}`,
  runsOn: anywhere, locations: [], folders: [], ...more,
});
const on = (targetId, path) => ({ targetId, cwd: path, locations: [{ targetId, path, primary: true }] });

export const PEOPLE = [
  { userId: "u", name: "Lee Park", role: "owner" },
  { userId: "noa", name: "Noa Weiss", role: "member" },
  { userId: "sam", name: "Sam Ortiz", role: "member" },
];
export const TARGETS = [
  { id: "mac", nodeId: "n-mac", kind: "local", status: "online", name: "MacBook Pro", defaultCwd: "/Users/lee", isDefault: true },
  { id: "studio", nodeId: "n-studio", kind: "ssh", status: "online", name: "Studio server", defaultCwd: "/home/studio" },
  { id: "mini", nodeId: "n-mini", kind: "local", status: "offline", name: "Mac mini", defaultCwd: "/Users/lee" },
];
export const PROJECTS = [
  project("notes", "Reading notes", { ...on("mac", "/Users/lee/notes"), onlyUserId: "u", runsOn: onlyOn("Reading notes", "mac"), sortOrder: 1, updatedAt: ago(50) }),
  project("site", "Portfolio site", { ...on("mac", "/Users/lee/dev/site"), onlyUserId: "u", repoUrl: "https://github.com/leepark/site.git", defaultBranch: "main", runsOn: own("Portfolio site"), shareable: true, sortOrder: 2,
    locations: [{ targetId: "mac", path: "/Users/lee/dev/site", primary: true }, { targetId: "mini", path: "/Users/lee/dev/site", primary: false }] }),
  project("web", "Storefront", { ...on("studio", "/home/studio/storefront"), repoUrl: "https://github.com/acme/storefront.git", defaultBranch: "main", sortOrder: 3,
    folders: [{ id: "a", name: "storefront", primary: true, paths: [] }, { id: "b", name: "design tokens", primary: false, paths: [] }] }),
  project("api", "Orders API", { repoUrl: "https://github.com/acme/orders-api.git", defaultBranch: "main", sortOrder: 4 }),
  project("docs", "Handbook", { repoUrl: "https://github.com/acme/handbook.git", defaultBranch: "main", sortOrder: 5 }),
];
export const MEMBER_PROJECTS = [
  { id: "m1", name: "Weekend game", person: { userId: "noa", name: "Noa Weiss" }, machine: "Noa's laptop", lastUsedAt: ago(35) },
  { id: "m2", name: "Checkout spike", person: { userId: "sam", name: "Sam Ortiz" }, repoUrl: "https://github.com/samortiz/checkout-spike.git", machine: "", lastUsedAt: ago(60 * 26) },
];
const thread = (id, projectId, status, minutes) => ({ id, projectId, status, title: id, archived: false, lastActivityAt: ago(minutes) });
export const THREADS = [
  thread("t1", "web", "running", 1), thread("t2", "web", "running", 2), thread("t3", "web", "idle", 90),
  thread("t4", "api", "idle", 200), thread("t5", "site", "idle", 60 * 20), thread("t6", "notes", "idle", 50),
];
export const DEVICES = [
  { nodeId: "n-mac", name: "MacBook Pro", hostname: "lee-mbp", os: "darwin", arch: "arm64", version: "0.2.8", kind: "device", access: "personal", ownerUserId: "u", online: true },
  { nodeId: "n-mini", name: "Mac mini", hostname: "mini", os: "darwin", arch: "arm64", version: "0.2.8", kind: "device", access: "personal", ownerUserId: "u", online: false, lastSeenAt: ago(300) },
  { nodeId: "n-studio", name: "Studio server", hostname: "studio", os: "linux", arch: "amd64", kind: "ssh", access: "shared", ownerUserId: "noa", online: true, ssh: { host: "studio.example.com", user: "dev" } },
];

/** GitHub, connected, with some repositories. */
export const GITHUB = { appConfigured: true, account: { login: "leepark", connected: true }, installations: [{ id: 1, account: "leepark", accountType: "User" }], needsUserAuth: false, canManage: false };
const REPOS = [["acme/storefront", 120], ["acme/first", 60 * 5], ["leepark/site", 60 * 30], ["acme/orders-api", 60 * 24 * 9]].map(([fullName, minutes]) => {
  const [owner, name] = fullName.split("/");
  return { owner, name, fullName, cloneUrl: `https://github.com/${fullName}.git`, defaultBranch: "main", updatedAt: ago(minutes), private: true };
});

/** What the server answers. `role` is the viewer's; an empty workspace has no projects. */
export function answers({ role = "member", empty = false, projects = PROJECTS, check } = {}) {
  return {
    "/api/auth/me": { userId: "u", name: "Lee Park", kind: "user", role, activeWorkspaceId: "ws" },
    "/api/bootstrap": { workspace: { id: "ws", name: "Acme", allowPrivateThreads: true, defaultThreadVisibility: "workspace" }, user: { id: "u" } },
    "/api/workspaces/ws/members": PEOPLE,
    "/api/projects": empty ? [] : projects,
    "/api/projects/members": empty ? [] : MEMBER_PROJECTS,
    "/api/projects/check-folder": check ?? { onlyYou: false, detected: "https://github.com/acme/storefront.git", check: { ok: true, status: "ok", message: "" } },
    "/api/threads": THREADS,
    "/api/targets": TARGETS,
    "/api/devices": DEVICES,
    "/api/nodes": DEVICES.map((d) => ({ id: d.nodeId, kind: "device", status: d.online ? "online" : "offline", name: d.name })),
    "/api/cloud": { enabled: true, running: 0, provider: { available: true }, limits: { pausedRetentionSeconds: 7 * 86400 } },
    "/api/machines/config": { enabled: true },
    "/api/targets/mac/dirs": ["storefront", "notes", "design"].map((name) => ({ path: `/Users/lee/${name}`, name, isGitRepo: name !== "design", branch: "main" })),
    "/api/targets/mini/dirs": [],
    "/api/targets/mac/branches": { current: "main", defaultBranch: "main", branches: ["main"] },
    "/api/integrations/github": GITHUB,
    "/api/integrations/github/repos": REPOS,
  };
}

/** Opens a page of the fixture on these answers. */
export async function openPage(browser, { script, css, path = "/projects", dark = false, width = 1440, height = 900, data = answers(), scale = 1, onRequest, sockets, touch = width < 640 } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width, height }, deviceScaleFactor: scale, hasTouch: touch, reducedMotion: "reduce" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [], sent = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await context.routeWebSocket("**/*", (socket) => (sockets ? sockets.push(socket) : socket.close()));
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (url.pathname === path.split("?")[0]) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    const body = request.method() === "GET" ? undefined : request.postDataJSON();
    if (body !== undefined) sent.push({ method: request.method(), path: url.pathname, body });
    const special = await onRequest?.({ method: request.method(), path: url.pathname, body });
    if (special) return route.fulfill(special);
    if (url.pathname === "/api/projects/scoped") return route.fulfill({ status: 201, json: { ...project("new", body.name, { onlyUserId: body.scope === "personal" ? "u" : undefined }) } });
    return route.fulfill({ json: data[url.pathname] ?? [] });
  });
  await page.goto(`https://fixture.invalid${path}`);
  return { page, errors, sent, close: () => context.close() };
}
