import * as React from "react";
import {
  useAuthMe,
  useGitHostTokens,
  useGitHubIntegration,
  usePlatform,
  useRetryCheckout,
  useStartWithout,
  useUpdateThread,
  type CheckoutWithout,
  type Thread,
} from "@ton618/core";
import { NoticeAction, Pressable, toast, useInNotice } from "@ton618/ui";
import { runtimeSwitchError } from "../cloud/cloud-model";
import { useOptionalNavigation } from "../navigation";
import { useProjectPlaces } from "../projects/use-project-places";
import { parseGitHubReturn, stripGitHubReturn } from "../settings/integrations/integrations-model";
import { useOpenGitHub } from "../settings/integrations/use-open-github";
import { CHECKOUT_FIX_LABELS, START_WITHOUT_LABELS, checkoutFixFor, connectPage, type SetupEnvironmentView } from "./setup-environment-model";

/** The inline fix: a quiet muted link that underlines on hover, not a call to action. */
export function CheckoutFixAction({
  label,
  onClick,
  pending,
}: {
  label: string;
  onClick: () => void;
  pending?: boolean;
}): React.JSX.Element {
  if (useInNotice()) {
    return <NoticeAction data-slot="setup-fix-action" onClick={onClick} disabled={pending}>{label}</NoticeAction>;
  }
  return (
    <Pressable
      type="button"
      data-slot="setup-fix-action"
      onClick={onClick}
      disabled={pending}
      className="shrink-0 cursor-pointer rounded-sm text-muted-foreground-1 underline decoration-muted-foreground-3/60 underline-offset-[3px] outline-none transition-colors hover:text-foreground hover:decoration-current focus-visible:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-50"
    >
      {label}
    </Pressable>
  );
}

/** Failures whose person went to the host's own page, by thread. Once they are back, the thread tries again. */
const wentToConnect = new Map<string, string | undefined>();

/**
 * The single inline fix for a failed environment setup. Once the person did it, the thread goes on
 * by itself: back from GitHub in this tab, back in this window after a trip to another one, or
 * with a GitLab token saved since the failure.
 */
export function CheckoutFixButton({
  thread,
  view,
}: {
  thread: Pick<Thread, "id" | "projectId">;
  view: SetupEnvironmentView & { fix: NonNullable<SetupEnvironmentView["fix"]> };
}): React.JSX.Element {
  const me = useAuthMe();
  const places = useProjectPlaces(view.fix.kind === "use_cloud" || view.fix.kind === "set_git_address" ? thread.projectId : null);
  // The address is set by now: what is left is to try again.
  const addressSet = view.fix.kind === "set_git_address" && Boolean(places.project?.repoUrl?.trim());
  const fix = addressSet || (view.fix.kind === "use_cloud" && places.problemAt("cloud"))
    ? { kind: "retry" as const, label: CHECKOUT_FIX_LABELS.retry, page: undefined }
    : checkoutFixFor(view.fix, me.data?.userId);
  const retry = useRetryCheckout();
  const github = useOpenGitHub();
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false, enabled: fix.kind === "add_repo_access" });
  const tokens = useGitHostTokens({ enabled: fix.kind === "connect_gitlab" });
  const updateThread = useUpdateThread();
  const platform = usePlatform();
  const nav = useOptionalNavigation();

  const retryRef = React.useRef<() => void>(() => undefined);
  retryRef.current = () => {
    if (!retry.isPending) retry.mutate(thread.id, { onError: (e) => toast.error(e.message) });
  };

  // Back from github.com in this tab.
  const search = nav?.searchParams.toString() ?? "";
  const handled = React.useRef("");
  React.useEffect(() => {
    const ret = parseGitHubReturn(search);
    if (!nav || !ret || handled.current === search) return;
    handled.current = search;
    nav.replace(`${nav.pathname}${stripGitHubReturn(`?${search}`)}`);
    if (ret.kind === "error") toast.error(ret.message);
    else if (ret.kind === "requested") toast.success("Installation requested. An owner of the organization has to approve it on GitHub.");
    else retryRef.current();
  }, [search, nav]);

  // Back in this window after GitHub opened in another one.
  const away = React.useRef(false);
  React.useEffect(() => {
    const onFocus = () => {
      if (!away.current) return;
      away.current = false;
      retryRef.current();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, []);

  // A GitLab token saved since this failure. The next failure is newer than the token: no loop.
  const failedAt = Date.parse(view.updatedAt ?? "");
  const saved = (tokens.data ?? []).some((t) => Date.parse(t.updatedAt) > failedAt);
  React.useEffect(() => {
    if (saved) retryRef.current();
  }, [saved]);

  // Back from the page of another host. The next failure is a newer one: no loop.
  React.useEffect(() => {
    if (fix.kind !== "connect_host" || !wentToConnect.has(thread.id)) return;
    const back = wentToConnect.get(thread.id) === view.updatedAt;
    wentToConnect.delete(thread.id);
    if (back) retryRef.current();
  }, [fix.kind, thread.id, view.updatedAt]);

  const openGitHub = (intent: "connect" | "install") => {
    away.current = platform.isDesktop;
    github.open({ intent });
  };

  const onClick = () => {
    switch (fix.kind) {
      case "retry":
        retryRef.current();
        return;
      case "connect_github":
        openGitHub("connect");
        return;
      case "install_github_app":
        openGitHub("install");
        return;
      case "connect_host":
        wentToConnect.set(thread.id, view.updatedAt);
        nav?.push(connectPage(fix.kind, { page: fix.page })!);
        return;
      case "connect_gitlab":
        nav?.push(connectPage(fix.kind, { page: fix.page })!);
        return;
      case "set_git_address":
        if (thread.projectId) nav?.push(`/projects/${encodeURIComponent(thread.projectId)}?tab=settings`);
        return;
      case "add_repo_access": {
        const owner = view.repo.split("/")[0]?.toLowerCase();
        const manageUrl = integration.data?.installations.find((i) => i.account.toLowerCase() === owner)?.manageUrl;
        if (!manageUrl) {
          openGitHub("install");
          return;
        }
        away.current = true;
        void platform.openExternal(manageUrl);
        toast.message("Add the repository on GitHub, then come back here.");
        return;
      }
      case "use_cloud":
        // "Continue in cloud" (TON-204): the thread moves to a cloud sandbox, then retries.
        updateThread.mutate(
          { id: thread.id, patch: { runOn: "cloud" } },
          {
            onSuccess: () => {
              toast.success("Continuing in cloud");
              retry.mutate(thread.id, { onError: () => undefined });
            },
            onError: (e) => {
              const r = runtimeSwitchError(e);
              if (r.quiet) toast.message(r.message);
              else toast.error(r.message);
            },
          },
        );
        return;
    }
  };

  return (
    <CheckoutFixAction
      label={fix.label}
      onClick={onClick}
      pending={retry.isPending || github.pending || updateThread.isPending}
    />
  );
}

/** Beside the fix: the person lets a stopped cloud thread start without what is missing (TON-372). `onlyUserId`: nobody else is asked. */
export function StartWithoutAction({ threadId, without, onlyUserId }: { threadId: string; without: CheckoutWithout; onlyUserId?: string }): React.JSX.Element | null {
  const start = useStartWithout();
  const me = useAuthMe();
  if (onlyUserId && (me.isPending || (me.data?.userId && me.data.userId !== onlyUserId))) return null;
  return (
    <CheckoutFixAction
      label={START_WITHOUT_LABELS[without]}
      onClick={() => start.mutate({ threadId, without }, { onError: (e) => toast.error(e.message) })}
      pending={start.isPending}
    />
  );
}
