import * as React from "react";
import {
  forgetPersonStorage,
  useComposerStore,
  usePlatform,
  useShellStore,
  useThemeStore,
  useUpdatePreferences,
  useWorkspaceStore,
  type EffortLevel,
  type HarnessId,
  type ModelGroupingMode,
  type PlatformDesktopConnection,
} from "@ton618/core";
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
} from "@ton618/ui";
import { AnswerAdsSetting } from "../ads/answer-ads-setting";
import { getEffortLabel, HARNESS_META, HARNESS_ORDER } from "../common/format";
import { SettingsPage } from "./settings-page";

const EFFORTS: readonly EffortLevel[] = ["low", "medium", "high", "xhigh", "max"];
const DEFAULT_REMOTE_URL = "https://ton618.ai-skills.sh";

export function GeneralSettings(): React.JSX.Element {
  const platform = usePlatform();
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

  return (
    <SettingsPage title="General">
      <SettingsCard>
        <SettingsRow
          title="Harness"
          description="For new threads"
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
              <SelectTrigger size="sm" variant="quiet" aria-label="Harness" className="-mr-2">
                <SelectValue>{HARNESS_META[harness].label}</SelectValue>
              </SelectTrigger>
              <SelectContent align="end" alignItemWithTrigger={false}>
                {HARNESS_ORDER.map((id) => (
                  <SelectItem key={id} value={id}>{HARNESS_META[id].label}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          }
        />
        <SettingsRow
          title="Reasoning"
          description="How long a model thinks"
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
              <SelectTrigger size="sm" variant="quiet" aria-label="Reasoning" className="-mr-2">
                <SelectValue>{getEffortLabel(effort)}</SelectValue>
              </SelectTrigger>
              <SelectContent align="end" alignItemWithTrigger={false}>
                {EFFORTS.map((e) => (
                  <SelectItem key={e} value={e}>{getEffortLabel(e)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          }
        />
        <SettingsRow
          title="Model list"
          description="How the picker groups models"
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
              <SelectTrigger size="sm" variant="quiet" aria-label="Model list" className="-mr-2">
                <SelectValue>{modelGrouping === "route" ? "By route" : "By provider"}</SelectValue>
              </SelectTrigger>
              <SelectContent align="end" alignItemWithTrigger={false}>
                <SelectItem value="route">By route</SelectItem>
                <SelectItem value="provider">By provider</SelectItem>
              </SelectContent>
            </Select>
          }
        />
        <SettingsRow
          title="Send with Enter"
          description={enterToSend ? "Shift Enter for a new line" : "Send with ⌘ Enter"}
          control={
            <Switch
              aria-label="Send with Enter"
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
          title="Welcome suggestions"
          description="On the start page"
          control={
            <Switch
              aria-label="Welcome suggestions"
              checked={!welcomeDismissed}
              onCheckedChange={(checked) => setWelcomeDismissed(!checked)}
            />
          }
        />
      </SettingsCard>

      <AnswerAdsSetting />

      {platform.desktopAuth && (
        <DesktopServerConnectionSection desktopAuth={platform.desktopAuth} />
      )}
    </SettingsPage>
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
      title="Desktop"
    >
      <SettingsCard>
        <SettingsRow
          title="Server"
          description={mode === "remote" ? "Elsewhere, with your sign-in" : "On this computer"}
          control={
            <SegmentedControl aria-label="Server">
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
            title="Address"
            control={
              <div className="flex items-center gap-1.5">
                <Input
                  value={remoteUrl}
                  onChange={(e) => setRemoteUrl(e.target.value)}
                  placeholder={DEFAULT_REMOTE_URL}
                  aria-label="Address of the server"
                  className="h-7 w-40 sm:w-56"
                />
                <Button variant="outline"
                  type="button"
                  size="sm"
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
            title="Back to this computer"
            control={
              <Button
                type="button"
                variant="outline"
                size="sm"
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
            title="Magpie relay"
            description={
              conn.signedIn
                ? conn.relayOnline
                  ? "Your sandboxes use this computer's Magpie"
                  : "Not connected"
                : "Sign in first"
            }
            control={
              <div className="flex items-center gap-1.5">
                {conn.signedIn ? (
                  <>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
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
                      size="sm"
                      disabled={busy}
                      onClick={async () => {
                        setBusy(true);
                        const leaving = useWorkspaceStore.getState().lastUserId;
                        try {
                          const res = await desktopAuth.signOut();
                          // The app is signed out now, whatever the server said.
                          if (leaving) forgetPersonStorage(leaving);
                          await refresh();
                          if (res && !res.revoked) {
                            // Signed out here, but the server did not confirm the session ended.
                            toast.warning("Signed out on this computer", {
                              description: `${res.error ?? "The session may still be active."} End it in Settings → Profile.`,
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
                    size="sm"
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
