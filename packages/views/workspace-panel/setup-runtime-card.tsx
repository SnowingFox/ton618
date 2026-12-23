import * as React from "react";
import { Check, Cloud, Laptop, Play, Server } from "lucide-react";
import {
  MAX_CONCURRENT_CREW,
  type ExecutionTarget,
  type HarnessId,
  type Thread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  HarnessLogo,
  Input,
  Pressable,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Switch,
  cn,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { isMachineAsleep, machineStatusMeta } from "../machines/machine-model";
import { ModelPicker } from "../model-picker/model-picker";
import { PlaceProblem } from "../projects/place-problem";
import { SetupEnvVarsEditor } from "./setup-env-vars-editor";
import {
  MACHINE_PREFIX,
  SAME_AS_BOT,
  TARGET_PREFIX,
  useSetupRuntimeForm,
} from "./use-setup-runtime-form";

function TargetGlyph({ kind }: { kind: ExecutionTarget["kind"] }): React.JSX.Element {
  return kind === "local" ? (
    <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
  ) : (
    <Server className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
  );
}

function SetupFieldRow({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-h-9 items-center justify-between gap-3 py-1.5">
      <div className="flex min-w-0 flex-col">
        <span className="text-caption font-medium text-foreground">{label}</span>
        {hint && (
          <span className="text-[10.5px] leading-3.5 text-muted-foreground-3">
            {hint}
          </span>
        )}
      </div>
      <div className="flex shrink-0 items-center justify-end gap-1.5">{children}</div>
    </div>
  );
}

export interface SetupRuntimeCardProps {
  botId: string;
  bot?: Thread;
  loadingCaptains: boolean;
}

export function SetupRuntimeCard({
  botId,
  bot,
  loadingCaptains,
}: SetupRuntimeCardProps): React.JSX.Element {
  const form = useSetupRuntimeForm(botId, bot);

  const renderRuntimeLabel = (value: string, sameLabel?: string): React.ReactNode => {
    if (value === SAME_AS_BOT) return sameLabel ?? "Same as bot";
    if (value.startsWith(MACHINE_PREFIX)) {
      const m = form.machines.find((item) => item.id === value.slice(MACHINE_PREFIX.length));
      if (!m) return "Cloud machine (no longer available)";
      const meta = machineStatusMeta(m);
      return (
        <span className="flex min-w-0 items-center gap-1.5">
          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
          <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
          <span className="truncate">{m.name}</span>
        </span>
      );
    }
    if (value.startsWith(TARGET_PREFIX)) {
      const t = form.targets.find((item) => item.id === value.slice(TARGET_PREFIX.length));
      if (!t) return "Select runtime";
      return (
        <span className="flex min-w-0 items-center gap-1.5">
          <TargetGlyph kind={t.kind} />
          <span className="truncate">{t.name}</span>
        </span>
      );
    }
    return "Select runtime";
  };

  const loadingConfig = (!bot && loadingCaptains) || form.targetsLoading;

  return (
    <section
      data-slot="setup-runtime-card"
      className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <div className="flex items-center justify-between pb-1">
        <span className="text-micro font-medium text-muted-foreground-1">
          Runtime &amp; Crew Defaults
        </span>
        {form.activeBotMachine &&
          form.activeBotMachineMeta &&
          form.activeBotMachineStatus && (
            <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground-2">
              {form.activeBotMachineStatus === "waking" ||
              form.activeBotMachineStatus === "starting" ? (
                <DotGridLoader size={9} label={form.activeBotMachineMeta.label} />
              ) : (
                <span
                  className={cn(
                    "size-1.5 rounded-full",
                    form.activeBotMachineMeta.dotClass,
                  )}
                />
              )}
              <span>{form.activeBotMachineMeta.label}</span>
              {(isMachineAsleep(form.activeBotMachineStatus) ||
                form.activeBotMachineStatus === "error") && (
                <Pressable
                  type="button"
                  disabled={form.wakingMachine}
                  onClick={form.wakeActiveMachine}
                  className="inline-flex h-5 cursor-pointer items-center gap-0.5 rounded-sm border-[0.5px] border-border-2 bg-button px-1.5 text-[10.5px] font-medium text-foreground hover:bg-button-hover disabled:opacity-50"
                >
                  <Play className="size-2.5 fill-current" />
                  <span>Wake</span>
                </Pressable>
              )}
            </span>
          )}
      </div>

      {loadingConfig ? (
        <div className="flex flex-col gap-2 py-1" aria-hidden="true">
          {Array.from({ length: 6 }, (_, i) => (
            <div key={i} className="flex items-center justify-between gap-3">
              <Skeleton className="h-3.5 w-24 rounded-[3px]" />
              <Skeleton className="h-7 w-36 rounded-md" />
            </div>
          ))}
        </div>
      ) : (
        <div className="flex flex-col divide-y-[0.5px] divide-border-1/70">
          <SetupFieldRow label="Captain runtime">
            <Select
              value={form.botRuntime}
              onValueChange={(v) => {
                if (!v) return;
                form.setBotRuntime(v);
              }}
            >
              <SelectTrigger size="sm" className="w-[180px]">
                <SelectValue>{renderRuntimeLabel(form.botRuntime)}</SelectValue>
              </SelectTrigger>
              <SelectContent className="flat-overlay">
                {form.standaloneTargets.length > 0 && (
                  <SelectGroup>
                    <SelectLabel>Local &amp; SSH</SelectLabel>
                    {form.standaloneTargets.map((t) => (
                      <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`} disabled={Boolean(form.problemAt(t))}>
                        <span className="flex min-w-0 items-center gap-1.5">
                          <TargetGlyph kind={t.kind} />
                          <span className="truncate">{t.name}</span>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectGroup>
                )}
              </SelectContent>
            </Select>
          </SetupFieldRow>

          <PlaceProblem className="py-1.5 text-right">{form.botProblem}</PlaceProblem>
          <SetupFieldRow label="Crew placement">
            <Select
              value={form.crewRuntime}
              onValueChange={(v) => {
                if (!v) return;
                form.setCrewRuntime(v);
              }}
            >
              <SelectTrigger size="sm" className="w-[180px]">
                <SelectValue>
                  {renderRuntimeLabel(form.crewRuntime, "Same as bot")}
                </SelectValue>
              </SelectTrigger>
              <SelectContent className="flat-overlay">
                <SelectItem value={SAME_AS_BOT}>Same as bot</SelectItem>
                {form.standaloneTargets.length > 0 && (
                  <SelectGroup>
                    <SelectLabel>Local &amp; SSH</SelectLabel>
                    {form.standaloneTargets.map((t) => (
                      <SelectItem key={t.id} value={`${TARGET_PREFIX}${t.id}`} disabled={Boolean(form.problemAt(t))}>
                        <span className="flex min-w-0 items-center gap-1.5">
                          <TargetGlyph kind={t.kind} />
                          <span className="truncate">{t.name}</span>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectGroup>
                )}
              </SelectContent>
            </Select>
          </SetupFieldRow>

          <PlaceProblem className="py-1.5 text-right">{form.crewProblem}</PlaceProblem>
          <SetupFieldRow label="Crew harness">
            <Select
              value={form.crewHarness}
              onValueChange={(v) => {
                if (!v) return;
                form.selectCrewHarness(v as HarnessId);
              }}
            >
              <SelectTrigger size="sm" className="w-[180px]">
                <SelectValue>
                  <span className="flex items-center gap-1.5">
                    <HarnessLogo harness={form.crewHarness} size={13} />
                    <span>{HARNESS_META[form.crewHarness]?.label ?? form.crewHarness}</span>
                  </span>
                </SelectValue>
              </SelectTrigger>
              <SelectContent className="flat-overlay">
                {HARNESS_ORDER.map((h) => (
                  <SelectItem key={h} value={h}>
                    <span className="flex items-center gap-1.5">
                      <HarnessLogo harness={h} size={13} />
                      <span>{HARNESS_META[h].label}</span>
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SetupFieldRow>

          <SetupFieldRow label="Crew model">
            <ModelPicker
              harness={form.crewHarness}
              targetId={form.crewPickerTargetId}
              modelKey={form.crewModelKey}
              routeId={form.crewRouteId}
              effort={form.crewEffort}
              fastMode={false}
              onSelectModel={(entry) => form.selectCrewModel(entry.key, entry.routeId)}
              onEffortChange={(next) => form.selectCrewEffort(next)}
              onFastModeChange={() => {}}
            />
          </SetupFieldRow>

          <SetupFieldRow label="Max concurrent crew">
            <Input
              type="number"
              min={1}
              max={MAX_CONCURRENT_CREW}
              value={form.maxConcurrentCrew}
              onChange={(e) => {
                const val = Number.parseInt(e.target.value, 10);
                form.setMaxConcurrentCrew(Number.isFinite(val) ? val : 1);
              }}
              className="h-7 w-20 text-right font-mono text-caption tabular-nums"
            />
          </SetupFieldRow>

          <SetupFieldRow label="Branch prefix">
            <Input
              value={form.branchPrefix}
              onChange={(e) => form.setBranchPrefix(e.target.value)}
              placeholder="ton618"
              className="h-7 w-[150px] font-mono text-micro"
            />
          </SetupFieldRow>

          <SetupFieldRow label="Open PRs as draft">
            <Switch
              size="sm"
              checked={form.prDefaultDraft}
              onCheckedChange={form.setPrDefaultDraft}
            />
          </SetupFieldRow>

          <SetupFieldRow label="Auto-wake on crew finish">
            <Switch
              size="sm"
              checked={form.autoWakeOnCrewDone}
              onCheckedChange={form.setAutoWakeOnCrewDone}
            />
          </SetupFieldRow>

          <SetupFieldRow
            label="Save uploads to Drive"
            hint="Save pasted images & files under owner/YYYY-MM-DD/"
          >
            <Switch
              size="sm"
              checked={form.autoSaveUploadsToDrive}
              onCheckedChange={form.setAutoSaveUploadsToDrive}
            />
          </SetupFieldRow>

          {/* Non-secret Environment Variables */}
          <SetupEnvVarsEditor
            entries={form.envEntries}
            onAdd={form.addEnvEntry}
            onUpdateKey={form.updateEnvKey}
            onUpdateValue={form.updateEnvValue}
            onRemove={form.removeEnvEntry}
          />
        </div>
      )}

      {form.dirty && (
        <div className="mt-2 flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 pt-2.5">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={form.resetForm}
          >
            Reset
          </Button>
          <Button
            variant="plate"
            type="button"
            size="xs"
            disabled={!form.canSave}
            onClick={form.saveRuntimeConfig}
          >
            <Check className="size-3" />
            <span>{form.saving ? "Saving…" : "Save defaults"}</span>
          </Button>
        </div>
      )}
    </section>
  );
}
