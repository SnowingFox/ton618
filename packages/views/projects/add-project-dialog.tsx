import * as React from "react";
import { Check, ChevronDown, Cloud, FolderOpen } from "lucide-react";
import {
  useCreateProject,
  useGitHubBranches,
  useMachinesConfig,
  useTargetBranches,
  useTargets,
  useUpdateProject,
  type ExecutionTarget,
  type GitHubRepo,
  type HarnessId,
  type Project,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  GitHubLogo,
  HarnessLogo,
  Input,
  Label,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  SpinningLoader,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import {
  DEVBOX_KIND_LABEL,
  getDevboxKind,
  getDevboxSubtitle,
  isMachineTarget,
} from "../devboxes/devbox-utils";
import {
  PHONE_SHEET,
  PHONE_SHEET_BODY,
  PHONE_SHEET_FOOTER,
  PHONE_SHEET_HEADER,
  PhoneSheet,
  useIsPhone,
} from "../settings/responsive";
import { BranchCombobox, buildBranchOptions } from "./branch-combobox";
import { useDebouncedValue } from "./combobox";
import { GitHubRepoPicker } from "./github-repo-picker";
import { PathCombobox } from "./path-combobox";

export interface AddProjectDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  defaultTargetId?: string | null;
  onCreated?: (project: Project) => void;
  /** Where focus goes on close (e.g. the project picker that opened it from another dialog). */
  finalFocus?: React.RefObject<HTMLElement | null>;
}

type Source = "folder" | "github";

/** Where a GitHub project runs: "cloud" (any cloud machine; nothing to clone now) or a device. */
export const CLOUD_PROJECT_TARGET = "cloud";

export function basenameOf(path: string): string {
  return path.replace(/\/+$/, "").split("/").filter(Boolean).pop() ?? "";
}

/** ton618's own clones on a device live here (TON-77); ~ is expanded on the device. */
export const WORKBENCH_ROOT = "~/.ton618/workbench";

/**
 * Where a GitHub repo is cloned on the chosen device: ~/.ton618/workbench/<owner>/<repo>
 * (a docker target keeps /workspace/<repo>).
 */
export function defaultCloneDir(
  target: Pick<ExecutionTarget, "kind" | "defaultCwd" | "env"> | undefined,
  repo: string | { owner?: string; name: string },
): string {
  const name = typeof repo === "string" ? repo : repo.name;
  const owner = typeof repo === "string" ? "" : (repo.owner ?? "");
  if (target?.kind === "docker") return `/workspace/${name}`;
  return owner ? `${WORKBENCH_ROOT}/${owner}/${name}` : `${WORKBENCH_ROOT}/${name}`;
}

function pickDefaultHarness(target: ExecutionTarget | undefined): HarnessId {
  const installed = HARNESS_ORDER.find((h) =>
    target?.harnesses?.some((info) => info.harness === h && info.installed),
  );
  return installed ?? "claude-code";
}

export function AddProjectDialog({
  open,
  onOpenChange,
  defaultTargetId,
  onCreated,
  finalFocus,
}: AddProjectDialogProps): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* forceBackdrop dims the dialog it was opened from (New Captain, New cloud machine). */}
      <DialogContent
        forceBackdrop
        finalFocus={finalFocus}
        className={cn("gap-0 sm:max-w-[560px]", PHONE_SHEET)}
      >
        {open && (
          <AddProjectForm
            defaultTargetId={defaultTargetId}
            onClose={() => onOpenChange(false)}
            onCreated={onCreated}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function AddProjectForm({
  defaultTargetId,
  onClose,
  onCreated,
}: {
  defaultTargetId?: string | null;
  onClose: () => void;
  onCreated?: (project: Project) => void;
}): React.JSX.Element {
  const targetsQuery = useTargets();
  const createProject = useCreateProject();
  const updateProject = useUpdateProject();

  const machinesConfig = useMachinesConfig({ retry: false });
  // Devices and devboxes (cloud machines' own targets are not places to keep a project).
  const targets = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t)),
    [targetsQuery.data],
  );
  const fallbackTargetId =
    (defaultTargetId && targets.some((t) => t.id === defaultTargetId) ? defaultTargetId : "") ||
    targets.find((t) => t.isDefault)?.id ||
    targets[0]?.id ||
    "";

  // Cloud-first: GitHub is the default source and runs on cloud machines; Folder is for a
  // device or devbox that already has the code.
  const [source, setSource] = React.useState<Source>("github");
  const [targetId, setTargetId] = React.useState(fallbackTargetId);
  React.useEffect(() => {
    if (!targetId && fallbackTargetId) setTargetId(fallbackTargetId);
  }, [fallbackTargetId, targetId]);
  const [githubTarget, setGithubTarget] = React.useState<string>(CLOUD_PROJECT_TARGET);
  const onCloud = source === "github" && githubTarget === CLOUD_PROJECT_TARGET;
  const effectiveTargetId = source === "github" ? githubTarget : targetId;
  const target = onCloud ? undefined : targets.find((t) => t.id === effectiveTargetId);

  const [cwd, setCwd] = React.useState("");
  const [repo, setRepo] = React.useState<GitHubRepo | null>(null);
  const [cloneDir, setCloneDir] = React.useState("");
  const [branch, setBranch] = React.useState("");
  const [branchTouched, setBranchTouched] = React.useState(false);
  const [name, setName] = React.useState("");
  const [nameTouched, setNameTouched] = React.useState(false);
  const [harness, setHarness] = React.useState<HarnessId>("claude-code");
  const [harnessTouched, setHarnessTouched] = React.useState(false);

  React.useEffect(() => {
    if (!harnessTouched) setHarness(pickDefaultHarness(target));
  }, [harnessTouched, target]);

  // ---- branch detection ----
  const debouncedCwd = useDebouncedValue(cwd.trim(), 350);
  const folderBranches = useTargetBranches(
    (source === "folder" && targetId) || undefined,
    debouncedCwd.length > 1 ? debouncedCwd : undefined,
    { enabled: source === "folder", staleTime: 15_000, retry: false },
  );
  const repoBranches = useGitHubBranches(repo?.owner, repo?.name, {
    enabled: source === "github",
    staleTime: 60_000,
  });
  const branchList = source === "folder" ? folderBranches.data : repoBranches.data;
  const branchLoading =
    source === "folder"
      ? folderBranches.isFetching
      : Boolean(repo) && repoBranches.isFetching;

  React.useEffect(() => {
    if (branchTouched) return;
    if (source === "github") {
      const detected =
        repoBranches.data?.defaultBranch || repoBranches.data?.current || repo?.defaultBranch;
      setBranch(detected ?? "");
    } else {
      const detected =
        folderBranches.data?.current || folderBranches.data?.defaultBranch;
      setBranch(detected && detected !== "HEAD" ? detected : "");
    }
  }, [
    branchTouched,
    folderBranches.data,
    repo?.defaultBranch,
    repoBranches.data,
    source,
  ]);

  // ---- name auto-fill ----
  React.useEffect(() => {
    if (nameTouched) return;
    if (source === "github") setName(repo?.name ?? "");
    else setName(basenameOf(cwd));
  }, [cwd, nameTouched, repo?.name, source]);

  const handleSelectRepo = (next: GitHubRepo) => {
    setRepo(next);
    setCloneDir(defaultCloneDir(target, next));
    setBranchTouched(false);
  };

  const handleTargetChange = (nextId: string) => {
    setTargetId(nextId);
    setCwd("");
    setBranchTouched(false);
  };

  const handleGithubTargetChange = (nextId: string) => {
    setGithubTarget(nextId);
    const nextTarget = targets.find((t) => t.id === nextId);
    if (repo) setCloneDir(defaultCloneDir(nextTarget, repo));
  };

  const isNewBranch =
    Boolean(branch.trim()) &&
    !buildBranchOptions(branchList, "").some((o) => o.name === branch.trim());

  const canSubmit =
    Boolean(name.trim()) &&
    (source === "folder"
      ? Boolean(targetId) && Boolean(cwd.trim())
      : Boolean(repo) && (onCloud || Boolean(target && cloneDir.trim())));

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault();
    if (!canSubmit) return;
    const trimmedBranch = branch.trim();

    const finish = (project: Project) => {
      toast.success(`Added ${project.name}`);
      onClose();
      onCreated?.(project);
    };

    if (source === "folder") {
      createProject.mutate(
        {
          name: name.trim(),
          cwd: cwd.trim(),
          targetId,
          defaultBranch: trimmedBranch || undefined,
          defaultHarness: harness,
        },
        { onSuccess: finish, onError: (err) => toast.error(err.message) },
      );
      return;
    }

    // Clone with an existing branch; a brand-new branch is set after the clone succeeds
    // because `git clone --branch` only accepts branches that already exist on the remote.
    // On the cloud nothing is cloned now: each cloud machine checks the repo out on first run.
    createProject.mutate(
      {
        name: name.trim(),
        cwd: onCloud ? "" : cloneDir.trim(),
        targetId: onCloud ? CLOUD_PROJECT_TARGET : githubTarget,
        repoUrl: repo!.cloneUrl,
        clone: true,
        defaultBranch: isNewBranch ? undefined : trimmedBranch || undefined,
        defaultHarness: harness,
      },
      {
        onSuccess: (project) => {
          if (isNewBranch && trimmedBranch) {
            updateProject.mutate(
              { id: project.id, patch: { defaultBranch: trimmedBranch } },
              {
                onSuccess: finish,
                onError: () => finish(project),
              },
            );
          } else {
            finish(project);
          }
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const pending = createProject.isPending || updateProject.isPending;

  return (
    <form onSubmit={handleSubmit} className="flex min-w-0 flex-col max-sm:min-h-0 max-sm:flex-1">
      <DialogHeader className={cn("pb-4", PHONE_SHEET_HEADER)}>
        <DialogTitle>Add project</DialogTitle>
        <DialogDescription className="text-caption">
          {source === "github"
            ? "Pick a GitHub repository. Threads run it on a cloud machine unless you choose a device."
            : "Pick the device or devbox that has the code, then a folder on it."}
        </DialogDescription>
      </DialogHeader>

      <div className={cn("flex min-w-0 flex-col gap-4", PHONE_SHEET_BODY)}>
        {/* 1. Source */}
        <div className="flex min-w-0 flex-col gap-2">
          <div className="flex items-center justify-between gap-3">
            <Label className="text-caption text-muted-foreground-1">
              {source === "folder" ? "Device" : "Repository"}
            </Label>
            <div className="inline-flex rounded-md bg-secondary p-0.5">
              {(
                [
                  { id: "github", label: "GitHub", icon: <GitHubLogo size={11} /> },
                  { id: "folder", label: "Folder", icon: <FolderOpen className="size-3" /> },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => {
                    setSource(opt.id);
                    setBranchTouched(false);
                  }}
                  className={cn(
                    "inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] px-2 text-caption font-medium transition-colors",
                    source === opt.id
                      ? "bg-card text-foreground shadow-plate"
                      : "text-muted-foreground-1 hover:text-foreground",
                  )}
                >
                  {opt.icon}
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          {source === "folder" ? (
            <>
              <DevboxPicker targets={targets} target={target} onChange={handleTargetChange} />
              <PathCombobox
                id="project-path"
                target={target}
                value={cwd}
                onValueChange={(next) => {
                  setCwd(next);
                  setBranchTouched(false);
                }}
              />
            </>
          ) : (
            <GitHubRepoPicker selected={repo} onSelect={handleSelectRepo} />
          )}
        </div>

        {/* 3. Branch / name / harness */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FieldBlock
            label="Branch"
            htmlFor="project-branch"
            hint={isNewBranch ? "New branch" : undefined}
          >
            <BranchCombobox
              id="project-branch"
              branches={branchList}
              loading={branchLoading}
              value={branch}
              onValueChange={(next) => {
                setBranch(next);
                setBranchTouched(true);
              }}
              disabled={source === "github" ? !repo : !cwd.trim()}
              emptyHint={
                source === "folder" && folderBranches.data && folderBranches.data.branches.length === 0
                  ? "Not a git repository. Branch is optional."
                  : undefined
              }
            />
          </FieldBlock>

          <FieldBlock label="Name" htmlFor="project-name">
            <Input
              id="project-name"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setNameTouched(true);
              }}
              placeholder="my-project"
              className="max-sm:h-10 max-sm:text-[16px]"
            />
          </FieldBlock>
        </div>

        {source === "github" && (
          <FieldBlock
            label="Runs on"
            htmlFor="project-runs-on"
            hint={onCloud ? undefined : "Optional"}
          >
            <RunsOnPicker
              targets={targets}
              value={githubTarget}
              onChange={handleGithubTargetChange}
              cloudEnabled={machinesConfig.data?.enabled ?? true}
            />
            {!onCloud && repo && (
              <div className="flex items-center gap-2 pt-1">
                <Label htmlFor="project-clone-dir" className="shrink-0 text-caption text-muted-foreground-2">
                  Clone into
                </Label>
                <Input
                  id="project-clone-dir"
                  value={cloneDir}
                  onChange={(e) => setCloneDir(e.target.value)}
                  className="h-7 font-mono text-caption max-sm:h-9 max-sm:text-[16px]"
                />
              </div>
            )}
          </FieldBlock>
        )}

        <FieldBlock label="Default harness" htmlFor="project-harness">
          <div id="project-harness" className="grid grid-cols-1 gap-1.5 sm:grid-cols-3">
            {HARNESS_ORDER.map((h) => {
              const installed = target?.harnesses?.some(
                (info) => info.harness === h && info.installed,
              );
              const active = harness === h;
              return (
                <button
                  key={h}
                  type="button"
                  onClick={() => {
                    setHarness(h);
                    setHarnessTouched(true);
                  }}
                  className={cn(
                    "flex h-8 cursor-pointer items-center gap-2 rounded-md border px-2.5 text-caption transition-colors max-sm:h-10",
                    active
                      ? "border-foreground/70 bg-card text-foreground shadow-plate"
                      : "border-border-1 text-muted-foreground-1 hover:border-border-2 hover:text-foreground",
                  )}
                >
                  <HarnessLogo harness={h} size={13} mono={!onCloud && !installed} />
                  <span className="truncate font-medium">{HARNESS_META[h].label}</span>
                  {target && !onCloud && !installed && (
                    <span className="ml-auto shrink-0 text-micro text-muted-foreground-3">
                      not installed
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </FieldBlock>
      </div>

      <DialogFooter className={cn("mt-5 items-center sm:justify-between", PHONE_SHEET_FOOTER)}>
        <span className="min-w-0 truncate text-micro text-muted-foreground-2 max-sm:hidden">
          {source === "github" && repo
            ? onCloud
              ? `${repo.fullName} · checked out on a cloud machine when a thread starts`
              : `Clones ${repo.fullName} onto ${target?.name ?? "the device"}`
            : target
              ? `${DEVBOX_KIND_LABEL[getDevboxKind(target)]} · ${target.name}`
              : ""}
        </span>
        <div className="flex shrink-0 items-center gap-2 max-sm:w-full">
          <Button type="button" variant="ghost" size="sm" onClick={onClose} className="max-sm:h-10 max-sm:flex-1">
            Cancel
          </Button>
          <Button type="submit" size="sm" disabled={!canSubmit || pending} className="max-sm:h-10 max-sm:flex-[2]">
            {pending && <SpinningLoader size={12} />}
            <span>
              {pending
                ? source === "github" && !onCloud
                  ? "Cloning…"
                  : "Adding…"
                : source === "github" && !onCloud
                  ? "Clone & add"
                  : "Add project"}
            </span>
          </Button>
        </div>
      </DialogFooter>
    </form>
  );
}

function FieldBlock({
  label,
  htmlFor,
  hint,
  children,
}: {
  label: string;
  htmlFor: string;
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <Label htmlFor={htmlFor} className="text-caption text-muted-foreground-1">
          {label}
        </Label>
        {hint && <span className="text-micro text-muted-foreground-2">{hint}</span>}
      </div>
      {children}
    </div>
  );
}

/** Select on desktop; a full-screen list on phones. */
function DevboxPicker({
  targets,
  target,
  onChange,
}: {
  targets: readonly ExecutionTarget[];
  target: ExecutionTarget | undefined;
  onChange: (id: string) => void;
}): React.JSX.Element {
  const isPhone = useIsPhone();
  const [sheetOpen, setSheetOpen] = React.useState(false);

  if (isPhone) {
    return (
      <>
        <button
          id="project-devbox"
          type="button"
          onClick={() => setSheetOpen(true)}
          className="flex h-10 w-full min-w-0 items-center gap-2 rounded-md border border-input bg-field-bg px-2.5 text-left text-label"
        >
          {target ? (
            <DevboxOption target={target} compact />
          ) : (
            <span className="flex-1 text-muted-foreground-2">Choose a devbox</span>
          )}
          <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-2" />
        </button>
        <PhoneSheet open={sheetOpen} onOpenChange={setSheetOpen} title="Which device has the code?">
          <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-2">
            {targets.map((t) => (
              <button
                key={t.id}
                type="button"
                data-autofocus={t.id === target?.id ? "" : undefined}
                onClick={() => {
                  onChange(t.id);
                  setSheetOpen(false);
                }}
                className="flex min-h-14 w-full min-w-0 items-center gap-2 rounded-lg px-3 text-left text-label active:bg-secondary"
              >
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <DevboxOption target={t} compact />
                  <span className="truncate pl-5.5 font-mono text-micro text-muted-foreground-3">
                    {getDevboxSubtitle(t)}
                  </span>
                </span>
                <Check className={cn("size-4 shrink-0", t.id === target?.id ? "text-foreground" : "invisible")} />
              </button>
            ))}
          </div>
        </PhoneSheet>
      </>
    );
  }

  return (
    <Select
      value={target?.id ?? ""}
      onValueChange={(val) => {
        if (val) onChange(String(val));
      }}
    >
      <SelectTrigger id="project-devbox" className="w-full">
        <SelectValue placeholder="Choose a device">
          {target ? <DevboxOption target={target} compact /> : "Choose a device"}
        </SelectValue>
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} className="min-w-[var(--anchor-width)]">
        <SelectGroup>
          <SelectLabel>Which device has the code?</SelectLabel>
          {targets.map((t) => (
            <SelectItem key={t.id} value={t.id}>
              <DevboxOption target={t} />
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

function DevboxOption({
  target,
  compact = false,
}: {
  target: ExecutionTarget;
  compact?: boolean;
}): React.JSX.Element {
  const kind = getDevboxKind(target);
  return (
    <span className="flex min-w-0 flex-1 items-center gap-2">
      <DevboxKindIcon kind={kind} className="size-3.5 shrink-0 text-muted-foreground-1" />
      <span className="truncate font-medium text-foreground">{target.name}</span>
      {!compact && (
        <span className="min-w-0 truncate font-mono text-micro text-muted-foreground-3">
          {getDevboxSubtitle(target)}
        </span>
      )}
      <span className="ml-auto flex shrink-0 items-center gap-1.5 pl-2 text-micro text-muted-foreground-2">
        <span
          className={cn(
            "size-1.5 rounded-full",
            target.status === "online" ? "bg-success" : "bg-muted-foreground-3",
          )}
        />
        {DEVBOX_KIND_LABEL[kind]}
      </span>
    </span>
  );
}

/** Cloud (default, any cloud machine) or one of the user's devices / devboxes. */
function RunsOnPicker({
  targets,
  value,
  onChange,
  cloudEnabled,
}: {
  targets: readonly ExecutionTarget[];
  value: string;
  onChange: (id: string) => void;
  cloudEnabled: boolean;
}): React.JSX.Element {
  const selected = targets.find((t) => t.id === value);
  const cloudRow = (
    <span className="flex min-w-0 flex-1 items-center gap-2">
      <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" />
      <span className="truncate font-medium text-foreground">Cloud machine</span>
      <span className="min-w-0 truncate text-micro text-muted-foreground-3">
        {cloudEnabled ? "Recommended · checked out per thread" : "Threads run once cloud machines are on"}
      </span>
    </span>
  );
  return (
    <Select value={value} onValueChange={(val) => val && onChange(String(val))}>
      <SelectTrigger id="project-runs-on" className="w-full">
        <SelectValue>
          {value === CLOUD_PROJECT_TARGET || !selected ? cloudRow : <DevboxOption target={selected} compact />}
        </SelectValue>
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} className="min-w-[var(--anchor-width)]">
        <SelectGroup>
          <SelectItem value={CLOUD_PROJECT_TARGET}>{cloudRow}</SelectItem>
        </SelectGroup>
        {targets.length > 0 && (
          <SelectGroup>
            <SelectLabel>Clone onto a device</SelectLabel>
            {targets.map((t) => (
              <SelectItem key={t.id} value={t.id}>
                <DevboxOption target={t} />
              </SelectItem>
            ))}
          </SelectGroup>
        )}
      </SelectContent>
    </Select>
  );
}
