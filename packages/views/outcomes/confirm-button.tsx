import * as React from "react";
import { Button, DotGridLoader, Popover, PopoverContent, PopoverTrigger } from "@ton618/ui";

/** A small inline confirm: the action never runs on the first click. */
export function ConfirmButton({
  label,
  icon,
  title,
  description,
  confirmLabel,
  destructive = false,
  busy = false,
  onConfirm,
}: {
  label: string;
  icon?: React.ReactNode;
  title: string;
  description?: string;
  confirmLabel: string;
  destructive?: boolean;
  busy?: boolean;
  onConfirm: () => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button variant="ghost" size="sm" intent={destructive ? "danger" : "default"} disabled={busy} />}>
        {busy ? <DotGridLoader size={9} label={label} /> : icon}
        {label}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64">
        <div className="flex flex-col gap-1">
          <span className="text-label font-medium text-foreground">{title}</span>
          {description && <span className="text-caption text-muted-foreground-2">{description}</span>}
        </div>
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button
            variant="outline"
            intent={destructive ? "danger" : "default"}
            size="sm"
            onClick={() => {
              setOpen(false);
              onConfirm();
            }}
          >
            {confirmLabel}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
