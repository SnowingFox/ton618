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
import { SettingsPageHeader } from "./settings-page-header";

export function DiagnosticsSettings(): React.JSX.Element {
  const platform = usePlatform();
  const healthQuery = useHealth();
  const refreshHealth = useRefreshHealth();
  const adminStorageQuery = useAdminStorage({ retry: false });
  const bootstrapQuery = useBootstrap();
  const wsStatus = useWorkspaceWsStatus();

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
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="Diagnostics"
        description="Control-plane connectivity, WebSocket health, storage provider, and desktop daemon status."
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
            <span>Recheck</span>
          </Button>
        }
      />

      <SettingsSection title="Server & Transport">
        <SettingsCard>
          <SettingsRow
            title="Control Plane API"
            description={
              <span className="font-mono text-micro">
                {platform.apiBaseUrl || "(same-origin)"}
              </span>
            }
            control={
              <Badge
                variant="secondary"
                className={
                  health?.ok
                    ? "bg-success/15 text-success"
                    : "bg-destructive-soft text-destructive"
                }
              >
                {health?.ok ? `Healthy (${health.version || "v0.1"})` : "Unreachable"}
              </Badge>
            }
          />

          <SettingsRow
            title="Workspace Event Stream"
            description={
              <span className="font-mono text-micro">
                {platform.wsBaseUrl || "(same-origin WebSocket)"}
              </span>
            }
            control={
              <Badge
                variant="secondary"
                className={
                  wsStatus === "connected"
                    ? "bg-success/15 text-success"
                    : "bg-warning-subtle text-warning-fg"
                }
              >
                {wsStatus}
              </Badge>
            }
          />

          <SettingsRow
            title="Object Storage"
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
                    <span className="text-micro text-destructive">{storage.error}</span>
                  ) : null}
                </span>
              )
            }
            control={
              storageLoading ? (
                <Skeleton className="h-5 w-16 rounded-md" />
              ) : (
                <Badge
                  variant="secondary"
                  className={
                    !storage.known
                      ? "bg-secondary text-muted-foreground-2"
                      : storage.ok
                        ? "bg-success/15 text-success tabular-nums"
                        : "bg-destructive-soft text-destructive"
                  }
                >
                  {!storage.known
                    ? "Unconfigured"
                    : storage.ok
                      ? typeof storage.latencyMs === "number"
                        ? `Healthy · ${storage.latencyMs}ms`
                        : "Healthy"
                      : "Degraded"}
                </Badge>
              )
            }
          />

          <SettingsRow
            title="Runtime Host"
            description={platform.isDesktop ? "Electron Desktop App" : "Browser SPA"}
            control={
              <Badge variant="outline" className="font-mono">
                {platform.os}
              </Badge>
            }
          />

          <SettingsRow
            title="Auth Mode"
            description="Server authentication mode from /api/bootstrap."
            control={
              <Badge variant="secondary">
                {bootstrapQuery.data?.authMode || "local"}
              </Badge>
            }
          />
        </SettingsCard>
      </SettingsSection>

      {platform.daemon && (
        <SettingsSection title="Desktop Local Daemon">
          <SettingsCard>
            <SettingsRow
              title="Daemon Process"
              description={
                daemonStatus?.error
                  ? daemonStatus.error
                  : daemonStatus?.pid
                    ? `PID ${daemonStatus.pid} · ${daemonStatus.version || "local"}`
                    : "Embedded desktop helper process"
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
                      size="xs"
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
    </div>
  );
}
