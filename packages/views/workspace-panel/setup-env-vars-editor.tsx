import * as React from "react";
import { Plus, Trash2 } from "lucide-react";
import { Input, Pressable } from "@ton618/ui";

export interface EnvEntry {
  id: string;
  key: string;
  value: string;
}

export function recordToEnvEntries(env: Record<string, string> | undefined): EnvEntry[] {
  if (!env) return [];
  return Object.entries(env).map(([key, value], idx) => ({
    id: `env-${idx}-${key}`,
    key,
    value,
  }));
}

export function envEntriesToRecord(
  entries: readonly EnvEntry[],
): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  let count = 0;
  for (const row of entries) {
    const k = row.key.trim();
    if (!k) continue;
    out[k] = row.value;
    count += 1;
  }
  return count > 0 ? out : undefined;
}

export interface SetupEnvVarsEditorProps {
  entries: readonly EnvEntry[];
  onAdd: () => void;
  onUpdateKey: (id: string, key: string) => void;
  onUpdateValue: (id: string, value: string) => void;
  onRemove: (id: string) => void;
}

export function SetupEnvVarsEditor({
  entries,
  onAdd,
  onUpdateKey,
  onUpdateValue,
  onRemove,
}: SetupEnvVarsEditorProps): React.JSX.Element {
  return (
    <div className="flex flex-col gap-1.5 pt-2">
      <div className="flex items-center justify-between gap-2">
        <div className="flex flex-col">
          <span className="text-caption font-medium text-foreground">
            Environment variables
          </span>
          <span className="text-[10.5px] text-muted-foreground-3">
            Non-secret defaults passed to crew runs
          </span>
        </div>
        <Pressable
          type="button"
          onClick={onAdd}
          className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
        >
          <Plus className="size-3" />
          <span>Add</span>
        </Pressable>
      </div>

      {entries.length > 0 && (
        <div className="flex flex-col gap-1">
          {entries.map((row) => (
            <div key={row.id} className="flex items-center gap-1">
              <Input
                value={row.key}
                onChange={(e) => onUpdateKey(row.id, e.target.value)}
                placeholder="KEY"
                aria-label="Variable name"
                className="h-7 w-[42%] font-mono text-[11px]"
              />
              <Input
                value={row.value}
                onChange={(e) => onUpdateValue(row.id, e.target.value)}
                placeholder="value"
                aria-label="Variable value"
                className="h-7 min-w-0 flex-1 font-mono text-[11px]"
              />
              <Pressable
                type="button"
                aria-label="Remove variable"
                onClick={() => onRemove(row.id)}
                className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
              >
                <Trash2 className="size-3" />
              </Pressable>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
