import * as React from "react";
import { Download, ExternalLink } from "lucide-react";
import { useApi, useDriveRefusal, type DriveEntry } from "@ton618/core";
import { Button, Skeleton } from "@ton618/ui";
import { formatDriveBytes } from "./drive-model";

export function DrivePdfPreview({
  captainId,
  path,
  name,
  version,
  openExternalUrl,
  onOpenExternal,
}: {
  captainId: string;
  path: string;
  name: string;
  version?: number;
  openExternalUrl: string;
  onOpenExternal: (url: string) => void;
}): React.JSX.Element {
  const api = useApi();
  const noteRefusal = useDriveRefusal(captainId);
  const [blobUrl, setBlobUrl] = React.useState<string | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  React.useEffect(() => {
    const controller = new AbortController();
    let created: string | null = null;
    setBlobUrl(null);
    setError(null);
    api
      .fetchDriveFileBytes(captainId, path, {
        version,
        signal: controller.signal,
      })
      .then(({ bytes }) => {
        if (controller.signal.aborted) return;
        const copy = new Uint8Array(bytes.byteLength);
        copy.set(bytes);
        const blob = new Blob([copy.buffer], { type: "application/pdf" });
        created = URL.createObjectURL(blob);
        setBlobUrl(created);
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        noteRefusal(err);
        setError(
          err instanceof Error ? err.message : "Couldn't load PDF preview",
        );
      });
    return () => {
      controller.abort();
      if (created) URL.revokeObjectURL(created);
    };
  }, [api, captainId, path, version, noteRefusal]);

  return (
    <div className="flex flex-col gap-2">
      {error ? (
        <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-4 py-10 text-center">
          <p className="text-caption text-muted-foreground-2">{error}</p>
        </div>
      ) : !blobUrl ? (
        <Skeleton className="h-[520px] w-full rounded-lg" />
      ) : (
        <iframe
          src={blobUrl}
          title={name}
          className="h-[520px] w-full rounded-lg border-[0.5px] border-border-1 bg-card"
        />
      )}
      <div className="flex items-center justify-end">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => onOpenExternal(openExternalUrl)}
        >
          <ExternalLink className="size-3.5" aria-hidden="true" />
          Open PDF
        </Button>
      </div>
    </div>
  );
}

export function LargePreviewFallback({
  entry,
  downloadUrl,
}: {
  entry: DriveEntry;
  downloadUrl: string;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-6 py-10 text-center">
      <p className="text-caption text-muted-foreground-2 tabular-nums">
        {entry.name} ({formatDriveBytes(entry.sizeBytes)}) is too large for
        inline preview.
      </p>
      <Button
        variant="ghost"
        size="xs"
        nativeButton={false}
        render={<a href={downloadUrl} download={entry.name} />}
      >
        <Download className="size-3" aria-hidden="true" />
        Download full file
      </Button>
    </div>
  );
}
