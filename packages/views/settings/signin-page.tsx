import * as React from "react";
import { useApi, useAuthProviders } from "@ton618/core";
import { GitHubLogo, Skeleton, Ton618Mark, buttonVariants } from "@ton618/ui";
import { useLocation } from "react-router-dom";
import { signInErrorMessage } from "./github-model";

/** /signin: "Continue with GitHub" (shown when the server answers 401 to a signed-out browser). */
export function SignInPage(): React.JSX.Element {
  const api = useApi();
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const error = signInErrorMessage(params.get("error"));
  const returnTo = params.get("return") || "/";
  const providers = useAuthProviders({ retry: false });

  return (
    <div className="grid min-h-dvh place-items-center bg-background px-4">
      <div className="flex w-full max-w-sm flex-col items-center gap-5 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-6 py-8 shadow-card">
        <Ton618Mark size={36} className="text-foreground" />
        <div className="flex flex-col items-center gap-1 text-center">
          <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">Sign in to ton618</h1>
          <p className="text-caption text-muted-foreground-2">Use your GitHub account.</p>
        </div>
        {providers.isLoading ? (
          <Skeleton className="h-[var(--button-height-default)] w-full rounded-md" />
        ) : providers.data?.github ? (
          <a href={api.githubLoginUrl(returnTo)} className={buttonVariants({ className: "w-full" })}>
            <GitHubLogo className="size-4" />
            Continue with GitHub
          </a>
        ) : (
          <p className="text-center text-caption text-muted-foreground-2">
            GitHub sign-in isn't set up on this server yet. The owner runs{" "}
            <code className="font-mono">ton github-app create</code> on the server's computer.
          </p>
        )}
        <p className="min-h-[1lh] text-center text-micro text-destructive">{error ?? ""}</p>
      </div>
    </div>
  );
}
