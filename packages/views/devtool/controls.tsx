import * as React from "react";
import { Check, ChevronRight, Copy } from "lucide-react";
import { useDevToolStore } from "@ton618/core";
import { Button, IconButton, copyText } from "@ton618/ui";

export function Folder({
  title,
  trailing,
  children,
}: {
  title: string;
  trailing?: React.ReactNode;
  children: React.ReactNode;
}): React.JSX.Element {
  const open = useDevToolStore((state) => !state.closedFolders.includes(title));
  return (
    <section className="tdt-folder" data-testid={`devtool-folder-${title}`}>
      <Button
        type="button"
        variant="ghost"
        className="tdt-folder-title"
        aria-expanded={open}
        onClick={() => useDevToolStore.getState().toggleFolder(title)}
      >
        <ChevronRight aria-hidden="true" size={12} />
        <span>{title}</span>
        {trailing === undefined ? null : <span className="tdt-folder-trailing">{trailing}</span>}
      </Button>
      {open ? <div className="tdt-folder-body">{children}</div> : null}
    </section>
  );
}

export function Row({
  label,
  title,
  copy,
  wrap,
  children,
}: {
  label: string;
  title?: string;
  /** Adds a copy button for this exact text. */
  copy?: string;
  /** Wraps long text such as URLs instead of cutting it off. */
  wrap?: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="tdt-row">
      <span className="tdt-label" title={label}>
        {label}
      </span>
      <span className="tdt-value" data-testid={`devtool-row-${label}`}>
        <span className="tdt-value-text" data-wrap={wrap || undefined} title={title}>
          {children}
        </span>
        {copy ? <CopyButton label={`Copy ${label}`} text={copy} /> : null}
      </span>
    </div>
  );
}

export function DevButton({
  onClick,
  children,
  danger,
  disabled,
  active,
  className,
  title,
  testId,
}: {
  onClick: () => void;
  children: React.ReactNode;
  danger?: boolean;
  disabled?: boolean;
  active?: boolean;
  className?: string;
  title?: string;
  testId?: string;
}): React.JSX.Element {
  return (
    <Button
      type="button"
      variant="ghost"
      className={className ? `tdt-button ${className}` : "tdt-button"}
      data-danger={danger || undefined}
      data-active={active || undefined}
      aria-pressed={active === undefined ? undefined : active}
      disabled={disabled}
      title={title}
      data-testid={testId}
      onClick={onClick}
    >
      {children}
    </Button>
  );
}

/** Shows a check for a moment after a successful copy. */
export function useCopied(): [boolean, (text: string) => Promise<boolean>] {
  const [copied, setCopied] = React.useState(false);
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  React.useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
  const copy = async (text: string) => {
    const ok = await copyText(text);
    if (ok) {
      setCopied(true);
      if (timer.current) clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1200);
    }
    return ok;
  };
  return [copied, copy];
}

function CopyButton({ label, text }: { label: string; text: string }): React.JSX.Element {
  const [copied, copy] = useCopied();
  return (
    <IconButton
      size="icon-xs"
      label={label}
      tooltip={label}
      className="tdt-icon-button"
      data-small=""
      onClick={() => void copy(text)}
    >
      {copied ? <Check aria-hidden="true" size={11} /> : <Copy aria-hidden="true" size={11} />}
    </IconButton>
  );
}

export function Status({
  tone,
  children,
}: {
  tone?: "on" | "bad";
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <span className="tdt-status" data-tone={tone}>
      {children}
    </span>
  );
}

export function Note({
  tone,
  children,
}: {
  tone?: "bad";
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <p className="tdt-note" data-tone={tone}>
      {children}
    </p>
  );
}

/** The one coloured element: a compact muted-amber MOCK tag. */
export function MockTag({ children = "MOCK" }: { children?: React.ReactNode }): React.JSX.Element {
  return <span className="tdt-mock-tag">{children}</span>;
}
