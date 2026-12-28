import * as React from "react";
import { Check } from "lucide-react";
import type { CaptainCard, ExecutionTarget, HarnessId, Project } from "@ton618/core";
import {
  Button,
  HarnessLogo,
  Input,
  Pressable,
  SegmentedControl,
  SegmentedControlItem,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
} from "@ton618/ui";
import { AvatarEditor } from "../captains/avatar-editor";
import { CaptainAvatar } from "../captains/captain-avatar";
import {
  DialogRow,
  FLAT_SELECT_TRIGGER,
  NO_PROJECT,
  isHarnessInstalled,
} from "../captains/captain-dialog-model";
import type { useAvatarDraft } from "../captains/use-avatar-draft";
import type { LocalWorkOffer } from "../cloud/local-work-offer";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { ModelPicker } from "../model-picker/model-picker";
import { IN_CLOUD, MachineMenu, type MenuComputer } from "../projects/machine-menu";
import { PlaceProblem } from "../projects/place-problem";
import { ProjectPicker } from "../projects/project-picker";
import { RuntimeBadge } from "./connector-row";

export type ConnectorAgentMode = "create" | "existing";

export interface AddConnectorAgentFieldsProps {
  agentMode: ConnectorAgentMode;
  onAgentModeChange: (mode: ConnectorAgentMode) => void;
  existingAgents: readonly CaptainCard[];
  selectedAgentId: string;
  onSelectAgentId: (id: string) => void;
  agentName: string;
  onAgentNameChange: (name: string) => void;
  avatarDraft: ReturnType<typeof useAvatarDraft>;
  runtime: string;
  waitingRuntime: boolean;
  cloudOn: boolean;
  computers: readonly MenuComputer[];
  selectedTarget?: ExecutionTarget;
  placeProblem?: string;
  localWork: LocalWorkOffer;
  onPickRuntime: (value: string) => void;
  onAddDevice?: () => void;
  projects: readonly Project[];
  projectId: string;
  selectedProject?: Project;
  targetsPending: boolean;
  targets: readonly ExecutionTarget[];
  onSelectProject: (value: string) => void;
  harness: HarnessId;
  onSelectHarness: (value: HarnessId) => void;
  modelKey: string;
  routeId: string;
  onSelectModel: (key: string, routeId: string) => void;
}

/** Step 1 agent fields inside AddConnectorDialog: Create new managed agent (with Runtime picker) or Bind existing. */
export function AddConnectorAgentFields(p: AddConnectorAgentFieldsProps): React.JSX.Element {
  return (
    <>
      <div className="mb-3 flex items-center justify-between gap-3">
        <span className="text-caption text-muted-foreground-2">Managed agent</span>
        <SegmentedControl aria-label="Managed agent mode">
          <SegmentedControlItem
            size="sm"
            active={p.agentMode === "create"}
            onClick={() => p.onAgentModeChange("create")}
          >
            Create new
          </SegmentedControlItem>
          <SegmentedControlItem
            size="sm"
            active={p.agentMode === "existing"}
            onClick={() => p.onAgentModeChange("existing")}
          >
            Bind existing{p.existingAgents.length > 0 ? ` (${p.existingAgents.length})` : ""}
          </SegmentedControlItem>
        </SegmentedControl>
      </div>

      {p.agentMode === "create" ? (
        <div className="flex flex-col">
          <div className="flex items-center gap-3 pb-3">
            <AvatarEditor {...p.avatarDraft} name={p.agentName.trim() || "Agent"} size={44} />
            <Input
              autoFocus
              value={p.agentName}
              onChange={(e) => p.onAgentNameChange(e.target.value)}
              placeholder="Agent name (e.g. Feishu Support)"
              aria-label="Managed agent name"
              maxLength={60}
              className="h-9 flex-1 text-label font-medium"
            />
          </div>

          <div className="flex flex-col divide-y-[0.5px] divide-border-1/80 border-t-[0.5px] border-border-1/80">
            <div className="flex flex-col">
              <DialogRow label="Runtime" hint="Cloud sandbox or your device">
                <MachineMenu
                  slot="add-connector-runtime"
                  align="end"
                  className="-mr-2 max-w-[230px] font-normal"
                  value={p.waitingRuntime ? undefined : p.runtime || undefined}
                  loading={p.waitingRuntime}
                  cloud={p.cloudOn}
                  computers={p.computers}
                  problem={p.placeProblem}
                  branch={
                    p.selectedProject?.repoUrl?.trim()
                      ? p.selectedProject.defaultBranch || "main"
                      : undefined
                  }
                  localWork={p.localWork}
                  onPick={p.onPickRuntime}
                  onAddDevice={p.onAddDevice}
                />
              </DialogRow>
              {p.placeProblem && (
                <PlaceProblem className="mb-2 text-right">{p.placeProblem}</PlaceProblem>
              )}
            </div>

            <DialogRow label="Project" hint="Optional">
              <ProjectPicker
                projects={[...p.projects]}
                value={p.projectId}
                noneValue={NO_PROJECT}
                selectedProject={p.selectedProject}
                targets={p.targetsPending ? undefined : [...p.targets]}
                cloudEnabled={p.cloudOn}
                triggerClassName="-mr-2 max-w-[230px]"
                onSelect={p.onSelectProject}
              />
            </DialogRow>

            <DialogRow label="Harness">
              <Select
                value={p.harness}
                onValueChange={(v) => {
                  if (v) p.onSelectHarness(v as HarnessId);
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="Harness"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[210px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <HarnessLogo harness={p.harness} size={13} />
                      <span className="truncate">{HARNESS_META[p.harness]?.label ?? p.harness}</span>
                    </span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  {HARNESS_ORDER.map((h) => {
                    const installed =
                      p.runtime === IN_CLOUD || isHarnessInstalled(p.selectedTarget, h);
                    return (
                      <SelectItem key={h} value={h} disabled={!installed}>
                        <span className="flex w-full items-center gap-1.5">
                          <HarnessLogo harness={h} size={13} />
                          <span>{HARNESS_META[h].label}</span>
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
            </DialogRow>

            <DialogRow label="Model">
              <ModelPicker
                harness={p.harness}
                targetId={p.runtime === IN_CLOUD ? null : p.selectedTarget?.id ?? null}
                modelKey={p.modelKey}
                routeId={p.routeId}
                effort="high"
                fastMode={false}
                className="-mr-2 max-w-[240px] text-caption hover:bg-secondary/65"
                onSelectModel={(entry) => p.onSelectModel(entry.key, entry.routeId)}
                onEffortChange={() => {}}
                onFastModeChange={() => {}}
              />
            </DialogRow>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-1.5 border-t-[0.5px] border-border-1/80 pt-3 pb-2">
          {p.existingAgents.length === 0 ? (
            <div className="flex flex-col items-center gap-2 rounded-lg bg-section px-4 py-6 text-center">
              <p className="text-caption text-muted-foreground-2">
                No managed connector agents yet.
              </p>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => p.onAgentModeChange("create")}
              >
                Create new agent
              </Button>
            </div>
          ) : (
            <div
              role="radiogroup"
              aria-label="Managed connector agents"
              className="flex max-h-52 flex-col gap-1 overflow-y-auto"
            >
              {p.existingAgents.map((a) => {
                const selected = a.id === p.selectedAgentId;
                return (
                  <Pressable
                    key={a.id}
                    role="radio"
                    aria-checked={selected}
                    onClick={() => p.onSelectAgentId(a.id)}
                    className={cn(
                      "flex h-10 w-full items-center gap-2.5 rounded-md px-2.5 text-left transition-colors",
                      selected ? "bg-secondary text-foreground" : "text-foreground hover:bg-section",
                    )}
                  >
                    <CaptainAvatar avatar={a.captainAvatar} name={a.title || "Agent"} seed={a.id} size={22} />
                    <span className="min-w-0 flex-1 truncate text-label font-medium">
                      {a.title || "Managed agent"}
                    </span>
                    <span className="inline-flex shrink-0 items-center gap-1 text-caption text-muted-foreground-2">
                      <RuntimeBadge runOn={a.runOn} targetName={a.targetName} />
                    </span>
                    {selected && <Check className="size-3.5 shrink-0 text-foreground" strokeWidth={1.75} />}
                  </Pressable>
                );
              })}
            </div>
          )}
        </div>
      )}
    </>
  );
}
