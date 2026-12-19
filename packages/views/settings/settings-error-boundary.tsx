import * as React from "react";
import { RotateCw } from "lucide-react";
import { Button } from "@galaxia/ui";

interface State {
  error: Error | null;
}

/**
 * Keeps a crashing settings pane from blanking the whole app: shows the error in place with
 * a retry. Reset by changing `resetKey` (the route).
 */
export class SettingsErrorBoundary extends React.Component<
  { resetKey: string; children: React.ReactNode },
  State
> {
  override state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  override componentDidCatch(error: Error, info: React.ErrorInfo): void {
    console.error("[settings] pane crashed", error, info.componentStack);
  }

  override componentDidUpdate(prev: { resetKey: string }): void {
    if (prev.resetKey !== this.props.resetKey && this.state.error) {
      this.setState({ error: null });
    }
  }

  override render(): React.ReactNode {
    const { error } = this.state;
    if (!error) return this.props.children;
    return (
      <div
        role="alert"
        className="flex flex-col items-start gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-5 shadow-card"
      >
        <span className="text-label font-medium text-foreground">This page couldn’t be shown</span>
        <code className="max-w-full overflow-x-auto rounded bg-secondary px-2 py-1 font-mono text-micro whitespace-pre-wrap text-muted-foreground-1">
          {error.message || String(error)}
        </code>
        <Button type="button" variant="outline" size="xs" onClick={() => this.setState({ error: null })}>
          <RotateCw className="size-3" />
          Try again
        </Button>
      </div>
    );
  }
}
