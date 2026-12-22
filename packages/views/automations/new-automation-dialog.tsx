import * as React from "react";
import { newId, useCaptains, useCreateAutomation, useProjects } from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { localTimeZone } from "../settings/usage/usage-summary-model";
import type { AutomationTemplate } from "./automations-list-model";

/**
 * New automation: name, where it runs and what it does. It starts on weekdays at 9:00 in the
 * browser's zone; the detail page refines the schedule and everything else.
 */
export function NewAutomationDialog({
  open,
  onOpenChange,
  captainId,
  template,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  captainId?: string;
  /** Prefill from a template (the list's Templates section). */
  template?: AutomationTemplate;
}): React.JSX.Element {
  const nav = useNavigation();
  const captains = (useCaptains().data ?? []).filter((c) => !c.archived);
  const projects = (useProjects().data ?? []).filter((p) => !p.archived);
  const targetNames = Object.fromEntries([
    ...captains.map((c) => [`captain:${c.id}`, c.title]),
    ...projects.map((p) => [`project:${p.id}`, p.name]),
  ]) as Record<string, string>;
  const create = useCreateAutomation();
  const [name, setName] = React.useState("");
  const [target, setTarget] = React.useState<string>(captainId ? `captain:${captainId}` : "");
  const [instructions, setInstructions] = React.useState("");
  const requestId = React.useMemo(() => (open ? newId() : ""), [open]);

  React.useEffect(() => {
    if (!open) return;
    setName(template?.draft.name ?? "");
    setInstructions(template?.draft.instructions ?? "");
    setTarget(captainId ? `captain:${captainId}` : captains[0] ? `captain:${captains[0].id}` : projects[0] ? `project:${projects[0].id}` : "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const ready = name.trim() && instructions.trim() && target;
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!ready) return;
    const [kind, id] = target.split(":") as ["captain" | "project", string];
    create.mutate(
      {
        requestId,
        input: {
          name: name.trim(),
          instructions: instructions.trim(),
          targetKind: kind,
          captainId: kind === "captain" ? id : undefined,
          projectId: kind === "project" ? id : undefined,
          threadMode: template?.draft.threadMode ?? (kind === "captain" ? "single" : "new"),
          maxRunsPerDay: template?.draft.maxRunsPerDay,
          preflight: template?.draft.preflight,
          triggers: (template?.draft.triggers.length ? template.draft.triggers : [{ kind: "schedule" as const, cron: "0 9 * * 1-5" }]).map((t) => ({
            ...t,
            timezone: t.timezone || localTimeZone() || "UTC",
          })),
        },
      },
      {
        onSuccess: (a) => {
          onOpenChange(false);
          nav.push(`/automations/${a.id}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const field =
    "w-full rounded-[6px] border-[0.5px] border-border-2 bg-card px-3 py-2 text-label text-foreground outline-none transition-colors duration-150 placeholder:text-muted-foreground-3";
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{template ? template.name : "New automation"}</DialogTitle>
            <DialogDescription>A prompt that runs on a schedule, as you.</DialogDescription>
          </DialogHeader>
          <label className="flex flex-col gap-1.5">
            <span className="text-caption font-medium text-muted-foreground-2">Name</span>
            <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Daily PR sweep" className={field} />
          </label>
          <div className="flex flex-col gap-1.5">
            <span className="text-caption font-medium text-muted-foreground-2">Runs in</span>
            <Select value={target} onValueChange={(v) => setTarget(v as string)} items={targetNames}>
              <SelectTrigger aria-label="Runs in" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="start">
                {captains.length > 0 && (
                  <SelectGroup>
                    <SelectLabel>Captains</SelectLabel>
                    {captains.map((c) => (
                      <SelectItem key={c.id} value={`captain:${c.id}`}>
                        {c.title}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                )}
                {projects.length > 0 && (
                  <SelectGroup>
                    <SelectLabel>Projects (a new thread each run)</SelectLabel>
                    {projects.map((p) => (
                      <SelectItem key={p.id} value={`project:${p.id}`}>
                        {p.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                )}
              </SelectContent>
            </Select>
          </div>
          <label className="flex flex-col gap-1.5">
            <span className="text-caption font-medium text-muted-foreground-2">Instructions</span>
            <textarea
              value={instructions}
              onChange={(e) => setInstructions(e.target.value)}
              rows={4}
              placeholder="Review open PRs, nudge stale ones, and post a short summary."
              className={`${field} resize-none leading-5`}
            />
          </label>
          <DialogFooter>
            <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="outline" size="sm" disabled={!ready || create.isPending}>
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
