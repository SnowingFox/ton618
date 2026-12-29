import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  useAdminStorage,
  useBootstrap,
  useHealth,
  usePlatform,
  useRefreshHealth,
  useWorkspaceWsStatus,
  type PlatformDaemonStatus,
} from "@ton618/core";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { resolveStorageDisplay } from "../common/storage-format";
import { StorageStatusIndicator } from "../common/storage-status";
import { SettingsLinkRow } from "./settings-link-row";
import { SettingsPage } from "./settings-page";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";

export function DiagnosticsSettings(): React.JSX.Element {
  const platform = usePlatform();
  const healthQuery = useHealth();
  const refreshHealth = useRefreshHealth();
  const adminStorageQuery = useAdminStorage({ retry: false });
  const bootstrapQuery = useBootstrap();
  const wsStatus = useWorkspaceWsStatus();
  const { canAdmin } = settingsRole(useSettingsWorkspace());

  const [daemonStatus, setDaemonStatus] =
    React.useState<PlatformDaemonStatus | null>(null);

  React.useEffect(() => {
    if (!platform.daemon) return;
    let active = true;
    void platform.daemon
      .getStatus()
      .then((s) => {
        if (active) setDaemonStatus(s);
      })
      .catch(() => {});
    const unsub = platform.daemon.onStatusChange?.((s) => setDaemonStatus(s));
    return () => {
      active = false;
      unsub?.();
    };
  }, [platform.daemon]);

  const health = healthQuery.data;
  const storageLoading = healthQuery.isLoading && !health?.storage && !adminStorageQuery.data;
  const storage = resolveStorageDisplay(adminStorageQuery.data, health?.storage);

  return (
    <SettingsPage
      title="Diagnostics"
      actions={
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={async () => {
              try {
                const h = await refreshHealth();
                await Promise.allSettled([
                  adminStorageQuery.refetch(),
                  bootstrapQuery.refetch(),
                ]);
                if (h.ok) {
                  toast.success("Server healthy");
                } else {
                  toast.warning("Server reported degraded health");
                }
              } catch {
                toast.error("Could not reach server");
              }
            }}
          >
            <RefreshCw className={cn(healthQuery.isFetching && "motion-safe:animate-spin")} />
            <span>Check</span>
          </Button>
        }
    >

        <SettingsCard>
          <SettingsRow
            title="Server"
            description={platform.apiBaseUrl || undefined}
            control={
              <Badge
                variant="secondary"
                className={
                  health?.ok
                    ? "bg-success/15 text-success"
                    : "bg-destructive-soft text-destructive"
                }
              >
                {health?.ok ? `Healthy, ${health.version || "v0.1"}` : "Unreachable"}
              </Badge>
            }
          />

          <SettingsRow
            title="Live updates"
            control={
              <Badge
                variant="secondary"
                className={cn("capitalize", wsStatus === "connected" ? "bg-success/15 text-success" : "bg-warning-subtle text-warning-fg")}
              >
                {wsStatus}
              </Badge>
            }
          />

          <SettingsRow
            title="Storage"
            description={
              storageLoading ? (
                <Skeleton className="h-3.5 w-44" />
              ) : (
                <span className="flex min-w-0 flex-col sm:flex-row sm:items-center sm:gap-1.5">
                  <span className="shrink-0">{storage.providerLabel}</span>
                  {storage.target ? (
                    <>
                      <span className="hidden text-muted-foreground-3 sm:inline" aria-hidden="true">
                        ·
                      </span>
                      <span
                        className="min-w-0 truncate font-mono text-micro text-muted-foreground-2"
                        title={storage.target}
                      >
                        {storage.target}
                      </span>
                    </>
                  ) : null}
                  {storage.known && storage.error ? (
                    <>
                      <span className="hidden text-muted-foreground-3 sm:inline" aria-hidden="true">
                        ·
                      </span>
                      <span
                        className="min-w-0 truncate text-micro text-muted-foreground-2"
                        title={storage.error}
                      >
                        {storage.error}
                      </span>
                    </>
                  ) : null}
                </span>
              )
            }
            control={
              storageLoading ? (
                <Skeleton className="h-4 w-20 rounded-[3px]" />
              ) : (
                <StorageStatusIndicator
                  known={storage.known}
                  ok={storage.ok}
                  latencyMs={storage.latencyMs}
                />
              )
            }
          />

          <SettingsRow
            title="App"
            description={platform.isDesktop ? "Desktop" : "Browser"}
            control={
              <Badge variant="outline" className="font-mono">
                {platform.os}
              </Badge>
            }
          />

          <SettingsRow
            title="Sign-in"
            control={
              <Badge variant="secondary">
                {bootstrapQuery.data?.authMode || "local"}
              </Badge>
            }
          />
        </SettingsCard>

      {platform.daemon && (
        <SettingsSection title="This computer">
          <SettingsCard>
            <SettingsRow
              title="Local daemon"
              description={
                daemonStatus?.error
                  ? daemonStatus.error
                  : daemonStatus?.pid
                    ? `PID ${daemonStatus.pid} · ${daemonStatus.version || "local"}`
                    : undefined
              }
              control={
                <div className="flex items-center gap-2">
                  <Badge
                    variant="secondary"
                    className={
                      daemonStatus?.running
                        ? "bg-success/15 text-success"
                        : "bg-secondary text-muted-foreground-2"
                    }
                  >
                    {daemonStatus?.running ? "Running" : "Stopped"}
                  </Badge>
                  {platform.daemon.restart && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() =>
                        void platform.daemon?.restart?.().then(() =>
                          toast.success("Restarted local daemon"),
                        )
                      }
                    >
                      Restart
                    </Button>
                  )}
                </div>
              }
            />
          </SettingsCard>
        </SettingsSection>
      )}

      {canAdmin && (
        <SettingsSection title="Work">
          <SettingsCard>
            <SettingsLinkRow to="/settings/diagnostics/executions" title="Executions" description="Every run, step by step" />
            <SettingsLinkRow to="/settings/diagnostics/stability" title="Stability" description="Where runs and sandboxes fail" />
          </SettingsCard>
        </SettingsSection>
      )}
    </SettingsPage>
  );
}
