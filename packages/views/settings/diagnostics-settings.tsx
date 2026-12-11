import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  useBootstrap,
  useHealth,
  usePlatform,
  useWorkspaceWsStatus,
  type PlatformDaemonStatus,
} from "@ton618/core";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  cn,
  toast,
} from "@ton618/ui";

export function DiagnosticsSettings(): React.JSX.Element {
  const platform = usePlatform();
  const healthQuery = useHealth();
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

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
            Diagnostics
          </h1>
          <p className="text-caption text-muted-foreground-2">
            Control-plane connectivity, WebSocket health, and desktop daemon
            status.
          </p>
        </div>

        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => {
            void healthQuery.refetch();
            void bootstrapQuery.refetch();
            toast.success("Re-checked server health");
          }}
        >
          <RefreshCw
            className={cn("size-3.5", healthQuery.isFetching && "animate-spin")}
          />
          <span>Recheck</span>
        </Button>
      </div>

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
