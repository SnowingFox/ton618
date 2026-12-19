/**
 * Accessibility snapshot: turns `Accessibility.getFullAXTree` output into an indented text
 * tree an agent can read, with refs (`e1`, `e2`, ...) on interactive elements. Each ref maps
 * to the element's backendDOMNodeId so `click e3` / `fill e3 ...` can target it over CDP.
 *
 * Pure (no Electron imports) so it is unit-tested against recorded AX trees in fixtures/.
 */

export type AXValue = { type?: string; value?: unknown };

export type AXProperty = { name: string; value: AXValue };

export type AXNode = {
  nodeId: string;
  ignored?: boolean;
  role?: AXValue;
  name?: AXValue;
  value?: AXValue;
  properties?: AXProperty[];
  childIds?: string[];
  parentId?: string;
  backendDOMNodeId?: number;
};

export type SnapshotRef = {
  backendNodeId: number;
  role: string;
  name: string;
};

export type SnapshotResult = {
  /** Indented tree, one element per line. */
  text: string;
  /** ref (`e1`) -> target element. */
  refs: Map<string, SnapshotRef>;
  /** Lines dropped because the tree exceeded `maxLines`. */
  truncatedLines: number;
};

export type SnapshotOptions = {
  /** Cap on rendered lines (refs past the cap are still resolvable). Default 800. */
  maxLines?: number;
  /** Cap on one text run. Default 160 characters. */
  maxTextLength?: number;
};

/** Roles that get a ref: things an agent clicks, types into, or toggles. */
const INTERACTIVE_ROLES = new Set([
  "button",
  "link",
  "textbox",
  "searchbox",
  "combobox",
  "listbox",
  "checkbox",
  "radio",
  "switch",
  "slider",
  "spinbutton",
  "menuitem",
  "menuitemcheckbox",
  "menuitemradio",
  "tab",
  "option",
  "treeitem",
  "textField",
  "PopUpButton",
]);

/** Roles whose own name says it all; their subtree is not walked. */
const LEAF_INTERACTIVE_ROLES = new Set([
  "button",
  "link",
  "textbox",
  "searchbox",
  "combobox",
  "checkbox",
  "radio",
  "switch",
  "slider",
  "spinbutton",
  "menuitem",
  "menuitemcheckbox",
  "menuitemradio",
  "tab",
  "option",
  "treeitem",
  "textField",
  "PopUpButton",
]);

/** Structural roles kept as containers (their children are indented under them). */
const CONTAINER_ROLES = new Set([
  "banner",
  "navigation",
  "main",
  "complementary",
  "contentinfo",
  "region",
  "search",
  "form",
  "dialog",
  "alertdialog",
  "list",
  "listitem",
  "listbox",
  "menu",
  "menubar",
  "tablist",
  "tabpanel",
  "tree",
  "table",
  "row",
  "toolbar",
  "radiogroup",
  "group",
  "article",
]);

/** Containers that only appear when they carry a name (otherwise they are just noise). */
const NAMED_ONLY_CONTAINERS = new Set(["region", "form", "group", "article", "toolbar"]);

const TEXT_ROLES = new Set(["StaticText", "staticText"]);

/** Text inside these is already part of the parent control's accessible name. */
const LABEL_ROLES = new Set(["LabelText", "label", "legend"]);

const VALUE_ROLES = new Set([
  "textbox",
  "searchbox",
  "combobox",
  "slider",
  "spinbutton",
  "textField",
  "PopUpButton",
]);

type Entry = {
  depth: number;
  role: string;
  name: string;
  ref?: string;
  attrs: string[];
  value?: string;
  /** Text node: rendered as `- text: ...`. */
  text?: string;
  /** Container entries are dropped when nothing was emitted under them. */
  container?: boolean;
  children: number;
};

/** Collapse whitespace and trim. */
export function cleanText(raw: unknown): string {
  if (raw === undefined || raw === null) return "";
  return String(raw).replace(/\s+/g, " ").trim();
}

function clip(text: string, max: number): string {
  if (text.length <= max) return text;
  return `${text.slice(0, Math.max(1, max - 1)).trimEnd()}…`;
}

function quote(text: string): string {
  return `"${text.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
}

function prop(node: AXNode, name: string): unknown {
  return node.properties?.find((p) => p.name === name)?.value?.value;
}

function stateAttrs(node: AXNode, role: string): string[] {
  const attrs: string[] = [];
  const checked = prop(node, "checked");
  if (checked === true || checked === "true") attrs.push("checked");
  else if (checked === "mixed") attrs.push("checked=mixed");
  const pressed = prop(node, "pressed");
  if (pressed === true || pressed === "true") attrs.push("pressed");
  if (prop(node, "selected") === true && (role === "option" || role === "tab" || role === "treeitem")) {
    attrs.push("selected");
  }
  const expanded = prop(node, "expanded");
  if (expanded === true) attrs.push("expanded");
  if (prop(node, "disabled") === true) attrs.push("disabled");
  if (prop(node, "focused") === true) attrs.push("focused");
  if (prop(node, "readonly") === true) attrs.push("readonly");
  return attrs;
}

/**
 * Build the snapshot from the flat node list returned by `Accessibility.getFullAXTree`
 * (the first node is the root web area).
 */
export function buildSnapshot(nodes: AXNode[], options: SnapshotOptions = {}): SnapshotResult {
  const maxLines = options.maxLines ?? 800;
  const maxText = options.maxTextLength ?? 160;

  const byId = new Map<string, AXNode>();
  for (const node of nodes) byId.set(node.nodeId, node);

  const root = nodes.find((n) => !n.parentId) ?? nodes[0];
  const entries: Entry[] = [];
  const refs = new Map<string, SnapshotRef>();
  let nextRef = 1;
  const seen = new Set<string>();

  const walkChildren = (node: AXNode, depth: number, inLabel: boolean): void => {
    for (const childId of node.childIds ?? []) {
      const child = byId.get(childId);
      if (child) walk(child, depth, inLabel);
    }
  };

  const walk = (node: AXNode, depth: number, inLabel: boolean): void => {
    if (seen.has(node.nodeId)) return; // defensive: malformed trees with cycles
    seen.add(node.nodeId);

    const role = String(node.role?.value ?? "");
    if (node.ignored || role === "none" || role === "presentation" || role === "InlineTextBox") {
      walkChildren(node, depth, inLabel);
      return;
    }

    const name = cleanText(node.name?.value);

    if (TEXT_ROLES.has(role)) {
      if (!inLabel && name) {
        entries.push({ depth, role: "text", name: "", text: clip(name, maxText), attrs: [], children: 0 });
      }
      return;
    }

    if (LABEL_ROLES.has(role)) {
      walkChildren(node, depth, true);
      return;
    }

    if (INTERACTIVE_ROLES.has(role) && node.backendDOMNodeId) {
      const ref = `e${nextRef++}`;
      refs.set(ref, { backendNodeId: node.backendDOMNodeId, role, name });
      const value = VALUE_ROLES.has(role) ? cleanText(node.value?.value) : "";
      entries.push({
        depth,
        role,
        name: clip(name, maxText),
        ref,
        attrs: stateAttrs(node, role),
        value: value ? clip(value, 80) : undefined,
        children: 0,
      });
      if (!LEAF_INTERACTIVE_ROLES.has(role)) {
        const at = entries.length - 1;
        const before = entries.length;
        walkChildren(node, depth + 1, inLabel);
        entries[at]!.children = entries.length - before;
      }
      return;
    }

    if (role === "heading") {
      const level = prop(node, "level");
      entries.push({
        depth,
        role,
        name: clip(name, maxText),
        attrs: typeof level === "number" ? [`level=${level}`] : [],
        children: 0,
      });
      return;
    }

    if ((role === "image" || role === "img") && name) {
      entries.push({ depth, role: "img", name: clip(name, maxText), attrs: [], children: 0 });
      return;
    }

    if (CONTAINER_ROLES.has(role) && !(NAMED_ONLY_CONTAINERS.has(role) && !name)) {
      const at = entries.length;
      entries.push({ depth, role, name: clip(name, maxText), attrs: [], container: true, children: 0 });
      walkChildren(node, depth + 1, inLabel);
      entries[at]!.children = entries.length - at - 1;
      return;
    }

    // Transparent (generic, paragraph, RootWebArea, ...): its children take its place.
    walkChildren(node, depth, inLabel);
  };

  if (root) {
    // The root web area's name is the page title, which the caller prints in its header.
    walkChildren(root, 0, false);
  }

  const lines = render(entries);
  const truncatedLines = Math.max(0, lines.length - maxLines);
  const shown = truncatedLines > 0 ? lines.slice(0, maxLines) : lines;
  if (truncatedLines > 0) {
    shown.push(`- … ${truncatedLines} more lines (use \`galaxia browser read\` for the full text)`);
  }
  return { text: shown.join("\n"), refs, truncatedLines };
}

function render(entries: Entry[]): string[] {
  // Drop empty containers, then fold a container whose only child is a single text run into
  // one line (`- listitem: First item`) so lists read naturally.
  const lines: string[] = [];
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i]!;
    const indent = "  ".repeat(entry.depth);
    if (entry.container) {
      if (entry.children === 0) continue;
      const next = entries[i + 1];
      const head = entry.name ? `${entry.role} ${quote(entry.name)}` : entry.role;
      if (entry.children === 1 && next?.text !== undefined) {
        lines.push(`${indent}- ${head}: ${next.text}`);
        i += 1;
        continue;
      }
      lines.push(`${indent}- ${head}`);
      continue;
    }
    if (entry.text !== undefined) {
      lines.push(`${indent}- text: ${entry.text}`);
      continue;
    }
    let line = `${indent}- ${entry.role}`;
    if (entry.name) line += ` ${quote(entry.name)}`;
    if (entry.ref) line += ` [ref=${entry.ref}]`;
    for (const attr of entry.attrs) line += ` [${attr}]`;
    if (entry.value !== undefined) line += `: ${quote(entry.value)}`;
    lines.push(line);
  }
  return lines;
}

/**
 * Normalize a user-supplied ref: `e3`, `@e3`, `[ref=e3]`, `ref=e3` and `E3` all mean `e3`.
 * Returns undefined for anything else.
 */
export function normalizeRef(input: unknown): string | undefined {
  if (input === undefined || input === null) return undefined;
  const raw = String(input)
    .trim()
    .replace(/^\[|\]$/g, "")
    .replace(/^ref=/i, "")
    .replace(/^@/, "")
    .toLowerCase();
  return /^e\d+$/.test(raw) ? raw : undefined;
}
