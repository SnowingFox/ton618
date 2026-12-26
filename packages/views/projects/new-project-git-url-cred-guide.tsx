import * as React from "react";
import { ExternalLink, KeyRound } from "lucide-react";
import {
  useConnectGitHubIntegration,
  useGitHubIntegration,
  usePlatform,
  useSaveGitHostToken,
  type ProjectGitUrlProbeHostKind,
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
  Switch,
  toast,
} from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import { projectNotices } from "./project-notices";

const INLINE_HOST_KIND_LABELS: Record<"gitlab" | "git", string> = {
  git: "Plain HTTPS Git",
  gitlab: "GitLab / compatible (API v4)",
};

export interface GitUrlCredentialGuideProps {
  /** Canonical origin (`scheme://host[:port]`) this guide instance is bound to (H2). */
  origin: string;
  /** Target repository URL on `origin` used to verify generic HTTPS tokens before saving (M3). */
  repoUrl: string;
  host: string;
  hostKind: ProjectGitUrlProbeHostKind;
  hasSavedToken: boolean;
  /** Optional initial state for the Cloud machines opt-in toggle (defaults to false). */
  initialAllowSandbox?: boolean;
  onTokenSaved: (savedOrigin: string) => void;
  onRetryProbe: () => void;
  probing?: boolean;
}

/**
 * Inline credential configuration guide shown inside GitUrlStep when probing reports
 * `auth_required`, when the user opts into Cloud access (M5), or when opened on a private 404.
 *
 * Mount keyed by `origin` so changing host or port synchronously resets every draft secret (H2).
 */
export function GitUrlCredentialGuide({
  origin,
  repoUrl,
  host,
  hostKind,
  hasSavedToken,
  initialAllowSandbox = false,
  onTokenSaved,
  onRetryProbe,
  probing,
}: GitUrlCredentialGuideProps): React.JSX.Element {
  if (hostKind === "github") {
    return (
      <GitHubInlineGuide
        hasSavedToken={hasSavedToken}
        onRetryProbe={onRetryProbe}
        probing={probing}
      />
    );
  }
  return (
    <TokenHostInlineGuide
      origin={origin}
      repoUrl={repoUrl}
      host={host}
      detectedKind={hostKind}
      hasSavedToken={hasSavedToken}
      initialAllowSandbox={initialAllowSandbox}
      onTokenSaved={onTokenSaved}
    />
  );
}

function GitHubInlineGuide({
  hasSavedToken,
  onRetryProbe,
  probing,
}: {
  hasSavedToken: boolean;
  onRetryProbe: () => void;
  probing?: boolean;
}): React.JSX.Element {
  const connect = useConnectGitHubIntegration();
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const platform = usePlatform();
  const nav = useOptionalNavigation();

  const manageUrl = integration.data?.installations.find((i) => !i.suspended)?.manageUrl;
  const connected = Boolean(integration.data?.account?.connected || hasSavedToken);

  const openGitHub = (intent: "connect" | "install") => {
    connect.mutate(
      { returnTo: nav?.pathname || undefined, intent },
      {
        onSuccess: ({ url }) => {
          if (platform.isDesktop) {
            void platform.openExternal(url);
            toast.message("Finish connecting GitHub in your browser, then click Check again.");
          } else {
            window.open(url, "_blank", "noopener,noreferrer");
            toast.message("Finish connecting GitHub in the new tab, then click Check again.");
          }
        },
        onError: (e) => toast.error(e.message),
      },
    );
  };

  const handlePrimary = () => {
    if (connected && manageUrl) {
      if (platform.isDesktop) void platform.openExternal(manageUrl);
      else window.open(manageUrl, "_blank", "noopener,noreferrer");
      toast.message("Grant repository access on GitHub, then click Check again.");
      return;
    }
    openGitHub(connected ? "install" : "connect");
  };

  return (
    <div
      data-slot="git-url-cred-guide"
      data-host-kind="github"
      className="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-section/40 p-3"
    >
      <div className="flex items-start gap-2 text-caption text-muted-foreground-1">
        <KeyRound className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
        <span>
          {connected
            ? "Grant the GitHub App access to this repository, then re-check."
            : "Connect GitHub so ton618 can verify and clone private repositories."}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          size="sm"
          variant="default"
          disabled={connect.isPending}
          onClick={handlePrimary}
        >
          {connect.isPending ? (
            <DotGridLoader size={10} label="Opening GitHub" />
          ) : (
            <ExternalLink className="size-3.5" />
          )}
          {connected ? "Manage GitHub access" : "Connect GitHub"}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={probing}
          onClick={onRetryProbe}
        >
          {probing ? <DotGridLoader size={10} label="Checking" /> : "Check again"}
        </Button>
      </div>
    </div>
  );
}

function TokenHostInlineGuide({
  origin,
  repoUrl,
  host,
  detectedKind,
  hasSavedToken,
  initialAllowSandbox,
  onTokenSaved,
}: {
  origin: string;
  repoUrl: string;
  host: string;
  detectedKind: "gitlab" | "generic";
  hasSavedToken: boolean;
  initialAllowSandbox: boolean;
  onTokenSaved: (savedOrigin: string) => void;
}): React.JSX.Element {
  const saveToken = useSaveGitHostToken();
  const [selectedKind, setSelectedKind] = React.useState<"gitlab" | "git">(
    detectedKind === "gitlab" ? "gitlab" : "git",
  );
  const [token, setToken] = React.useState("");
  const [gitUsername, setGitUsername] = React.useState("");
  // Explicit opt-in for Cloud sandboxes; always serialized as an explicit boolean (H3).
  const [allowSandbox, setAllowSandbox] = React.useState<boolean>(initialAllowSandbox);
  const [saveErr, setSaveErr] = React.useState<string | null>(null);
  const activeOriginRef = React.useRef(origin);
  activeOriginRef.current = origin;

  // Defense-in-depth alongside parent `key={origin}`: wipe draft secrets if origin ever changes (H2).
  React.useEffect(() => {
    setSelectedKind(detectedKind === "gitlab" ? "gitlab" : "git");
    setToken("");
    setGitUsername("");
    setAllowSandbox(initialAllowSandbox);
    setSaveErr(null);
  }, [origin, detectedKind, initialAllowSandbox]);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    const tok = token.trim();
    if (!tok || saveToken.isPending) return;
    const boundOrigin = origin;
    setSaveErr(null);
    const notice = projectNotices();
    saveToken.mutate(
      {
        host,
        hostKind: selectedKind,
        tokenKind: "pat",
        token: tok,
        gitUsername: gitUsername.trim() || undefined,
        // Always send explicit boolean true/false so unchecked never falls back to server defaults (H3).
        allowSandbox: Boolean(allowSandbox),
        verify: true,
        // For plain HTTPS Git, verify candidate against the target repository BEFORE saving (M3).
        ...(selectedKind === "git" && repoUrl ? { probeRepoUrl: repoUrl } : {}),
      },
      {
        onSuccess: () => {
          if (activeOriginRef.current !== boundOrigin) return;
          setToken("");
          setSaveErr(null);
          notice.success(`Verified and saved token for ${host}`);
          onTokenSaved(boundOrigin);
        },
        onError: (err) => {
          if (activeOriginRef.current !== boundOrigin) return;
          setSaveErr(err.message);
        },
      },
    );
  };

  return (
    <form
      onSubmit={handleSave}
      data-slot="git-url-cred-guide"
      data-host-kind={detectedKind}
      data-origin={origin}
      className="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-section/40 p-3"
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-caption font-medium text-foreground">
          <KeyRound className="size-3.5 shrink-0 text-muted-foreground-2" />
          <span className="truncate">
            {hasSavedToken ? `Update token for ${host}` : `Configure token for ${host}`}
          </span>
        </div>
        <Select
          value={selectedKind}
          onValueChange={(v) => {
            if (v === "gitlab" || v === "git") setSelectedKind(v);
          }}
        >
          <SelectTrigger
            aria-label="Host type"
            className="h-7 w-auto min-w-[148px] text-micro"
          >
            <SelectValue>{INLINE_HOST_KIND_LABELS[selectedKind]}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="git">{INLINE_HOST_KIND_LABELS.git}</SelectItem>
            <SelectItem value="gitlab">{INLINE_HOST_KIND_LABELS.gitlab}</SelectItem>
          </SelectContent>
        </Select>
      </div>

      <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_140px]">
        <Input
          type="password"
          autoComplete="new-password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder="Personal / Project Access Token"
          aria-label="Personal or Project Access Token"
          className="h-8 text-caption"
        />
        <Input
          type="text"
          value={gitUsername}
          onChange={(e) => setGitUsername(e.target.value)}
          placeholder="Username (optional)"
          aria-label="Git HTTPS username (optional)"
          className="h-8 text-caption"
        />
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <label className="flex cursor-pointer items-center gap-2 text-micro text-muted-foreground-2">
          <Switch
            size="sm"
            checked={allowSandbox}
            onCheckedChange={setAllowSandbox}
          />
          Allow in cloud machines
        </label>
        <Button
          type="submit"
          size="sm"
          variant="default"
          disabled={saveToken.isPending || !token.trim()}
        >
          {saveToken.isPending ? (
            <DotGridLoader size={10} label="Verifying token" />
          ) : (
            "Save & verify"
          )}
        </Button>
      </div>

      {saveErr && (
        <p role="alert" className="text-micro text-destructive">
          {saveErr}
        </p>
      )}
    </form>
  );
}
