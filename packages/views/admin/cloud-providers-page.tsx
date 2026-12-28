import * as React from "react";
import { Plus } from "lucide-react";
import {
  Ton618ApiError,
  useCloudServices,
  type CloudService,
} from "@ton618/core";
import { Button, SettingsCard, SettingsSection } from "@ton618/ui";
import { AdminSandboxSearch } from "./admin-sandbox-search";
import { AdminNotice, AdminPageHeader } from "./admin-shared";
import { CloudKeptSection } from "./cloud-kept-list";
import { ServiceDialog } from "./cloud-service-dialog";
import {
  DeploymentDefaultsSection,
  ProviderGroup,
  ServiceRowSkeleton,
  formatCapabilityDetails,
  formatCapabilitySummary,
} from "./cloud-service-list";

export { formatCapabilityDetails, formatCapabilitySummary };

/**
 * Cloud providers (TON-204, operator only): every configured service grouped by provider type,
 * with health, latency, running/max, priority, enable and Test connection; add, edit and remove.
 * Below, a cross-workspace sandbox search by request id, sandbox id, thread or workspace with the
 * same timeline detail users see. Workspace admins see a notice: the routes are operator-only.
 */
export function AdminCloudProvidersPage(): React.JSX.Element {
  const overview = useCloudServices({ retry: false });
  const forbidden =
    overview.error instanceof Ton618ApiError && (overview.error.status === 403 || overview.error.status === 401);
  const [editing, setEditing] = React.useState<CloudService | "new" | null>(null);

  if (forbidden) {
    return (
      <div className="flex min-w-0 flex-col gap-6">
        <AdminPageHeader title="Cloud providers" description="Sandbox services this server uses for Cloud." />
        <AdminNotice title="Server operator only">
          Cloud providers are set up by whoever runs this server, not by workspace admins.
        </AdminNotice>
      </div>
    );
  }

  const providers = (overview.data?.providers ?? []).filter((p) => p.services.length > 0);
  return (
    <div data-slot="admin-cloud-providers" className="flex min-w-0 flex-col gap-8">
      <AdminPageHeader
        title="Cloud providers"
        description="New machines start on the first healthy service in priority order and fail over on errors. A machine stays on the service it started on."
      />

      <SettingsSection
        title="Services"
        description={
          overview.data?.envSeeded
            ? "The default service comes from the E2B_* environment and is read-only here."
            : undefined
        }
        action={
          <Button variant="outline" size="sm" onClick={() => setEditing("new")}>
            <Plus />
            Add service
          </Button>
        }
      >
        {overview.isLoading ? (
          <SettingsCard>
            <ServiceRowSkeleton />
            <ServiceRowSkeleton />
          </SettingsCard>
        ) : overview.isError ? (
          <SettingsCard>
            <p className="px-4 py-5 text-center text-caption text-muted-foreground-2">
              Couldn't load services. {overview.error?.message}
            </p>
          </SettingsCard>
        ) : providers.length === 0 ? (
          <SettingsCard>
            <p className="px-4 py-6 text-center text-caption text-muted-foreground-2">
              No services yet. Add one, or set E2B_API_KEY on the server.
            </p>
          </SettingsCard>
        ) : (
          <div className="flex flex-col gap-4">
            {providers.map((p) => (
              <ProviderGroup
                key={p.id}
                label={p.label}
                services={p.services}
                defaultTemplate={overview.data?.defaultTemplate}
                onEdit={setEditing}
              />
            ))}
          </div>
        )}
      </SettingsSection>

      <DeploymentDefaultsSection
        loading={overview.isLoading}
        defaultTemplate={overview.data?.defaultTemplate}
        defaultSize={overview.data?.defaultSize}
        sizes={overview.data?.sizes}
      />

      <CloudKeptSection />

      <AdminSandboxSearch />

      <ServiceDialog
        key={editing === "new" ? "new" : (editing?.id ?? "none")}
        service={editing === "new" ? null : editing}
        defaultTemplate={overview.data?.defaultTemplate}
        open={editing !== null}
        onOpenChange={(o) => !o && setEditing(null)}
      />
    </div>
  );
}
