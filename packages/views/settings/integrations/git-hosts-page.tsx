import * as React from "react";
import { Check, ShieldAlert, Trash2 } from "lucide-react";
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
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Switch,
  toast,
} from "@ton618/ui";
import { detectGitHostFromUrl } from "../../projects/new-project-model";
import { SettingsPageHeader } from "../settings-page-header";

const HOST_KIND_LABELS: Record<"gitlab" | "git", string> = {
  gitlab: "GitLab / compatible (API v4)",
  git: "Plain HTTPS Git",
};

const TOKEN_KIND_LABELS: Record<GitHostTokenKind, string> = {
  pat: "Personal / Project Access Token",
  oauth: "OAuth2 Access Token",
};

function looksLikeGitUrl(raw: string): boolean {
  const s = raw.trim();
  return s.includes("://") || /^[\w.-]+@[\w.-]+:/.test(s);
}

function isBlockedHostError(err: unknown): boolean {
  if (!err || typeof err !== "object") return false;
  const code = (err as { code?: string }).code;
  const msg = (err as { message?: string }).message ?? "";
  return (
    code === "blocked_host" ||
    /blocked by network policy/i.test(msg) ||
    /TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS/.test(msg)
  );
}

function isAllowlistEligibleBlockedError(err: unknown): boolean {
  if (!err || typeof err !== "object") return false;
  const details = (err as { details?: { allowlistEligible?: boolean } }).details;
  if (typeof details?.allowlistEligible === "boolean") {
    return details.allowlistEligible;
  }
  const msg = (err as { message?: string }).message ?? "";
  return /TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS/.test(msg);
}

/** Settings → Integrations → GitLab & Self-Hosted Git (TON-230 prototype). */
export function GitHostsIntegrationPage(): React.JSX.Element {
  const tokensQuery = useGitHostTokens();
  const saveToken = useSaveGitHostToken();
  const deleteToken = useDeleteGitHostToken();
  const testToken = useTestGitHostToken();
  const detectHost = useDetectGitHost();

  const [hostInput, setHostInput] = React.useState("");
  const [hostKind, setHostKind] = React.useState<"gitlab" | "git">("gitlab");
  const [tokenKind, setTokenKind] = React.useState<GitHostTokenKind>("pat");
  const [tokenValue, setTokenValue] = React.useState("");
  const [gitUsername, setGitUsername] = React.useState("");
  const [allowSandbox, setAllowSandbox] = React.useState(false);
  const [verify, setVerify] = React.useState(true);
  const [testingId, setTestingId] = React.useState<string | null>(null);
  const [deletingId, setDeletingId] = React.useState<string | null>(null);
  const [probed, setProbed] = React.useState<GitHostDetectResult | null>(null);
  const [blockedHostNotice, setBlockedHostNotice] = React.useState<{
    host: string;
    message: string;
    allowlistEligible: boolean;
  } | null>(null);

  const staticDetected = React.useMemo(() => {
    const raw = hostInput.trim();
    if (!raw) return null;
    if (looksLikeGitUrl(raw)) return detectGitHostFromUrl(raw);
    return detectGitHostFromUrl(`https://${raw.replace(/^\/+|\/+$/g, "")}/org/repo.git`);
  }, [hostInput]);

  const resolvedHost = probed?.ref.host ?? staticDetected?.host ?? hostInput.trim();
  const isGitHubInput = staticDetected?.kind === "github";

  const handleHostChange = (next: string) => {
    setHostInput(next);
    setProbed(null);
    setBlockedHostNotice(null);
    const trimmed = next.trim();
    if (!trimmed) return;
    const parsed = looksLikeGitUrl(trimmed)
      ? detectGitHostFromUrl(trimmed)
      : detectGitHostFromUrl(`https://${trimmed.replace(/^\/+|\/+$/g, "")}/org/repo.git`);
    if (parsed?.kind === "gitlab") {
      setHostKind("gitlab");
    }
  };

  const handleDetect = () => {
    const raw = hostInput.trim();
    if (!raw) return;
    setBlockedHostNotice(null);
    const repoUrl = looksLikeGitUrl(raw)
      ? raw
      : `https://${raw.replace(/^https?:\/\//i, "").replace(/\/+$/, "")}/group/repo.git`;
    detectHost.mutate(
      { repoUrl, probe: true },
      {
        onSuccess: (res) => {
          setProbed(res);
          setBlockedHostNotice(null);
          if (res.ref.hostKind === "gitlab") {
            setHostKind("gitlab");
          } else if (res.ref.hostKind === "git") {
            setHostKind("git");
          }
        },
        onError: (err) => {
          setProbed(null);
          if (isBlockedHostError(err)) {
            setBlockedHostNotice({
              host: resolvedHost || raw,
              message: err.message,
              allowlistEligible: isAllowlistEligibleBlockedError(err),
            });
          }
          toast.error(err.message);
        },
      },
    );
  };

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    const h = resolvedHost.trim();
    const tok = tokenValue.trim();
    if (!h || !tok) {
      toast.error("Host and token are required.");
      return;
    }
    setBlockedHostNotice(null);
    saveToken.mutate(
      {
        host: h,
        hostKind,
        tokenKind,
        token: tok,
        gitUsername: gitUsername.trim() || undefined,
        // Always send an explicit boolean so leaving the toggle off never inherits server defaults (H3).
        allowSandbox: Boolean(allowSandbox),
        verify: hostKind === "gitlab" ? verify : false,
      },
      {
        onSuccess: (res) => {
          setTokenValue("");
          setHostInput("");
          setAllowSandbox(false);
          setProbed(null);
          setBlockedHostNotice(null);
          const who = res.token.accountLogin ? ` as @${res.token.accountLogin}` : "";
          toast.success(`Saved sealed token for ${res.token.host}${who}`);
        },
        onError: (err) => {
          if (isBlockedHostError(err)) {
            setBlockedHostNotice({
              host: h,
              message: err.message,
              allowlistEligible: isAllowlistEligibleBlockedError(err),
            });
          }
          toast.error(err.message);
        },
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

  const tokens = tokensQuery.data ?? [];

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="GitLab & Self-Hosted Git"
        description="GitLab.com and self-hosted hosts via sealed per-user HTTPS tokens."
      />

      <SettingsSection
        title="Connected hosts"
        description="Sealed per user with AES-256-GCM. Writes always use your own token; read-only creator fallback is opt-in per project."
      >
        <SettingsCard>
          {tokensQuery.isLoading ? (
            <div className="flex min-h-12 items-center justify-between gap-3 px-4 py-2.5" aria-hidden="true">
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <Skeleton className="h-3.5 w-32 rounded-[3px]" />
                <Skeleton className="h-3 w-48 max-w-full rounded-[3px]" />
              </div>
              <Skeleton className="h-7 w-14 rounded-md" />
            </div>
          ) : tokensQuery.isError ? (
            <div className="px-4 py-3 text-caption text-destructive">
              {tokensQuery.error?.message ?? "Couldn't load saved git host tokens."}
            </div>
          ) : tokens.length === 0 ? (
            <div className="px-4 py-4 text-caption text-muted-foreground-2">
              No hosts connected yet.
            </div>
          ) : (
            <div className="flex flex-col divide-y divide-border-1">
              {tokens.map((row) => (
                <div
                  key={row.id}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5"
                >
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="truncate text-label font-medium text-foreground">
                        {row.host}
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        {row.hostKind === "gitlab" ? "GitLab API v4" : "HTTPS Git"} ·{" "}
                        {row.tokenKind === "oauth" ? "OAuth" : "PAT"}
                        {row.allowSandbox ? " · Cloud machines" : ""}
                      </span>
                    </div>
                    <span className="truncate text-caption text-muted-foreground-2">
                      {[
                        row.accountLogin ? `@${row.accountLogin}` : null,
                        row.tokenHint || null,
                        row.scopes.length > 0 ? row.scopes.join(", ") : null,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "Saved credential"}
                    </span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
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
                      size="icon-sm"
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
        title="Add host"
        description="Paste a hostname or Git URL to auto-detect its host type."
      >
        <SettingsCard>
          <form onSubmit={handleSave} className="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-1.5">
              <label htmlFor="git-host-input" className="text-micro font-medium text-muted-foreground-1">
                Host or Git URL
              </label>
              <div className="flex items-center gap-2">
                <Input
                  id="git-host-input"
                  type="text"
                  value={hostInput}
                  onChange={(e) => handleHostChange(e.target.value)}
                  placeholder="gitlab.com or https://gitlab.com/group/repo.git"
                  className="flex-1 text-caption"
                />
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={detectHost.isPending || !hostInput.trim() || isGitHubInput}
                  onClick={handleDetect}
                >
                  {detectHost.isPending ? <DotGridLoader className="size-3" /> : "Detect"}
                </Button>
              </div>
              {isGitHubInput ? (
                <p className="text-micro text-muted-foreground-2">
                  GitHub uses the GitHub App under Integrations → GitHub.
                </p>
              ) : probed ? (
                <p
                  data-slot="git-host-detect-result"
                  className="flex flex-wrap items-center gap-1.5 text-micro text-muted-foreground-2"
                >
                  {probed.probe?.detected && <Check className="size-3 text-success" />}
                  <span className="font-medium text-foreground">{probed.ref.host}</span>
                  <span>·</span>
                  <span>
                    {probed.ref.hostKind === "gitlab"
                      ? `GitLab API v4${probed.probe?.version ? ` (${probed.probe.version})` : probed.probe?.detected ? " verified" : ""}`
                      : "Plain HTTPS Git"}
                  </span>
                  {looksLikeGitUrl(hostInput) && (
                    <>
                      <span>·</span>
                      <span className="font-mono">{probed.ref.repoPath}</span>
                    </>
                  )}
                </p>
              ) : staticDetected && looksLikeGitUrl(hostInput) ? (
                <p
                  data-slot="git-host-detect-static"
                  className="flex flex-wrap items-center gap-1.5 text-micro text-muted-foreground-2"
                >
                  <span className="font-medium text-foreground">{staticDetected.host}</span>
                  <span>·</span>
                  <span>{staticDetected.kind === "gitlab" ? "GitLab" : "Self-hosted Git"}</span>
                  <span>·</span>
                  <span className="font-mono">{staticDetected.path}</span>
                </p>
              ) : null}
              {blockedHostNotice && (
                <div
                  role="alert"
                  data-slot="git-host-blocked-notice"
                  className="mt-1 flex items-start gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/45 px-3 py-2 text-micro text-muted-foreground-1"
                >
                  <ShieldAlert className="mt-0.5 size-3.5 shrink-0 text-warning-fg" />
                  <div className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="font-medium text-foreground">
                      {blockedHostNotice.allowlistEligible
                        ? `${blockedHostNotice.host} resolves to a private network address`
                        : `${blockedHostNotice.host} is blocked by server network policy`}
                    </span>
                    <span className="text-muted-foreground-2">
                      {blockedHostNotice.allowlistEligible ? (
                        <>
                          To prevent SSRF, private-network Git hosts are blocked by default. Ask
                          your server operator to allow this host via{" "}
                          <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">
                            TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS={blockedHostNotice.host}
                          </code>
                          , or turn off &ldquo;Verify token&rdquo; / choose Plain HTTPS Git if only
                          local devices need it.
                        </>
                      ) : (
                        blockedHostNotice.message
                      )}
                    </span>
                  </div>
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <span className="text-micro font-medium text-muted-foreground-1">Host type</span>
                <Select
                  value={hostKind}
                  onValueChange={(v) => {
                    if (v === "gitlab" || v === "git") setHostKind(v);
                  }}
                >
                  <SelectTrigger className="w-full text-caption">
                    <SelectValue>{HOST_KIND_LABELS[hostKind]}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="gitlab">{HOST_KIND_LABELS.gitlab}</SelectItem>
                    <SelectItem value="git">{HOST_KIND_LABELS.git}</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <span className="text-micro font-medium text-muted-foreground-1">Token type</span>
                <Select
                  value={tokenKind}
                  onValueChange={(v) => {
                    if (v === "pat" || v === "oauth") setTokenKind(v);
                  }}
                >
                  <SelectTrigger className="w-full text-caption">
                    <SelectValue>{TOKEN_KIND_LABELS[tokenKind]}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="pat">{TOKEN_KIND_LABELS.pat}</SelectItem>
                    <SelectItem value="oauth">{TOKEN_KIND_LABELS.oauth}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <label htmlFor="git-host-token" className="text-micro font-medium text-muted-foreground-1">
                  Access token
                </label>
                <Input
                  id="git-host-token"
                  type="password"
                  autoComplete="new-password"
                  value={tokenValue}
                  onChange={(e) => setTokenValue(e.target.value)}
                  placeholder="Write-only token"
                  className="text-caption"
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <label htmlFor="git-host-username" className="text-micro font-medium text-muted-foreground-1">
                  Git HTTPS username <span className="text-muted-foreground-3">(optional)</span>
                </label>
                <Input
                  id="git-host-username"
                  type="text"
                  value={gitUsername}
                  onChange={(e) => setGitUsername(e.target.value)}
                  placeholder="oauth2"
                  disabled={tokenKind === "oauth"}
                  className="text-caption"
                />
              </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
              <div className="flex flex-wrap items-center gap-4">
                <label className="flex cursor-pointer items-center gap-2 text-caption text-muted-foreground-2">
                  <Switch
                    size="sm"
                    checked={hostKind === "gitlab" ? verify : false}
                    disabled={hostKind !== "gitlab"}
                    onCheckedChange={setVerify}
                  />
                  Verify token
                </label>
                <label className="flex cursor-pointer items-center gap-2 text-caption text-muted-foreground-2">
                  <Switch
                    size="sm"
                    checked={allowSandbox}
                    onCheckedChange={setAllowSandbox}
                  />
                  Allow in cloud machines
                </label>
              </div>
              <Button
                type="submit"
                size="sm"
                variant="default"
                disabled={saveToken.isPending || !resolvedHost || !tokenValue.trim() || isGitHubInput}
              >
                {saveToken.isPending ? <DotGridLoader className="size-3" /> : "Save token"}
              </Button>
            </div>
          </form>
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
