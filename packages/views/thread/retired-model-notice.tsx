import * as React from "react";
import { useModels, type ModelCatalogEntry } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";
import { hasNoOfficialModel } from "../billing/credits-model";
import { openModelPicker } from "../model-picker/model-picker";
import { formatModelDisplayName } from "./thread-metrics";

/**
 * The thread's Official model when Official doesn't offer it any more. Only while other Official models can run: a catalog
 * that is loading, empty or without a gateway says nothing about a single model.
 */
export function retiredOfficialModel(models: readonly ModelCatalogEntry[] | undefined, routeId: string, modelKey: string): string | undefined {
  if (routeId !== "official" || !modelKey) return undefined;
  const official = (models ?? []).filter((m) => m.routeKind === "official");
  if (!official.some((m) => !m.unavailable) || official.some((m) => m.key === modelKey)) return undefined;
  return formatModelDisplayName(modelKey);
}

/** Why a thread on Official has no model: this one has gone, or Official has none at all for this person (TON-502). */
export function missingOfficialModel(models: readonly ModelCatalogEntry[] | undefined, routeId: string, modelKey: string): string | undefined {
  const retired = retiredOfficialModel(models, routeId, modelKey);
  if (retired) return `${retired} isn't offered on Official any more`;
  return routeId === "official" && modelKey && hasNoOfficialModel(models) ? "Official has no models for you yet" : undefined;
}

/** Why the composer can't send: the model has gone. The draft stays, and nothing is chosen for the person. */
export function RetiredModelNotice({ routeId, modelKey }: { routeId: string; modelKey: string }): React.JSX.Element | null {
  const why = missingOfficialModel(useModels().data, routeId, modelKey);
  if (!why) return null;
  return (
    <Notice
      data-slot="retired-model-notice"
      tone="neutral"
      hint="Your draft stays."
      live
      className="px-2"
      action={<NoticeAction onClick={() => openModelPicker()}>Pick model</NoticeAction>}
    >
      {why}
    </Notice>
  );
}
