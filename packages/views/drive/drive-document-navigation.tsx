import * as React from "react";
import { ChevronRight, ListTree } from "lucide-react";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Pressable,
} from "@ton618/ui";
import { FileName } from "../common/file-name";
import { buildDriveBreadcrumbs, driveParentPath } from "./drive-model";

export function DriveFileBreadcrumbs({
  path,
  onDirectory,
}: {
  path: string;
  onDirectory: (path: string) => void;
}) {
  const crumbs = buildDriveBreadcrumbs(driveParentPath(path));
  return (
    <nav
      aria-label="Drive path"
      className="flex min-w-0 flex-1 items-center gap-0.5 text-[12px] text-muted-foreground-1"
    >
      <div className="no-scrollbar flex min-w-0 shrink items-center gap-0.5 overflow-x-auto">
        {crumbs.map((crumb) => (
          <React.Fragment key={crumb.path}>
            <Pressable
              onClick={() => onDirectory(crumb.path)}
              title={crumb.path || "Drive"}
              className="h-6 max-w-36 shrink-0 truncate rounded px-1 hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring"
            >
              {crumb.label}
            </Pressable>
            <ChevronRight aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-3" />
          </React.Fragment>
        ))}
      </div>
      <span aria-current="page" title={path} className="min-w-0 max-w-[65%] shrink-0 text-foreground">
        <FileName name={path.split("/").pop() || path} />
      </span>
    </nav>
  );
}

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
        render={
          <Button
            variant="ghost"
            size="icon-sm"
            className="size-7 shrink-0"
            title="Document outline"
            aria-label="Document outline"
            disabled={!headings.length}
          />
        }
      >
        <ListTree className="size-4" />
      </DropdownMenuTrigger>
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
