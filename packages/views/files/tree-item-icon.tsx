import * as React from "react";
import { File, FileCode2, FileImage, FileText, Folder, FolderOpen } from "lucide-react";
import { cn, fileTypeForName } from "@ton618/ui";

const IMAGE = new Set(["image", "svg"]);
const TEXT = new Set(["markdown", "readme", "text", "pdf", "license", "log", "table"]);
const CODE = new Set([
  "typescript", "tsx", "javascript", "jsx", "json", "go", "python", "rust", "css", "sass", "html", "yaml", "toml", "shell", "docker", "makefile",
  "database", "config", "c", "cpp", "header", "java", "kotlin", "ruby", "swift", "php", "vue", "svelte", "graphql", "xml", "diff", "git", "env",
]);

/** The one icon a file or folder has in the tree, in its tab and in lists of files. */
export function TreeItemIcon({ name, isDir = false, expanded = false, className }: { name: string; isDir?: boolean; expanded?: boolean; className?: string }): React.JSX.Element {
  const type = isDir ? "" : fileTypeForName(name);
  const Icon = isDir ? (expanded ? FolderOpen : Folder) : IMAGE.has(type) ? FileImage : TEXT.has(type) ? FileText : CODE.has(type) ? FileCode2 : File;
  return <Icon aria-hidden="true" strokeWidth={1.6} className={cn("size-3.5 shrink-0 text-muted-foreground-2", className)} />;
}
