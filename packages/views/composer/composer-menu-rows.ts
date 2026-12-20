import type {
  EffortLevel,
  HarnessId,
  ModelCatalogEntry,
} from "@ton618/core";
import {
  filterCompatibleModels,
  findModelEntry,
} from "../model-picker/model-compat";
import type { SlashMenuEntry } from "./composer-logic";
import type { MentionCategoryId, MentionRow } from "./mention-model";
import { EFFORT_OPTIONS, type SlashRow } from "./slash-menu";

export type SlashSubmenu = "model" | "reasoning" | null;

export function buildSlashMenuRows({
  slashSubmenu,
  slashQuery,
  models,
  harness,
  modelKey,
  routeId,
  effort,
  slashEntries,
}: {
  slashSubmenu: SlashSubmenu;
  slashQuery?: string;
  models?: readonly ModelCatalogEntry[];
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  slashEntries: readonly SlashMenuEntry[];
}): SlashRow[] {
  if (slashSubmenu === "model") {
    const q = (slashQuery ?? "")
      .replace(/^model\s*/, "")
      .trim()
      .toLowerCase();
    // One row per model name: the current route wins, then a featured one, then the first.
    const byName = new Map<string, ModelCatalogEntry>();
    for (const m of filterCompatibleModels(models ?? [], harness)) {
      if (m.older) continue;
      if (
        q &&
        !m.name.toLowerCase().includes(q) &&
        !m.key.toLowerCase().includes(q)
      ) {
        continue;
      }
      const key = m.name.trim().toLowerCase();
      const prev = byName.get(key);
      const isCurrent = m.key === modelKey && m.routeId === routeId;
      if (
        !prev ||
        isCurrent ||
        (!(prev.key === modelKey && prev.routeId === routeId) &&
          m.featured &&
          !prev.featured)
      ) {
        byName.set(key, m);
      }
    }
    return [...byName.values()].slice(0, 40).map((m) => ({
      kind: "model" as const,
      model: m,
      active: m.key === modelKey && m.routeId === routeId,
    }));
  }
  if (slashSubmenu === "reasoning") {
    const current = findModelEntry(models ?? [], modelKey, routeId);
    const allowed =
      current?.efforts && current.efforts.length > 0
        ? new Set(current.efforts)
        : null;
    return EFFORT_OPTIONS.filter((o) => !allowed || allowed.has(o.id)).map(
      (o) => ({
        kind: "effort" as const,
        effort: o.id,
        label: o.label,
        active: o.id === effort,
      }),
    );
  }
  return slashEntries.map(
    (e): SlashRow =>
      e.kind === "command"
        ? { kind: "command", command: e.command }
        : { kind: "skill", skill: e.skill },
  );
}

export function handleComposerMenuKey({
  event,
  slashOpen,
  slashRows,
  slashSubmenu,
  mentionOpen,
  mentionRows,
  mentionCategory,
  mentionSearch,
  menuIndex,
  setMenuIndex,
  setSlashSubmenu,
  setMenuDismissed,
  selectSlashRow,
  selectMentionRow,
  setMentionCategory,
}: {
  event: React.KeyboardEvent<HTMLTextAreaElement>;
  slashOpen: boolean;
  slashRows: readonly SlashRow[];
  slashSubmenu: SlashSubmenu;
  mentionOpen: boolean;
  mentionRows: readonly MentionRow[];
  mentionCategory: MentionCategoryId | null;
  mentionSearch: string;
  menuIndex: number;
  setMenuIndex: React.Dispatch<React.SetStateAction<number>>;
  setSlashSubmenu: (next: SlashSubmenu) => void;
  setMenuDismissed: (dismissed: boolean) => void;
  selectSlashRow: (row: SlashRow) => void;
  selectMentionRow: (row: MentionRow) => void;
  setMentionCategory: (category: MentionCategoryId | null) => void;
}): boolean {
  if (slashOpen) {
    const count = slashRows.length;
    if (event.key === "ArrowDown" && count > 0) {
      event.preventDefault();
      setMenuIndex((i) => (i + 1) % count);
      return true;
    }
    if (event.key === "ArrowUp" && count > 0) {
      event.preventDefault();
      setMenuIndex((i) => (i - 1 + count) % count);
      return true;
    }
    if ((event.key === "Enter" || event.key === "Tab") && count > 0) {
      event.preventDefault();
      const row = slashRows[Math.min(menuIndex, count - 1)];
      if (row) selectSlashRow(row);
      return true;
    }
    if (event.key === "ArrowRight" && count > 0) {
      const row = slashRows[Math.min(menuIndex, count - 1)];
      if (row?.kind === "command" && row.command.submenu) {
        event.preventDefault();
        selectSlashRow(row);
        return true;
      }
    }
    if (slashSubmenu && event.key === "ArrowLeft") {
      event.preventDefault();
      setSlashSubmenu(null);
      setMenuIndex(0);
      return true;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      if (slashSubmenu) {
        setSlashSubmenu(null);
        setMenuIndex(0);
      } else {
        setMenuDismissed(true);
      }
      return true;
    }
  }

  if (mentionOpen) {
    const count = mentionRows.length;
    if (event.key === "ArrowDown" && count > 0) {
      event.preventDefault();
      setMenuIndex((i) => (i + 1) % count);
      return true;
    }
    if (event.key === "ArrowUp" && count > 0) {
      event.preventDefault();
      setMenuIndex((i) => (i - 1 + count) % count);
      return true;
    }
    if ((event.key === "Enter" || event.key === "Tab") && count > 0) {
      event.preventDefault();
      const row = mentionRows[Math.min(menuIndex, count - 1)];
      if (row) selectMentionRow(row);
      return true;
    }
    if (event.key === "ArrowRight" && count > 0) {
      const row = mentionRows[Math.min(menuIndex, count - 1)];
      if (row?.kind === "category") {
        event.preventDefault();
        selectMentionRow(row);
        return true;
      }
    }
    // `@captain:` with nothing after it: Backspace backs out of the category (drops `captain:`).
    if (mentionCategory && event.key === "Backspace" && !mentionSearch) {
      event.preventDefault();
      setMentionCategory(null);
      return true;
    }
    // Escape only closes the menu: what was typed (`@captain:ops`) stays as text.
    if (event.key === "Escape") {
      event.preventDefault();
      setMenuDismissed(true);
      return true;
    }
  }

  return false;
}
