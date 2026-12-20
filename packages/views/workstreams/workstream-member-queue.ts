import * as React from "react";

export interface WorkstreamMemberMutationRunner {
  save: (
    userIds: string[],
    callbacks: { onSuccess: () => void; onError: (err: Error) => void },
  ) => void;
  onError: (err: Error) => void;
}

/**
 * Serializes rapid workstream member toggles/removals on top of the latest local intent so
 * back-to-back clicks never read stale `editorIds` from props or race out of order on the wire.
 */
export class WorkstreamMemberQueue {
  private serverIds: string[];
  private desiredIds: string[] | null = null;
  private inFlight = false;
  private dirty = false;
  private generation = 0;
  private readonly listeners = new Set<() => void>();
  private runner: WorkstreamMemberMutationRunner;

  constructor(initialServerIds: readonly string[], runner: WorkstreamMemberMutationRunner) {
    this.serverIds = [...initialServerIds];
    this.runner = runner;
  }

  updateRunner(runner: WorkstreamMemberMutationRunner): void {
    this.runner = runner;
  }

  syncServerIds(serverIds: readonly string[]): void {
    this.serverIds = [...serverIds];
  }

  reset(serverIds: readonly string[]): void {
    this.generation += 1;
    this.serverIds = [...serverIds];
    this.desiredIds = null;
    this.inFlight = false;
    this.dirty = false;
    this.notify();
  }

  getActiveEditorIds(): readonly string[] {
    return this.desiredIds ?? this.serverIds;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  toggle(userId: string): void {
    const base = this.desiredIds ?? this.serverIds;
    const next = base.includes(userId)
      ? base.filter((id) => id !== userId)
      : [...base, userId];
    this.enqueue(next);
  }

  remove(userId: string): void {
    const base = this.desiredIds ?? this.serverIds;
    this.enqueue(base.filter((id) => id !== userId));
  }

  private enqueue(nextIds: string[]): void {
    this.desiredIds = nextIds;
    this.notify();
    if (this.inFlight) {
      this.dirty = true;
      return;
    }
    this.flush();
  }

  private flush(): void {
    if (!this.desiredIds) {
      this.inFlight = false;
      this.dirty = false;
      return;
    }
    const gen = this.generation;
    const payload = [...this.desiredIds];
    this.inFlight = true;
    this.dirty = false;
    this.runner.save(payload, {
      onSuccess: () => {
        if (gen !== this.generation) return;
        this.serverIds = payload;
        if (this.dirty) {
          this.flush();
          return;
        }
        this.inFlight = false;
        this.desiredIds = null;
        this.notify();
      },
      onError: (err) => {
        if (gen !== this.generation) return;
        this.runner.onError(err);
        if (this.dirty) {
          this.flush();
          return;
        }
        this.inFlight = false;
        this.desiredIds = null;
        this.notify();
      },
    });
  }

  private notify(): void {
    for (const listener of this.listeners) {
      listener();
    }
  }
}

export function useWorkstreamMemberEditor({
  workstreamId,
  serverEditorIds,
  save,
  onError,
}: {
  workstreamId: string;
  serverEditorIds: readonly string[];
  save: WorkstreamMemberMutationRunner["save"];
  onError: (err: Error) => void;
}): {
  activeEditorIds: readonly string[];
  toggle: (userId: string) => void;
  remove: (userId: string) => void;
} {
  const queueRef = React.useRef<WorkstreamMemberQueue | null>(null);
  const lastWorkstreamIdRef = React.useRef(workstreamId);

  if (!queueRef.current) {
    queueRef.current = new WorkstreamMemberQueue(serverEditorIds, { save, onError });
  }
  const queue = queueRef.current;
  queue.updateRunner({ save, onError });
  queue.syncServerIds(serverEditorIds);

  React.useEffect(() => {
    if (lastWorkstreamIdRef.current !== workstreamId) {
      lastWorkstreamIdRef.current = workstreamId;
      queue.reset(serverEditorIds);
    }
  }, [queue, workstreamId, serverEditorIds]);

  const [, forceRender] = React.useReducer((n: number) => n + 1, 0);
  React.useEffect(() => queue.subscribe(forceRender), [queue]);

  const toggle = React.useCallback((userId: string) => queue.toggle(userId), [queue]);
  const remove = React.useCallback((userId: string) => queue.remove(userId), [queue]);

  return {
    activeEditorIds: queue.getActiveEditorIds(),
    toggle,
    remove,
  };
}
