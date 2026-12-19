import * as React from "react";
import {
  useBootstrap,
  useComposerStore,
  usePlatform,
  useShellStore,
  useThemeStore,
  useUpdatePreferences,
  type EffortLevel,
  type HarnessId,
  type ModelGroupingMode,
  type PlatformDesktopConnection,
} from "@galaxia/core";
import {
  Button,
  Input,
  SegmentedControl,
  SegmentedControlItem,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Switch,
  toast,
} from "@galaxia/ui";
import { getEffortLabel, HARNESS_META, HARNESS_ORDER } from "../common/format";
import { SettingsPageHeader } from "./settings-page-header";

const EFFORTS: readonly EffortLevel[] = ["low", "medium", "high", "xhigh", "max"];
const DEFAULT_REMOTE_URL = "https://ton618.ai-skills.sh";

export function GeneralSettings(): React.JSX.Element {
  const platform = usePlatform();
  const bootstrapQuery = useBootstrap();
  const updatePrefs = useUpdatePreferences();

  const harness = useComposerStore((s) => s.harness);
  const setHarness = useComposerStore((s) => s.setHarness);
  const effort = useComposerStore((s) => s.effort);
  const setEffort = useComposerStore((s) => s.setEffort);
  const modelGrouping = useComposerStore((s) => s.modelGrouping);
  const setModelGrouping = useComposerStore((s) => s.setModelGrouping);

  const enterToSend = useThemeStore((s) => s.enterToSend);
  const setEnterToSend = useThemeStore((s) => s.setEnterToSend);

  const welcomeDismissed = useShellStore((s) => s.welcomeDismissed);
  const setWelcomeDismissed = useShellStore((s) => s.setWelcomeDismissed);

  const workspace = bootstrapQuery.data?.workspace;

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="General"
        description="Default agent harness, composer input behavior, and workspace basics."
      />

      <SettingsSection title="Composer Defaults">
        <SettingsCard>
          <SettingsRow
            title="Default harness"
            description="Pre-selected coding agent for new threads."
            control={
              <Select
                value={harness}
                onValueChange={(v) => {
                  if (!v) return;
                  const next = v as HarnessId;
                  setHarness(next);
                  updatePrefs.mutate({ defaultHarness: next });
                }}
              >
                <SelectTrigger size="sm" className="w-40">
                  <SelectValue>{HARNESS_META[harness].label}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {HARNESS_ORDER.map((id) => (
                    <SelectItem key={id} value={id}>
                      {HARNESS_META[id].label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            }
          />

          <SettingsRow
            title="Default reasoning effort"
            description="Initial depth for models supporting stepped reasoning."
            control={
              <Select
                value={effort}
                onValueChange={(v) => {
                  if (!v) return;
                  const next = v as EffortLevel;
                  setEffort(next);
                  updatePrefs.mutate({ defaultEffort: next });
                }}
              >
                <SelectTrigger size="sm" className="w-40">
                  <SelectValue>{getEffortLabel(effort)}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {EFFORTS.map((e) => (
                    <SelectItem key={e} value={e}>
                      {getEffortLabel(e)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            }
          />

          <SettingsRow
            title="Send message with Enter"
            description="When enabled, Enter submits and Shift+Enter inserts a newline. Otherwise use Cmd/Ctrl+Enter."
            control={
              <Switch
                checked={enterToSend}
                onCheckedChange={(checked) => {
                  const next = Boolean(checked);
                  setEnterToSend(next);
                  updatePrefs.mutate({ enterToSend: next });
                }}
              />
            }
          />

          <SettingsRow
            title="Model picker grouping"
            description="Group models by delivery route (Magpie, Codex plan, BYOK) or by model family."
            control={
              <Select
                value={modelGrouping}
                onValueChange={(v) => {
                  if (!v) return;
                  const next = v as ModelGroupingMode;
                  setModelGrouping(next);
                  updatePrefs.mutate({ modelGrouping: next });
                }}
              >
                <SelectTrigger size="sm" className="w-40">
                  <SelectValue>
                    {modelGrouping === "route" ? "By route" : "By provider"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="route">By route</SelectItem>
                  <SelectItem value="provider">By provider</SelectItem>
                </SelectContent>
              </Select>
            }
          />
        </SettingsCard>
      </SettingsSection>

      <SettingsSection title="Workspace">
        <SettingsCard>
          <SettingsRow
            title="Active workspace"
            description={workspace?.slug || "local"}
            control={
              <span className="text-caption font-medium text-foreground">
                {workspace?.name || "Galaxia Local"}
              </span>
            }
          />

          <SettingsRow
            title="Welcome quick-start pills"
            description="Show quick-start project and onboarding pills on the Home screen."
            control={
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => {
                  setWelcomeDismissed(!welcomeDismissed);
                  toast.success(
                    welcomeDismissed
                      ? "Restored Home welcome pills"
                      : "Hidden Home welcome pills",
                  );
                }}
              >
                {welcomeDismissed ? "Restore pills" : "Hide pills"}
              </Button>
            }
          />
        </SettingsCard>
      </SettingsSection>

      {platform.desktopAuth && (
        <DesktopServerConnectionSection desktopAuth={platform.desktopAuth} />
      )}
    </div>
  );
}

function DesktopServerConnectionSection({
  desktopAuth,
}: {
  desktopAuth: NonNullable<ReturnType<typeof usePlatform>["desktopAuth"]>;
}): React.JSX.Element {
  const [conn, setConn] = React.useState<PlatformDesktopConnection | null>(null);
  const [mode, setMode] = React.useState<"local" | "remote">("local");
  const [remoteUrl, setRemoteUrl] = React.useState(DEFAULT_REMOTE_URL);
  const [busy, setBusy] = React.useState(false);

  const refresh = React.useCallback(async () => {
    try {
      const next = await desktopAuth.getConnection();
      setConn(next);
      setMode(next.mode);
      if (next.remoteUrl) setRemoteUrl(next.remoteUrl);
    } catch {
      // ignore if IPC unavailable
    }
  }, [desktopAuth]);

  React.useEffect(() => {
    void refresh();
  }, [refresh]);

  const applyConnection = async (nextMode: "local" | "remote", urlOverride?: string) => {
    setBusy(true);
    try {
      await desktopAuth.setConnection({
        mode: nextMode,
        remoteUrl: (urlOverride ?? remoteUrl).trim() || DEFAULT_REMOTE_URL,
      });
      toast.success(
        nextMode === "remote"
          ? "Switched to remote server — reloading…"
          : "Switched to local server — reloading…",
      );
      window.location.reload();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Could not update connection");
    } finally {
      setBusy(false);
    }
  };

  return (
    <SettingsSection
      title="Desktop Server & Magpie Relay"
      description="Connect Galaxia Desktop to your remote workspace to relay your local Magpie gateway and subscriptions strictly for your account."
    >
      <SettingsCard>
        <SettingsRow
          title="Connection mode"
          description={
            mode === "remote"
              ? "Signed in to a remote Galaxia server with personal Desktop relay."
              : "Running standalone against the local server on this computer."
          }
          control={
            <SegmentedControl aria-label="Connection mode">
              {(["local", "remote"] as const).map((m) => (
                <SegmentedControlItem
                  key={m}
                  size="sm"
                  active={mode === m}
                  disabled={busy}
                  onClick={() => setMode(m)}
                >
                  {m === "local" ? "Local" : "Remote"}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          }
        />

        {mode === "remote" && (
          <SettingsRow
            title="Server URL"
            description="Remote Galaxia control plane (e.g. https://ton618.ai-skills.sh or http://127.0.0.1:8618)."
            control={
              <div className="flex items-center gap-1.5">
                <Input
                  value={remoteUrl}
                  onChange={(e) => setRemoteUrl(e.target.value)}
                  placeholder={DEFAULT_REMOTE_URL}
                  className="h-7 w-56 text-caption"
                />
                <Button variant="outline"
                  type="button"
                  size="xs"
                  disabled={busy}
                  onClick={() => void applyConnection("remote", remoteUrl)}
                >
                  Connect
                </Button>
              </div>
            }
          />
        )}

        {mode === "local" && conn?.mode === "remote" && (
          <SettingsRow
            title="Switch back to local"
            description="Disconnect from the remote server and return to your local server."
            control={
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={busy}
                onClick={() => void applyConnection("local")}
              >
                Use local server
              </Button>
            }
          />
        )}

        {conn?.mode === "remote" && (
          <SettingsRow
            title="Desktop Magpie relay"
            description={
              conn.signedIn
                ? conn.relayOnline
                  ? `Connected as ${conn.nodeId ?? "desktop"} — your local Magpie streams privately to your Cloud sandboxes.`
                  : "Signed in; enroll or reconnect to relay your local Magpie."
                : "Sign in in your browser to link this Desktop app via galaxia://."
            }
            control={
              <div className="flex items-center gap-1.5">
                {conn.signedIn ? (
                  <>
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={busy}
                      onClick={async () => {
                        setBusy(true);
                        try {
                          const res = await desktopAuth.enrollRelay();
                          if (res.ok) {
                            toast.success("Desktop Magpie relay connected");
                            await refresh();
                          } else {
                            toast.error(res.error || "Relay enrollment failed");
                          }
                        } finally {
                          setBusy(false);
                        }
                      }}
                    >
                      {conn.relayOnline ? "Reconnect relay" : "Connect relay"}
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      disabled={busy}
                      onClick={async () => {
                        setBusy(true);
                        try {
                          const res = await desktopAuth.signOut();
                          await refresh();
                          if (res && !res.revoked) {
                            // Signed out here, but the server did not confirm the session ended.
                            toast.warning("Signed out on this computer", {
                              description: `${res.error ?? "The session may still be active."} End it in Settings → Account.`,
                            });
                          } else {
                            toast.success("Signed out of Desktop");
                          }
                        } finally {
                          setBusy(false);
                        }
                      }}
                    >
                      Sign out
                    </Button>
                  </>
                ) : (
                  <Button variant="outline"
                    type="button"
                    size="xs"
                    disabled={busy}
                    onClick={() => void desktopAuth.startBrowserSignIn()}
                  >
                    Sign in via browser
                  </Button>
                )}
              </div>
            }
          />
        )}
      </SettingsCard>
    </SettingsSection>
  );
}
