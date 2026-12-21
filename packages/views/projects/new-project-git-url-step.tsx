import * as React from "react";
import {
  AlertTriangle,
  CheckCircle2,
  FolderGit2,
  GitBranch,
  Link2,
  RefreshCw,
  ShieldAlert,
} from "lucide-react";
import {
  useProbeProjectGitUrl,
  type ProjectGitUrlProbeResult,
} from "@ton618/core";
import { Button, DotGridLoader, Input } from "@ton618/ui";
import { useDebouncedValue } from "./combobox";
import {
  detectGitHostFromUrl,
  repoNameFromUrl,
  shortRemote,
  validateGitUrl,
} from "./new-project-model";
import { GitUrlCredentialGuide } from "./new-project-git-url-cred-guide";

export interface GitUrlCreatePayload {
  repoUrl: string;
  name: string;
  defaultBranch?: string;
}

export interface GitUrlStepProps {
  value: string;
  name: string;
  nameTouched?: boolean;
  pending?: boolean;
  /** Optional pre-populated probe result for deterministic unit tests and previews. */
  initialProbe?: ProjectGitUrlProbeResult | null;
  onChange: (v: string) => void;
  onNameChange: (name: string) => void;
  onCreate: (payload: GitUrlCreatePayload) => void;
  onBack: () => void;
  inputSlot: (props: React.ComponentProps<"input"> & { icon?: React.ReactNode }) => React.JSX.Element;
  footerSlot: (props: {
    hints: readonly { keys: string; label: string }[];
    action?: React.ReactNode;
    onBack: () => void;
  }) => React.JSX.Element;
}

function hostBadgeLabel(
  probe: ProjectGitUrlProbeResult | null,
  detectedKind: "github" | "gitlab" | "git" | null,
): string | null {
  const kind = probe?.hostKind ?? detectedKind;
  if (kind === "github") return "GitHub";
  if (kind === "gitlab") return "GitLab";
  if (kind) return "Git";
  return null;
}

/**
 * Machine-free Git URL step: validates the URL, probes reachability & authentication live via
 * POST /api/projects/probe-git-url, guides inline credential setup when required, and creates the
 * repository project directly with an explicit clickable button (and Enter).
 */
export function GitUrlStep({
  value,
  name,
  nameTouched = false,
  pending = false,
  initialProbe = null,
  onChange,
  onNameChange,
  onCreate,
  onBack,
  inputSlot: InputSlot,
  footerSlot: FooterSlot,
}: GitUrlStepProps): React.JSX.Element {
  const valid = validateGitUrl(value);
  const detected = valid ? detectGitHostFromUrl(valid) : null;
  const debouncedValid = useDebouncedValue(valid, 350);

  const probeMutation = useProbeProjectGitUrl();
  const [probe, setProbe] = React.useState<ProjectGitUrlProbeResult | null>(initialProbe);
  const [probeUrl, setProbeUrl] = React.useState<string | null>(initialProbe ? valid : null);
  const [probeTransportErr, setProbeTransportErr] = React.useState<string | null>(null);
  const [showCredOverride, setShowCredOverride] = React.useState(false);
  const [tried, setTried] = React.useState(false);
  const seqRef = React.useRef(0);
  const probeMutateRef = React.useRef(probeMutation.mutate);
  probeMutateRef.current = probeMutation.mutate;

  const activeProbe = valid && probeUrl === valid ? probe : null;
  const probing = Boolean(valid) && probeMutation.isPending && probeUrl !== valid;
  const reProbing = Boolean(valid) && probeMutation.isPending && probeUrl === valid;

  const runProbe = React.useCallback((url: string) => {
    const seq = ++seqRef.current;
    setProbeTransportErr(null);
    probeMutateRef.current(url, {
      onSuccess: (res) => {
        if (seqRef.current !== seq) return;
        setProbe(res);
        setProbeUrl(url);
        setProbeTransportErr(null);
        if (res.status === "ok") setShowCredOverride(false);
      },
      onError: (err) => {
        if (seqRef.current !== seq) return;
        setProbe(null);
        setProbeUrl(url);
        setProbeTransportErr(err.message || "Couldn't check repository right now.");
      },
    });
  }, []);

  React.useEffect(() => {
    if (!debouncedValid) {
      seqRef.current += 1;
      setProbe(null);
      setProbeUrl(null);
      setProbeTransportErr(null);
      setShowCredOverride(false);
      return;
    }
    if (initialProbe && probeUrl === debouncedValid) return;
    if (probeUrl === debouncedValid && (probe || probeTransportErr)) return;
    runProbe(debouncedValid);
  }, [debouncedValid, initialProbe, probe, probeTransportErr, probeUrl, runProbe]);

  const effectiveName = (
    nameTouched
      ? name
      : name.trim() || activeProbe?.repoName || (valid ? repoNameFromUrl(valid) : "")
  ).trim();
  const badge = hostBadgeLabel(activeProbe, detected?.kind ?? null);

  const canCreate = Boolean(valid && effectiveName && !pending);
  const isVerifiedOk = activeProbe?.status === "ok";
  const isSsh = activeProbe?.status === "unsupported_ssh";
  const isProblem =
    Boolean(probeTransportErr) ||
    (activeProbe !== null && !isVerifiedOk && !isSsh);

  const submitCreate = () => {
    setTried(true);
    if (!valid || !effectiveName || pending) return;
    onCreate({
      repoUrl: valid,
      name: effectiveName,
      defaultBranch: activeProbe?.defaultBranch || undefined,
    });
  };

  const handleEnter = () => {
    setTried(true);
    if (!valid) return;
    if (!activeProbe && !probeTransportErr) {
      runProbe(valid);
      return;
    }
    submitCreate();
  };

  const showInlineGuide =
    activeProbe?.status === "auth_required" ||
    (showCredOverride && Boolean(activeProbe || detected));

  const guideHost = activeProbe?.host ?? detected?.host ?? "";
  const guideHostKind =
    activeProbe?.hostKind ??
    (detected?.kind === "github"
      ? "github"
      : detected?.kind === "gitlab"
        ? "gitlab"
        : "generic");

  const primaryLabel = isProblem
    ? "Create anyway"
    : effectiveName
      ? `Create ${effectiveName}`
      : "Create project";

  return (
    <>
      <InputSlot
        icon={<Link2 className="size-4 shrink-0 text-muted-foreground-2" />}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            handleEnter();
          }
        }}
        placeholder="https://gitlab.com/group/repo.git or git@host:owner/repo.git"
        aria-label="Git URL"
        className="font-mono text-label"
      />

      <div className="flex flex-col gap-3 px-4 py-3 text-caption">
        {!valid ? (
          <p className="text-muted-foreground-2">
            {tried && value.trim()
              ? "That doesn’t look like a git URL."
              : "Paste a GitHub, GitLab, or self-hosted Git URL. No machine required — threads check it out on Cloud or any device on demand."}
          </p>
        ) : (
          <>
            {/* Repo summary & explicit Check trigger */}
            <div className="flex min-w-0 items-center gap-2.5">
              <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
              <span className="min-w-0 flex-1 truncate font-medium text-foreground">
                {shortRemote(valid)}
              </span>
              {badge && (
                <span
                  data-slot="git-url-host-badge"
                  className="shrink-0 rounded-full border-[0.5px] border-border-2 px-2 py-0.5 text-micro text-foreground"
                >
                  {badge}
                </span>
              )}
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={probing || reProbing}
                onClick={() => runProbe(valid)}
              >
                {probing || reProbing ? (
                  <DotGridLoader size={9} label="Checking repository" />
                ) : (
                  <RefreshCw className="size-3" />
                )}
                Check
              </Button>
            </div>

            {/* Live probe status area */}
            {(probing || reProbing) && !activeProbe && (
              <div
                data-slot="git-url-probe-loading"
                className="flex items-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-section/30 px-3 py-2 text-muted-foreground-2"
              >
                <DotGridLoader size={10} label="Checking repository access" />
                <span>Checking repository access…</span>
              </div>
            )}

            {activeProbe?.status === "ok" && (
              <div
                data-slot="git-url-probe-status"
                data-status="ok"
                className="flex flex-wrap items-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-section/35 px-3 py-2"
              >
                <CheckCircle2 className="size-3.5 shrink-0 text-success" />
                <span className="text-foreground">Repository reachable</span>
                {activeProbe.defaultBranch && (
                  <span className="inline-flex items-center gap-1 rounded-full border-[0.5px] border-border-2 px-2 py-0.5 font-mono text-micro text-muted-foreground-1">
                    <GitBranch className="size-3" />
                    {activeProbe.defaultBranch}
                  </span>
                )}
                {activeProbe.accountLogin && (
                  <span className="text-micro text-muted-foreground-2">
                    as @{activeProbe.accountLogin}
                  </span>
                )}
              </div>
            )}

            {activeProbe?.status === "auth_required" && (
              <div
                data-slot="git-url-probe-status"
                data-status="auth_required"
                className="flex items-start gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/30 px-3 py-2 text-muted-foreground-1"
              >
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-warning-fg" />
                <span className="min-w-0 flex-1">{activeProbe.message}</span>
              </div>
            )}

            {activeProbe?.status === "blocked_host" && (
              <div
                data-slot="git-url-probe-status"
                data-status="blocked_host"
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/35 px-3 py-2.5 text-muted-foreground-1"
              >
                <div className="flex items-start gap-2">
                  <ShieldAlert className="mt-0.5 size-3.5 shrink-0 text-warning-fg" />
                  <div className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="font-medium text-foreground">
                      Private network host blocked by server policy
                    </span>
                    <span className="text-micro text-muted-foreground-2">
                      {activeProbe.message}
                    </span>
                    <code className="w-fit rounded bg-secondary px-1.5 py-0.5 font-mono text-[11px] text-foreground">
                      TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS={activeProbe.host}
                    </code>
                  </div>
                </div>
                <div className="flex items-center gap-2 pl-5">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={reProbing}
                    onClick={() => runProbe(valid)}
                  >
                    Retry check
                  </Button>
                </div>
              </div>
            )}

            {activeProbe?.status === "unsupported_ssh" && (
              <div
                data-slot="git-url-probe-status"
                data-status="unsupported_ssh"
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-section/35 px-3 py-2.5 text-muted-foreground-1"
              >
                <span>{activeProbe.message}</span>
                {activeProbe.httpsUrl && (
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      onClick={() => {
                        onChange(activeProbe.httpsUrl!);
                      }}
                    >
                      Use HTTPS URL
                    </Button>
                    <span className="min-w-0 truncate font-mono text-micro text-muted-foreground-3">
                      {activeProbe.httpsUrl}
                    </span>
                  </div>
                )}
              </div>
            )}

            {(activeProbe?.status === "not_found" ||
              activeProbe?.status === "network_error" ||
              probeTransportErr) && (
              <div
                data-slot="git-url-probe-status"
                data-status={activeProbe?.status ?? "network_error"}
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/30 px-3 py-2.5 text-muted-foreground-1"
              >
                <div className="flex items-start gap-2">
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="min-w-0 flex-1">
                    {activeProbe?.message ?? probeTransportErr}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2 pl-5">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={reProbing}
                    onClick={() => runProbe(valid)}
                  >
                    Retry
                  </Button>
                  {activeProbe?.status === "not_found" && !showCredOverride && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => setShowCredOverride(true)}
                    >
                      Configure token
                    </Button>
                  )}
                </div>
              </div>
            )}

            {/* Inline credential setup guide */}
            {showInlineGuide && guideHost && (
              <GitUrlCredentialGuide
                host={guideHost}
                hostKind={guideHostKind}
                hasSavedToken={Boolean(activeProbe?.hasSavedToken)}
                probing={probing || reProbing}
                onTokenSaved={() => runProbe(valid)}
                onRetryProbe={() => runProbe(valid)}
              />
            )}

            {/* Editable project name */}
            <div className="flex items-center gap-2.5 pt-0.5">
              <label
                htmlFor="git-url-project-name"
                className="shrink-0 text-micro font-medium text-muted-foreground-2"
              >
                Project name
              </label>
              <Input
                id="git-url-project-name"
                type="text"
                value={nameTouched ? name : effectiveName}
                onChange={(e) => onNameChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    submitCreate();
                  }
                }}
                placeholder="Project name"
                className="h-8 flex-1 text-caption"
              />
            </div>
          </>
        )}
      </div>

      <FooterSlot
        hints={[
          { keys: "↵", label: activeProbe ? "Create" : "Check" },
          { keys: "Esc", label: "Back" },
        ]}
        action={
          <Button
            type="button"
            size="sm"
            variant={isProblem ? "outline" : "default"}
            data-slot="git-url-create-button"
            disabled={!canCreate}
            onClick={submitCreate}
          >
            {pending && <DotGridLoader size={10} label="Creating project" />}
            <span className="max-w-[200px] truncate">{primaryLabel}</span>
          </Button>
        }
        onBack={onBack}
      />
    </>
  );
}
