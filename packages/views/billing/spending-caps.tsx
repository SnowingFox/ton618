import * as React from "react";
import { useBillingCaps, useBillingMode, useSetMemberCap, useUpdateBillingCaps, type BillingCaps, type MemberCap } from "@ton618/core";
import {
  Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SettingsCard, SettingsRow, SettingsSection, Skeleton, toast,
} from "@ton618/ui";
import { formatMicros, formatMicrosShort, parseUsdToMicros } from "../admin/admin-format";
import { SavedTextField } from "../settings/saved-text-field";
import { SettingsAvatar } from "../settings/settings-identity";

const SHOWN = 8;

export const capText = (micros: number | null): string => (micros === null ? "No limit" : formatMicrosShort(micros));

/** An amount in dollars, or null for an empty field. */
export function capFromText(text: string): number | null {
  if (!text.trim()) return null;
  const micros = parseUsdToMicros(text);
  // It is saved at once. "1.000" is a thousand in many languages, so three decimals are asked about, not guessed.
  if (micros === null || /\.\d{3,}$/.test(text.trim())) throw new Error("Enter an amount in dollars, such as 50.");
  return micros;
}

/** What the organization and each person may spend in a month (TON-622). Only on a server that bills. */
export function SpendingCaps(): React.JSX.Element | null {
  const query = useBillingCaps();
  const update = useUpdateBillingCaps();
  const [all, setAll] = React.useState(false);
  const caps = query.data;
  // Only where the server is known to have limits: elsewhere the title would come and go.
  const limits = useBillingMode() === "limits";
  if (query.isLoading && limits) {
    return (
      <SettingsSection title="Monthly limits" aria-busy="true">
        <SettingsCard>
          {[0, 1].map((i) => (
            <SettingsRow key={i} aria-hidden="true" title={<Skeleton className="h-4 w-24" />} description={<Skeleton className="h-4 w-32" />} control={<Skeleton className="h-7 w-24 rounded-md sm:w-32" />} />
          ))}
        </SettingsCard>
      </SettingsSection>
    );
  }
  if (!caps?.enforced) return null;
  const members = all ? caps.members : caps.members.slice(0, SHOWN);

  return (
    <SettingsSection title="Monthly limits">
      <SettingsCard>
        <SettingsRow
          title="Organization"
          description={`${formatMicros(caps.organization.spentMicros)} spent`}
          control={<CapField label="Limit of the organization" caps={caps} micros={caps.organization.capMicros} onSave={(organizationMicros) => update.mutateAsync({ organizationMicros })} />}
        />
        <SettingsRow
          title="Each person"
          description="Unless they have their own"
          control={<CapField label="Limit of each person" caps={caps} micros={caps.memberDefaultMicros} onSave={(memberDefaultMicros) => update.mutateAsync({ memberDefaultMicros })} />}
        />
      </SettingsCard>
      {caps.members.length > 0 && (
        <SettingsCard>
          {members.map((member) => <MemberCapRow key={member.userId} member={member} caps={caps} />)}
          {caps.members.length > SHOWN && !all && (
            <div className="flex min-h-12 items-center px-2">
              <Button size="sm" variant="ghost" onClick={() => setAll(true)}>Show all {caps.members.length}</Button>
            </div>
          )}
        </SettingsCard>
      )}
    </SettingsSection>
  );
}

function CapField({ label, caps, micros, onSave, autoFocus, placeholder = "No limit" }: {
  label: string;
  caps: BillingCaps;
  micros: number | null;
  onSave: (micros: number | null) => Promise<unknown>;
  autoFocus?: boolean;
  /** What an empty field means. */
  placeholder?: string;
}): React.JSX.Element {
  if (!caps.canEdit) return <span className="text-label text-muted-foreground-1 tabular-nums">{capText(micros)}</span>;
  return (
    <SavedTextField
      aria-label={label}
      inputMode="decimal"
      autoFocus={autoFocus}
      value={micros === null ? "" : formatMicrosShort(micros)}
      placeholder={placeholder}
      onSave={async (text) => onSave(capFromText(text))}
      className="w-24 text-right tabular-nums sm:w-32"
    />
  );
}

type Choice = "default" | "none" | "own";

function MemberCapRow({ member, caps }: { member: MemberCap; caps: BillingCaps }): React.JSX.Element {
  const setCap = useSetMemberCap();
  const [typing, setTyping] = React.useState(false);
  const saved: Choice = !member.own ? "default" : member.capMicros === null ? "none" : "own";
  const choice: Choice = typing ? "own" : saved;
  const labels: Record<Choice, string> = { default: `Default, ${capText(caps.memberDefaultMicros)}`, none: "No limit", own: "Own limit" };
  const choose = (next: Choice) => {
    setTyping(next === "own");
    if (next !== "own" && next !== saved) {
      setCap.mutate({ userId: member.userId, capMicros: next === "none" ? null : "default" }, { onError: (err) => toast.error(err.message) });
    }
  };
  return (
    <SettingsRow
      icon={<SettingsAvatar person={member} size={28} />}
      title={member.name}
      description={`${formatMicros(member.spentMicros)} spent`}
      control={!caps.canEdit ? <span className="text-label text-muted-foreground-1 tabular-nums">{capText(member.capMicros)}</span> : (
        <div className="flex items-center justify-end gap-2">
          {choice === "own" && (
            <CapField
              label={`Limit of ${member.name}`}
              caps={caps}
              micros={saved === "own" ? member.capMicros : null}
              autoFocus={typing}
              placeholder="Default"
              onSave={async (micros) => {
                await setCap.mutateAsync({ userId: member.userId, capMicros: micros ?? "default" });
                setTyping(false);
              }}
            />
          )}
          <Select value={choice} disabled={setCap.isPending} onValueChange={(next) => next && choose(next as Choice)}>
            <SelectTrigger size="sm" variant="quiet" aria-label={`Kind of limit of ${member.name}`} className="-mr-2">
              <SelectValue>{labels[choice]}</SelectValue>
            </SelectTrigger>
            <SelectContent align="end" alignItemWithTrigger={false}>
              {(["default", "none", "own"] as const).map((id) => <SelectItem key={id} value={id}>{labels[id]}</SelectItem>)}
            </SelectContent>
          </Select>
        </div>
      )}
    />
  );
}
