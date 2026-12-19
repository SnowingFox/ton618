import * as React from "react";
import { CheckCircle2, GitBranch, KeyRound, Search, Trash2 } from "lucide-react";
import {
  useDeleteGitHostToken,
  useDetectGitHost,
  useGitHostTokens,
  useSaveGitHostToken,
  useTestGitHostToken,
  type GitHostDetectResult,
  type GitHostToken,
  type GitHostTokenKind,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  SettingsCard,
  SettingsSection,
  Skeleton,
  cn,
  fieldFocus,
  toast,
} from "@ton618/ui";
import { IntegrationIconTile } from "./integration-row";

const INPUT_CLASS = cn(
  fieldFocus,
  "h-[var(--h-control-base)] w-full rounded-md border-[0.5px] border-input bg-field-bg px-2.5 text-caption text-foreground placeholder:text-muted-foreground-2",
);

const SELECT_CLASS = cn(
  fieldFocus,
  "h-[var(--h-control-base)] w-full rounded-md border-[0.5px] border-input bg-field-bg px-2 text-caption text-foreground",
);

/** Settings → Integrations → GitLab & Self-Hosted Git (TON-230 prototype). */
export function GitHostsIntegrationPage(): React.JSX.Element {
  const tokensQuery = useGitHostTokens();
  const saveToken = useSaveGitHostToken();
  const deleteToken = useDeleteGitHostToken();
  const testToken = useTestGitHostToken();
  const detectHost = useDetectGitHost();

  const [host, setHost] = React.useState("gitlab.com");
  const [hostKind, setHostKind] = React.useState<"gitlab" | "git">("gitlab");
  const [tokenKind, setTokenKind] = React.useState<GitHostTokenKind>("pat");
  const [tokenValue, setTokenValue] = React.useState("");
  const [gitUsername, setGitUsername] = React.useState("");
  const [verify, setVerify] = React.useState(true);
  const [testingId, setTestingId] = React.useState<string | null>(null);
  const [deletingId, setDeletingId] = React.useState<string | null>(null);

  const [probeUrl, setProbeUrl] = React.useState("https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp.git");
  const [probeActive, setProbeActive] = React.useState(true);
  const [detected, setDetected] = React.useState<GitHostDetectResult | null>(null);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    const h = host.trim();
    const tok = tokenValue.trim();
    if (!h || !tok) {
      toast.error("Host and token are required.");
      return;
    }
    saveToken.mutate(
      {
        host: h,
        hostKind,
        tokenKind,
        token: tok,
        gitUsername: gitUsername.trim() || undefined,
        verify: hostKind === "gitlab" ? verify : false,
      },
      {
        onSuccess: (res) => {
          setTokenValue("");
          const who = res.token.accountLogin ? ` as @${res.token.accountLogin}` : "";
          toast.success(`Saved sealed token for ${res.token.host}${who}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleTest = (row: GitHostToken) => {
    setTestingId(row.id);
    testToken.mutate(row.id, {
      onSuccess: (res) => {
        const ver = res.version ? ` (GitLab ${res.version})` : "";
        const who = res.token.accountLogin ? `@${res.token.accountLogin}` : row.host;
        toast.success(res.message ?? `Verified ${who}${ver}`);
      },
      onError: (err) => toast.error(err.message),
      onSettled: () => setTestingId(null),
    });
  };

  const handleDelete = (row: GitHostToken) => {
    setDeletingId(row.id);
    deleteToken.mutate(row.id, {
      onSuccess: () => toast.success(`Removed token for ${row.host}`),
      onError: (err) => toast.error(err.message),
      onSettled: () => setDeletingId(null),
    });
  };

  const handleDetect = (e: React.FormEvent) => {
    e.preventDefault();
    const u = probeUrl.trim();
    if (!u) return;
    detectHost.mutate(
      { repoUrl: u, probe: probeActive },
      {
        onSuccess: (res) => setDetected(res),
        onError: (err) => {
          setDetected(null);
          toast.error(err.message);
        },
      },
    );
  };

  const tokens = tokensQuery.data ?? [];

  return (
    <div className="flex flex-col gap-6">
      <div className="flex items-center gap-3">
        <IntegrationIconTile>
          <GitBranch />
        </IntegrationIconTile>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <h2 className="text-title-sm font-medium tracking-[-0.01em] text-foreground">
            GitLab &amp; Self-Hosted Git
          </h2>
          <p className="text-caption text-muted-foreground-2">
            GitHub stays first-class through the GitHub App. Connect GitLab.com or self-hosted
            GitLab-compatible hosts using native HTTPS git and a sealed per-user OAuth or personal
            access token.
          </p>
        </div>
      </div>

      <SettingsSection
        title="Connected hosts"
        description="Tokens are sealed at rest with AES-256-GCM per user and never returned by the API. Project operations resolve the project creator's token."
      >
        <SettingsCard>
          {tokensQuery.isLoading ? (
            <div className="flex flex-col divide-y divide-border-1" aria-hidden="true">
              <div className="flex min-h-14 items-center gap-3 px-4 py-3">
                <Skeleton className="size-7 shrink-0 rounded-md" />
                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <Skeleton className="h-3.5 w-32 rounded-[3px]" />
                  <Skeleton className="h-3 w-52 max-w-full rounded-[3px]" />
                </div>
                <Skeleton className="h-7 w-16 rounded-md" />
              </div>
            </div>
          ) : tokensQuery.isError ? (
            <div className="px-4 py-4 text-caption text-destructive">
              {tokensQuery.error?.message ?? "Couldn't load saved git host tokens."}
            </div>
          ) : tokens.length === 0 ? (
            <div className="px-4 py-5 text-caption text-muted-foreground-2">
              No non-GitHub git host tokens saved yet. Add a GitLab.com or self-hosted GitLab token
              below to enable private clones, pushes, and merge requests.
            </div>
          ) : (
            <div className="flex flex-col divide-y divide-border-1">
              {tokens.map((row) => (
                <div
                  key={row.id}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-md border-[0.5px] border-border-2 bg-section text-muted-foreground-1">
                      <KeyRound className="size-3.5" />
                    </span>
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate text-label font-medium text-foreground">
                          {row.host}
                        </span>
                        <span className="rounded-full border-[0.5px] border-border-1 px-1.5 py-0.5 text-micro text-muted-foreground-2">
                          {row.hostKind === "gitlab" ? "GitLab API v4" : "HTTPS Git"}
                        </span>
                        <span className="rounded-full border-[0.5px] border-border-1 px-1.5 py-0.5 text-micro text-muted-foreground-2">
                          {row.tokenKind === "oauth" ? "OAuth" : "PAT"}
                        </span>
                      </div>
                      <span className="truncate text-caption text-muted-foreground-2">
                        {[
                          row.accountLogin ? `@${row.accountLogin}` : null,
                          row.tokenHint || null,
                          row.scopes.length > 0 ? row.scopes.join(", ") : null,
                        ]
                          .filter(Boolean)
                          .join(" · ") || "Saved sealed credential"}
                      </span>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={testingId === row.id}
                      onClick={() => handleTest(row)}
                    >
                      {testingId === row.id ? <DotGridLoader className="size-3" /> : "Test"}
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={deletingId === row.id}
                      aria-label={`Remove ${row.host}`}
                      onClick={() => handleDelete(row)}
                    >
                      <Trash2 className="size-3.5 text-muted-foreground-2" />
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </SettingsCard>
      </SettingsSection>

      <SettingsSection
        title="Add or update a host token"
        description="Save a Personal Access Token (api, read_repository, write_repository) or OAuth2 token for gitlab.com or any self-hosted GitLab-compatible domain."
      >
        <SettingsCard>
          <form onSubmit={handleSave} className="flex flex-col gap-3 p-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-muted-foreground-1">Host</span>
                <input
                  type="text"
                  value={host}
                  onChange={(e) => setHost(e.target.value)}
                  placeholder="gitlab.com or git.example.org"
                  className={INPUT_CLASS}
                />
              </label>
              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-muted-foreground-1">Host type</span>
                <select
                  value={hostKind}
                  onChange={(e) => setHostKind(e.target.value as "gitlab" | "git")}
                  className={SELECT_CLASS}
                >
                  <option value="gitlab">GitLab / compatible (API v4)</option>
                  <option value="git">Plain HTTPS Git</option>
                </select>
              </label>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-muted-foreground-1">Token type</span>
                <select
                  value={tokenKind}
                  onChange={(e) => setTokenKind(e.target.value as GitHostTokenKind)}
                  className={SELECT_CLASS}
                >
                  <option value="pat">Personal / Project Access Token</option>
                  <option value="oauth">OAuth2 Access Token</option>
                </select>
              </label>
              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-muted-foreground-1">
                  Git HTTPS username <span className="text-muted-foreground-3">(optional)</span>
                </span>
                <input
                  type="text"
                  value={gitUsername}
                  onChange={(e) => setGitUsername(e.target.value)}
                  placeholder="oauth2 (default)"
                  disabled={tokenKind === "oauth"}
                  className={INPUT_CLASS}
                />
              </label>
            </div>

            <label className="flex flex-col gap-1">
              <span className="text-micro font-medium text-muted-foreground-1">
                Access token (write-only)
              </span>
              <input
                type="password"
                autoComplete="new-password"
                value={tokenValue}
                onChange={(e) => setTokenValue(e.target.value)}
                placeholder="glpat-••••••••••••••••"
                className={INPUT_CLASS}
              />
            </label>

            <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
              <label className="flex items-center gap-2 text-caption text-muted-foreground-2">
                <input
                  type="checkbox"
                  checked={verify}
                  disabled={hostKind !== "gitlab"}
                  onChange={(e) => setVerify(e.target.checked)}
                  className="size-3.5 rounded border-input accent-foreground"
                />
                Verify token against /api/v4/user before saving
              </label>
              <Button
                type="submit"
                size="sm"
                variant="default"
                disabled={saveToken.isPending || !host.trim() || !tokenValue.trim()}
              >
                {saveToken.isPending ? <DotGridLoader className="size-3" /> : "Save token"}
              </Button>
            </div>
          </form>
        </SettingsCard>
      </SettingsSection>

      <SettingsSection
        title="Git URL host detector"
        description="Inspect how a Git URL (HTTPS, SSH, or SCP-like, including nested subgroups) is classified and routed."
      >
        <SettingsCard>
          <form onSubmit={handleDetect} className="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-2 sm:flex-row">
              <input
                type="text"
                value={probeUrl}
                onChange={(e) => setProbeUrl(e.target.value)}
                placeholder="https://gitlab.com/group/subgroup/repo.git"
                className={cn(INPUT_CLASS, "flex-1")}
              />
              <Button
                type="submit"
                size="sm"
                variant="outline"
                disabled={detectHost.isPending || !probeUrl.trim()}
              >
                {detectHost.isPending ? (
                  <DotGridLoader className="size-3" />
                ) : (
                  <>
                    <Search className="size-3.5" />
                    Detect
                  </>
                )}
              </Button>
            </div>
            <label className="flex items-center gap-2 text-caption text-muted-foreground-2">
              <input
                type="checkbox"
                checked={probeActive}
                onChange={(e) => setProbeActive(e.target.checked)}
                className="size-3.5 rounded border-input accent-foreground"
              />
              Probe /api/v4/version for custom domains (guarded by SSRF network policy)
            </label>

            {detected && (
              <div
                data-slot="git-host-detect-result"
                className="flex flex-col gap-2 rounded-md border-[0.5px] border-border-1 bg-section p-3 text-caption"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="font-medium text-foreground">{detected.ref.host}</span>
                    <span className="rounded-full border-[0.5px] border-border-2 px-2 py-0.5 text-micro font-medium text-foreground">
                      {detected.ref.hostKind}
                    </span>
                    {detected.probe?.detected && (
                      <span className="inline-flex items-center gap-1 text-micro text-success">
                        <CheckCircle2 className="size-3" />
                        API v4 verified{detected.probe.version ? ` (${detected.probe.version})` : ""}
                      </span>
                    )}
                  </div>
                  <span className="text-micro text-muted-foreground-2">
                    {detected.hasToken
                      ? `Token ready${detected.accountLogin ? ` (@${detected.accountLogin})` : ""}`
                      : detected.cloudReady
                        ? "Public / cloud-ready"
                        : "Token needed for private repos"}
                  </span>
                </div>
                <div className="grid grid-cols-1 gap-1 font-mono text-micro text-muted-foreground-2 sm:grid-cols-2">
                  <span className="truncate">Path: {detected.ref.repoPath}</span>
                  <span className="truncate">Clone: {detected.ref.httpsUrl}</span>
                  {detected.ref.apiBaseUrl && (
                    <span className="truncate sm:col-span-2">API: {detected.ref.apiBaseUrl}</span>
                  )}
                </div>
              </div>
            )}
          </form>
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
