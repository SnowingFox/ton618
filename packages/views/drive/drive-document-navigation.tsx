import * as React from "react";
import { ListTree } from "lucide-react";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@ton618/ui";
import { DocumentAction } from "../files/document-header";

interface Heading {
  node: HTMLElement;
  label: string;
  slug: string;
  depth: number;
}

// Read the rendered headings, so inline markup, setext headings and fenced code
// follow the Markdown renderer exactly. The same document can be open twice.
export function useDriveHeadings(
  path: string,
  source: string | undefined,
  rendered: boolean,
  version: number | null,
) {
  const article = React.useRef<HTMLElement>(null);
  const viewport = React.useRef<HTMLDivElement>(null);
  const prefix = React.useId();
  const [headings, setHeadings] = React.useState<Heading[]>([]);
  React.useLayoutEffect(() => {
    if (viewport.current) viewport.current.scrollTop = 0;
    const used = new Set<string>();
    const nodes = article.current?.querySelectorAll<HTMLElement>("h1,h2,h3,h4,h5,h6");
    const next = Array.from(nodes ?? [], (node, index) => {
      const label = node.textContent?.trim() || `Section ${index + 1}`;
      const base =
        label
          .toLowerCase()
          .replace(/[^\p{Letter}\p{Number}\s_-]/gu, "")
          .replace(/\s+/g, "-") || "section";
      let slug = base;
      for (let n = 1; used.has(slug); n++) slug = `${base}-${n}`;
      used.add(slug);
      node.id = `${prefix}-${slug}`;
      node.tabIndex = -1;
      return { node, label, slug, depth: Number(node.tagName.slice(1)) };
    });
    setHeadings(next);
  }, [path, source, rendered, version, prefix]);
  const jump = React.useCallback(
    (slug: string) => {
      const heading = headings.find((h) => h.slug === slug);
      if (!heading || !viewport.current) return;
      const pane = viewport.current;
      pane.scrollTop += heading.node.getBoundingClientRect().top - pane.getBoundingClientRect().top - 16;
      heading.node.focus({ preventScroll: true });
    },
    [headings],
  );
  return { article, viewport, headings, jump };
}

export function DriveOutline({
  headings,
  jump,
}: Pick<ReturnType<typeof useDriveHeadings>, "headings" | "jump">) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<DocumentAction label="Document outline" icon={ListTree} disabled={!headings.length} />}
      />
      <DropdownMenuContent
        align="end"
        className="max-h-[min(60vh,26rem)] w-[min(18rem,85vw)] overflow-y-auto"
      >
        {headings.map(({ label, slug, depth }) => (
          <DropdownMenuItem
            key={slug}
            onClick={() => jump(slug)}
            style={{ paddingLeft: 8 + (depth - 1) * 12 }}
          >
            <span className="truncate" title={label}>
              {label}
            </span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
