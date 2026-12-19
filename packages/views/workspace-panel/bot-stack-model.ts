import type { BotStackLayer } from "@galaxia/core";

/** One row of the bot panel's stack tree: a layer and how deep it sits under its base. */
export interface StackTreeRow {
  layer: BotStackLayer;
  depth: number;
}

/** A base branch (trunk or batch branch) and the layers stacked on it, depth-first. */
export interface StackTree {
  base: string;
  rows: StackTreeRow[];
  needsRestack: number;
}

/**
 * Groups bot stack layers into trees rooted at their base branches (a parent that is not
 * itself a layer), ordered depth-first so every layer follows its parent. Bases are sorted by
 * name; siblings keep branch order. Layers caught in a parent cycle are appended at depth 0.
 */
export function buildStackTrees(layers: BotStackLayer[]): StackTree[] {
  const stacked = layers.filter((l) => l.parent);
  const byBranch = new Map(stacked.map((l) => [l.branch, l]));
  const children = new Map<string, BotStackLayer[]>();
  for (const l of stacked) {
    const list = children.get(l.parent!) ?? [];
    list.push(l);
    children.set(l.parent!, list);
  }
  for (const list of children.values()) list.sort((a, b) => a.branch.localeCompare(b.branch));

  const bases = [...new Set(stacked.filter((l) => !byBranch.has(l.parent!)).map((l) => l.parent!))].sort();
  const seen = new Set<string>();
  const trees: StackTree[] = [];
  for (const base of bases) {
    const rows: StackTreeRow[] = [];
    const walk = (branch: string, depth: number) => {
      for (const child of children.get(branch) ?? []) {
        if (seen.has(child.branch)) continue;
        seen.add(child.branch);
        rows.push({ layer: child, depth });
        walk(child.branch, depth + 1);
      }
    };
    walk(base, 0);
    trees.push({ base, rows, needsRestack: rows.filter((r) => r.layer.needsRestack).length });
  }
  const orphans = stacked.filter((l) => !seen.has(l.branch));
  if (orphans.length > 0) {
    trees.push({
      base: orphans[0]!.parent!,
      rows: orphans.map((layer) => ({ layer, depth: 0 })),
      needsRestack: orphans.filter((l) => l.needsRestack).length,
    });
  }
  return trees;
}

/** Short state label for a layer row: landed, needs restack, or ahead count. */
export function layerStateLabel(layer: BotStackLayer): string {
  if (layer.landedInto) return `landed in ${layer.landedInto}`;
  if (layer.needsRestack) return `${layer.behind} behind · restack`;
  return `+${layer.ahead}`;
}
