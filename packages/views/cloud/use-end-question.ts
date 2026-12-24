import * as React from "react";
import { useApi, type CloudMemorySandbox, type CloudSandbox } from "@ton618/core";
import { toast } from "@ton618/ui";

type Shown = CloudSandbox | CloudMemorySandbox;

const ids = (threads: CloudSandbox["sharedWith"]) => (threads ?? []).map((t) => t.id).sort();

/** What the answer to "End?" depends on: the disk, its use, what happens to the work, and whose work it is. */
export function endDecisionKey(sb: Shown | null | undefined): string {
  if (!sb) return "";
  return JSON.stringify([
    sb.id, sb.useCount ?? 0, sb.failure ?? 0, Boolean(sb.savesFirst), Boolean(sb.used), sb.state === "running",
    sb.threadId ?? "", Boolean(sb.noThread), ids(sb.sharedWith), sb.sharedHidden ?? 0, ids(sb.leftUnsaved), sb.leftUnsavedHidden ?? 0,
  ]);
}

/**
 * Asks before a sandbox ends (TON-430). Other threads can work in it, and a live event brings its new use without their
 * names. So the question and the decision both come from one fresh answer of the server, and any later change of `shown`
 * takes the question back.
 */
export function useEndQuestion(shown: Shown | null | undefined): {
  /** What the person is asked about, and decides about. */
  asked: CloudSandbox | null;
  reading: boolean;
  /** False when there is nothing to ask: it couldn't be read, or the person went away. */
  ask: () => Promise<boolean>;
  clear: () => void;
} {
  const api = useApi();
  const [asked, setAsked] = React.useState<CloudSandbox | null>(null);
  const [reading, setReading] = React.useState(false);
  const run = React.useRef(0);
  const key = endDecisionKey(shown);
  const latest = React.useRef(key);
  latest.current = key;
  const [seenKey, setSeenKey] = React.useState(key);
  if (key !== seenKey) {
    // While rendering, so that a name the person may no longer see is never painted again.
    setSeenKey(key);
    if (asked && key !== endDecisionKey(asked)) setAsked(null);
  }
  React.useEffect(() => () => { run.current += 1; }, []);

  const ask = async (): Promise<boolean> => {
    if (!shown) return false;
    const mine = ++run.current;
    setAsked(null);
    setReading(true);
    try {
      for (;;) {
        const before = latest.current;
        const { sandbox } = await api.getCloudSandbox(shown.id);
        if (mine !== run.current) return false;
        // It changed meanwhile, and this answer can be from before that.
        if (latest.current !== before && latest.current !== endDecisionKey(sandbox)) continue;
        setAsked(sandbox);
        return true;
      }
    } catch (e) {
      if (mine === run.current) toast.error(e instanceof Error ? e.message : "The sandbox couldn't be read");
      return false;
    } finally {
      if (mine === run.current) setReading(false);
    }
  };
  const clear = () => {
    run.current += 1;
    setAsked(null);
    setReading(false);
  };
  return { asked, reading, ask, clear };
}
