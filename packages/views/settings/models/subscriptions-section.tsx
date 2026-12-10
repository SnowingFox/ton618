import * as React from "react";
import { useQuotas } from "@ton618/core";
import {
  ProviderLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  cn,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { QuotaWindows } from "../quota-windows";
import { StatusDot } from "../settings-page-header";
import {
  describeSubscription,
  exhaustedUntil,
  mergeSubscriptions,
} from "./model-catalog";

/**
 * Connected subscriptions (Claude / Codex CLIs, plus plans Magpie reports) with live
 * 5h / 7d windows — one quiet row per provider.
 */
export function SubscriptionsSection({
  action,
}: {
  action?: React.ReactNode;
}): React.JSX.Element {
  const quotasQuery = useQuotas();
  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? []),
    [quotasQuery.data],
  );

  return (
    <SettingsSection
      title="Subscriptions"
      description="Plans signed in on your devboxes. Live limits refresh from the CLIs and Magpie."
      action={action}
    >
      <SettingsCard>
        {quotasQuery.isLoading
          ? Array.from({ length: 2 }, (_, i) => (
              <div key={i} className="flex items-center gap-3 px-4 py-3">
                <Skeleton className="size-8 rounded-lg" />
                <div className="flex flex-1 flex-col gap-1.5">
                  <Skeleton className="h-3.5 w-24" />
                  <Skeleton className="h-3 w-40" />
                </div>
              </div>
            ))
          : subscriptions.map((sub) => {
              const connected = sub.authState === "subscription" || sub.authState === "api_key";
              const until = exhaustedUntil(sub.windows);
              return (
                <div
                  key={sub.key}
                  className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3"
                >
                  <span
                    className={cn(
                      "flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section",
                      !connected && "opacity-60",
                    )}
                  >
                    <ProviderLogo provider={sub.logo} size={16} mono={!connected} />
                  </span>
                  <div className="flex min-w-0 flex-1 basis-40 flex-col gap-0.5">
                    <div className="flex items-center gap-2">
                      <span className="text-label font-medium text-foreground">
                        {sub.label}
                      </span>
                      <StatusDot tone={connected ? "ok" : "off"} />
                    </div>
                    <span
                      className="truncate text-caption text-muted-foreground-2"
                      title={sub.updatedAt ? `Updated ${formatRelativeTimeAgo(sub.updatedAt)}` : undefined}
                    >
                      {until ? `Used up until ${until}` : describeSubscription(sub)}
                    </span>
                  </div>
                  {sub.windows.length > 0 ? (
                    <QuotaWindows
                      windows={sub.windows}
                      className="max-sm:w-full max-sm:justify-start max-sm:pl-11 sm:max-w-[55%]"
                    />
                  ) : (
                    <span className="shrink-0 text-caption text-muted-foreground-3">
                      {connected ? "No live limits" : sub.authState === "signed_out" ? "Sign in on a devbox" : "—"}
                    </span>
                  )}
                </div>
              );
            })}
      </SettingsCard>
    </SettingsSection>
  );
}
