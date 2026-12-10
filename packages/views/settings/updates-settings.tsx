import * as React from "react";
import {
  AlertCircle,
  ArrowDownToLine,
  ArrowUpRight,
  Check,
  CheckCircle2,
  Loader2,
  RefreshCw,
} from "lucide-react";
import {
  getReleaseNotesUrl,
  useHealth,
  usePlatform,
  useUpdaterStore,
} from "@ton618/core";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Switch,
  toast,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";

export function UpdatesSettings(): React.JSX.Element {
  const platform = usePlatform();
  const healthQuery = useHealth();

  const status = useUpdaterStore((s) => s.status);
  const preferences = useUpdaterStore((s) => s.preferences);
  const preferencesReady = useUpdaterStore((s) => s.preferencesReady);
  const lastCheckedAt = useUpdaterStore((s) => s.lastCheckedAt);
  const currentVersionFromBridge = useUpdaterStore((s) => s.currentVersion);
  const canInstall = useUpdaterStore((s) => s.canInstall);
  const checkForUpdates = useUpdaterStore((s) => s.checkForUpdates);
  const downloadUpdate = useUpdaterStore((s) => s.downloadUpdate);
  const installUpdate = useUpdaterStore((s) => s.installUpdate);
  const setAutomaticUpdates = useUpdaterStore((s) => s.setAutomaticUpdates);

  const [savingPreference, setSavingPreference] = React.useState(false);

  const appVersion =
    platform.appVersion ??
    currentVersionFromBridge ??
    healthQuery.data?.version ??
    "0.1.0";
  const serverVersion = healthQuery.data?.version;
  const showServerVersionSeparately =
    platform.isDesktop &&
    Boolean(serverVersion) &&
    serverVersion !== appVersion;

  const isChecking = status.state === "checking";
  const isDownloading = status.state === "downloading";

  const handleAutomaticUpdatesChange = async (checked: boolean) => {
    setSavingPreference(true);
    try {
      await setAutomaticUpdates(checked);
      toast.success(
        checked ? "Automatic updates enabled" : "Automatic updates disabled",
        { id: "ton618-updater-pref" },
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to save update preference",
      );
    } finally {
      setSavingPreference(false);
    }
  };

  const handleCheck = async () => {
    const result = await checkForUpdates();
    if (!result.ok) {
      toast.error("Update check failed", { description: result.error });
    }
  };

  const releaseUrl =
    ("releaseUrl" in status && status.releaseUrl) ||
    ("version" in status && status.version
      ? getReleaseNotesUrl(status.version)
      : getReleaseNotesUrl());

  const releaseNotes =
    "releaseNotes" in status && typeof status.releaseNotes === "string"
      ? status.releaseNotes
      : undefined;

  const releaseNotesVersion =
    "version" in status && typeof status.version === "string"
      ? status.version
      : undefined;

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          Updates
        </h1>
        <p className="text-caption text-muted-foreground-2">
          Check for new TON 618 releases and control automatic background
          updates.
        </p>
      </div>

      <SettingsSection title="Application Updates">
        <SettingsCard>
          <SettingsRow
            title="Current version"
            description={
              showServerVersionSeparately
                ? `Connected ton618-server is running v${serverVersion}.`
                : platform.isDesktop
                  ? canInstall
                    ? "Packaged Electron desktop build."
                    : "Development desktop build (checks GitHub Releases only)."
                  : "Web client connected to ton618-server."
            }
            control={
              <div className="flex items-center gap-2">
                <Badge variant="outline" className="font-mono">
                  v{appVersion}
                </Badge>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() =>
                    void platform.openExternal(getReleaseNotesUrl())
                  }
                >
                  <span>Releases</span>
                  <ArrowUpRight className="size-3" />
                </Button>
              </div>
            }
          />

          <SettingsRow
            title="Automatic updates"
            description={
              canInstall
                ? "Automatically check for and download updates in the background, then install on next restart."
                : "Automatically check for new TON 618 releases on startup and every hour."
            }
            control={
              <Switch
                checked={preferences.automaticUpdates}
                onCheckedChange={(checked) =>
                  void handleAutomaticUpdatesChange(Boolean(checked))
                }
                disabled={!preferencesReady || savingPreference}
                aria-label="Automatic updates"
              />
            }
          />

          <SettingsRow
            title="Check for updates"
            description={
              <div className="flex flex-col gap-2">
                <span>
                  {preferences.automaticUpdates
                    ? "Updates are checked automatically shortly after launch and once per hour."
                    : "Automatic checks are paused. Run a manual check anytime."}
                </span>

                {status.state === "not-available" && (
                  <p className="inline-flex items-center gap-1.5 text-caption text-foreground">
                    <Check className="size-3.5 shrink-0 text-success" />
                    <span>
                      You&apos;re on the latest version
                      {lastCheckedAt
                        ? ` · checked ${formatRelativeTime(lastCheckedAt)}`
                        : ""}
                    </span>
                  </p>
                )}

                {status.state === "available" && (
                  <div className="flex flex-wrap items-center gap-2 text-caption text-foreground">
                    <ArrowDownToLine className="size-3.5 shrink-0 text-foreground" />
                    <span>
                      {status.manualOnly
                        ? `Version v${status.version} is available.`
                        : `Version v${status.version} is available and downloading…`}
                    </span>
                    <button
                      type="button"
                      onClick={() => void platform.openExternal(releaseUrl)}
                      className="cursor-pointer underline underline-offset-2 text-muted-foreground-1 hover:text-foreground"
                    >
                      Release notes
                    </button>
                  </div>
                )}

                {status.state === "downloading" && (
                  <div className="flex flex-col gap-1.5 pt-0.5">
                    <div className="flex items-center justify-between gap-2 text-caption text-foreground tabular-nums">
                      <span>Downloading v{status.version}…</span>
                      <span>
                        {Math.max(0, Math.min(100, Math.round(status.percent)))}%
                      </span>
                    </div>
                    <div
                      role="progressbar"
                      aria-valuemin={0}
                      aria-valuemax={100}
                      aria-valuenow={Math.round(status.percent)}
                      className="h-1.5 w-full max-w-xs overflow-hidden rounded-full bg-border-1"
                    >
                      <div
                        className="h-full rounded-full bg-foreground/80 transition-[width] duration-300 ease-out"
                        style={{
                          width: `${Math.max(Math.min(100, Math.round(status.percent)), 4)}%`,
                        }}
                      />
                    </div>
                  </div>
                )}

                {status.state === "downloaded" && (
                  <div className="flex flex-wrap items-center gap-2 text-caption text-foreground">
                    <CheckCircle2 className="size-3.5 shrink-0 text-success" />
                    <span>
                      {status.installing
                        ? `Restarting to install v${status.version}…`
                        : `Version v${status.version} is ready to install.`}
                    </span>
                    <button
                      type="button"
                      onClick={() => void platform.openExternal(releaseUrl)}
                      className="cursor-pointer underline underline-offset-2 text-muted-foreground-1 hover:text-foreground"
                    >
                      Release notes
                    </button>
                  </div>
                )}

                {status.state === "error" && (
                  <p className="inline-flex items-start gap-1.5 text-caption text-destructive">
                    <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                    <span>{status.message}</span>
                  </p>
                )}
              </div>
            }
            control={
              <div className="flex items-center gap-2">
                {status.state === "downloaded" && (
                  <Button
                    type="button"
                    variant="default"
                    size="sm"
                    disabled={status.installing}
                    onClick={() => void installUpdate()}
                  >
                    {status.installing ? (
                      <>
                        <Loader2 className="size-3.5 animate-spin" />
                        <span>Restarting…</span>
                      </>
                    ) : (
                      <>
                        <RefreshCw className="size-3.5" />
                        <span>Restart to update</span>
                      </>
                    )}
                  </Button>
                )}

                {status.state === "available" && status.manualOnly && (
                  <Button
                    type="button"
                    variant="default"
                    size="sm"
                    onClick={() => void platform.openExternal(releaseUrl)}
                  >
                    <span>View release</span>
                    <ArrowUpRight className="size-3.5" />
                  </Button>
                )}

                {status.state === "available" &&
                  !status.manualOnly &&
                  canInstall && (
                    <Button
                      type="button"
                      variant="default"
                      size="sm"
                      onClick={() => void downloadUpdate()}
                    >
                      <ArrowDownToLine className="size-3.5" />
                      <span>Download</span>
                    </Button>
                  )}

                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => void handleCheck()}
                  disabled={isChecking || isDownloading || (status.state === "downloaded" && status.installing)}
                >
                  {isChecking ? (
                    <>
                      <Loader2 className="size-3.5 animate-spin" />
                      <span>Checking…</span>
                    </>
                  ) : (
                    <>
                      <RefreshCw className="size-3.5" />
                      <span>Check now</span>
                    </>
                  )}
                </Button>
              </div>
            }
          />
        </SettingsCard>
      </SettingsSection>

      {releaseNotes && releaseNotesVersion && (
        <SettingsSection
          title={`What's new in v${releaseNotesVersion}`}
          action={
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => void platform.openExternal(releaseUrl)}
            >
              <span>Full release notes</span>
              <ArrowUpRight className="size-3" />
            </Button>
          }
        >
          <SettingsCard>
            <div className="max-h-72 overflow-y-auto px-4 py-3 text-caption leading-relaxed whitespace-pre-wrap text-muted-foreground-1">
              {releaseNotes}
            </div>
          </SettingsCard>
        </SettingsSection>
      )}
    </div>
  );
}
