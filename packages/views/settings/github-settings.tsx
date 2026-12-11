import * as React from "react";
import { ExternalLink, RefreshCw, Trash2 } from "lucide-react";
import {
  useApi,
  useAuthMe,
  useCompleteGitHubApp,
  useCreateGitHubAppManifest,
  useDeleteGitHubApp,
  useGitHubApp,
  useMyGitHubInstallations,
  useRefreshGitHubApp,
  type GitHubAppInfo,
  type GitHubInstallation,
} from "@ton618/core";
import {
  Button,
  buttonVariants,
  DotGridLoader,
  GitHubLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  toast,
} from "@ton618/ui";
import { useLocation } from "react-router-dom";
import { AppLink } from "../navigation";
import {
  defaultManifestBaseUrl,
  installationScope,
  parseManifestCallback,
  sortInstallations,
  submitManifestForm,
} from "./github-model";

/** Settings → GitHub: the platform GitHub App, your GitHub sign-in, installations. */
export function GitHubSettings(): React.JSX.Element {
  const appQuery = useGitHubApp();
  const meQuery = useAuthMe();
  const location = useLocation();
  const justInstalled = new URLSearchParams(location.search).get("installed") === "1";
  const refresh = useRefreshGitHubApp();
  const refreshRef = React.useRef(refresh.mutate);
  refreshRef.current = refresh.mutate;

  // Back from GitHub's install/update page (setup_url): re-list installations once.
  React.useEffect(() => {
    if (justInstalled) refreshRef.current();
  }, [justInstalled]);

  const status = appQuery.data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">GitHub</h1>
        <p className="text-caption text-muted-foreground-2">
          Sign in with GitHub and choose which repositories cloud agents may clone and push to.
          Agents get short-lived tokens for one repository at a time; nothing is stored on
          machines.
        </p>
      </div>

      <SettingsSection title="ton618 GitHub App">
        <SettingsCard>
          {appQuery.isLoading ? (
            <AppRowSkeleton />
          ) : appQuery.isError ? (
            <div className="px-4 py-6 text-caption text-muted-foreground-2">
              {appQuery.error?.message ?? "Couldn't load the GitHub App."}
            </div>
          ) : status?.configured && status.app ? (
            <AppRow app={status.app} />
          ) : (
            <CreateAppRow />
          )}
        </SettingsCard>
      </SettingsSection>

      {appQuery.isLoading ? (
        <>
          <SettingsSection title="Your GitHub account">
            <SettingsCard>
              <AccountRowSkeleton />
            </SettingsCard>
          </SettingsSection>
          <SettingsSection title="Installations">
            <SettingsCard>
              <AccountRowSkeleton />
            </SettingsCard>
          </SettingsSection>
        </>
      ) : (
        status?.configured && status.app && (
          <>
            <SettingsSection title="Your GitHub account">
              <SettingsCard>
                {meQuery.isLoading ? (
                  <AccountRowSkeleton />
                ) : (
                  <AccountRow login={meQuery.data?.githubLogin} avatarUrl={meQuery.data?.avatarUrl} name={meQuery.data?.name} />
                )}
              </SettingsCard>
            </SettingsSection>
            <InstallationsSection
              app={status.app}
              workspaceInstallations={status.installations}
              signedIn={Boolean(meQuery.data?.githubLogin)}
              refreshing={refresh.isPending}
              onRefresh={() => refresh.mutate()}
              error={status.installationsError ?? refresh.error?.message}
            />
          </>
        )
      )}
    </div>
  );
}

function AppRow({ app }: { app: GitHubAppInfo }): React.JSX.Element {
  const del = useDeleteGitHubApp();
  const [confirm, setConfirm] = React.useState(false);
  return (
    <div className="flex items-center gap-3 px-4 py-3">
      <GitHubLogo className="size-5 shrink-0 text-foreground" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <a href={app.htmlUrl} target="_blank" rel="noreferrer" className="truncate text-label font-medium text-foreground hover:underline">
          {app.name}
        </a>
        <span className="truncate text-micro text-muted-foreground-2">
          Owned by {app.owner} · app {app.appId} · created {app.createdAt.slice(0, 10)}
        </span>
      </div>
      <a href={app.installUrl} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "outline", size: "xs" })}>
        Install on repositories
      </a>
      {confirm ? (
        <div className="flex items-center gap-1.5">
          <Button size="xs" variant="ghost" disabled={del.isPending} onClick={() => setConfirm(false)}>
            Cancel
          </Button>
          <Button
            size="xs"
            variant="destructive"
            disabled={del.isPending}
            onClick={() =>
              del.mutate(undefined, {
                onSuccess: (res) => toast.success(res.message),
                onError: (e) => toast.error(e.message),
                onSettled: () => setConfirm(false),
              })
            }
          >
            Remove from ton618
          </Button>
        </div>
      ) : (
        <Button size="xs" variant="ghost" aria-label="Remove the GitHub App" onClick={() => setConfirm(true)}>
          <Trash2 className="size-3.5" />
        </Button>
      )}
    </div>
  );
}

function CreateAppRow(): React.JSX.Element {
  const create = useCreateGitHubAppManifest();
  const [org, setOrg] = React.useState("");
  const start = () =>
    create.mutate(
      { org: org.trim() || undefined, baseUrl: defaultManifestBaseUrl(window.location.origin) },
      { onSuccess: (form) => submitManifestForm(form), onError: (e) => toast.error(e.message) },
    );
  return (
    <div className="flex flex-col gap-3 px-4 py-3">
      <div className="flex items-center gap-3">
        <GitHubLogo className="size-5 shrink-0 text-muted-foreground-2" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">Not set up</span>
          <span className="text-micro text-muted-foreground-2">
            Create the app once. GitHub asks you to confirm, then sends you back here.
            Or run <code className="font-mono">ton github-app create</code>.
          </span>
        </div>
        <Button size="sm" disabled={create.isPending} onClick={start}>
          {create.isPending ? <DotGridLoader size={12} label="Opening GitHub" /> : <GitHubLogo className="size-3.5" />}
          <span>Create GitHub App</span>
        </Button>
      </div>
      <label className="flex items-center gap-2 text-micro text-muted-foreground-2">
        <span className="shrink-0">Organization (optional)</span>
        <input
          value={org}
          onChange={(e) => setOrg(e.target.value)}
          placeholder="personal account"
          className="h-6 w-48 rounded-md border border-border-1 bg-transparent px-2 text-caption text-foreground"
        />
      </label>
    </div>
  );
}

function AccountRow({ login, avatarUrl, name }: { login?: string; avatarUrl?: string; name?: string }): React.JSX.Element {
  const api = useApi();
  if (!login) {
    return (
      <div className="flex items-center gap-3 px-4 py-3">
        <span className="size-7 shrink-0 rounded-full bg-secondary" />
        <span className="flex-1 text-caption text-muted-foreground-2">Not signed in with GitHub.</span>
        <a href={api.githubLoginUrl("/settings/github")} className={buttonVariants({ size: "xs" })}>
          <GitHubLogo className="size-3.5" />
          Continue with GitHub
        </a>
      </div>
    );
  }
  return (
    <div className="flex items-center gap-3 px-4 py-3">
      {avatarUrl ? <img src={avatarUrl} alt="" className="size-7 shrink-0 rounded-full" /> : <span className="size-7 shrink-0 rounded-full bg-secondary" />}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{name || login}</span>
        <span className="truncate text-micro text-muted-foreground-2">@{login} · pushes from your threads are attributed to you</span>
      </div>
    </div>
  );
}

function InstallationsSection({
  app,
  workspaceInstallations,
  signedIn,
  refreshing,
  onRefresh,
  error,
}: {
  app: GitHubAppInfo;
  workspaceInstallations: GitHubInstallation[];
  signedIn: boolean;
  refreshing: boolean;
  onRefresh: () => void;
  error?: string;
}): React.JSX.Element {
  const mine = useMyGitHubInstallations({ enabled: signedIn });
  const list = sortInstallations(signedIn && mine.data ? mine.data : workspaceInstallations);
  const loading = signedIn && mine.isLoading;
  return (
    <SettingsSection title="Installations" description="Accounts and repositories the app can reach.">
      <SettingsCard>
        {loading ? (
          <InstallationRowSkeleton />
        ) : list.length === 0 ? (
          <div className="px-4 py-6 text-center text-caption text-muted-foreground-2">
            Not installed anywhere yet.
          </div>
        ) : (
          list.map((inst) => <InstallationRow key={inst.id} inst={inst} />)
        )}
        <div className="flex items-center gap-2 border-t border-border-1 px-4 py-2">
          <a href={app.installUrl} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "outline", size: "xs" })}>
            <ExternalLink className="size-3.5" />
            Install on more repositories
          </a>
          <Button size="xs" variant="ghost" disabled={refreshing} onClick={onRefresh}>
            <RefreshCw className="size-3.5" />
            <span className={refreshing ? "ton-shimmer" : undefined}>Refresh</span>
          </Button>
          {error && <span className="truncate text-micro text-destructive">{error}</span>}
        </div>
      </SettingsCard>
    </SettingsSection>
  );
}

function InstallationRow({ inst }: { inst: GitHubInstallation }): React.JSX.Element {
  const repos = inst.repositorySelection === "all" ? [] : inst.repositories;
  return (
    <div className="flex items-start gap-3 px-4 py-3">
      <GitHubLogo className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">
          {inst.account} <span className="font-normal text-muted-foreground-2">· {inst.accountType}</span>
        </span>
        <span className="text-micro text-muted-foreground-2">
          {installationScope(inst)}
          {repos.length > 0 && `: ${repos.slice(0, 6).join(", ")}${repos.length > 6 ? ` +${repos.length - 6}` : ""}`}
        </span>
      </div>
    </div>
  );
}

function AppRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-5 shrink-0 rounded-full" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-56 rounded-[3px]" />
      </div>
      <Skeleton className="h-[var(--button-height-xs)] w-[148px] rounded-md" />
    </div>
  );
}

function AccountRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-7 shrink-0 rounded-full" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Skeleton className="h-3.5 w-28 rounded-[3px]" />
        <Skeleton className="h-3 w-64 rounded-[3px]" />
      </div>
    </div>
  );
}

function InstallationRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-start gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="mt-0.5 size-4 shrink-0 rounded-full" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Skeleton className="h-3.5 w-40 rounded-[3px]" />
        <Skeleton className="h-3 w-72 rounded-[3px]" />
      </div>
    </div>
  );
}

/** /settings/github-app/callback: GitHub's manifest redirect. Completes the registration. */
export function GitHubAppCallback(): React.JSX.Element {
  const location = useLocation();
  const complete = useCompleteGitHubApp();
  const parsed = React.useMemo(() => parseManifestCallback(location.search), [location.search]);
  const started = React.useRef(false);
  const mutate = complete.mutate;

  React.useEffect(() => {
    if (started.current || "error" in parsed) return;
    started.current = true;
    mutate(parsed);
  }, [parsed, mutate]);

  const error = "error" in parsed ? parsed.error : complete.error?.message;
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">GitHub App</h1>
      <SettingsCard>
        <div className="flex min-h-[88px] items-center gap-3 px-4 py-4">
          {error ? (
            <div className="flex flex-col gap-2">
              <span className="text-label font-medium text-destructive">Couldn't finish setting up the app</span>
              <span className="text-caption text-muted-foreground-2">{error}</span>
              <AppLink to="/settings/github" className="text-caption text-foreground underline">
                Back to GitHub settings
              </AppLink>
            </div>
          ) : complete.data ? (
            <>
              <GitHubLogo className="size-6 shrink-0 text-foreground" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-label font-medium text-foreground">{complete.data.name} is ready</span>
                <span className="truncate text-micro text-muted-foreground-2">
                  Owned by {complete.data.owner}. Install it on the repositories agents should work on.
                </span>
              </div>
              <a href={complete.data.installUrl} className={buttonVariants({ size: "sm" })}>
                Install on repositories
              </a>
            </>
          ) : (
            <>
              <DotGridLoader size={16} label="Finishing" />
              <span className="text-caption text-muted-foreground-2 ton-shimmer">Finishing the GitHub App registration…</span>
            </>
          )}
        </div>
      </SettingsCard>
    </div>
  );
}
