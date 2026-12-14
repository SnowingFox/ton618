import * as React from "react";
import { AlertCircle, FolderGit2 } from "lucide-react";
import {
  useConnectGitHubIntegration,
  useCreateMachine,
  useGitHubIntegration,
  useMachinesConfig,
  useRetryCheckout,
  useUpdateThread,
  usePlatform,
  type Thread,
} from "@ton618/core";
import { Button, DotGridLoader, TextShimmer, cn, toast } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import { checkoutStatusView, type CheckoutStatusView } from "./checkout-status-model";

/**
 * One quiet line while a thread's repository is cloned or prepared on its device or cloud
 * machine: the repo glyph, "Cloning acme/web…" with a thin progress bar, then "Preparing
 * environment…", then nothing. A failure is one line with one fix. role=status, so screen
 * readers hear each phase; the row keeps one height in every state (no layout shift).
 */
export function CheckoutStatusLine({
  thread,
  isCloud,
  className,
}: {
  thread: Pick<Thread, "id" | "checkoutStatus" | "projectId" | "title">;
  isCloud?: boolean;
  className?: string;
}): React.JSX.Element | null {
  const view = checkoutStatusView(thread.checkoutStatus, { isCloud });
  if (!view) return null;
  return <CheckoutStatusRow view={view} thread={thread} className={className} />;
}

/** Presentational row (also used by the screenshot story). */
export function CheckoutStatusRow({
  view,
  thread,
  className,
  onFix,
  fixPending,
}: {
  view: CheckoutStatusView;
  thread?: Pick<Thread, "id" | "projectId" | "title">;
  className?: string;
  onFix?: () => void;
  fixPending?: boolean;
}): React.JSX.Element {
  const failed = view.phase === "error";
  return (
    <div
      data-slot="checkout-status-line"
      data-phase={view.phase}
      role="status"
      aria-live="polite"
      className={cn(
        "glass-rise-in flex min-h-7 min-w-0 flex-col justify-center gap-1 px-1 text-[13px] leading-[18px]",
        className,
      )}
    >
      <div className="flex min-w-0 items-center gap-2">
        {failed ? (
          <AlertCircle className="size-3.5 shrink-0 text-destructive" aria-hidden />
        ) : (
          <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden />
        )}
        {failed ? (
          <span className="min-w-0 truncate font-medium text-foreground/90" title={view.label}>
            {view.label}
          </span>
        ) : (
          <TextShimmer tone="secondary" className="min-w-0 shrink truncate font-medium">
            {view.label}
          </TextShimmer>
        )}
        {!failed && view.detail && (
          <span className="hidden min-w-0 truncate text-muted-foreground-3 sm:inline">
            {view.detail}
          </span>
        )}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {!failed && view.percent !== undefined && (
            <span className="inline-block w-[4ch] text-right text-micro text-muted-foreground-3 tabular-nums">
              {view.percent}%
            </span>
          )}
          {!failed && view.percent === undefined && (
            <DotGridLoader size={11} label={view.label} className="text-muted-foreground-2" />
          )}
          {failed && view.fix && thread && !onFix && (
            <CheckoutFixButton thread={thread} fix={view.fix} />
          )}
          {failed && view.fix && onFix && (
            <Button type="button" size="xs" variant="outline" onClick={onFix} disabled={fixPending}>
              {view.fix.label}
            </Button>
          )}
        </span>
      </div>
      {!failed && <CheckoutProgressBar percent={view.percent} />}
    </div>
  );
}

/** 2px bar: determinate when git reports a percent, a sliding segment otherwise. */
export function CheckoutProgressBar({ percent }: { percent?: number }): React.JSX.Element {
  const determinate = percent !== undefined;
  return (
    <div
      data-slot="checkout-progress"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={determinate ? percent : undefined}
      aria-label="Checkout progress"
      className="relative ml-[22px] h-[2px] overflow-hidden rounded-full bg-border-1"
    >
      {determinate ? (
        <div
          className="h-full rounded-full bg-muted-foreground-2 transition-[width] duration-300 ease-out"
          style={{ width: `${Math.max(2, percent)}%` }}
        />
      ) : (
        <div className="ton-progress-indeterminate h-full w-[28%] rounded-full bg-muted-foreground-3" />
      )}
    </div>
  );
}

/** The single fix action of a failed checkout. */
function CheckoutFixButton({
  thread,
  fix,
}: {
  thread: Pick<Thread, "id" | "projectId" | "title">;
  fix: NonNullable<CheckoutStatusView["fix"]>;
}): React.JSX.Element {
  const retry = useRetryCheckout();
  const connect = useConnectGitHubIntegration();
  const integration = useGitHubIntegration({
    staleTime: 30_000,
    retry: false,
    enabled: fix.kind === "add_repo_access",
  });
  const createMachine = useCreateMachine();
  const updateThread = useUpdateThread();
  const machinesConfig = useMachinesConfig({ enabled: fix.kind === "use_cloud" });
  const platform = usePlatform();
  const nav = useOptionalNavigation();

  const openGitHub = (intent: "connect" | "install") =>
    connect.mutate(
      { returnTo: nav ? `${nav.pathname}` : undefined, intent },
      {
        onSuccess: ({ url }) => {
          if (platform.isDesktop) {
            void platform.openExternal(url);
            toast.message("Continue on GitHub in your browser, then Retry here.");
          } else {
            window.location.assign(url);
          }
        },
        onError: (e) => toast.error(e.message),
      },
    );

  const onClick = () => {
    switch (fix.kind) {
      case "retry":
        retry.mutate(thread.id, { onError: (e) => toast.error(e.message) });
        return;
      case "connect_github":
        openGitHub("connect");
        return;
      case "add_repo_access": {
        const manageUrl = integration.data?.installations.find((i) => !i.suspended)?.manageUrl;
        if (manageUrl) {
          window.open(manageUrl, "_blank", "noopener,noreferrer");
          toast.message("Add the repository on GitHub, then Retry here.");
        } else {
          openGitHub("install");
        }
        return;
      }
      case "use_cloud": {
        const sizes = machinesConfig.data?.sizes ?? [];
        const size =
          sizes.find((s) => s.id === "large" && !s.locked)?.id ??
          sizes.find((s) => !s.locked)?.id ??
          "small";
        createMachine.mutate(
          { projectId: thread.projectId || undefined, size, start: true },
          {
            onSuccess: (created) =>
              updateThread.mutate(
                { id: thread.id, patch: { machineId: created.id } },
                {
                  onSuccess: () => {
                    toast.success(`Moved to a cloud machine (${created.name})`);
                    retry.mutate(thread.id, { onError: () => undefined });
                  },
                  onError: (e) => toast.error(e.message),
                },
              ),
            onError: (e) => toast.error(e.message),
          },
        );
      }
    }
  };
  const pending =
    retry.isPending || connect.isPending || createMachine.isPending || updateThread.isPending;
  return (
    <Button type="button" size="xs" variant="outline" onClick={onClick} disabled={pending}>
      {fix.label}
    </Button>
  );
}
