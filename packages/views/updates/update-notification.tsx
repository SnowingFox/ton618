import * as React from "react";
import {
  AlertCircle,
  ArrowUpRight,
  Check,
  Download,
  Loader2,
  RefreshCw,
  X,
} from "lucide-react";
import {
  getReleaseNotesUrl,
  usePlatform,
  useUpdaterStore,
  type UpdateStatus,
} from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";

function versionOf(status: UpdateStatus): string | null {
  if ("version" in status && typeof status.version === "string" && status.version) {
    return status.version;
  }
  return null;
}

const NOTIFICATION_POS =
  "animate-rise-in fixed right-[calc(1rem+env(safe-area-inset-right,0px))] bottom-[calc(1rem+env(safe-area-inset-bottom,0px))] z-50 max-w-[calc(100vw-2rem)] rounded-xl border border-border-2 bg-popover/95 shadow-overlay backdrop-blur-md";

/**
 * Floating bottom-right update notification card.
 *
 * Background checks stay invisible until an update is ready to install (or a
 * manual-only release is found on Web/dev). User-initiated checks from the app
 * menu or Command Palette show lightweight inline progress and auto-dismiss
 * when up to date.
 */
export function UpdateNotification(): React.JSX.Element | null {
  const platform = usePlatform();
  const nav = useOptionalNavigation();

  const status = useUpdaterStore((s) => s.status);
  const dismissedVersion = useUpdaterStore((s) => s.dismissedVersion);
  const userInitiatedCycle = useUpdaterStore((s) => s.userInitiatedCycle);
  const dismissNotification = useUpdaterStore((s) => s.dismissNotification);
  const clearUserInitiatedCycle = useUpdaterStore(
    (s) => s.clearUserInitiatedCycle,
  );
  const checkForUpdates = useUpdaterStore((s) => s.checkForUpdates);
  const installUpdate = useUpdaterStore((s) => s.installUpdate);

  const onUpdatesSettingsPage =
    nav?.pathname === "/settings/updates" ||
    Boolean(nav?.pathname?.startsWith("/settings/updates/"));

  // Auto-dismiss transient "up to date" feedback after 3 seconds.
  React.useEffect(() => {
    if (status.state !== "not-available" || !userInitiatedCycle) return;
    const timer = window.setTimeout(() => {
      clearUserInitiatedCycle();
    }, 3_000);
    return () => window.clearTimeout(timer);
  }, [status, userInitiatedCycle, clearUserInitiatedCycle]);

  // Do not duplicate status UI while the user is already looking at Settings → Updates.
  if (onUpdatesSettingsPage && status.state !== "downloaded") {
    return null;
  }

  const version = versionOf(status);
  const isDismissed =
    version !== null && dismissedVersion === version && !userInitiatedCycle;

  if (status.state === "idle") {
    return null;
  }

  if (status.state === "checking") {
    if (!userInitiatedCycle) return null;
    return (
      <div
        role="status"
        aria-live="polite"
        data-slot="update-notification"
        className={cn(
          NOTIFICATION_POS,
          "flex w-72 items-center gap-2.5 px-3.5 py-2.5 text-caption text-foreground",
        )}
      >
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground-1" />
        <span className="min-w-0 flex-1 truncate">Checking for updates…</span>
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Dismiss"
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3" />
        </button>
      </div>
    );
  }

  if (status.state === "not-available") {
    if (!userInitiatedCycle) return null;
    return (
      <div
        role="status"
        aria-live="polite"
        data-slot="update-notification"
        className={cn(
          NOTIFICATION_POS,
          "flex w-72 items-center gap-2.5 px-3.5 py-2.5 text-caption text-foreground",
        )}
      >
        <span className="grid size-5 shrink-0 place-items-center rounded-full bg-success/15 text-success">
          <Check className="size-3" strokeWidth={2.5} />
        </span>
        <span className="min-w-0 flex-1 truncate">
          You&apos;re on the latest version.
        </span>
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Dismiss"
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3" />
        </button>
      </div>
    );
  }

  if (status.state === "error") {
    if (!userInitiatedCycle) return null;
    return (
      <div
        role="alert"
        data-slot="update-notification"
        className={cn(NOTIFICATION_POS, "w-80 p-3.5")}
      >
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Dismiss"
          className="absolute top-2.5 right-2.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3.5" />
        </button>
        <div className="flex items-start gap-3 pr-5">
          <div className="mt-0.5 rounded-md bg-destructive-soft p-1.5 text-destructive">
            <AlertCircle className="size-4" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-label font-medium text-foreground">
              Update check failed
            </p>
            <p className="mt-0.5 line-clamp-3 text-caption text-muted-foreground-2">
              {status.message}
            </p>
            <div className="mt-2.5 flex items-center gap-1.5">
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => void checkForUpdates()}
              >
                <RefreshCw className="size-3" />
                <span>Try again</span>
              </Button>
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (status.state === "downloading") {
    // Silent background downloads stay invisible unless the user initiated the check.
    if (!userInitiatedCycle || isDismissed) return null;
    const pct = Math.max(0, Math.min(100, Math.round(status.percent)));
    return (
      <div
        role="status"
        aria-live="polite"
        data-slot="update-notification"
        className={cn(NOTIFICATION_POS, "w-80 p-3.5")}
      >
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Hide notification"
          className="absolute top-2.5 right-2.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3.5" />
        </button>
        <div className="flex items-start gap-3 pr-5">
          <div className="mt-0.5 rounded-md bg-secondary p-1.5 text-foreground">
            <Download className="size-4" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-label font-medium text-foreground">
              Downloading update
            </p>
            <p className="mt-0.5 text-caption text-muted-foreground-2 tabular-nums">
              TON 618 v{status.version} · {pct}%
            </p>
            <div
              role="progressbar"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={pct}
              className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-border-1"
            >
              <div
                className="h-full rounded-full bg-foreground/80 transition-[width] duration-300 ease-out"
                style={{ width: `${Math.max(pct, 4)}%` }}
              />
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (status.state === "available") {
    if (isDismissed) return null;
    // On packaged Desktop with silent auto-download, wait for `downloaded`
    // unless the user explicitly clicked Check for Updates.
    if (!status.manualOnly && !userInitiatedCycle) {
      return null;
    }
    const releaseUrl = status.releaseUrl ?? getReleaseNotesUrl(status.version);
    return (
      <div
        role="status"
        aria-live="polite"
        data-slot="update-notification"
        className={cn(NOTIFICATION_POS, "w-80 p-3.5")}
      >
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Dismiss update notification"
          className="absolute top-2.5 right-2.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3.5" />
        </button>
        <div className="flex items-start gap-3 pr-5">
          <div className="mt-0.5 rounded-md bg-secondary p-1.5 text-foreground">
            <Download className="size-4" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-label font-medium text-foreground">
              Update available
            </p>
            <p className="mt-0.5 text-caption text-muted-foreground-2">
              {status.manualOnly
                ? `TON 618 v${status.version} is available.`
                : `Downloading TON 618 v${status.version} in the background…`}
            </p>
            <div className="mt-2.5 flex items-center gap-1.5">
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => void platform.openExternal(releaseUrl)}
              >
                <span>View release</span>
                <ArrowUpRight className="size-3" />
              </Button>
            </div>
          </div>
        </div>
      </div>
    );
  }

  // status.state === "downloaded"
  if (isDismissed && !status.installing) {
    return null;
  }

  const releaseUrl = status.releaseUrl ?? getReleaseNotesUrl(status.version);

  return (
    <div
      role="status"
      aria-live="polite"
      data-slot="update-notification"
      className="animate-rise-in fixed right-4 bottom-4 z-50 w-80 rounded-xl border border-border-2 bg-popover/95 p-3.5 shadow-overlay backdrop-blur-md"
    >
      {!status.installing && (
        <button
          type="button"
          onClick={dismissNotification}
          aria-label="Dismiss update notification"
          className="absolute top-2.5 right-2.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3.5" />
        </button>
      )}

      <div className="flex items-start gap-3 pr-5">
        <div className="mt-0.5 rounded-md bg-success/15 p-1.5 text-success">
          <RefreshCw
            className={cn("size-4", status.installing && "animate-spin")}
          />
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-label font-medium text-foreground">
            {status.installing ? "Installing update…" : "Update ready"}
          </p>
          <p className="mt-0.5 text-caption text-muted-foreground-2">
            {status.installing
              ? `Stopping local services and restarting into v${status.version}.`
              : `v${status.version} will be applied on next launch.`}
          </p>
          <div className="mt-2.5 flex items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={status.installing}
              onClick={() => void platform.openExternal(releaseUrl)}
            >
              <span>See changelog</span>
            </Button>
            <Button
              type="button"
              variant="default"
              size="xs"
              disabled={status.installing}
              onClick={() => void installUpdate()}
            >
              {status.installing ? (
                <>
                  <Loader2 className="size-3 animate-spin" />
                  <span>Restarting…</span>
                </>
              ) : (
                <span>Restart now</span>
              )}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
