import * as React from "react";
import { ArrowLeft } from "lucide-react";
import type { LarkDomain } from "@ton618/core";
import { Button, Input } from "@ton618/ui";
import { submitOnModEnter } from "../common/mod-enter-submit";
import { larkRegionLabel } from "../settings/connectors/lark-integration-model";

export interface AddConnectorManualStepProps {
  region: LarkDomain;
  runtimeUnavailableMessage?: string;
  manualName: string;
  onManualNameChange: (v: string) => void;
  manualAppId: string;
  onManualAppIdChange: (v: string) => void;
  manualAppSecret: string;
  onManualAppSecretChange: (v: string) => void;
  canSubmit: boolean;
  submitting: boolean;
  onBack: () => void;
  onSubmit: (e: React.FormEvent) => void;
}

/** Step 2B of AddConnectorDialog: connect an existing Feishu/Lark custom app by App ID & Secret. */
export function AddConnectorManualStep(p: AddConnectorManualStepProps): React.JSX.Element {
  const cloud = larkRegionLabel(p.region);
  return (
    <form onSubmit={p.onSubmit} onKeyDown={submitOnModEnter} className="flex flex-col">
      <div className="flex flex-col gap-3 px-5 pt-3 pb-4">
        <p className="text-caption text-muted-foreground-2">
          Connect an existing {cloud} custom app with Bot capability and long-connection event delivery.
        </p>
        {p.runtimeUnavailableMessage && (
          <p role="alert" className="text-caption text-destructive">
            {p.runtimeUnavailableMessage}
          </p>
        )}
        <div className="flex flex-col gap-1.5">
          <label htmlFor="connector-manual-name" className="text-caption font-medium text-foreground">
            Bot name <span className="font-normal text-muted-foreground-3">(optional)</span>
          </label>
          <Input
            id="connector-manual-name"
            value={p.manualName}
            onChange={(e) => p.onManualNameChange(e.target.value)}
            placeholder={`${cloud} Bot`}
            className="h-8 text-caption"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="connector-manual-appid" className="text-caption font-medium text-foreground">
            App ID
          </label>
          <Input
            id="connector-manual-appid"
            autoFocus
            value={p.manualAppId}
            onChange={(e) => p.onManualAppIdChange(e.target.value)}
            placeholder="cli_a1b2c3d4e5f6"
            className="h-8 font-mono text-caption"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="connector-manual-secret" className="text-caption font-medium text-foreground">
            App Secret
          </label>
          <Input
            id="connector-manual-secret"
            type="password"
            value={p.manualAppSecret}
            onChange={(e) => p.onManualAppSecretChange(e.target.value)}
            placeholder="••••••••••••••••"
            className="h-8 font-mono text-caption"
          />
        </div>
      </div>
      <div className="flex items-center justify-between border-t-[0.5px] border-border-1 px-5 py-3">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="-ml-2 text-muted-foreground-1"
          onClick={p.onBack}
        >
          <ArrowLeft className="size-3.5" strokeWidth={1.75} />
          Back
        </Button>
        <Button type="submit" variant="primary" size="sm" disabled={!p.canSubmit || p.submitting}>
          {p.submitting ? "Connecting…" : "Connect"}
        </Button>
      </div>
    </form>
  );
}
