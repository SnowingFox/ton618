import * as React from "react";
import { ChevronRight } from "lucide-react";
import { useCreateGitHubAppManifest, type GitHubIntegration } from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DotGridLoader,
  GitHubLogo,
  Input,
  Pressable,
  SettingsCard,
  cn,
  toast,
} from "@ton618/ui";
import { defaultManifestBaseUrl, submitManifestForm } from "../github-model";
import { IntegrationIconTile, IntegrationStatusPill } from "./integration-row";

/** This server has no GitHub App yet. */
export function GitHubNotConfigured({ data }: { data: GitHubIntegration }): React.JSX.Element {
  return (
    <>
      <SettingsCard>
        <div className="flex min-h-16 items-center gap-3 px-4 py-3">
          <IntegrationIconTile className="text-muted-foreground-2">
            <GitHubLogo />
          </IntegrationIconTile>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">GitHub App isn't configured on this server</span>
            <span className="text-caption text-muted-foreground-2">
              {data.canManage
                ? "Set TON618_GITHUB_APP_* on the server, or register an app for this server below."
                : "Ask a workspace owner or admin to set up the GitHub App."}
            </span>
          </div>
          <IntegrationStatusPill status="unavailable" className="max-sm:hidden" />
        </div>
        {data.configProblem && (
          <div className="px-4 py-2.5 text-caption text-destructive">{data.configProblem}</div>
        )}
      </SettingsCard>
      {data.canManage && <SelfHostAppDisclosure />}
    </>
  );
}

/** Owners/admins on a server without TON618_GITHUB_APP_*: register an app via the manifest flow. */
function SelfHostAppDisclosure(): React.JSX.Element {
  const create = useCreateGitHubAppManifest();
  const [open, setOpen] = React.useState(false);
  const [org, setOrg] = React.useState("");
  const start = () =>
    create.mutate(
      { org: org.trim() || undefined, baseUrl: defaultManifestBaseUrl(window.location.origin) },
      { onSuccess: (form) => submitManifestForm(form), onError: (e) => toast.error(e.message) },
    );
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <SettingsCard>
        <CollapsibleTrigger
          render={
            <Pressable
              type="button"
              className="flex h-11 w-full items-center gap-2 px-4 text-left text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
            />
          }
        >
          <ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} />
          Advanced (self-hosting)
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="flex flex-col gap-3 px-4 py-3">
            <p className="text-caption text-muted-foreground-2">
              Register a GitHub App owned by you for this server. GitHub asks you to confirm, then
              returns here. Or run <code className="font-mono">ton github-app create</code>.
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-2 text-micro text-muted-foreground-2">
                <span className="shrink-0">Organization (optional)</span>
                <Input
                  value={org}
                  onChange={(e) => setOrg(e.target.value)}
                  placeholder="personal account"
                  className="h-6 w-44 px-2 text-caption max-md:text-[16px]"
                />
              </label>
              <Button size="xs" variant="outline" className="ml-auto" disabled={create.isPending} onClick={start}>
                {create.isPending ? <DotGridLoader size={12} label="Opening GitHub" /> : <GitHubLogo className="size-3.5" />}
                <span>Create GitHub App</span>
              </Button>
            </div>
          </div>
        </CollapsibleContent>
      </SettingsCard>
    </Collapsible>
  );
}
