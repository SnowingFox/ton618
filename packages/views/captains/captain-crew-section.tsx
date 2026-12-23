import * as React from "react";
import { ChevronRight, RotateCcw } from "lucide-react";
import {
  MAX_CONCURRENT_CREW,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type MachineView,
  type ProjectPlace,
} from "@ton618/core";
import {
  Button,
  HarnessLogo,
  Input,
  ModelLogo,
  Pressable,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  Switch,
  cn,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { ModelPicker } from "../model-picker/model-picker";
import { PlaceProblem } from "../projects/place-problem";
import {
  DialogRow,
  FLAT_SELECT_TRIGGER,
  SAME_AS_CAPTAIN,
  TARGET_PREFIX,
  TargetIcon,
  renderRuntimeTriggerLabel,
} from "./captain-dialog-model";

export interface CaptainCrewSectionProps {
  open: boolean;
  onToggleOpen: () => void;
  summaryHint: string;
  machines: readonly MachineView[];
  targets: readonly ExecutionTarget[];
  standaloneTargets: readonly ExecutionTarget[];
  selectedTarget?: ExecutionTarget;
  captainRuntimeLabel: string;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  /** Why the crew can't run on a computer: it works in the captain's project. */
  problemAt: (place: ProjectPlace) => string | undefined;
  crewRuntime: string;
  /** Why the crew can't run there in the project. */
  crewProblem?: string;
  onCrewRuntimeChange: (value: string) => void;
  crewHarness: HarnessId | typeof SAME_AS_CAPTAIN;
  onCrewHarnessChange: (value: HarnessId | typeof SAME_AS_CAPTAIN) => void;
  effectiveCrewHarness: HarnessId;
  crewModelKey: string;
  crewRouteId: string;
  onCrewModelSelect: (key: string, routeId: string) => void;
  onResetCrewModel: () => void;
  crewModelInherited: boolean;
  effectiveCrewModelLabel: string;
  crewEffort: EffortLevel;
  crewEffortPinned: boolean;
  onCrewEffortChange: (effort: EffortLevel) => void;
  maxConcurrentCrew: number;
  onMaxConcurrentCrewChange: (max: number) => void;
  branchPrefix: string;
  onBranchPrefixChange: (prefix: string) => void;
  prDefaultDraft: boolean;
  onPrDefaultDraftChange: (checked: boolean) => void;
  autoWakeOnCrewDone: boolean;
  onAutoWakeOnCrewDoneChange: (checked: boolean) => void;
  autoSaveUploadsToDrive: boolean;
  onAutoSaveUploadsToDriveChange: (checked: boolean) => void;
}

export function CaptainCrewSection({
  open,
  onToggleOpen,
  summaryHint,
  machines,
  targets,
  standaloneTargets,
  selectedTarget,
  captainRuntimeLabel,
  modelKey,
  routeId,
  effort,
  problemAt,
  crewRuntime,
  crewProblem,
  onCrewRuntimeChange,
  crewHarness,
  onCrewHarnessChange,
  effectiveCrewHarness,
  crewModelKey,
  crewRouteId,
  onCrewModelSelect,
  onResetCrewModel,
  crewModelInherited,
  effectiveCrewModelLabel,
  crewEffort,
  crewEffortPinned,
  onCrewEffortChange,
  maxConcurrentCrew,
  onMaxConcurrentCrewChange,
  branchPrefix,
  onBranchPrefixChange,
  prDefaultDraft,
  onPrDefaultDraftChange,
  autoWakeOnCrewDone,
  onAutoWakeOnCrewDoneChange,
  autoSaveUploadsToDrive,
  onAutoSaveUploadsToDriveChange,
}: CaptainCrewSectionProps): React.JSX.Element {
  const crewPanelId = React.useId();

  return (
    <div data-slot="crew-environment-section" className="py-2">
      <Pressable
        type="button"
        aria-expanded={open}
        aria-controls={crewPanelId}
        onClick={onToggleOpen}
        className="-mx-2 flex w-[calc(100%+1rem)] cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left transition-colors duration-150 outline-none hover:bg-secondary/50 focus-visible:ring-1 focus-visible:ring-ring/40"
      >
        <span className="flex items-center gap-1.5 text-label font-medium text-foreground">
          <ChevronRight
            aria-hidden="true"
            className={cn(
              "size-3.5 text-muted-foreground-2 transition-transform duration-150",
              open && "rotate-90",
            )}
          />
          <span>Crew &amp; Environment</span>
        </span>
        <span className="truncate text-micro text-muted-foreground-3 tabular-nums">
          {summaryHint}
        </span>
      </Pressable>
      <div
        id={crewPanelId}
        className="ton-collapse-grid"
        data-open={open ? "true" : "false"}
        aria-hidden={!open || undefined}
        inert={!open || undefined}
      >
        <div>
          <div className="mt-1.5 mb-0.5 flex flex-col divide-y-[0.5px] divide-border-1/70 rounded-lg border-[0.5px] border-border-1/80 bg-section/60 px-3 py-0.5">
            <div className="flex flex-col">
              <DialogRow label="Crew runtime">
                <Select
                  value={crewRuntime}
                  onValueChange={(v) => v && onCrewRuntimeChange(v)}
                >
                  <SelectTrigger
                    size="sm"
                    aria-label="Crew runtime"
                    aria-invalid={crewProblem ? true : undefined}
                    className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[190px]")}
                  >
                    <SelectValue className="min-w-0 justify-end">
                      {renderRuntimeTriggerLabel(
                        crewRuntime,
                        machines,
                        targets,
                        "Same as captain",
                      )}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent align="end" className="flat-overlay">
                    <SelectItem value={SAME_AS_CAPTAIN}>
                      Same as captain
                    </SelectItem>
                    {standaloneTargets.length > 0 && (
                      <SelectGroup>
                        <SelectLabel>Local &amp; SSH</SelectLabel>
                        {standaloneTargets.map((t) => (
                          <SelectItem
                            key={t.id}
                            value={`${TARGET_PREFIX}${t.id}`}
                            disabled={Boolean(problemAt(t))}
                          >
                            <span className="flex min-w-0 items-center gap-1.5">
                              <TargetIcon kind={t.kind} />
                              <span className="truncate">{t.name}</span>
                            </span>
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    )}
                  </SelectContent>
                </Select>
              </DialogRow>
              <PlaceProblem className="-mt-1 pb-1.5 text-right">{crewProblem}</PlaceProblem>
              {crewRuntime === SAME_AS_CAPTAIN && (
                <p
                  data-slot="crew-inherit-hint"
                  className="-mt-1 truncate pb-1.5 text-micro text-muted-foreground-2"
                  title={`Crew run on ${captainRuntimeLabel} with ${effectiveCrewModelLabel}`}
                >
                  Crew run on {captainRuntimeLabel} with{" "}
                  <ModelLogo
                    model={`${crewModelInherited ? modelKey : crewModelKey} ${effectiveCrewModelLabel}`}
                    size={11}
                    mono
                    className="inline-block -translate-y-px align-middle"
                  />{" "}
                  {effectiveCrewModelLabel}
                </p>
              )}
            </div>

            <DialogRow label="Crew harness">
              <Select
                value={crewHarness}
                onValueChange={(v) => {
                  if (!v) return;
                  onCrewHarnessChange(v as HarnessId | typeof SAME_AS_CAPTAIN);
                  if (v === SAME_AS_CAPTAIN) {
                    onResetCrewModel();
                  }
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="Crew harness"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[190px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    {crewHarness === SAME_AS_CAPTAIN ? (
                      "Same as captain"
                    ) : (
                      <span className="flex min-w-0 items-center gap-1.5">
                        <HarnessLogo harness={crewHarness} size={13} />
                        <span className="truncate">
                          {HARNESS_META[crewHarness]?.label ?? crewHarness}
                        </span>
                      </span>
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  <SelectItem value={SAME_AS_CAPTAIN}>
                    Same as captain
                  </SelectItem>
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
            </DialogRow>

            <DialogRow
              label="Crew model"
              hint={crewModelInherited ? "Same as captain" : "Custom"}
            >
              <div className="flex min-w-0 items-center justify-end gap-1">
                {/* Left of the picker, so the picker stays flush right like Model above. */}
                {!crewModelInherited && crewHarness === SAME_AS_CAPTAIN && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    title="Same as captain"
                    aria-label="Use the captain's model for crew"
                    onClick={onResetCrewModel}
                  >
                    <RotateCcw className="size-3" />
                  </Button>
                )}
                <ModelPicker
                  harness={effectiveCrewHarness}
                  targetId={selectedTarget?.id ?? null}
                  modelKey={crewModelKey || modelKey}
                  routeId={crewModelKey ? crewRouteId : routeId}
                  effort={crewEffortPinned ? crewEffort : effort}
                  fastMode={false}
                  className={cn(
                    "-mr-2 max-w-[200px] hover:bg-secondary/65",
                    crewModelInherited && "text-muted-foreground-1",
                  )}
                  onSelectModel={(entry) =>
                    onCrewModelSelect(entry.key, entry.routeId)
                  }
                  onEffortChange={onCrewEffortChange}
                  onFastModeChange={() => {}}
                />
              </div>
            </DialogRow>

            <DialogRow label="Max concurrent crew">
              <Input
                type="number"
                min={1}
                max={MAX_CONCURRENT_CREW}
                value={maxConcurrentCrew}
                onChange={(e) => {
                  const val = Number.parseInt(e.target.value, 10);
                  onMaxConcurrentCrewChange(Number.isFinite(val) ? val : 1);
                }}
                className="h-7 w-16 border-[0.5px] border-border-2/70 bg-transparent px-2 text-right font-mono text-caption tabular-nums transition-colors duration-150 hover:border-border-3 focus-visible:bg-card"
              />
            </DialogRow>

            <DialogRow label="Branch prefix">
              <Input
                value={branchPrefix}
                onChange={(e) => onBranchPrefixChange(e.target.value)}
                placeholder="ton618"
                className="h-7 w-[140px] border-[0.5px] border-border-2/70 bg-transparent px-2 text-right font-mono text-micro transition-colors duration-150 hover:border-border-3 focus-visible:bg-card"
              />
            </DialogRow>

            <DialogRow label="Draft PRs" hint="Open crew PRs as drafts">
              <Switch
                size="sm"
                checked={prDefaultDraft}
                onCheckedChange={onPrDefaultDraftChange}
              />
            </DialogRow>

            <DialogRow
              label="Auto-wake on crew finish"
              hint="Resume captain when a crew run settles"
            >
              <Switch
                size="sm"
                checked={autoWakeOnCrewDone}
                onCheckedChange={onAutoWakeOnCrewDoneChange}
              />
            </DialogRow>

            <DialogRow
              label="Save uploads to Drive"
              hint="Save pasted images & files to owner/YYYY-MM-DD/"
            >
              <Switch
                size="sm"
                checked={autoSaveUploadsToDrive}
                onCheckedChange={onAutoSaveUploadsToDriveChange}
              />
            </DialogRow>
          </div>
        </div>
      </div>
    </div>
  );
}
