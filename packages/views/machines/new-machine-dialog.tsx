import * as React from "react";
import { AlertTriangle, Check, Lock } from "lucide-react";
import {
  useCreateMachine,
  useMachinesConfig,
  useProjects,
  type CreateMachineInput,
  type MachineDetail,
  type MachineProviderId,
  type MachineSize,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { FundingSheet, useFundingGate } from "../billing/funding-sheet";
import { AddProjectDialog } from "../projects/add-project-dialog";
import {
  NoProjectsHint,
  ProjectPickerFooter,
  routeProjectPick,
} from "../projects/project-picker";
import {
  PHONE_SHEET,
  PHONE_SHEET_BODY,
  PHONE_SHEET_FOOTER,
  PHONE_SHEET_HEADER,
  useIsPhone,
} from "../settings/responsive";
import {
  availableProviders,
  formatMicrosUsd,
  pickDefaultSize,
  providerLabel,
  resolveSizeOptions,
  type MachineSizeOption,
} from "./machine-model";

const NO_PROJECT = "__none__";

export interface NewMachineDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Preselect a project (its environment decides repos and setup). */
  defaultProjectId?: string;
  /** Called once the server accepted the machine (it keeps starting in the background). */
  onCreated?: (machine: MachineDetail) => void;
}

export function NewMachineDialog({
  open,
  onOpenChange,
  defaultProjectId,
  onCreated,
}: NewMachineDialogProps): React.JSX.Element {
  const isPhone = useIsPhone();
  // Owned here (not by the form) so its callbacks still run after the dialog closes.
  const createMachine = useCreateMachine();
  const handleCreate = (input: CreateMachineInput) => {
    createMachine.mutate(input, {
      onSuccess: (machine) => {
        toast.success(`${machine.name} is starting`);
        onCreated?.(machine);
      },
      onError: (err) => toast.error(`Couldn't create the machine: ${err.message}`),
    });
    // The card appears right away in "Starting"; live updates take it from there.
    onOpenChange(false);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className={cn("gap-0 sm:max-w-[600px]", PHONE_SHEET)}
        initialFocus={!isPhone}
      >
        {open && (
          <NewMachineForm
            defaultProjectId={defaultProjectId}
            onClose={() => onOpenChange(false)}
            onCreate={handleCreate}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function NewMachineForm({
  defaultProjectId,
  onClose,
  onCreate,
}: {
  defaultProjectId?: string;
  onClose: () => void;
  onCreate: (input: CreateMachineInput) => void;
}): React.JSX.Element {
  const configQuery = useMachinesConfig();
  const projectsQuery = useProjects();
  const fundingGate = useFundingGate();
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const projectTriggerRef = React.useRef<HTMLButtonElement>(null);

  const config = configQuery.data;
  const providers = React.useMemo(
    () => availableProviders(config?.providers ?? []),
    [config?.providers],
  );
  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);

  const [name, setName] = React.useState("");
  const [projectId, setProjectId] = React.useState<string>(defaultProjectId ?? NO_PROJECT);
  const [providerId, setProviderId] = React.useState<MachineProviderId | null>(null);
  const [sizeId, setSizeId] = React.useState<string | null>(null);

  const provider =
    providers.find((p) => p.id === providerId) ??
    providers.find((p) => p.id === config?.defaultProvider) ??
    providers.find((p) => p.isDefault) ??
    providers[0];

  const sizeOptions = React.useMemo(
    () => resolveSizeOptions(config?.sizes ?? [], provider),
    [config?.sizes, provider],
  );
  const effectiveSize = sizeOptions.some((o) => o.size.id === sizeId && !o.disabled)
    ? (sizeId ?? undefined)
    : pickDefaultSize(sizeOptions);

  const fundingNeeds = fundingGate.checkFunding({
    runsOnCloud: true,
    usesOfficialModel: false,
  });
  const serverUnavailableReason = !config
    ? undefined
    : !config.enabled
      ? "Cloud machines are turned off on this server."
      : providers.length === 0
        ? "Cloud machines aren't available on this server."
        : undefined;
  const needsFunding =
    Boolean(config && !serverUnavailableReason) &&
    (!effectiveSize || fundingNeeds.length > 0);
  const disabledReason =
    serverUnavailableReason ??
    (needsFunding
      ? !effectiveSize
        ? "Your current plan doesn’t include cloud machines yet."
        : "Your workspace is out of credits."
      : undefined);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (needsFunding) {
      setFundingOpen(true);
      return;
    }
    if (disabledReason || !provider || !effectiveSize) return;
    onCreate({
      name: name.trim() || undefined,
      projectId: projectId === NO_PROJECT ? undefined : projectId,
      size: effectiveSize,
      provider: provider.id,
    });
  };

  const selectedProject = projects.find((p) => p.id === projectId);
  // Only once the list has loaded, so the hint never flashes while projects are loading.
  const noProjectsYet = projectsQuery.isSuccess && projects.length === 0;

  return (
    <>
      <form onSubmit={handleSubmit} className="flex min-h-0 flex-col max-sm:flex-1">
        <DialogHeader className={cn("pb-4", PHONE_SHEET_HEADER)}>
          <DialogTitle>New cloud machine</DialogTitle>
          <DialogDescription className="text-caption">
            A Linux machine for agents. It sleeps when idle and costs nothing
            while asleep; the next message wakes it.
          </DialogDescription>
        </DialogHeader>

        <div className={cn("flex min-w-0 flex-col gap-4", PHONE_SHEET_BODY)}>
          {needsFunding && (
            <div className="flex flex-wrap items-center justify-between gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-secondary/70 px-3.5 py-2.5 text-caption">
              <div className="flex min-w-0 flex-1 items-start gap-2">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                <span className="text-foreground">
                  {!effectiveSize
                    ? "Cloud machines unlock with a plan or purchased credit balance."
                    : "Your workspace is out of credits. Add credits or upgrade to start cloud machines."}
                </span>
              </div>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => setFundingOpen(true)}
              >
                Choose a plan / Add credits
              </Button>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor="machine-name" className="text-caption text-muted-foreground-1">
                Name
              </Label>
              <Input
                id="machine-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={selectedProject ? `${selectedProject.name} machine` : "New machine"}
                autoFocus
              />
            </div>
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label className="text-caption text-muted-foreground-1">Project</Label>
              <Select
                value={projectId}
                onValueChange={(v) =>
                  routeProjectPick(v, {
                    onPick: setProjectId,
                    onAdd: () => setAddProjectOpen(true),
                  })
                }
              >
                <SelectTrigger ref={projectTriggerRef} className="w-full">
                  <SelectValue>
                    {selectedProject ? selectedProject.name : "No project"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NO_PROJECT}>No project</SelectItem>
                  {projects.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                  <ProjectPickerFooter />
                </SelectContent>
              </Select>
            </div>
          </div>
          <p className="-mt-2 text-micro text-muted-foreground-2">
            {selectedProject ? (
              `Uses ${selectedProject.name}'s dev environment: its repositories, setup scripts and startup tasks.`
            ) : noProjectsYet ? (
              <NoProjectsHint
                lead="No projects yet, so the machine starts empty"
                onAdd={() => setAddProjectOpen(true)}
              />
            ) : (
              "Without a project the machine starts empty."
            )}
          </p>

          <div className="flex min-w-0 flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label className="text-caption text-muted-foreground-1">Size</Label>
              {providers.length > 1 && provider && (
                <div className="inline-flex rounded-md bg-secondary p-0.5" role="radiogroup" aria-label="Provider">
                  {providers.map((p) => (
                    <Button variant="ghost"
                      key={p.id}
                      type="button"
                      role="radio"
                      aria-checked={p.id === provider.id}
                      onClick={() => setProviderId(p.id)}
                      className={cn(
                        "h-6 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors",
                        p.id === provider.id
                          ? "bg-card text-foreground shadow-plate"
                          : "text-muted-foreground-1 hover:text-foreground",
                      )}
                    >
                      {providerLabel(p.id)}
                    </Button>
                  ))}
                </div>
              )}
            </div>
            <SizeTable
              loading={configQuery.isLoading}
              options={sizeOptions}
              value={effectiveSize}
              onChange={setSizeId}
            />
            <p className="text-micro text-muted-foreground-2">
              You pay only while a machine is awake, plus a 2-minute wind-down each
              time it sleeps. Machine minutes: 1 per minute for every 4 GB of RAM.
            </p>
          </div>
        </div>

        <DialogFooter
          className={cn("mt-4 items-center sm:justify-between", PHONE_SHEET_FOOTER)}
        >
          <span className="min-w-0 truncate text-micro text-muted-foreground-2">
            {disabledReason ??
              (provider
                ? `${providerLabel(provider.id)}${provider.capabilities.local ? " on this computer" : ""}`
                : " ")}
          </span>
          <div className="flex shrink-0 items-center gap-2 max-sm:w-full">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClose}
              className="max-sm:h-10 max-sm:flex-1"
            >
              Cancel
            </Button>
            {needsFunding ? (
              <Button variant="outline"
                type="button"
                size="sm"
                onClick={() => setFundingOpen(true)}
                className="max-sm:h-10 max-sm:flex-[2]"
              >
                Choose a plan / Add credits
              </Button>
            ) : (
              <Button variant="plate"
                type="submit"
                size="sm"
                disabled={Boolean(disabledReason) || !config}
                className="max-sm:h-10 max-sm:flex-[2]"
              >
                Create machine
              </Button>
            )}
          </div>
        </DialogFooter>
      </form>

      <FundingSheet
        open={fundingOpen}
        onOpenChange={setFundingOpen}
        needs={fundingNeeds.length > 0 ? fundingNeeds : ["machine"]}
        onFunded={() => {
          void configQuery.refetch();
        }}
      />

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        finalFocus={projectTriggerRef}
        onCreated={(project) => setProjectId(project.id)}
      />
    </>
  );
}

const SIZE_GRID =
  "grid grid-cols-[minmax(0,1.3fr)_0.7fr_0.8fr_0.8fr_0.9fr_0.9fr] items-center gap-2";

/**
 * Machine size table: vCPU, memory, disk, price per hour and machine minutes per
 * minute. Sizes above the plan (or the provider's limits) are locked with the reason.
 */
export function SizeTable({
  options,
  value,
  onChange,
  loading,
}: {
  options: readonly MachineSizeOption[];
  value?: string;
  onChange: (id: string) => void;
  loading?: boolean;
}): React.JSX.Element {
  return (
    <div
      role="radiogroup"
      aria-label="Machine size"
      className="overflow-hidden rounded-lg border-[0.5px] border-border-2 bg-card"
    >
      <div
        className={cn(
          SIZE_GRID,
          "border-b-[0.5px] border-border-1 bg-section/60 px-3 py-1.5 text-micro font-medium text-muted-foreground-2",
        )}
      >
        <span>Size</span>
        <span className="text-right">vCPU</span>
        <span className="text-right">Memory</span>
        <span className="text-right">Disk</span>
        <span className="text-right">Per hour</span>
        <span className="text-right" title="Machine minutes used per minute awake">
          Min / min
        </span>
      </div>
      <div className="divide-y-[0.5px] divide-border-1">
        {loading
          ? Array.from({ length: 6 }, (_, i) => (
              <div key={i} className={cn(SIZE_GRID, "h-9 px-3")} aria-hidden="true">
                <Skeleton className="h-3 w-20 rounded-[3px]" />
                {Array.from({ length: 5 }, (_, j) => (
                  <Skeleton key={j} className="ml-auto h-3 w-8 rounded-[3px]" />
                ))}
              </div>
            ))
          : options.map((option) => (
              <SizeRow
                key={option.size.id}
                option={option}
                selected={option.size.id === value}
                onSelect={() => onChange(option.size.id)}
              />
            ))}
      </div>
    </div>
  );
}

function SizeRow({
  option,
  selected,
  onSelect,
}: {
  option: MachineSizeOption;
  selected: boolean;
  onSelect: () => void;
}): React.JSX.Element {
  const { size, disabled, reason } = option;
  const row = (
    <Button variant="ghost"
      type="button"
      role="radio"
      aria-checked={selected}
      aria-disabled={disabled}
      disabled={disabled}
      onClick={onSelect}
      className={cn(
        SIZE_GRID,
        "h-9 w-full px-3 text-left text-caption tabular-nums transition-colors outline-none",
        disabled
          ? "cursor-not-allowed text-muted-foreground-3"
          : "cursor-pointer text-foreground hover:bg-row-hover focus-visible:bg-row-hover",
        selected && "bg-primary-soft/60 hover:bg-primary-soft/60",
      )}
    >
      <SizeName size={size} selected={selected} disabled={disabled} />
      <span className="text-right">{size.vcpu}</span>
      <span className="text-right">{size.memoryGb} GB</span>
      <span className="text-right">{size.diskGb} GB</span>
      <span className="text-right">{formatMicrosUsd(size.hourlyMicros)}</span>
      <span className="text-right">{size.machineMinutesPerMinute}</span>
    </Button>
  );
  if (!disabled || !reason) return row;
  return (
    <Tooltip>
      <TooltipTrigger render={<div />}>{row}</TooltipTrigger>
      <TooltipContent side="left">{reason}</TooltipContent>
    </Tooltip>
  );
}

function SizeName({
  size,
  selected,
  disabled,
}: {
  size: MachineSize;
  selected: boolean;
  disabled: boolean;
}): React.JSX.Element {
  return (
    <span className="flex min-w-0 items-center gap-1.5 font-medium">
      <span className="flex size-3.5 shrink-0 items-center justify-center">
        {disabled ? (
          <Lock className="size-3" />
        ) : selected ? (
          <Check className="size-3.5 text-primary-ink" />
        ) : null}
      </span>
      <span className="truncate">{size.label}</span>
      {size.id === "large" && !disabled && (
        <span className="shrink-0 text-micro font-normal text-muted-foreground-2">default</span>
      )}
    </span>
  );
}
