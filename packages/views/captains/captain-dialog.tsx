import * as React from "react";
import { Check, X } from "lucide-react";
import { projectPlaceProblem, type HarnessId } from "@ton618/core";
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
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
  Textarea,
  TextShimmer,
  cn,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { submitOnModEnter } from "../common/mod-enter-submit";
import { ModelPicker } from "../model-picker/model-picker";
import { AddProjectDialog } from "../projects/add-project-dialog";
import {
  NoProjectsHint,
  ProjectPickerFooter,
  routeProjectPick,
} from "../projects/project-picker";
import { PHONE_SHEET } from "../settings/responsive";
import { AvatarEditor } from "./avatar-editor";
import { CaptainCrewSection } from "./captain-crew-section";
import {
  DESCRIPTION_MAX,
  DialogRow,
  FLAT_SELECT_TRIGGER,
  NO_PROJECT,
  TARGET_PREFIX,
  TargetIcon,
  buildCreateCaptainInput,
  isHarnessInstalled,
  projectPickPatch,
  renderRuntimeTriggerLabel,
} from "./captain-dialog-model";
import { PlaceProblem } from "../projects/place-problem";
import {
  closeCaptainDialog,
  useCaptainDialogState,
} from "./captain-dialog-store";
import { useCaptainForm } from "./use-captain-form";

export { AvatarEditor, buildCreateCaptainInput, projectPickPatch };

/** Mounted once in the shell; opened through `openNewCaptainDialog()` / `openEditCaptainDialog()`. */
export function CaptainDialogHost(): React.JSX.Element {
  const state = useCaptainDialogState();
  // Remount the form for each open so state starts fresh.
  const formKey = state.open
    ? state.mode === "edit"
      ? `edit:${state.captainId}`
      : "create"
    : "closed";

  return (
    <Dialog
      open={state.open}
      onOpenChange={(open) => {
        if (!open) closeCaptainDialog();
      }}
    >
      <DialogContent
        showCloseButton={false}
        className={cn(
          PHONE_SHEET,
          "gap-0 overflow-hidden p-0 flat-overlay sm:max-w-[440px]",
        )}
      >
        {state.open && (
          <CaptainForm
            key={formKey}
            captainId={state.mode === "edit" ? state.captainId : null}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

export function CaptainForm({
  captainId,
}: {
  captainId: string | null;
}): React.JSX.Element {
  const f = useCaptainForm(captainId);

  return (
    <>
      <form
        onSubmit={f.submit}
        onKeyDown={submitOnModEnter}
        className="flex max-h-[calc(100dvh-2rem)] flex-col max-sm:h-full max-sm:max-h-none"
      >
        {/* Modal top bar (desktop + mobile safe-area sheet) */}
        <div
          data-slot="captain-dialog-header"
          className="flex h-11 shrink-0 items-center justify-between gap-2 px-5 pt-2 max-sm:box-content max-sm:h-12 max-sm:border-b-[0.5px] max-sm:border-border-1 max-sm:px-4 max-sm:pt-[env(safe-area-inset-top)]"
        >
          <DialogTitle className="min-w-0 truncate text-label font-medium tracking-[-0.01em] text-foreground">
            {f.isEdit ? "Edit Captain" : "New Captain"}
          </DialogTitle>
          <DialogClose
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Close"
                className="-mr-1.5 text-muted-foreground-2 transition-colors duration-150 hover:bg-secondary/70 hover:text-foreground"
              />
            }
          >
            <X className="size-4" aria-hidden="true" />
          </DialogClose>
        </div>

        <DialogDescription className="sr-only">
          {f.isEdit
            ? "Update your Captain's name, description, project, runtime, harness, model, and crew settings."
            : "Create a new Captain with its name, description, project, runtime, harness, and model."}
        </DialogDescription>

        <div className="flex min-h-0 flex-col max-sm:flex-1 max-sm:overflow-y-auto max-sm:overscroll-contain">
          {/* Hero: centered pixel face + name */}
          <div
            data-slot="captain-dialog-hero"
            className="flex shrink-0 flex-col items-center gap-3 px-5 pt-3 pb-5 max-sm:px-4"
          >
            <AvatarEditor {...f.avatarDraft} name={f.trimmedName} />
            <Input
              autoFocus={!f.isEdit}
              value={f.name}
              onChange={(e) => f.setName(e.target.value)}
              placeholder="Captain"
              aria-label="Captain name"
              maxLength={60}
              className="h-9 w-full rounded-none border-0 bg-transparent px-0 py-0 text-center text-base font-medium tracking-[-0.015em] text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 placeholder:text-muted-foreground-3"
            />
          </div>

          {/* Essential fields */}
          <div className="flex min-h-0 flex-col divide-y-[0.5px] divide-border-1/80 overflow-y-auto border-t-[0.5px] border-border-1/80 px-5 max-sm:overflow-visible max-sm:px-4">
            <DialogRow label="Description" hint="What it's for" align="start">
              <Textarea
                value={f.description}
                onChange={(e) => f.setDescription(e.target.value)}
                maxLength={DESCRIPTION_MAX}
                rows={2}
                aria-label="Description"
                placeholder="e.g. Keep CI green and triage flaky tests"
                className="-mr-2 block field-sizing-fixed min-h-[48px] w-full resize-none rounded-md border-0 bg-transparent px-2 py-1.5 text-right text-caption leading-[18px] text-foreground shadow-none transition-colors duration-150 outline-none placeholder:text-muted-foreground-3 hover:bg-secondary/45 focus:bg-secondary/55 focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0"
              />
            </DialogRow>

            <DialogRow
              label="Project"
              hint={
                f.noProjectsYet ? (
                  // 14px leading keeps the row at its 44px height with the hint.
                  <NoProjectsHint
                    className="leading-[14px]"
                    onAdd={() => f.setAddProjectOpen(true)}
                  />
                ) : undefined
              }
            >
              <Select
                value={f.projectId}
                onValueChange={(v) =>
                  routeProjectPick(v, {
                    onPick: (value) => f.applyProject(value),
                    onAdd: () => f.setAddProjectOpen(true),
                  })
                }
              >
                <SelectTrigger
                  ref={f.projectTriggerRef}
                  size="sm"
                  aria-label="Project"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[230px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span
                      className={cn(
                        "truncate",
                        !f.selectedProject &&
                          "font-normal text-muted-foreground-2",
                      )}
                    >
                      {f.selectedProject ? f.selectedProject.name : "No project"}
                    </span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  <SelectItem value={NO_PROJECT}>No project</SelectItem>
                  {f.projects.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                  <ProjectPickerFooter />
                </SelectContent>
              </Select>
            </DialogRow>

            {/* Runtime: your devices (Local / SSH) or Cloud (switchable for captains & workstreams). */}
            <div className="flex flex-col">
              <DialogRow label="Runtime">
                <div className="-mr-1.5 flex min-w-0 items-center justify-end gap-0.5">
                  <Select
                    value={f.runtimeValue}
                    onValueChange={(v) => {
                      if (!v) return;
                      f.setRuntimeValue(v);
                      f.setRuntimeTouched(true);
                    }}
                  >
                    <SelectTrigger
                      size="sm"
                      aria-label="Runtime"
                      aria-invalid={f.runtimeProblem ? true : undefined}
                      className={cn(FLAT_SELECT_TRIGGER, "max-w-[205px]")}
                    >
                      <SelectValue className="min-w-0 justify-end">
                        {renderRuntimeTriggerLabel(
                          f.runtimeValue,
                          f.machines,
                          f.targets,
                        )}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent align="end" className="flat-overlay">
                      {f.standaloneTargets.length > 0 && (
                        <SelectGroup>
                          <SelectLabel>Local &amp; SSH</SelectLabel>
                          {f.standaloneTargets.map((t) => (
                            <SelectItem
                              key={t.id}
                              value={`${TARGET_PREFIX}${t.id}`}
                              disabled={Boolean(projectPlaceProblem(f.placesProject, t))}
                            >
                              <span className="flex min-w-0 items-center gap-1.5">
                                <span
                                  className={cn(
                                    "size-1.5 shrink-0 rounded-full",
                                    t.status === "online"
                                      ? "bg-success"
                                      : t.status === "error"
                                        ? "bg-destructive"
                                        : "bg-muted-foreground-3",
                                  )}
                                />
                                <TargetIcon kind={t.kind} />
                                <span className="truncate">{t.name}</span>
                              </span>
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      )}
                    </SelectContent>
                  </Select>
                </div>
              </DialogRow>
              <PlaceProblem className="mb-2.5 text-right">{f.runtimeProblem}</PlaceProblem>
              {f.machineProjectMismatch && (
                <p
                  data-slot="captain-runtime-project-warning"
                  title={`This machine was created for ${f.machineProjectMismatch.machineProject}.`}
                  className="mb-2.5 truncate text-micro text-muted-foreground-2"
                >
                  {f.machineProjectMismatch.project} is checked out at{" "}
                  <span className="font-mono">
                    {f.machineProjectMismatch.checkoutPath}
                  </span>{" "}
                  on first run.
                </p>
              )}
            </div>

            <DialogRow label="Harness">
              <Select
                value={f.harness}
                onValueChange={(v) => {
                  if (v) f.setHarness(v as HarnessId);
                }}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="Harness"
                  className={cn(FLAT_SELECT_TRIGGER, "-mr-2 max-w-[230px]")}
                >
                  <SelectValue className="min-w-0 justify-end">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <HarnessLogo harness={f.harness} size={13} />
                      <span className="truncate">
                        {HARNESS_META[f.harness]?.label ?? f.harness}
                      </span>
                    </span>
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" className="flat-overlay">
                  {HARNESS_ORDER.map((h) => {
                    const installed =
                      Boolean(f.selectedMachineId) ||
                      isHarnessInstalled(f.selectedTarget, h);
                    return (
                      <SelectItem key={h} value={h} disabled={!installed}>
                        <span className="flex w-full items-center gap-1.5">
                          <HarnessLogo harness={h} size={13} />
                          <span>{HARNESS_META[h].label}</span>
                          {!installed && (
                            <span className="ml-auto text-micro text-muted-foreground-3">
                              Not installed
                            </span>
                          )}
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
            </DialogRow>

            <DialogRow label="Model">
              <ModelPicker
                harness={f.harness}
                targetId={f.selectedTarget?.id ?? null}
                modelKey={f.modelKey}
                routeId={f.routeId}
                effort={f.effort}
                fastMode={f.fastMode}
                className="-mr-2 max-w-[250px] hover:bg-secondary/65"
                onSelectModel={(entry) => {
                  f.setModelKey(entry.key);
                  f.setRouteId(entry.routeId);
                }}
                onEffortChange={f.setEffort}
                onFastModeChange={f.setFastMode}
              />
            </DialogRow>

            {/* Edit-mode collapsible Crew & Environment defaults */}
            {f.isEdit && (
              <CaptainCrewSection
                open={f.crewSectionOpen}
                onToggleOpen={() => f.setCrewSectionOpen((v) => !v)}
                summaryHint={f.crewSummaryHint}
                machines={f.machines}
                targets={f.targets}
                standaloneTargets={f.standaloneTargets}
                selectedTarget={f.selectedTarget}
                captainRuntimeLabel={f.captainRuntimeLabel}
                modelKey={f.modelKey}
                routeId={f.routeId}
                effort={f.effort}
                project={f.placesProject}
                crewRuntime={f.crewRuntime}
                crewProblem={f.crewProblem}
                onCrewRuntimeChange={f.setCrewRuntime}
                crewHarness={f.crewHarness}
                onCrewHarnessChange={f.setCrewHarness}
                effectiveCrewHarness={f.effectiveCrewHarness}
                crewModelKey={f.crewModelKey}
                crewRouteId={f.crewRouteId}
                onCrewModelSelect={(key, route) => {
                  // Picking a model pins the model only; effort stays as it is.
                  f.setCrewModelKey(key);
                  f.setCrewRouteId(route);
                }}
                onResetCrewModel={() => {
                  f.setCrewModelKey("");
                  f.setCrewRouteId("");
                }}
                crewModelInherited={f.crewModelInherited}
                effectiveCrewModelLabel={f.effectiveCrewModelLabel}
                crewEffort={f.crewEffort}
                crewEffortPinned={f.crewEffortPinned}
                onCrewEffortChange={(next) => {
                  // Changing effort pins effort only; the model keeps following the captain.
                  f.setCrewEffort(next);
                  f.setCrewEffortPinned(true);
                }}
                maxConcurrentCrew={f.maxConcurrentCrew}
                onMaxConcurrentCrewChange={f.setMaxConcurrentCrew}
                branchPrefix={f.branchPrefix}
                onBranchPrefixChange={f.setBranchPrefix}
                prDefaultDraft={f.prDefaultDraft}
                onPrDefaultDraftChange={f.setPrDefaultDraft}
                autoWakeOnCrewDone={f.autoWakeOnCrewDone}
                onAutoWakeOnCrewDoneChange={f.setAutoWakeOnCrewDone}
                autoSaveUploadsToDrive={f.autoSaveUploadsToDrive}
                onAutoSaveUploadsToDriveChange={f.setAutoSaveUploadsToDrive}
              />
            )}
          </div>
        </div>

        <div
          data-slot="captain-dialog-footer"
          className={cn(
            "flex shrink-0 items-center gap-2 px-5 py-3.5 max-sm:border-t-[0.5px] max-sm:border-border-1/70 max-sm:px-4 max-sm:pb-[max(0.875rem,env(safe-area-inset-bottom))]",
            f.isEdit && "border-t-[0.5px] border-border-1/60",
          )}
        >
          {f.recordFailed ? (
            <span data-slot="captain-dialog-load-error" className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-2">
              <span className="truncate">Couldn’t load this Captain</span>
              <Button type="button" variant="ghost" size="xs" onClick={f.retryRecord}>Retry</Button>
            </span>
          ) : f.recordLoading ? (
            <TextShimmer data-slot="captain-dialog-loading" className="min-w-0 truncate text-micro text-muted-foreground-2">
              Loading Captain…
            </TextShimmer>
          ) : f.harnessBlocked ? (
            <span className="min-w-0 truncate text-micro text-muted-foreground-2">
              {HARNESS_META[f.harness]?.label ?? f.harness} isn’t installed on
              this runtime
            </span>
          ) : f.isEdit && f.existing ? (
            f.confirmDelete ? (
              <div className="flex items-center gap-1.5">
                <Button
                  type="button"
                  variant="destructive"
                  size="xs"
                  disabled={f.deletePending}
                  onClick={f.deleteExisting}
                >
                  {f.deletePending ? "Deleting…" : "Confirm delete"}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => f.setConfirmDelete(false)}
                >
                  Cancel
                </Button>
              </div>
            ) : (
              <div className="flex items-center gap-0.5">
                <Pressable
                  type="button"
                  disabled={f.pending}
                  onClick={f.demoteExisting}
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 transition-colors duration-150 hover:bg-secondary hover:text-foreground focus-visible:ring-0 disabled:opacity-50"
                >
                  Demote
                </Pressable>
                <Pressable
                  type="button"
                  disabled={f.pending}
                  onClick={f.archiveExisting}
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 transition-colors duration-150 hover:bg-secondary hover:text-foreground focus-visible:ring-0 disabled:opacity-50"
                >
                  Archive
                </Pressable>
                <Pressable
                  type="button"
                  disabled={f.pending}
                  onClick={() => f.setConfirmDelete(true)}
                  className="cursor-pointer rounded-md px-1.5 py-1 text-caption text-destructive/85 transition-colors duration-150 hover:bg-destructive-soft/50 hover:text-destructive focus-visible:ring-0 disabled:opacity-50"
                >
                  Delete
                </Pressable>
              </div>
            )
          ) : null}

          {/* One solid primary; × and Esc close the dialog, so there is no Cancel. */}
          <div className="ml-auto flex shrink-0 items-center gap-2">
            <Button type="submit" variant="primary" size="sm" disabled={!f.canSubmit}>
              {f.pending ? (
                f.isEdit ? (
                  "Saving…"
                ) : (
                  "Creating…"
                )
              ) : (
                <>
                  <Check className="size-3.5" aria-hidden="true" />
                  {f.isEdit ? "Save" : "Create Captain"}
                </>
              )}
            </Button>
          </div>
        </div>
      </form>

      <AddProjectDialog
        open={f.addProjectOpen}
        onOpenChange={f.setAddProjectOpen}
        defaultTargetId={f.selectedTarget?.id}
        finalFocus={f.projectTriggerRef}
        onCreated={(project) => f.applyProject(project.id, project)}
      />
    </>
  );
}
