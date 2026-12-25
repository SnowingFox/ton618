import * as React from "react";
import { Download } from "lucide-react";
import { useApi, type CloudDiskCopy, type CloudSandboxDetail } from "@ton618/core";
import { Button, CARD_CLASS, SectionLabel, cn } from "@ton618/ui";
import { formatBytes } from "./byte-size";
import { copyLines } from "./disk-copies-model";

/** The checked copies of a sandbox's files on the server (TON-362). Nothing when there is none that the reader may have. */
export function DiskCopies({ detail }: { detail: CloudSandboxDetail }): React.JSX.Element | null {
  const copies = detail.copies ?? [];
  if (copies.length === 0) return null;
  return (
    <section data-slot="cloud-disk-copies" className="flex flex-col gap-2">
      <SectionLabel>{copies.length === 1 ? "Copy of its files" : "Copies of its files"}</SectionLabel>
      <ul className={cn(CARD_CLASS, "flex flex-col divide-y-[0.5px] divide-border-1")}>
        {copies.map((c) => (
          <CopyRow key={c.id} sandboxId={detail.sandbox.id} copy={c} />
        ))}
      </ul>
    </section>
  );
}

function CopyRow({ sandboxId, copy }: { sandboxId: string; copy: CloudDiskCopy }): React.JSX.Element {
  const api = useApi();
  const { title, state, notes } = copyLines(copy);
  return (
    <li className="flex min-w-0 items-start gap-3 px-3.5 py-2.5 text-caption">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="text-foreground tabular-nums">
          {title}{" "}
          <span className="whitespace-nowrap text-muted-foreground-2">· {formatBytes(copy.bytes)}</span>
          {state && <>{" "}<span className="whitespace-nowrap text-muted-foreground-2">· {state}</span></>}
        </span>
        {notes.map((n) => (
          <span key={n} className="break-words text-micro text-muted-foreground-2">{n}</span>
        ))}
      </div>
      <Button
        variant="ghost"
        size="xs"
        nativeButton={false}
        className="shrink-0"
        render={<a href={api.diskCopyUrl(sandboxId, copy.id)} download />}
      >
        <Download aria-hidden="true" />
        Download
      </Button>
    </li>
  );
}
