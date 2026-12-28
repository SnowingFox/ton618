import * as React from "react";
import {
  clearDevToolRequests,
  forceMockEmail,
  queryKeys,
  useAuthMe,
  useAuthProviders,
  useCore,
  useDevAuthDeleteMockData,
  useDevAuthLogin,
  useDevAuthLogoutAllMock,
  useDevAuthResetOnboarding,
  useDevPersonas,
  useDevToolRequests,
  useHealth,
  useLogout,
  useWorkspaceStore,
  type AuthMe,
  type DevMockProvider,
  type DevPersona,
  type DevToolRequestRecord,
} from "@ton618/core";
import { TOTAL_STEPS } from "../onboarding/onboarding-model";
import { DevButton, Folder, MockTag, Note, Row, Status, useCopied } from "./controls";
import type { DevToolPage, DevToolPlatform } from "./types";

const timeFormat = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

const muted = (text: string) => <span className="tdt-muted">{text}</span>;

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// ---------------------------------------------------------------------------
// App
// ---------------------------------------------------------------------------

export function AppFolder({ platform }: { platform: DevToolPlatform }): React.JSX.Element {
  const health = useHealth({ retry: false, staleTime: 30_000 });
  const providers = useAuthProviders({ retry: false });
  const p = providers.data;
  const mode = p ? (p.localMode ? "local (owner, no sign-in)" : "jwt (sign-in required)") : null;
  return (
    <Folder title="App" trailing={platform.kind}>
      <Row label="Platform">{platform.kind}</Row>
      <Row label="Build" title={platform.build}>
        {platform.build}
      </Row>
      <Row label="Server">
        {health.data?.version ?? (health.isError ? muted("unreachable") : muted("…"))}
      </Row>
      <Row label="API" copy={platform.apiBaseUrl || undefined} wrap>
        {platform.apiBaseUrl || muted("same origin")}
      </Row>
      <Row label="Auth mode">{mode ?? (providers.isError ? muted("unknown") : muted("…"))}</Row>
      <Row label="Dev auth">
        {p ? (
          p.devAuth ? (
            <Status tone="on">enabled</Status>
          ) : (
            <Status>off</Status>
          )
        ) : (
          muted("…")
        )}
      </Row>
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

function subscribeToViewport(onChange: () => void) {
  window.addEventListener("resize", onChange);
  return () => window.removeEventListener("resize", onChange);
}

function viewportSnapshot(): string {
  return `${window.innerWidth}×${window.innerHeight} @${window.devicePixelRatio || 1}x`;
}

function useViewport(): string {
  return React.useSyncExternalStore(subscribeToViewport, viewportSnapshot, () => "");
}

export function routePath(route: string): string {
  const end = route.search(/[?#]/);
  return end === -1 ? route : route.slice(0, end);
}

export function PageFolder({ page }: { page: DevToolPage }): React.JSX.Element {
  const viewport = useViewport();
  return (
    <Folder title="Page" trailing={routePath(page.route)}>
      <Row label="Route" copy={page.route} wrap>
        {page.route}
      </Row>
      <Row label="URL" copy={page.url} wrap>
        {page.url}
      </Row>
      <Row label="Viewport">{viewport}</Row>
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Session
// ---------------------------------------------------------------------------

/** Which provider the session came from: the first mock_* / real identity. */
export function sessionProvider(me: AuthMe | undefined): string | null {
  const ids = me?.identities ?? [];
  return ids[0] ?? null;
}

export function SessionFolder({ page }: { page: DevToolPage }): React.JSX.Element {
  const me = useAuthMe({ retry: false });
  const csrf = useWorkspaceStore((s) => s.csrfToken);
  const activeWs = useWorkspaceStore((s) => s.activeWorkspaceId);
  const logout = useLogout();
  const { queryClient } = useCore();
  const data = me.data;
  const signedOut = !data && me.isError;
  const workspace = data?.workspaces?.find((w) => w.id === (data.activeWorkspaceId || activeWs));
  const trailing = data?.isMock ? (
    <MockTag />
  ) : data?.signedIn ? (
    "signed in"
  ) : data?.kind === "local_owner" ? (
    "local owner"
  ) : signedOut ? (
    "signed out"
  ) : (
    "…"
  );

  return (
    <Folder title="Session" trailing={trailing}>
      {data ? (
        <>
          <Row label="Kind">{data.kind}</Row>
          <Row label="User" title={data.userId} copy={data.userId || undefined}>
            {data.name || muted("(no name)")}
          </Row>
          <Row label="Email" title={data.email} copy={data.email || undefined}>
            {data.email || muted("—")}
          </Row>
          <Row label="Provider">{sessionProvider(data) ?? muted("—")}</Row>
          <Row label="Mock">{data.isMock ? <MockTag>MOCK SESSION</MockTag> : muted("no")}</Row>
          <Row label="Workspace" title={workspace?.id ?? data.activeWorkspaceId} copy={workspace?.id ?? data.activeWorkspaceId}>
            {workspace ? `${workspace.name} (${workspace.kind ?? "?"})` : data.activeWorkspaceId || muted("—")}
          </Row>
          <Row label="Role">{data.role ?? muted("—")}</Row>
          <Row label="Onboarded">{data.onboardedAt ? timeFormat.format(new Date(data.onboardedAt)) : muted("not yet")}</Row>
          <Row label="Invites">
            <span className="tdt-num">{data.pendingInvitationsCount ?? 0}</span>
          </Row>
          <Row label="CSRF">{csrf ? "present" : muted("none")}</Row>
        </>
      ) : signedOut ? (
        <Note>No session ({errorText(me.error)}).</Note>
      ) : (
        <Note>Checking session…</Note>
      )}
      {data?.signedIn ? (
        <div className="tdt-buttons">
          <DevButton
            disabled={logout.isPending}
            onClick={() =>
              logout.mutate(undefined, {
                onSuccess: () => {
                  queryClient.removeQueries({ queryKey: queryKeys.auth.me() });
                  page.navigate("/signin");
                },
              })
            }
          >
            {logout.isPending ? "Signing out…" : "Sign out"}
          </DevButton>
        </div>
      ) : null}
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Mock sign-in
// ---------------------------------------------------------------------------

const PROVIDERS: Array<{ id: DevMockProvider; label: string }> = [
  { id: "github", label: "GitHub" },
  { id: "google", label: "Google" },
  { id: "email", label: "Email" },
];

/** Where to go after a mock sign-in: the auth gate decides invitations/onboarding from there. */
export function mockLandingRoute(persona: Pick<DevPersona, "onboarded" | "invited"> | null, onboarded: boolean): string {
  if (persona?.invited) return "/invitations";
  return (persona ? persona.onboarded : onboarded) ? "/new" : "/onboarding";
}

export function MockSignInFolder({ page }: { page: DevToolPage }): React.JSX.Element | null {
  const providers = useAuthProviders({ retry: false });
  const enabled = providers.data?.devAuth === true;
  const personas = useDevPersonas(enabled);
  const login = useDevAuthLogin();
  const resetOnboarding = useDevAuthResetOnboarding();
  const deleteMock = useDevAuthDeleteMockData();
  const logoutAll = useDevAuthLogoutAllMock();
  const me = useAuthMe({ retry: false, enabled });

  const [provider, setProvider] = React.useState<DevMockProvider>("github");
  const [name, setName] = React.useState("");
  const [email, setEmail] = React.useState("");
  const [fresh, setFresh] = React.useState(false);
  const [onboarded, setOnboarded] = React.useState(false);
  const [message, setMessage] = React.useState<{ text: string; bad?: boolean } | null>(null);

  if (!enabled) {
    return (
      <Folder title="Mock sign-in" trailing="off">
        <Note>
          Developer mock sign-in is off on this server. Run <code>make dev-mock</code> and{" "}
          <code>make dev-mock-web</code> (TON618_DEV_AUTH=1, separate :8628 server and ton618_dev database).
        </Note>
      </Folder>
    );
  }

  const busy = login.isPending || resetOnboarding.isPending || deleteMock.isPending || logoutAll.isPending;
  const preview = forceMockEmail(email, name);

  const signIn = (input: Parameters<typeof login.mutate>[0], persona: DevPersona | null) => {
    setMessage(null);
    login.mutate(input, {
      onSuccess: (res) => {
        setMessage({ text: `Signed in as ${res.user.email}` });
        page.navigate(mockLandingRoute(persona, input.onboarded ?? false));
      },
      onError: (err) => setMessage({ text: errorText(err), bad: true }),
    });
  };

  return (
    <Folder title="Mock sign-in" trailing="on">
      {personas.isError ? <Note tone="bad">{errorText(personas.error)}</Note> : null}
      <div className="tdt-buttons" style={{ flexDirection: "column" }}>
        {(personas.data?.personas ?? []).map((p) => (
          <DevButton
            key={p.id}
            className="tdt-persona"
            disabled={busy}
            testId={`devtool-persona-${p.id}`}
            title={`${p.email} · ${p.description}`}
            onClick={() => signIn({ persona: p.id, fresh }, p)}
          >
            <span>Sign in as {p.label}</span>
            <span className="tdt-persona-provider">{p.provider}</span>
            <span className="tdt-persona-desc">{p.description}</span>
          </DevButton>
        ))}
        {personas.isLoading ? <Note>Loading personas…</Note> : null}
      </div>

      <div className="tdt-buttons" role="tablist" aria-label="Mock provider">
        {PROVIDERS.map((p) => (
          <DevButton key={p.id} active={provider === p.id} onClick={() => setProvider(p.id)}>
            {p.label}
          </DevButton>
        ))}
      </div>
      <div className="tdt-row">
        <span className="tdt-label">Name</span>
        <input
          className="tdt-input"
          value={name}
          placeholder="Ada Lovelace"
          spellCheck={false}
          aria-label="Mock user name"
          onChange={(e) => setName(e.target.value)}
        />
      </div>
      <div className="tdt-row">
        <span className="tdt-label">Email</span>
        <input
          className="tdt-input"
          value={email}
          placeholder="ada"
          spellCheck={false}
          autoComplete="off"
          aria-label="Mock user email"
          onChange={(e) => setEmail(e.target.value)}
        />
      </div>
      <Row label="Becomes" title="Mock users always live in the reserved @mock.ton618.test domain">
        {preview}
      </Row>
      <label className="tdt-check">
        <input type="checkbox" checked={fresh} onChange={(e) => setFresh(e.target.checked)} />
        Fresh user (new account every time)
      </label>
      <label className="tdt-check">
        <input type="checkbox" checked={onboarded} onChange={(e) => setOnboarded(e.target.checked)} />
        Already onboarded
      </label>
      <div className="tdt-buttons">
        <DevButton
          disabled={busy}
          onClick={() =>
            signIn(
              { provider, name: name.trim() || undefined, email: email.trim() || undefined, fresh, onboarded },
              null,
            )
          }
        >
          Sign in with mock {PROVIDERS.find((p) => p.id === provider)?.label}
        </DevButton>
      </div>
      <div className="tdt-buttons">
        <DevButton
          disabled={busy || !me.data?.isMock}
          title={me.data?.isMock ? "Clear onboarded_at for the current mock user" : "Sign in as a mock user first"}
          onClick={() =>
            resetOnboarding.mutate(undefined, {
              onSuccess: () => {
                setMessage({ text: "Onboarding reset." });
                page.navigate("/onboarding?step=1");
              },
              onError: (err) => setMessage({ text: errorText(err), bad: true }),
            })
          }
        >
          Reset onboarding
        </DevButton>
        <DevButton
          disabled={busy}
          onClick={() =>
            logoutAll.mutate(undefined, {
              onSuccess: (res) => {
                setMessage({ text: `Ended ${res.revoked} mock session(s).` });
                page.navigate("/signin");
              },
              onError: (err) => setMessage({ text: errorText(err), bad: true }),
            })
          }
        >
          Sign out all mock
        </DevButton>
        <DevButton
          danger
          disabled={busy}
          onClick={() => {
            if (!window.confirm("Delete every mock user and mock workspace on this server?")) return;
            deleteMock.mutate(undefined, {
              onSuccess: (res) => {
                setMessage({ text: `Deleted ${res.users} mock user(s), ${res.workspaces} workspace(s).` });
                page.navigate("/signin");
              },
              onError: (err) => setMessage({ text: errorText(err), bad: true }),
            });
          }}
        >
          Clear all mock data
        </DevButton>
      </div>
      {message ? <Note tone={message.bad ? "bad" : undefined}>{message.text}</Note> : null}
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Flows
// ---------------------------------------------------------------------------

export const FLOW_LINKS: ReadonlyArray<{ label: string; to: string }> = [
  { label: "Sign in", to: "/signin" },
  { label: "Invitations", to: "/invitations" },
  { label: "CLI auth", to: "/cli-auth?callback=http%3A%2F%2F127.0.0.1%3A9%2Fcallback&state=devtool" },
  { label: "Billing", to: "/settings/billing" },
  { label: "Home", to: "/new" },
];

export function FlowsFolder({ page }: { page: DevToolPage }): React.JSX.Element {
  return (
    <Folder title="Flows">
      <div className="tdt-buttons">
        {FLOW_LINKS.map((link) => (
          <DevButton key={link.to} onClick={() => page.navigate(link.to)}>
            {link.label}
          </DevButton>
        ))}
      </div>
      <Row label="Onboarding">
        <span className="tdt-buttons" style={{ flexWrap: "nowrap" }}>
          {Array.from({ length: TOTAL_STEPS }, (_, idx) => idx + 1).map((step) => (
            <DevButton key={step} onClick={() => page.navigate(`/onboarding?step=${step}`)}>
              {step}
            </DevButton>
          ))}
        </span>
      </Row>
      <div className="tdt-buttons">
        <DevButton
          title="The sign-in page renders even while signed in; the session is kept"
          onClick={() => page.navigate("/signin?return=%2Fnew")}
        >
          Preview sign-in page (stay signed in)
        </DevButton>
      </div>
      <Note>Funding sheet: sign in as Out of credits, pick Cloud on Home and send.</Note>
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Requests
// ---------------------------------------------------------------------------

function statusTone(record: DevToolRequestRecord): "bad" | "warn" | undefined {
  if (record.status === null || record.status >= 500) return "bad";
  if (record.status >= 400) return "warn";
  return undefined;
}

function statusText(record: DevToolRequestRecord): string {
  if (record.status !== null) return String(record.status);
  return record.failure === "aborted" ? "abort" : "fail";
}

export function RequestsFolder(): React.JSX.Element {
  const { records, total } = useDevToolRequests();
  const recent = [...records].reverse();
  return (
    <Folder title="Requests" trailing={<span className="tdt-num">{total.toLocaleString()}</span>}>
      {recent.length === 0 ? (
        <Note>No API calls recorded yet.</Note>
      ) : (
        <ul className="tdt-requests" aria-label="Recent API calls">
          {recent.map((record) => (
            <li key={record.seq} title={`${record.method} ${record.path}`}>
              <span className="tdt-muted">{record.method}</span>
              <span className="tdt-request-path">{record.path}</span>
              <span className="tdt-request-status" data-tone={statusTone(record)}>
                {statusText(record)}
              </span>
              <span className="tdt-muted tdt-num">
                {timeFormat.format(record.startedAt)} · {record.durationMs}ms
                {record.mockSession ? " · mock" : ""}
              </span>
            </li>
          ))}
        </ul>
      )}
      <div className="tdt-buttons">
        <DevButton onClick={clearDevToolRequests} disabled={records.length === 0}>
          Clear log
        </DevButton>
      </div>
    </Folder>
  );
}

// ---------------------------------------------------------------------------
// Tools
// ---------------------------------------------------------------------------

/** Non-secret state for bug reports: no token, cookie, CSRF value or header. */
export function buildDebugInfo(
  platform: DevToolPlatform,
  page: DevToolPage,
  me: AuthMe | undefined,
  records: readonly DevToolRequestRecord[],
): Record<string, unknown> {
  return {
    capturedAt: new Date().toISOString(),
    platform: platform.kind,
    build: platform.build,
    apiBaseUrl: platform.apiBaseUrl,
    route: routePath(page.route),
    viewport: typeof window === "undefined" ? null : viewportSnapshot(),
    userAgent: typeof navigator === "undefined" ? null : navigator.userAgent,
    session: me
      ? {
          kind: me.kind,
          userId: me.userId ?? null,
          email: me.email ?? null,
          isMock: Boolean(me.isMock),
          workspaceId: me.activeWorkspaceId ?? me.workspaceId ?? null,
          role: me.role ?? null,
          onboardedAt: me.onboardedAt ?? null,
        }
      : null,
    recentRequests: records.map((r) => ({
      at: new Date(r.startedAt).toISOString(),
      method: r.method,
      path: r.path,
      status: r.status,
      ...(r.failure ? { failure: r.failure } : {}),
      durationMs: r.durationMs,
    })),
  };
}

export function ToolsFolder({ platform, page }: { platform: DevToolPlatform; page: DevToolPage }): React.JSX.Element {
  const { queryClient } = useCore();
  const [copied, copy] = useCopied();
  const [message, setMessage] = React.useState<string | null>(null);
  const { records } = useDevToolRequests();
  return (
    <Folder title="Tools">
      <div className="tdt-buttons">
        <DevButton
          onClick={() => {
            const me = queryClient.getQueryData<AuthMe>(queryKeys.auth.me());
            void copy(JSON.stringify(buildDebugInfo(platform, page, me, records), null, 2)).then((ok) => {
              setMessage(ok ? null : "Copy failed: the clipboard is not available.");
            });
          }}
        >
          {copied ? "Copied" : "Copy debug info"}
        </DevButton>
        <DevButton onClick={() => window.location.reload()}>Reload</DevButton>
      </div>
      <div className="tdt-buttons">
        <DevButton
          onClick={() => {
            const n = queryClient.getQueryCache().getAll().length;
            void queryClient.invalidateQueries();
            setMessage(`Invalidated ${n} queries; active ones refetch.`);
          }}
        >
          Refetch all
        </DevButton>
        <DevButton
          danger
          onClick={() => {
            const n = queryClient.getQueryCache().getAll().length;
            queryClient.clear();
            setMessage(`Cleared ${n} cached queries.`);
          }}
        >
          Clear query cache
        </DevButton>
      </div>
      {message ? <Note>{message}</Note> : null}
    </Folder>
  );
}
