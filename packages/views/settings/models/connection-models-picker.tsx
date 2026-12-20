import * as React from "react";
import { Check, Lock, Plus, Search, X } from "lucide-react";
import { Input, ModelName, Pressable, cn } from "@ton618/ui";

export interface ConnectionModelsPickerProps {
  availableModels: readonly string[];
  visibleModels: readonly string[];
  selectedModels: readonly string[];
  modelFilter: string;
  newModelInput: string;
  checkButtonLabel: string;
  onModelFilterChange: (value: string) => void;
  onNewModelInputChange: (value: string) => void;
  onSelectAll: () => void;
  onSelectNone: () => void;
  onToggleModel: (modelId: string) => void;
  onAddCustomModel: () => void;
}

export function ConnectionModelsPicker({
  availableModels,
  visibleModels,
  selectedModels,
  modelFilter,
  newModelInput,
  checkButtonLabel,
  onModelFilterChange,
  onNewModelInputChange,
  onSelectAll,
  onSelectNone,
  onToggleModel,
  onAddCustomModel,
}: ConnectionModelsPickerProps): React.JSX.Element {
  return (
    <div className="flex flex-col gap-2.5 border-t border-border-1 pt-4">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[13px] font-medium text-foreground tabular-nums">
          Serves {selectedModels.length}{" "}
          {selectedModels.length === 1 ? "model" : "models"}
        </span>
        {availableModels.length > 0 && (
          <div className="flex items-center gap-3 text-[12px]">
            <Pressable
              type="button"
              onClick={onSelectAll}
              className="cursor-pointer text-muted-foreground-2 transition-colors hover:text-foreground"
            >
              Select all
            </Pressable>
            <Pressable
              type="button"
              onClick={onSelectNone}
              className="cursor-pointer text-muted-foreground-2 transition-colors hover:text-foreground"
            >
              None
            </Pressable>
          </div>
        )}
      </div>

      <div className="flex flex-col overflow-hidden rounded-xl bg-secondary/40">
        {availableModels.length > 6 && (
          <div className="border-b border-border-1/70 px-3 py-2">
            <div className="flex h-7 items-center gap-1.5 rounded-lg bg-card/75 px-2.5">
              <Search className="size-3 shrink-0 text-muted-foreground-2" />
              <Input
                type="text"
                value={modelFilter}
                onChange={(e) => onModelFilterChange(e.target.value)}
                placeholder={`Filter ${availableModels.length} models`}
                className="h-full min-w-0 flex-1 border-0 bg-transparent px-0 py-0 text-[12px] text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:ring-0 placeholder:text-muted-foreground-3"
              />
              {modelFilter && (
                <Pressable
                  type="button"
                  aria-label="Clear model filter"
                  onClick={() => onModelFilterChange("")}
                  className="cursor-pointer text-muted-foreground-2 hover:text-foreground"
                >
                  <X className="size-3" />
                </Pressable>
              )}
            </div>
          </div>
        )}

        {availableModels.length === 0 ? (
          <div className="px-4 py-5 text-center text-[12.5px] text-muted-foreground-2">
            {checkButtonLabel} to list models, or add one below.
          </div>
        ) : visibleModels.length === 0 ? (
          <div className="px-4 py-5 text-center text-[12.5px] text-muted-foreground-2">
            No models match “{modelFilter.trim()}”.
          </div>
        ) : (
          <div className="max-h-52 divide-y divide-border-1/50 overflow-y-auto">
            {visibleModels.map((modelId) => {
              const checked = selectedModels.includes(modelId);
              return (
                <Pressable
                  key={modelId}
                  type="button"
                  role="checkbox"
                  aria-checked={checked}
                  onClick={() => onToggleModel(modelId)}
                  className="flex w-full cursor-pointer items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-secondary/50"
                >
                  <span
                    className={cn(
                      "flex size-4 shrink-0 items-center justify-center rounded-[5px] transition-colors",
                      checked
                        ? "bg-tint text-tint-text"
                        : "bg-card ring-[0.5px] ring-border-3",
                    )}
                  >
                    {checked && <Check className="size-2.5" />}
                  </span>
                  <ModelName
                    name={modelId}
                    size={12}
                    className={cn(
                      "flex-1 font-mono text-[12.5px]",
                      checked ? "text-foreground" : "text-muted-foreground-2",
                    )}
                  />
                </Pressable>
              );
            })}
          </div>
        )}

        {/* Inline + Add model row */}
        <div className="flex items-center gap-2 border-t border-border-1/70 p-2.5">
          <Input
            value={newModelInput}
            onChange={(e) => onNewModelInputChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onAddCustomModel();
              }
            }}
            placeholder="Add model ID manually"
            aria-label="Add model ID"
            className="h-8 min-w-0 flex-1 rounded-lg bg-card font-mono text-[12px]"
            autoComplete="off"
            spellCheck={false}
          />
          <Pressable
            type="button"
            disabled={!newModelInput.trim()}
            onClick={onAddCustomModel}
            className="inline-flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-lg bg-secondary/85 px-3 text-[12px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-45"
          >
            <Plus className="size-3" />
            <span>Add</span>
          </Pressable>
        </div>
      </div>
    </div>
  );
}

/**
 * A saved write-only value (header, env var): the server only returns it masked. Shows a calm
 * Saved state with the last characters and a Replace action that starts a fresh input.
 */
export function SavedSecretValue({
  masked,
  label,
  onReplace,
}: {
  masked: string;
  label: string;
  onReplace: () => void;
}): React.JSX.Element {
  return (
    <div className="flex h-8 min-w-0 items-center justify-between gap-1.5 rounded-lg bg-secondary/45 pl-2.5 pr-1">
      <span className="flex min-w-0 items-center gap-1 text-[12px] text-muted-foreground-1">
        <Lock
          className="size-3 shrink-0 text-muted-foreground-2"
          aria-hidden="true"
        />
        <span className="min-w-0 truncate">Saved</span>
        {/* The last characters are the point of the mask: never truncated. */}
        <span className="shrink-0 font-mono text-[11.5px] tabular-nums text-muted-foreground-3">
          {masked}
        </span>
      </span>
      <Pressable
        type="button"
        onClick={onReplace}
        aria-label={`Replace the saved value of ${label || "this header"}`}
        className="inline-flex h-6 shrink-0 cursor-pointer items-center rounded-md px-1.5 text-[11.5px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
      >
        Replace
      </Pressable>
    </div>
  );
}
