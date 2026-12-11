# Desktop (Electron)

## What it owns

The Electron shell that turns the shared React app into a native desktop client: window lifecycle, native menus and shortcuts, the tabs layer, the preload IPC bridge, auto-updates, and supervision of the local `ton618-server` and `ton618-daemon` processes.

It renders `@ton618/views` inside a sandboxed renderer and owns the desktop-only platform adapter: tab persistence, directory picking, notifications, window chrome reporting and external-link routing.

Packaging lives here too: `electron.vite.config.ts` builds main/preload/renderer, and `electron-builder.yml` declares mac/linux/windows targets publishing to GitHub releases.

## Entry points

- `apps/desktop/src/main/index.ts:418` — `app.whenReady()` registers IPC handlers and the auto-updater,
  starts the local server, installs the menu, then opens the main window.
- `apps/desktop/src/main/index.ts:460` — `serverManager.ensureStarted()` is awaited before first paint,
  so a healthy API is guaranteed (or an error status surfaced) before the renderer loads.
- `apps/desktop/src/main/index.ts:292` — `createMainWindow` builds the `BrowserWindow`, restores saved
  bounds, applies the custom title bar, and installs navigation / window-open guards.
- `apps/desktop/src/preload/index.ts:144` — `contextBridge` exposes `electronAPI` and the typed
  `ton618Desktop` surface; runtime config is fetched synchronously to avoid a flash of defaults.
- `apps/desktop/src/main/ipc-handlers.ts:78` — `registerIpcHandlers` wires dialogs, notifications,
  chrome reporting, daemon and server channels, and returns the cleanup function used on quit.
- `apps/desktop/src/main/server-manager.ts:138` — `ensureStarted` attaches to an already healthy server
  or spawns the `ton618-server` binary and polls `/api/health` until ready.
- `apps/desktop/src/main/daemon-manager.ts:117` — `start` spawns `ton618-daemon --server <ws> --name <host>`
  and streams connection state parsed from its stderr.
- `apps/desktop/src/renderer/src/App.tsx:20` — `MemoryRouter` plus `DesktopNavigationProvider` and
  `DesktopTabStrip` wrap the shared shell; the route is mirrored into the tab store.

## Invariants

- The renderer stays sandboxed: `sandbox: true`, `contextIsolation: true`, `nodeIntegration: false`
  (`index.ts:330`); every privileged action goes through preload IPC, never a direct Node import.
- Window bounds persist to `window-state.json` in `userData`, are debounce-saved on move/resize
  (400ms) and clamped to connected displays so they never restore off-screen (`window-state.ts:105`).
- A spawned server or daemon is always torn down on quit: `SIGTERM`, then `SIGKILL` after the 2s grace
  (`server-manager.ts:11`), with `before-quit` holding the quit until both have stopped (`index.ts:486`).
- The window is created hidden and shown only on `ready-to-show`, after fullscreen or maximized state
  from the saved session has been applied (`index.ts:347`).
- Server management is local-only: a remote `TON618_API_URL` is health-checked but never spawned
  (`server-manager.ts:146`), and a single-instance lock prevents a second app process (`index.ts:408`).

## Sharp edges

- `electron-builder.yml:14` registers the `ton618://` protocol, but main never calls
  `setAsDefaultProtocolClient` and handles neither `open-url` nor `second-instance` argv, so deep links
  are silently dropped even though the OS hands them to the app.
- Startup awaits `ensureStarted()` before creating the window (`index.ts:460`), so a missing binary or
  slow health check delays the UI by up to `STARTUP_WAIT_MS = 5000` (`server-manager.ts:9`); the window
  then opens in an error state with no automatic retry, only a manual `server.restart()` over IPC.
- Binary discovery mixes `__dirname`, `app.getAppPath()` and `process.cwd()` candidates
  (`server-manager.ts:116`), so running `electron-vite dev` from the repo root versus `apps/desktop`
  can fail to find `server/bin`; `TON618_SERVER_BIN` / `TON618_DAEMON_BIN` override the search.
- Update install stops server and daemon (`index.ts:444`) but restarts only the server, and only if it
  was managed before the install (`index.ts:446`); the daemon stays down until the renderer explicitly
  calls `daemon.start`, so a node can look offline after an update until the UI re-requests it.
- WebSocket upgrade requests have their `Origin` header deleted (`index.ts:356`), which keeps localhost
  and `file://` renderers connecting but will break any future server-side origin check.
