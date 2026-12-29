import * as React from "react";
import { useUploadDriveFile } from "@ton618/core";
import { toast } from "@ton618/ui";

const MAX_UPLOAD_BYTES = 100 * 1024 * 1024;

export interface DriveUploadState {
  name: string;
  /** 0 to 100. */
  percent: number;
  /** Files that wait behind this one. */
  waiting: number;
}

/** Uploads one after the other, each into the folder it was dropped on. More can be added while it runs. */
export function useDriveUploads(captainId: string) {
  const { mutateAsync } = useUploadDriveFile();
  const queue = React.useRef<{ file: File; folder: string }[]>([]);
  const running = React.useRef(false);
  const [state, setState] = React.useState<DriveUploadState | null>(null);

  const run = React.useCallback(async () => {
    if (running.current) return;
    running.current = true;
    let done = 0;
    let last = "";
    for (let next = queue.current.shift(); next; next = queue.current.shift()) {
      const { file, folder } = next;
      const show = (fraction: number) => setState({ name: file.name, percent: Math.round(fraction * 100), waiting: queue.current.length });
      show(0);
      try {
        await mutateAsync({ captainId, file, name: file.name, path: folder ? `${folder}/${file.name}` : file.name, onProgress: show });
        done += 1;
        last = file.name;
      } catch (err) {
        toast.error(err instanceof Error ? err.message : `Couldn't upload ${file.name}`);
      }
    }
    running.current = false;
    setState(null);
    if (done > 0) toast.success(done === 1 ? `Uploaded ${last}` : `Uploaded ${done} files`);
  }, [captainId, mutateAsync]);

  const upload = React.useCallback((files: readonly File[], folder: string) => {
    for (const file of files) {
      if (file.size > MAX_UPLOAD_BYTES) toast.error(`${file.name} is larger than 100 MB`);
      else queue.current.push({ file, folder });
    }
    void run();
  }, [run]);
  return { state, upload };
}
