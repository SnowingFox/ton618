import * as React from "react";
import {
  FileCode2,
  GitBranch,
  History,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
} from "lucide-react";
import {
  useCloudConfig,
  useEnvironmentVersions,
  useProjectEnvironment,
  useRollbackEnvironment,
  useSyncEnvironmentRepo,
  useUpdateProjectEnvironment,
  useCanChangeWorkspaceConfig,
  ADMIN_ONLY_HINT,
  type Environment,
  type Project,
} from "@ton618/core";
import {
  Button,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  Textarea,
  cn,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { AdminOnlyNote } from "../common/admin-only-note";
import { BaseImageRow } from "./base-image-row";
import { LineStrut } from "../machines/machine-status";
import { useSkeletonCount } from "../machines/use-live-ui";
import { formatCloudSizeSpec, formatRetention } from "../cloud/cloud-model";
import { CloudSnapshotsList } from "./cloud-snapshots-list";
import {
  INITIALIZE_TIMEOUT_DEFAULT,
  REFRESH_TIMEOUT_DEFAULT,
  STARTUP_TIMEOUT_DEFAULT,
  draftToSpec,
  draftsEqual,
  emptyCommandDraft,
  emptyRepoDraft,
  emptyTaskDraft,
  specToDraft,
  validateDraft,
  type CommandDraft,
  type EnvironmentDraft,
  type RepoDraft,
  type TaskDraft,
} from "./environment-model";
import { projectNotice, projectNotices } from "./project-notices";

const PROJECT_SIZE_DEFAULT = "__default__";

/** Project → "Dev environment" tab: the setup recipe for this project's cloud sandboxes. */
export function ProjectEnvironmentTab({ project }: { project: Project }): React.JSX.Element {
  const envQuery = useProjectEnvironment(project.id);
  const env = envQuery.data;
  const repoSkeletons = useSkeletonCount(
    `env-repos.${project.id}`,
    env?.spec.repositories.length,
    1,
    4,
  );

  if (envQuery.isLoading) return <EnvironmentSkeleton repos={repoSkeletons} />;
  if (!env) {
    return (
      <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-6 py-12 text-center text-caption text-muted-foreground-2 shadow-card">
        {envQuery.error?.message ?? "Couldn't load this project's environment."}
      </div>
    );
  }
  return <EnvironmentEditor key={env.id} project={project} env={env} />;
}

function EnvironmentEditor({
  project,
  env,
}: {
  project: Project;
  env: Environment;
}): React.JSX.Element {
  const update = useUpdateProjectEnvironment();
  const sync = useSyncEnvironmentRepo();
  const configQuery = useCloudConfig();

  const saved = React.useMemo(() => specToDraft(env.spec), [env.spec]);
  const [draft, setDraft] = React.useState<EnvironmentDraft>(saved);
  const [note, setNote] = React.useState("");
  const [showErrors, setShowErrors] = React.useState(false);

  // A new version from elsewhere (rollback, repo sync, another tab) resets an untouched form.
  const lastSaved = React.useRef(saved);
  React.useEffect(() => {
    setDraft((current) => (draftsEqual(current, lastSaved.current) ? saved : current));
    lastSaved.current = saved;
  }, [saved]);

  // TON-126: env vars and setup scripts run in every member's machines; members read them only.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();
  const repoOwned = env.source === "repo";
  const readOnly = repoOwned || !isAdmin;
  const dirty = !readOnly && !draftsEqual(draft, saved);
  const validation = validateDraft(draft);
  const errors = showErrors ? validation.errors : {};

  const patch = (next: Partial<EnvironmentDraft>) => setDraft((d) => ({ ...d, ...next }));

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    if (!validation.valid) {
      setShowErrors(true);
      projectNotice("error", "Fix the highlighted fields first");
      return;
    }
    const notice = projectNotices();
    update.mutate(
      {
        projectId: project.id,
        input: { spec: draftToSpec(draft, env.spec), note: note.trim() || undefined },
      },
      {
        onSuccess: (next) => {
          setShowErrors(false);
          setNote("");
          notice.success(`Saved version ${next.currentVersion}`);
        },
        onError: notice.failed,
      },
    );
  };

  const snapshotExpiry = formatRetention(configQuery.data?.limits.snapshotExpireAfterSeconds);
  // Cloud size comes from the deployment's ladder (TON618_CLOUD_SIZES); default is its default.
  const sizes = configQuery.data?.sizes ?? [];
  const defaultSize = sizes.find((s) => s.id === configQuery.data?.defaultSize);
  const selectedSize = sizes.find((s) => s.id === draft.size);

  return (
    <div className="flex flex-col gap-6">
      {!isAdmin && !repoOwned && <AdminOnlyNote className="-mb-3 px-0.5" />}
      {repoOwned && (
        <div className="flex flex-wrap items-center gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-3 shadow-card">
          <FileCode2 className="size-4 shrink-0 text-muted-foreground-2" />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">
              Synced from <code className="font-mono">.ton618/setup.json</code>
            </span>
            <span className="text-caption text-muted-foreground-2">
              The repository's file owns this setup, so it is read-only here. Edit
              the file on the default branch, then sync.
              {!isAdmin && <span className="text-muted-foreground-3"> {ADMIN_ONLY_HINT}.</span>}
            </span>
          </div>
          <Button
            size="sm"
            variant="outline"
            hidden={!isAdmin}
            disabled={!isAdmin || sync.isPending}
            onClick={() => {
              const notice = projectNotices();
              sync.mutate(env.id, { onSuccess: (next) => notice.success(`Synced version ${next.currentVersion}`), onError: notice.failed });
            }}
          >
            <RefreshCw className={cn("size-3.5", sync.isPending && "animate-spin")} />
            <span>Sync from repo</span>
          </Button>
        </div>
      )}

      <form onSubmit={handleSave} className="flex flex-col gap-6">
        <fieldset disabled={readOnly} className="flex min-w-0 flex-col gap-6">
          <SettingsSection
            title="Cloud"
            description="New cloud sandboxes and the project snapshot use this size. Running sandboxes keep theirs."
          >
            <SettingsCard>
              <SettingsRow
                title="Cloud size"
                description={
                  selectedSize
                    ? formatCloudSizeSpec(selectedSize)
                    : defaultSize
                      ? `Default: ${defaultSize.label} · ${formatCloudSizeSpec(defaultSize)}`
                      : "Uses the server's default size."
                }
                control={
                  <Select
                    value={draft.size || PROJECT_SIZE_DEFAULT}
                    onValueChange={(v) =>
                      v && patch({ size: v === PROJECT_SIZE_DEFAULT ? "" : String(v) })
                    }
                    disabled={readOnly}
                  >
                    <SelectTrigger size="sm" className="w-40">
                      <SelectValue>{selectedSize?.label ?? "Default"}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={PROJECT_SIZE_DEFAULT}>Default</SelectItem>
                      {sizes.map((s) => (
                        <SelectItem key={s.id} value={s.id}>
                          {s.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                }
              />
              <BaseImageRow shown={!!configQuery.data?.images} image={draft.image} readOnly={readOnly} onChange={(image) => patch({ image })} />
            </SettingsCard>
          </SettingsSection>

          <SettingsSection
            title="Repositories"
            description="Cloned under /workspace. initialize runs once on a fresh clone; refresh runs when a restored checkout moves to a newer commit."
            action={
              !readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => patch({ repositories: [...draft.repositories, emptyRepoDraft()] })}
                >
                  <Plus className="size-3" />
                  <span>Add repository</span>
                </Button>
              )
            }
          >
            {draft.repositories.length === 0 ? (
              <EmptyCard>No repositories. Machines start with an empty /workspace.</EmptyCard>
            ) : (
              draft.repositories.map((repo, index) => (
                <RepoEditor
                  key={index}
                  index={index}
                  repo={repo}
                  errors={errors}
                  readOnly={readOnly}
                  onChange={(next) =>
                    patch({
                      repositories: draft.repositories.map((r, i) =>
                        i === index ? { ...r, ...next } : r,
                      ),
                    })
                  }
                  onRemove={() =>
                    patch({ repositories: draft.repositories.filter((_, i) => i !== index) })
                  }
                />
              ))
            )}
          </SettingsSection>

          <SettingsSection
            title="Startup tasks"
            description="Run in order on every boot, each in its own terminal. A task with a port is ready once the port listens; others when they exit 0."
            action={
              !readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => patch({ startup: [...draft.startup, emptyTaskDraft()] })}
                >
                  <Plus className="size-3" />
                  <span>Add task</span>
                </Button>
              )
            }
          >
            {draft.startup.length === 0 ? (
              <EmptyCard>No startup tasks. Add databases and dev servers that should run on every boot.</EmptyCard>
            ) : (
              <SettingsCard>
                {draft.startup.map((task, index) => (
                  <TaskRow
                    key={index}
                    index={index}
                    task={task}
                    errors={errors}
                    readOnly={readOnly}
                    onChange={(next) =>
                      patch({
                        startup: draft.startup.map((t, i) => (i === index ? { ...t, ...next } : t)),
                      })
                    }
                    onRemove={() => patch({ startup: draft.startup.filter((_, i) => i !== index) })}
                  />
                ))}
              </SettingsCard>
            )}
          </SettingsSection>

          <SettingsSection
            title="Commands"
            description="Named actions you or the agent launch on demand: test, typecheck, a database reset. They never run on their own."
            action={
              !readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => patch({ commands: [...draft.commands, emptyCommandDraft()] })}
                >
                  <Plus className="size-3" />
                  <span>Add command</span>
                </Button>
              )
            }
          >
            {draft.commands.length === 0 ? (
              <EmptyCard>No commands yet.</EmptyCard>
            ) : (
              <SettingsCard>
                {draft.commands.map((command, index) => (
                  <CommandRow
                    key={index}
                    index={index}
                    command={command}
                    errors={errors}
                    readOnly={readOnly}
                    onChange={(next) =>
                      patch({
                        commands: draft.commands.map((c, i) =>
                          i === index ? { ...c, ...next } : c,
                        ),
                      })
                    }
                    onRemove={() =>
                      patch({ commands: draft.commands.filter((_, i) => i !== index) })
                    }
                  />
                ))}
              </SettingsCard>
            )}
          </SettingsSection>

          <SettingsSection
            title="Environment variables"
            description="Non-secret values for setup scripts, startup tasks and the agent. One KEY=value per line. On people's own computers the agent doesn't get names that change how programs run, such as PATH or NODE_OPTIONS."
          >
            <SettingsCard>
              <div className="flex flex-col gap-1.5 px-4 py-3">
                <Textarea
                  aria-label="Environment variables"
                  rows={4}
                  value={draft.env}
                  onChange={(e) => patch({ env: e.target.value })}
                  placeholder={"NODE_ENV=development\nDATABASE_URL=postgres://localhost:5432/app"}
                  aria-invalid={Boolean(errors.env)}
                  className="font-mono text-caption"
                />
                <FieldError message={errors.env} />
                <p className="text-micro text-muted-foreground-2">
                  Don't put secrets here: they are stored in plain text and shown in
                  version history.
                </p>
              </div>
            </SettingsCard>
          </SettingsSection>

        </fieldset>

        {/* Outside the read-only fieldset: Rebuild and View log follow their own rules (admins
            rebuild, everyone reads logs) even when the setup comes from the repository file. */}
          <SettingsSection
            title="Cloud snapshots"
            description={`One per branch of the repository. New sandboxes start from the thread's branch, else the default branch, then get the branch, secrets and setup injected.${
              snapshotExpiry ? ` Unused snapshots expire after ${snapshotExpiry}.` : ""
            }`}
          >
            <SettingsCard>
              <CloudSnapshotsList projectId={project.id} canRebuild={isAdmin} />
              <SettingsRow
                title="Use cloud snapshots"
                description="Rebuilt on setup, lockfile or size changes, or with Rebuild. Off: every sandbox sets up from scratch."
                control={
                  <Switch
                    checked={draft.prebuildEnabled}
                    disabled={readOnly}
                    aria-label="Use cloud snapshots"
                    onCheckedChange={(checked) => patch({ prebuildEnabled: Boolean(checked) })}
                  />
                }
              />
            </SettingsCard>
          </SettingsSection>

        {!readOnly && (
          <div className="sticky bottom-0 z-10 -mx-1 flex items-center gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card/95 px-3 py-2 shadow-card backdrop-blur-xs">
            <Input
              aria-label="Version note"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder="What changed? (optional)"
              className="h-8 min-w-0 flex-1"
            />
            <span className="w-28 shrink-0 text-right text-micro text-muted-foreground-2">
              {dirty ? "Unsaved changes" : `Version ${env.currentVersion}`}
            </span>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={!dirty || update.isPending}
              onClick={() => {
                setDraft(saved);
                setShowErrors(false);
              }}
            >
              Discard
            </Button>
            <Button variant="plate" type="submit" size="sm" disabled={!dirty || update.isPending}>
              {update.isPending ? "Saving…" : "Save new version"}
            </Button>
          </div>
        )}
      </form>

      <VersionHistory env={env} readOnly={readOnly} repoOwned={repoOwned} />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Field rows
// ---------------------------------------------------------------------------

function FieldError({ message }: { message?: string }): React.JSX.Element | null {
  if (!message) return null;
  return <span className="text-micro text-destructive">{message}</span>;
}

function EmptyCard({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="rounded-[var(--radius-card)] border-[0.5px] border-dashed border-border-2 px-4 py-5 text-center text-caption text-muted-foreground-2">
      {children}
    </div>
  );
}

function Field({
  label,
  htmlFor,
  error,
  className,
  children,
}: {
  label: string;
  htmlFor: string;
  error?: string;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className={cn("flex min-w-0 flex-col gap-1", className)}>
      <Label htmlFor={htmlFor} className="text-micro text-muted-foreground-1">
        {label}
      </Label>
      {children}
      <FieldError message={error} />
    </div>
  );
}

function RemoveButton({
  label,
  onClick,
  hidden,
}: {
  label: string;
  onClick: () => void;
  hidden?: boolean;
}): React.JSX.Element {
  return (
    <Button
      type="button"
      size="icon-xs"
      variant="ghost"
      aria-label={label}
      onClick={onClick}
      className={cn("shrink-0 text-muted-foreground-2", hidden && "invisible")}
    >
      <Trash2 className="size-3.5" />
    </Button>
  );
}

function RepoEditor({
  index,
  repo,
  errors,
  readOnly,
  onChange,
  onRemove,
}: {
  index: number;
  repo: RepoDraft;
  errors: Record<string, string>;
  readOnly: boolean;
  onChange: (next: Partial<RepoDraft>) => void;
  onRemove: () => void;
}): React.JSX.Element {
  const id = (field: string) => `repo-${index}-${field}`;
  const err = (field: string) => errors[`repositories.${index}.${field}`];
  return (
    <SettingsCard>
      <div className="flex flex-col gap-3 px-4 py-3">
        <div className="flex items-start gap-2">
          <div className="grid min-w-0 flex-1 grid-cols-1 gap-2.5 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)]">
            <Field label="Repository" htmlFor={id("url")} error={err("url")}>
              <Input
                id={id("url")}
                value={repo.url}
                onChange={(e) => onChange({ url: e.target.value })}
                placeholder="https://github.com/acme/app.git"
                aria-invalid={Boolean(err("url"))}
                className="font-mono text-caption"
              />
            </Field>
            <Field label="Branch" htmlFor={id("branch")}>
              <Input
                id={id("branch")}
                value={repo.branch}
                onChange={(e) => onChange({ branch: e.target.value })}
                placeholder="default"
                className="font-mono text-caption"
              />
            </Field>
            <Field label="Path" htmlFor={id("path")}>
              <Input
                id={id("path")}
                value={repo.path}
                onChange={(e) => onChange({ path: e.target.value })}
                placeholder="/workspace/app"
                className="font-mono text-caption"
              />
            </Field>
          </div>
          <div className="pt-5">
            <RemoveButton label="Remove repository" onClick={onRemove} hidden={readOnly} />
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <ScriptField
            id={id("initialize")}
            label="initialize"
            hint="Once, on a fresh clone"
            value={repo.initialize}
            onChange={(initialize) => onChange({ initialize })}
            timeout={repo.initializeTimeout}
            timeoutDefault={INITIALIZE_TIMEOUT_DEFAULT}
            onTimeoutChange={(initializeTimeout) => onChange({ initializeTimeout })}
            timeoutError={err("initializeTimeout")}
            placeholder="pnpm install --frozen-lockfile"
          />
          <ScriptField
            id={id("refresh")}
            label="refresh"
            hint="When a restored checkout moves"
            value={repo.refresh}
            onChange={(refresh) => onChange({ refresh })}
            timeout={repo.refreshTimeout}
            timeoutDefault={REFRESH_TIMEOUT_DEFAULT}
            onTimeoutChange={(refreshTimeout) => onChange({ refreshTimeout })}
            timeoutError={err("refreshTimeout")}
            placeholder="pnpm install --frozen-lockfile"
          />
        </div>

        <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-caption">
          <label className="inline-flex cursor-pointer items-center gap-2 text-muted-foreground-1">
            <Switch
              size="sm"
              checked={repo.lazy}
              disabled={readOnly}
              onCheckedChange={(checked) => onChange({ lazy: Boolean(checked) })}
            />
            <span>Clone lazily (only when a thread needs it)</span>
          </label>
          <label className="inline-flex cursor-pointer items-center gap-2 text-muted-foreground-1">
            <Switch
              size="sm"
              checked={repo.prebuild && !repo.lazy}
              disabled={readOnly || repo.lazy}
              onCheckedChange={(checked) => onChange({ prebuild: Boolean(checked) })}
            />
            <span>Include in snapshot</span>
          </label>
        </div>
      </div>
    </SettingsCard>
  );
}

function ScriptField({
  id,
  label,
  hint,
  value,
  onChange,
  timeout,
  timeoutDefault,
  onTimeoutChange,
  timeoutError,
  placeholder,
}: {
  id: string;
  label: string;
  hint: string;
  value: string;
  onChange: (v: string) => void;
  timeout: string;
  timeoutDefault: number;
  onTimeoutChange: (v: string) => void;
  timeoutError?: string;
  placeholder: string;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex items-center justify-between gap-2">
        <Label htmlFor={id} className="text-micro text-muted-foreground-1">
          <span className="font-mono">{label}</span>
          <span className="ml-1.5 font-normal text-muted-foreground-3">{hint}</span>
        </Label>
        <span className="inline-flex items-center gap-1 text-micro text-muted-foreground-2">
          <input
            aria-label={`${label} timeout in seconds`}
            inputMode="numeric"
            value={timeout}
            onChange={(e) => onTimeoutChange(e.target.value)}
            placeholder={String(timeoutDefault)}
            className={cn(
              "h-5 w-12 rounded border-[0.5px] bg-field-bg px-1 text-right font-mono tabular-nums outline-none focus-visible:border-ring",
              timeoutError ? "border-destructive" : "border-border-2",
            )}
          />
          <span>s</span>
        </span>
      </div>
      <Textarea
        id={id}
        rows={2}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        className="min-h-14 font-mono text-caption"
      />
      <FieldError message={timeoutError} />
    </div>
  );
}

function TaskRow({
  index,
  task,
  errors,
  readOnly,
  onChange,
  onRemove,
}: {
  index: number;
  task: TaskDraft;
  errors: Record<string, string>;
  readOnly: boolean;
  onChange: (next: Partial<TaskDraft>) => void;
  onRemove: () => void;
}): React.JSX.Element {
  const id = (field: string) => `task-${index}-${field}`;
  const err = (field: string) => errors[`startup.${index}.${field}`];
  return (
    <div className="flex items-start gap-2 px-4 py-3">
      <span className="mt-6 w-4 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
        {index + 1}
      </span>
      <div className="grid min-w-0 flex-1 grid-cols-2 gap-2.5 sm:grid-cols-[minmax(0,0.9fr)_minmax(0,2fr)_72px_80px]">
        <Field label="Name" htmlFor={id("name")} error={err("name")}>
          <Input
            id={id("name")}
            value={task.name}
            onChange={(e) => onChange({ name: e.target.value })}
            placeholder="web"
            aria-invalid={Boolean(err("name"))}
          />
        </Field>
        <Field label="Command" htmlFor={id("command")} error={err("command")} className="max-sm:col-span-2 max-sm:row-start-2">
          <Input
            id={id("command")}
            value={task.command}
            onChange={(e) => onChange({ command: e.target.value })}
            placeholder="pnpm dev"
            aria-invalid={Boolean(err("command"))}
            className="font-mono text-caption"
          />
        </Field>
        <Field label="Port" htmlFor={id("port")} error={err("port")}>
          <Input
            id={id("port")}
            inputMode="numeric"
            value={task.port}
            onChange={(e) => onChange({ port: e.target.value })}
            placeholder="—"
            aria-invalid={Boolean(err("port"))}
            className="font-mono text-caption tabular-nums"
          />
        </Field>
        <Field label="Timeout (s)" htmlFor={id("timeout")} error={err("timeout")}>
          <Input
            id={id("timeout")}
            inputMode="numeric"
            value={task.timeout}
            onChange={(e) => onChange({ timeout: e.target.value })}
            placeholder={String(STARTUP_TIMEOUT_DEFAULT)}
            aria-invalid={Boolean(err("timeout"))}
            className="font-mono text-caption tabular-nums"
          />
        </Field>
      </div>
      <div className="pt-5">
        <RemoveButton label="Remove task" onClick={onRemove} hidden={readOnly} />
      </div>
    </div>
  );
}

function CommandRow({
  index,
  command,
  errors,
  readOnly,
  onChange,
  onRemove,
}: {
  index: number;
  command: CommandDraft;
  errors: Record<string, string>;
  readOnly: boolean;
  onChange: (next: Partial<CommandDraft>) => void;
  onRemove: () => void;
}): React.JSX.Element {
  const id = (field: string) => `command-${index}-${field}`;
  const err = (field: string) => errors[`commands.${index}.${field}`];
  return (
    <div className="flex items-start gap-2 px-4 py-3">
      <div className="grid min-w-0 flex-1 grid-cols-2 gap-2.5 sm:grid-cols-[minmax(0,0.9fr)_minmax(0,2fr)_72px]">
        <Field label="Name" htmlFor={id("name")} error={err("name")}>
          <Input
            id={id("name")}
            value={command.name}
            onChange={(e) => onChange({ name: e.target.value })}
            placeholder="test"
            aria-invalid={Boolean(err("name"))}
          />
        </Field>
        <Field label="Command" htmlFor={id("command")} error={err("command")} className="max-sm:col-span-2 max-sm:row-start-2">
          <Input
            id={id("command")}
            value={command.command}
            onChange={(e) => onChange({ command: e.target.value })}
            placeholder="pnpm test"
            aria-invalid={Boolean(err("command"))}
            className="font-mono text-caption"
          />
        </Field>
        <Field label="Port" htmlFor={id("port")} error={err("port")}>
          <Input
            id={id("port")}
            inputMode="numeric"
            value={command.port}
            onChange={(e) => onChange({ port: e.target.value })}
            placeholder="—"
            aria-invalid={Boolean(err("port"))}
            className="font-mono text-caption tabular-nums"
          />
        </Field>
      </div>
      <div className="pt-5">
        <RemoveButton label="Remove command" onClick={onRemove} hidden={readOnly} />
      </div>
    </div>
  );
}

function VersionRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-4 py-2.5" aria-hidden="true">
      <Skeleton className="size-3 rounded-[3px]" />
      <Skeleton className="h-3 w-20 rounded-[3px]" />
      <Skeleton className="h-3 flex-1 rounded-[3px]" />
      <Skeleton className="h-3 w-14 rounded-[3px]" />
      <Skeleton className="h-3 w-12 rounded-[3px]" />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Version history
// ---------------------------------------------------------------------------

function VersionHistory({
  env,
  readOnly,
  repoOwned,
}: {
  env: Environment;
  readOnly: boolean;
  repoOwned: boolean;
}): React.JSX.Element {
  const versionsQuery = useEnvironmentVersions(env.id);
  const rollback = useRollbackEnvironment();
  const versions = [...(versionsQuery.data ?? [])].sort((a, b) => b.version - a.version);

  return (
    <SettingsSection
      title="Version history"
      description="Every save, repo sync and rollback creates a new version."
    >
      <SettingsCard>
        {versionsQuery.isLoading ? (
          <>
            <VersionRowSkeleton />
            <VersionRowSkeleton />
          </>
        ) : versions.length === 0 ? (
          <div className="px-4 py-5 text-center text-caption text-muted-foreground-2">
            No versions yet.
          </div>
        ) : (
          versions.map((v) => {
            const current = v.version === env.currentVersion;
            return (
              <div key={v.version} className="flex items-center gap-3 px-4 py-2.5">
                <History className="size-3.5 shrink-0 text-muted-foreground-2" />
                <span className="w-10 shrink-0 text-caption font-medium text-foreground tabular-nums">
                  v{v.version}
                </span>
                <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-1">
                  {v.note || (v.author === "repo" ? "Synced from repository" : "No note")}
                  <span className="text-muted-foreground-3"> · {v.author}</span>
                </span>
                <span className="w-16 shrink-0 text-right text-micro text-muted-foreground-3">
                  {formatRelativeTimeAgo(v.createdAt)}
                </span>
                {current ? (
                  <span className="inline-flex w-[84px] shrink-0 items-center justify-end gap-1 text-micro text-muted-foreground-2">
                    <GitBranch className="size-3" />
                    Current
                  </span>
                ) : (
                  <Button
                    size="xs"
                    variant="ghost"
                    className="w-[84px] shrink-0"
                    disabled={readOnly || rollback.isPending}
                    title={
                      repoOwned
                        ? "This environment is owned by .ton618/setup.json"
                        : readOnly
                          ? ADMIN_ONLY_HINT
                          : undefined
                    }
                    onClick={() => {
                      const notice = projectNotices();
                      rollback.mutate(
                        { environmentId: env.id, version: v.version },
                        {
                          onSuccess: (next) =>
                            notice.success(`Rolled back to v${v.version} (now v${next.currentVersion})`),
                          onError: notice.failed,
                        },
                      );
                    }}
                  >
                    <RotateCcw className="size-3" />
                    <span>Roll back</span>
                  </Button>
                )}
              </div>
            );
          })
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function SectionHeadSkeleton({ action = false }: { action?: boolean }): React.JSX.Element {
  return (
    <div className="flex items-end justify-between gap-4 px-0.5">
      <div className="flex flex-col gap-0.5">
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-28 rounded-[3px]" />
        </div>
        <div className="flex items-center">
          <LineStrut className="text-caption" />
          <Skeleton className="h-3 w-96 max-w-full rounded-[3px]" />
        </div>
      </div>
      {action && <Skeleton className="h-[var(--button-height-xs)] w-28 shrink-0 rounded-md" />}
    </div>
  );
}

/** A labelled input (or, `script`, a script textarea whose label row holds the timeout box). */
function FieldSkeleton({ script = false }: { script?: boolean }): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className={cn("flex items-center", script && "h-5")}>
        <LineStrut className="text-micro" />
        <Skeleton className="h-2.5 w-16 rounded-[3px]" />
      </div>
      <Skeleton
        className={cn("w-full rounded-md", script ? "h-14" : "h-[var(--h-control-base)]")}
      />
    </div>
  );
}

/** Same footprint as the loaded editor's first sections: Machine row, then repository cards. */
function EnvironmentSkeleton({ repos }: { repos: number }): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6" aria-hidden="true">
      <div className="flex flex-col gap-2.5">
        <SectionHeadSkeleton />
        <SettingsCard>
          <div className="flex items-center justify-between gap-4 px-4 py-3 text-label">
            <div className="flex flex-col gap-0.5">
              <div className="flex items-center font-medium">
                <LineStrut />
                <Skeleton className="h-3.5 w-10 rounded-[3px]" />
              </div>
              <div className="flex items-center text-caption leading-relaxed">
                <LineStrut />
                <Skeleton className="h-3 w-40 rounded-[3px]" />
              </div>
            </div>
            <Skeleton className="h-[var(--h-control-sm)] w-40 rounded-md" />
          </div>
        </SettingsCard>
      </div>
      <div className="flex flex-col gap-2.5">
        <SectionHeadSkeleton action />
        {Array.from({ length: repos }, (_, i) => (
          <SettingsCard key={i}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex items-start gap-2">
                <div className="grid min-w-0 flex-1 grid-cols-1 gap-2.5 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)]">
                  <FieldSkeleton />
                  <FieldSkeleton />
                  <FieldSkeleton />
                </div>
                <div className="pt-5">
                  <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
                </div>
              </div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <FieldSkeleton script />
                <FieldSkeleton script />
              </div>
              <div className="flex items-center gap-5 text-caption">
                <LineStrut />
                <Skeleton className="h-3.5 w-56 rounded-[3px]" />
                <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              </div>
            </div>
          </SettingsCard>
        ))}
      </div>
    </div>
  );
}
