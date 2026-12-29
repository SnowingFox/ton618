import * as React from "react";
import { useContactEnterprise } from "@ton618/core";
import {
  Button, CARD_CLASS, Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle, Input, Label, Select, SelectContent,
  SelectItem, SelectTrigger, SelectValue, Textarea, cn, toast,
} from "@ton618/ui";

/** The sizes that the server takes. */
const SIZES = ["1-10", "11-50", "51-200", "201-1000", "1000+"] as const;

/** The fifth plan: no price, a person answers. */
export function EnterpriseCard(): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  return (
    <div className={cn(CARD_CLASS, "flex min-h-16 items-center justify-between gap-6 px-4 py-3 text-label max-md:-mx-4")}>
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-body font-medium text-foreground">Enterprise</span>
        <span className="text-muted-foreground-2">Limits and a price for your company</span>
      </div>
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>Contact us</Button>
      <ContactDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}

function ContactDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }): React.JSX.Element {
  const contact = useContactEnterprise();
  const [company, setCompany] = React.useState("");
  const [size, setSize] = React.useState<string>(SIZES[0]);
  const [message, setMessage] = React.useState("");
  const id = React.useId();
  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    if (!company.trim() || contact.isPending) return;
    contact.mutate({ company: company.trim(), size, message: message.trim() }, {
      onSuccess: () => {
        toast.success("Sent. We answer by email.");
        setCompany("");
        setMessage("");
        onOpenChange(false);
      },
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Contact us</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-company`}>Company</Label>
            <Input id={`${id}-company`} value={company} maxLength={200} autoComplete="organization" autoFocus required onChange={(e) => setCompany(e.target.value)} />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-size`}>People</Label>
            <Select value={size} onValueChange={(next) => next && setSize(next)}>
              <SelectTrigger id={`${id}-size`} className="w-full"><SelectValue>{size}</SelectValue></SelectTrigger>
              <SelectContent>{SIZES.map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}</SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-message`}>What do you need?</Label>
            <Textarea id={`${id}-message`} rows={4} maxLength={4000} value={message} onChange={(e) => setMessage(e.target.value)} />
          </div>
          {contact.isError && <p role="alert" className="text-label text-destructive">{contact.error.message}</p>}
          <DialogFooter>
            <Button type="submit" variant="primary" size="sm" disabled={!company.trim() || contact.isPending}>{contact.isPending ? "Sending…" : "Send"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
