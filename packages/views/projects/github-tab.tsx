import * as React from "react";
import { useGitHubIntegration, useGitHubIntegrationRepos, usePlatform, useSyncGitHubIntegration } from "@ton618/core";
import { GitHubLogo } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { useOpenGitHub } from "../settings/integrations/use-open-github";
import { gitHubPickerState, parseRepoInput } from "./github-repository-model";
import { newProjectPath } from "./new-project-model";
import type { SourceTabProps } from "./project-sources";
import { RepositoryTab, type Repository } from "./repository-tab";

/** The person's own repositories first, then by last push. */
function inOrder(repos: readonly Repository[], login: string | undefined): Repository[] {
  const mine = (r: Repository) => Number(r.owner.toLowerCase() === login?.toLowerCase());
  return [...repos].sort((a, b) => mine(b) - mine(a) || (Date.parse(b.updatedAt ?? "") || 0) - (Date.parse(a.updatedAt ?? "") || 0));
}

const typedRepository = (text: string): Repository | null => {
  const repo = parseRepoInput(text);
  return repo && { fullName: repo.fullName, name: repo.name, owner: repo.owner, cloneUrl: repo.cloneUrl! };
};

export function GitHubTab({ scope, pending, create, close }: SourceTabProps): React.JSX.Element {
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const state = gitHubPickerState(integration.data, integration.isLoading);
  const repos = useGitHubIntegrationRepos("", undefined, { enabled: state.kind === "ready" });
  const login = integration.data?.account?.login;
  const repositories = React.useMemo(
    () => inOrder((repos.data ?? []).map((r) => ({ fullName: r.fullName, name: r.name, owner: r.owner, cloneUrl: r.cloneUrl || `https://github.com/${r.fullName}.git`, defaultBranch: r.defaultBranch, updatedAt: r.updatedAt })), login),
    [repos.data, login],
  );
  const github = useOpenGitHub();
  const nav = useNavigation();
  // The desktop app opens GitHub in the browser: ask again when the person is back.
  const { isDesktop } = usePlatform();
  const { mutate: sync } = useSyncGitHubIntegration();
  const away = React.useRef(false);
  React.useEffect(() => {
    const back = () => {
      if (!away.current) return;
      away.current = false;
      sync();
    };
    window.addEventListener("focus", back);
    return () => window.removeEventListener("focus", back);
  }, [sync]);
  const go = (intent: "connect" | "install") => {
    away.current = isDesktop;
    github.open({ intent, returnTo: newProjectPath("github") });
  };
  const setUp = () => {
    close();
    nav.push("/settings/account/integrations/github");
  };
  const action =
    integration.isError || state.kind === "ready" || state.kind === "loading"
      ? undefined
      : state.kind === "unavailable"
        ? { label: "Set up GitHub", run: setUp }
        : { label: state.kind === "connect" ? "Connect GitHub" : "Add repositories", run: () => go(state.kind), pending: github.pending };
  return (
    <RepositoryTab
      icon={<GitHubLogo />}
      repositories={repositories}
      loading={state.kind === "loading" || (state.kind === "ready" && repos.isPending)}
      failed={integration.isError || repos.isError}
      onRetry={() => void (integration.isError ? integration.refetch() : repos.refetch())}
      action={action}
      find={typedRepository}
      scope={scope}
      pending={pending}
      onCreate={create}
    />
  );
}
