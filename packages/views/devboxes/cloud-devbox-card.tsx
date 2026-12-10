import * as React from "react";
import { ArrowRight, ChevronRight, Cloud } from "lucide-react";
import {
  useJobs,
  useProvisionCloudDevbox,
  type BackgroundJob,
} from "@ton618/core";
import { Button, Input, Label, cn, toast } from "@ton618/ui";
import { selectRecentJobs } from "./devbox-utils";
import { JobProgressRow } from "./job-progress";

export const DEFAULT_CLOUD_IMAGE = "node:22-bookworm";

export interface CloudDevboxCardProps {
  className?: string;
  /** Called once the provisioning job has been accepted by the server. */
  onStarted?: (job: BackgroundJob) => void;
  /** Called when the tracked job finishes successfully. */
  onReady?: (job: BackgroundJob) => void;
}

/**
 * Primary "out-of-box" devbox offer: one click provisions a managed sandbox through the
 * background job manager; live progress renders inline (and in the global jobs indicator).
 */
export function CloudDevboxCard({
  className,
  onStarted,
  onReady,
}: CloudDevboxCardProps): React.JSX.Element {
  const provision = useProvisionCloudDevbox();
  const jobsQuery = useJobs();
  const [optionsOpen, setOptionsOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [image, setImage] = React.useState("");
  const [repoUrl, setRepoUrl] = React.useState("");
  const [branch, setBranch] = React.useState("");
  const [trackedJobId, setTrackedJobId] = React.useState<string | null>(null);

  const cloudJobs = React.useMemo(
    () =>
      selectRecentJobs(
        jobsQuery.data,
        (job) =>
          job.kind === "cloud_devbox" &&
          (job.status === "running" || job.id === trackedJobId),
      ),
    [jobsQuery.data, trackedJobId],
  );

  const trackedJob = cloudJobs.find((job) => job.id === trackedJobId);
  const anyRunning = cloudJobs.some((job) => job.status === "running");

  const readyFiredRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (
      trackedJob?.status === "completed" &&
      readyFiredRef.current !== trackedJob.id
    ) {
      readyFiredRef.current = trackedJob.id;
      toast.success(`${trackedJob.title.replace(/^Provision /, "")} is ready`);
      onReady?.(trackedJob);
    }
  }, [onReady, trackedJob]);

  const handleCreate = () => {
    provision.mutate(
      {
        name: name.trim() || undefined,
        image: image.trim() || undefined,
        repoUrl: repoUrl.trim() || undefined,
        branch: repoUrl.trim() ? branch.trim() || undefined : undefined,
      },
      {
        onSuccess: (job) => {
          setTrackedJobId(job.id);
          setOptionsOpen(false);
          onStarted?.(job);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <div
      data-slot="cloud-devbox-card"
      className={cn(
        "@container overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card",
        className,
      )}
    >
      <div className="flex flex-wrap items-start gap-3 p-4">
        <div className="flex size-9 shrink-0 items-center justify-center rounded-md bg-secondary">
          <Cloud className="size-4 text-foreground" />
        </div>
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <span className="text-label font-medium whitespace-nowrap text-foreground">
              Cloud devbox
            </span>
            <span className="text-caption whitespace-nowrap text-muted-foreground-2">
              Ready in about a minute
            </span>
          </div>
          <p className="text-caption leading-relaxed text-muted-foreground-2">
            A managed Linux sandbox with git and Node preinstalled. Nothing to
            configure — agents can start working as soon as it is up.
          </p>
          <button
            type="button"
            onClick={() => setOptionsOpen((v) => !v)}
            aria-expanded={optionsOpen}
            className="mt-1 inline-flex w-fit cursor-pointer items-center gap-0.5 text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <ChevronRight
              className={cn(
                "size-3 transition-transform duration-150",
                optionsOpen && "rotate-90",
              )}
            />
            <span>Options</span>
          </button>
        </div>
        <Button
          size="sm"
          className="shrink-0 max-@sm:ml-12 max-@sm:h-9 max-@sm:w-[calc(100%-3rem)]"
          disabled={provision.isPending}
          onClick={handleCreate}
        >
          <span>{provision.isPending ? "Starting…" : "Create"}</span>
          <ArrowRight className="size-3.5" />
        </Button>
      </div>

      {optionsOpen && (
        <div className="grid grid-cols-1 gap-3 border-t-[0.5px] border-border-1 px-4 py-3 @md:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="cloud-name">Name</Label>
            <Input
              id="cloud-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Cloud devbox"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="cloud-image">Image</Label>
            <Input
              id="cloud-image"
              value={image}
              onChange={(e) => setImage(e.target.value)}
              placeholder={DEFAULT_CLOUD_IMAGE}
              className="font-mono text-caption"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="cloud-repo">Clone repository (optional)</Label>
            <Input
              id="cloud-repo"
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
              placeholder="https://github.com/owner/repo.git"
              className="font-mono text-caption"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="cloud-branch">Branch</Label>
            <Input
              id="cloud-branch"
              value={branch}
              disabled={!repoUrl.trim()}
              onChange={(e) => setBranch(e.target.value)}
              placeholder="default"
              className="font-mono text-caption"
            />
          </div>
        </div>
      )}

      {cloudJobs.length > 0 && (
        <div
          className={cn(
            "flex flex-col gap-3 border-t border-border-1 px-4 py-3",
            anyRunning ? "bg-card" : "bg-section/40",
          )}
        >
          {cloudJobs.map((job) => (
            <JobProgressRow key={job.id} job={job} />
          ))}
        </div>
      )}
    </div>
  );
}
