import * as React from "react";
import {
  useBootstrap,
  useComposerStore,
  useShellStore,
  useThemeStore,
  useUpdatePreferences,
  type EffortLevel,
  type HarnessId,
  type ModelGroupingMode,
} from "@ton618/core";
import {
  Button,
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
import { getEffortLabel, HARNESS_META, HARNESS_ORDER } from "../common/format";

const EFFORTS: readonly EffortLevel[] = ["low", "medium", "high", "xhigh", "max"];

export function GeneralSettings(): React.JSX.Element {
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
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          General
        </h1>
        <p className="text-caption text-muted-foreground-2">
          Default agent harness, composer input behavior, and workspace basics.
        </p>
      </div>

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
                {workspace?.name || "TON 618 Local"}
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
    </div>
  );
}
