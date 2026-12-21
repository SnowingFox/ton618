import * as React from "react";
import { useUpdateWorkspace, type GitHubIntegration } from "@ton618/core";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  toast,
} from "@ton618/ui";
import { useSettingsWorkspace } from "../settings-workspace";
import { PR_IDENTITY_OPTIONS, prIdentityValue, prIdentitySummary, type PRIdentityChoice } from "./pr-identity-model";

/**
 * Settings → Integrations → GitHub → Pull requests (TON-348): who agents push and open pull
 * requests as. Admins pick; everyone else sees the current choice, read-only.
 */
export function PRIdentitySection({ data }: { data: GitHubIntegration }): React.JSX.Element {
  const { current } = useSettingsWorkspace();
  const update = useUpdateWorkspace();
  const value = prIdentityValue(current?.prIdentity);
  const covered = data.installations.some((i) => i.linked && !i.suspended);
  const onChange = (next: PRIdentityChoice) => {
    if (!current?.id || next === value) return;
    update.mutate(
      { id: current.id, input: { prIdentity: next === "auto" ? "" : next } },
      { onError: (e) => toast.error(e.message) },
    );
  };
  return (
    <SettingsSection title="Pull requests">
      <SettingsCard>
        <SettingsRow
          title="Agents push as"
          description={prIdentitySummary(value, covered, appBotName(data))}
          control={<PRIdentityPicker value={value} disabled={!data.canManage || !current || update.isPending} onChange={onChange} />}
        />
      </SettingsCard>
    </SettingsSection>
  );
}

function PRIdentityPicker({
  value,
  disabled,
  onChange,
}: {
  value: PRIdentityChoice;
  disabled: boolean;
  onChange: (v: PRIdentityChoice) => void;
}): React.JSX.Element {
  const label = PR_IDENTITY_OPTIONS.find((o) => o.value === value)?.label ?? "Automatic";
  return (
    <Select value={value} disabled={disabled} onValueChange={(v) => v && onChange(v as PRIdentityChoice)}>
      <SelectTrigger size="sm" className="w-44" aria-label="Agents push as">
        <SelectValue>{label}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {PR_IDENTITY_OPTIONS.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function appBotName(data: GitHubIntegration): string | undefined {
  return data.appSlug ? `${data.appSlug}[bot]` : undefined;
}
