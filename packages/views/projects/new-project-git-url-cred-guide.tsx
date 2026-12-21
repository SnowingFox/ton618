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

const INLINE_HOST_KIND_LABELS: Record<"gitlab" | "git", string> = {
  git: "Plain HTTPS Git",
  gitlab: "GitLab / compatible (API v4)",
};

export interface GitUrlCredentialGuideProps {
  host: string;
  hostKind: ProjectGitUrlProbeHostKind;
  hasSavedToken: boolean;
  onTokenSaved: () => void;
  onRetryProbe: () => void;
  probing?: boolean;
}

/**
 * Inline credential configuration guide shown inside GitUrlStep when probing a repository reports
 * `auth_required` (or when the user opens it for a private 404). Supports GitHub App connect/access
 * and per-user sealed tokens for GitLab and generic HTTPS Git hosts.
 */
export function GitUrlCredentialGuide({
  host,
  hostKind,
  hasSavedToken,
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
      host={host}
      detectedKind={hostKind}
      hasSavedToken={hasSavedToken}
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
  host,
  detectedKind,
  hasSavedToken,
  onTokenSaved,
}: {
  host: string;
  detectedKind: "gitlab" | "generic";
  hasSavedToken: boolean;
  onTokenSaved: () => void;
}): React.JSX.Element {
  const saveToken = useSaveGitHostToken();
  const [selectedKind, setSelectedKind] = React.useState<"gitlab" | "git">(
    detectedKind === "gitlab" ? "gitlab" : "git",
  );
  const [token, setToken] = React.useState("");
  const [gitUsername, setGitUsername] = React.useState("");
  // Cloud credentials always stay an explicit user opt-in (default off).
  const [allowSandbox, setAllowSandbox] = React.useState(false);
  const [saveErr, setSaveErr] = React.useState<string | null>(null);

  React.useEffect(() => {
    setSelectedKind(detectedKind === "gitlab" ? "gitlab" : "git");
    setSaveErr(null);
  }, [host, detectedKind]);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    const tok = token.trim();
    if (!tok || saveToken.isPending) return;
    setSaveErr(null);
    saveToken.mutate(
      {
        host,
        hostKind: selectedKind,
        tokenKind: "pat",
        token: tok,
        gitUsername: gitUsername.trim() || undefined,
        allowSandbox: allowSandbox ? true : undefined,
        verify: selectedKind === "gitlab",
      },
      {
        onSuccess: () => {
          setToken("");
          setSaveErr(null);
          toast.success(`Saved token for ${host}`);
          onTokenSaved();
        },
        onError: (err) => {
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
            <DotGridLoader size={10} label="Saving token" />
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
