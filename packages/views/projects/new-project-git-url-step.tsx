import * as React from "react";
import {
  AlertTriangle,
  CheckCircle2,
  CloudOff,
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
  canonicalGitOrigin,
  detectGitHostFromUrl,
  gitUrlValidationError,
  repoNameFromUrl,
  shortRemote,
  validateGitUrl,
} from "./new-project-model";
import { GitUrlCredentialGuide } from "./new-project-git-url-cred-guide";

export interface GitUrlCreatePayload {
  repoUrl: string;
  name: string;
  defaultBranch?: string;
  /** False when Cloud readiness was denied, SSH-only, or unverified (M5). */
  cloudReady?: boolean;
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

function isAbortError(err: unknown): boolean {
  return err instanceof Error && (err.name === "AbortError" || /aborted/i.test(err.message));
}

/**
 * Machine-free Git URL step: validates the URL strictly on the client before any request (M4),
 * probes reachability & authentication live via POST /api/projects/probe-git-url with request
 * cancellation (M2), isolates draft credentials strictly per canonical origin (H2), surfaces
 * Cloud vs device-only readiness (M5), and creates the project via an explicit clickable button
 * or Enter after checking the current URL.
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
  const validationErr = value.trim() ? gitUrlValidationError(value) : null;
  const origin = valid ? canonicalGitOrigin(valid) : null;
  const detected = valid ? detectGitHostFromUrl(valid) : null;
  const debouncedValid = useDebouncedValue(valid, 350);

  const probeMutation = useProbeProjectGitUrl();
  const [probe, setProbe] = React.useState<ProjectGitUrlProbeResult | null>(initialProbe);
  const [probeUrl, setProbeUrl] = React.useState<string | null>(initialProbe ? valid : null);
  const [probeOrigin, setProbeOrigin] = React.useState<string | null>(initialProbe ? origin : null);
  const [probeTransportErr, setProbeTransportErr] = React.useState<string | null>(null);
  // Origin-bound override state (H2): changing host or port synchronously clears manual guide open.
  const [credOverride, setCredOverride] = React.useState<{
    origin: string;
    preferCloud: boolean;
  } | null>(null);
  const [tried, setTried] = React.useState(false);

  const seqRef = React.useRef(0);
  const abortRef = React.useRef<AbortController | null>(null);
  const inFlightUrlRef = React.useRef<string | null>(null);
  const currentUrlRef = React.useRef(valid);
  currentUrlRef.current = valid;
  const currentOriginRef = React.useRef(origin);
  currentOriginRef.current = origin;
  const probeMutateRef = React.useRef(probeMutation.mutate);
  probeMutateRef.current = probeMutation.mutate;

  const activeProbe =
    valid && origin && probeUrl === valid && probeOrigin === origin ? probe : null;
  const activeTransportErr =
    valid && origin && probeUrl === valid && probeOrigin === origin
      ? probeTransportErr
      : null;
  const checkedCurrentUrl = Boolean(activeProbe || activeTransportErr);
  const probing = Boolean(valid) && probeMutation.isPending && !checkedCurrentUrl;
  const reProbing = Boolean(valid) && probeMutation.isPending && checkedCurrentUrl;

  const cancelInFlight = React.useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    inFlightUrlRef.current = null;
  }, []);

  // Abort any in-flight probe on unmount (M2).
  React.useEffect(() => () => cancelInFlight(), [cancelInFlight]);

  // Synchronously drop origin-bound override and cancel stale probes when origin changes (H2).
  const prevOriginRef = React.useRef(origin);
  if (prevOriginRef.current !== origin) {
    prevOriginRef.current = origin;
    if (credOverride && credOverride.origin !== origin) {
      setCredOverride(null);
    }
  }

  const runProbe = React.useCallback(
    (url: string, opts?: { force?: boolean }) => {
      const targetOrigin = canonicalGitOrigin(url);
      if (!targetOrigin) return;
      // Avoid repeating an identical in-flight check unless explicitly forced (L5).
      if (!opts?.force && inFlightUrlRef.current === url) return;
      cancelInFlight();
      const controller = new AbortController();
      abortRef.current = controller;
      inFlightUrlRef.current = url;
      const seq = ++seqRef.current;
      setProbeTransportErr(null);
      probeMutateRef.current(
        { repoUrl: url, signal: controller.signal },
        {
          onSuccess: (res) => {
            if (inFlightUrlRef.current === url && seqRef.current === seq) {
              inFlightUrlRef.current = null;
            }
            if (
              seqRef.current !== seq ||
              currentUrlRef.current !== url ||
              currentOriginRef.current !== targetOrigin
            ) {
              return;
            }
            setProbe(res);
            setProbeUrl(url);
            setProbeOrigin(targetOrigin);
            setProbeTransportErr(null);
            if (res.status === "ok" && res.cloudReady !== false) {
              setCredOverride(null);
            }
          },
          onError: (err) => {
            if (inFlightUrlRef.current === url && seqRef.current === seq) {
              inFlightUrlRef.current = null;
            }
            if (
              isAbortError(err) ||
              seqRef.current !== seq ||
              currentUrlRef.current !== url ||
              currentOriginRef.current !== targetOrigin
            ) {
              return;
            }
            setProbe(null);
            setProbeUrl(url);
            setProbeOrigin(targetOrigin);
            setProbeTransportErr(err.message || "Couldn't check repository right now.");
          },
        },
      );
    },
    [cancelInFlight],
  );

  React.useEffect(() => {
    if (!valid) {
      seqRef.current += 1;
      cancelInFlight();
      setProbe(null);
      setProbeUrl(null);
      setProbeOrigin(null);
      setProbeTransportErr(null);
      setCredOverride(null);
      return;
    }
    // L5: never re-probe a stale debounced URL after the user already changed input or ran a manual Check.
    if (!debouncedValid || debouncedValid !== valid) {
      return;
    }
    const debouncedOrigin = canonicalGitOrigin(debouncedValid);
    if (initialProbe && probeUrl === debouncedValid && probeOrigin === debouncedOrigin) return;
    if (
      probeUrl === debouncedValid &&
      probeOrigin === debouncedOrigin &&
      (probe || probeTransportErr)
    ) {
      return;
    }
    runProbe(debouncedValid);
  }, [
    cancelInFlight,
    debouncedValid,
    initialProbe,
    probe,
    probeOrigin,
    probeTransportErr,
    probeUrl,
    runProbe,
    valid,
  ]);

  const effectiveName = (
    nameTouched
      ? name
      : name.trim() || activeProbe?.repoName || (valid ? repoNameFromUrl(valid) : "")
  ).trim();
  const badge = hostBadgeLabel(activeProbe, detected?.kind ?? null);

  const isVerifiedOk = activeProbe?.status === "ok";
  const isSsh = activeProbe?.status === "unsupported_ssh";
  const isDeviceOnlyToken = Boolean(
    isVerifiedOk && activeProbe?.hasSavedToken && activeProbe.cloudReady === false,
  );
  const isProblem =
    Boolean(activeTransportErr) ||
    (activeProbe !== null && !isVerifiedOk && !isSsh);

  // Unified submit/check path (M4): every submit trigger (button click, URL Enter, Name Enter)
  // verifies the current URL first before creating a project.
  const handleSubmitOrCheck = () => {
    setTried(true);
    if (!valid || pending) return;
    if (!checkedCurrentUrl) {
      if (!probing) runProbe(valid);
      return;
    }
    if (!effectiveName) return;
    onCreate({
      repoUrl: valid,
      name: effectiveName,
      defaultBranch: activeProbe?.defaultBranch || undefined,
      cloudReady: activeProbe?.status === "ok" ? activeProbe.cloudReady !== false : false,
    });
  };

  const overrideActiveForOrigin = Boolean(origin && credOverride?.origin === origin);
  const showInlineGuide =
    Boolean(origin && valid) &&
    (activeProbe?.status === "auth_required" || overrideActiveForOrigin);

  const guideHost = activeProbe?.host ?? detected?.host ?? "";
  const guideHostKind =
    activeProbe?.hostKind ??
    (detected?.kind === "github"
      ? "github"
      : detected?.kind === "gitlab"
        ? "gitlab"
        : "generic");

  const primaryDisabled =
    !valid ||
    pending ||
    probing ||
    (checkedCurrentUrl && !effectiveName);

  const primaryLabel = !checkedCurrentUrl
    ? probing
      ? "Checking…"
      : "Check & continue"
    : isProblem
      ? "Create anyway"
      : effectiveName
        ? `Create ${effectiveName}`
        : "Create project";

  return (
    <>
      <InputSlot
        icon={<Link2 className="size-4 shrink-0 text-muted-foreground-2" />}
        value={value}
        readOnly={pending} // it was already sent
        onChange={(e) => {
          onChange(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            handleSubmitOrCheck();
          }
        }}
        placeholder="https://gitlab.com/group/repo.git or git@host:owner/repo.git"
        aria-label="Git URL"
        className="font-mono text-label"
      />

      <div className="flex flex-col gap-3 px-4 py-3 text-caption">
        {!valid ? (
          <p
            data-slot="git-url-validation-message"
            className={validationErr ? "text-destructive" : "text-muted-foreground-2"}
          >
            {validationErr
              ? validationErr
              : tried && value.trim()
                ? "That doesn’t look like a valid git URL."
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
                onClick={() => {
                  const latest = currentUrlRef.current;
                  if (latest) runProbe(latest, { force: true });
                }}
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
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-section/35 px-3 py-2"
              >
                <div className="flex flex-wrap items-center gap-2">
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
                {isDeviceOnlyToken && origin && (
                  <div
                    data-slot="git-url-device-only-notice"
                    className="flex flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-border-1 pt-2 text-micro text-muted-foreground-2"
                  >
                    <span className="inline-flex items-center gap-1.5">
                      <CloudOff className="size-3.5 shrink-0 text-muted-foreground-2" />
                      Devices only — saved token is not enabled for Cloud sandboxes.
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      onClick={() =>
                        setCredOverride({ origin, preferCloud: true })
                      }
                    >
                      Enable for Cloud
                    </Button>
                  </div>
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
                      {activeProbe.allowlistEligible
                        ? "Private network host blocked by server policy"
                        : "Host blocked by server network policy"}
                    </span>
                    <span className="text-micro text-muted-foreground-2">
                      {activeProbe.message}
                    </span>
                    {activeProbe.allowlistEligible && (
                      <code className="w-fit rounded bg-secondary px-1.5 py-0.5 font-mono text-[11px] text-foreground">
                        TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS={activeProbe.host}
                      </code>
                    )}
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
              activeTransportErr) && (
              <div
                data-slot="git-url-probe-status"
                data-status={activeProbe?.status ?? "network_error"}
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/30 px-3 py-2.5 text-muted-foreground-1"
              >
                <div className="flex items-start gap-2">
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="min-w-0 flex-1">
                    {activeProbe?.message ?? activeTransportErr}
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
                  {activeProbe?.status === "not_found" &&
                    origin &&
                    !overrideActiveForOrigin && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={() =>
                          setCredOverride({ origin, preferCloud: false })
                        }
                      >
                        Configure token
                      </Button>
                    )}
                </div>
              </div>
            )}

            {/* Inline credential setup guide — keyed strictly by canonical origin (H2). */}
            {showInlineGuide && guideHost && origin && (
              <GitUrlCredentialGuide
                key={`${origin}:${credOverride?.preferCloud ? "cloud" : "default"}`}
                origin={origin}
                repoUrl={valid}
                host={guideHost}
                hostKind={guideHostKind}
                hasSavedToken={Boolean(activeProbe?.hasSavedToken)}
                initialAllowSandbox={Boolean(credOverride?.preferCloud)}
                probing={probing || reProbing}
                onTokenSaved={(savedOrigin) => {
                  if (savedOrigin !== currentOriginRef.current) return;
                  setCredOverride(null);
                  runProbe(valid);
                }}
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
                readOnly={pending}
                onChange={(e) => onNameChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    handleSubmitOrCheck();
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
          { keys: "↵", label: checkedCurrentUrl ? "Create" : "Check" },
          { keys: "Esc", label: "Back" },
        ]}
        action={
          <Button
            type="button"
            size="sm"
            variant={isProblem ? "outline" : "default"}
            data-slot="git-url-create-button"
            disabled={primaryDisabled}
            onClick={handleSubmitOrCheck}
          >
            {(pending || probing) && (
              <DotGridLoader
                size={10}
                label={pending ? "Creating project" : "Checking repository"}
              />
            )}
            <span className="max-w-[200px] truncate">{primaryLabel}</span>
          </Button>
        }
        onBack={onBack}
      />
    </>
  );
}
