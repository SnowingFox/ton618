import * as React from "react";
import { CalendarClock, Globe } from "lucide-react";
import { useHasGitHub } from "@ton618/core";
import { GitHubLogo, LarkLogo, cn } from "@ton618/ui";
import { AppLink } from "../navigation";
import { AUTOMATION_TEMPLATES, TEMPLATE_KIND_LABEL, type AutomationTemplate } from "./automations-list-model";

/** The templates that this server can offer: one about GitHub only where GitHub is the code provider. */
export function useAutomationTemplates(): readonly AutomationTemplate[] {
  const hasGitHub = useHasGitHub() !== false;
  return hasGitHub ? AUTOMATION_TEMPLATES : AUTOMATION_TEMPLATES.filter((t) => t.kind !== "github");
}

function TemplateGlyph({ kind }: { kind: AutomationTemplate["kind"] }): React.JSX.Element {
  if (kind === "github") return <GitHubLogo size={14} className="shrink-0 text-muted-foreground-1" />;
  if (kind === "lark") return <LarkLogo size={14} className="shrink-0 text-muted-foreground-1" />;
  if (kind === "webhook") return <Globe aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />;
  return <CalendarClock aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />;
}

export function TemplateRow({ t }: { t: AutomationTemplate }): React.JSX.Element {
  const content = (
    <>
      <TemplateGlyph kind={t.kind} />
      <span className="min-w-0 shrink truncate text-body font-medium text-foreground sm:shrink-0">{t.name}</span>
      <span className="min-w-0 flex-1 truncate text-label text-muted-foreground-2 max-sm:hidden">{t.description}</span>
      <span className="ml-auto flex shrink-0 items-center gap-1.5">
        <span className={cn("inline-flex h-6 items-center gap-1 rounded-full border-[0.5px] border-border-2 bg-card px-2 text-caption text-muted-foreground-1 [&_svg]:size-3", !t.available && "max-sm:hidden")}>
          <TemplateGlyph kind={t.kind} />
          {TEMPLATE_KIND_LABEL[t.kind]}
        </span>
        {!t.available && (
          <span className="inline-flex h-6 items-center rounded-full border-[0.5px] border-border-2 bg-card px-2 text-caption text-muted-foreground-2">
            Coming soon
          </span>
        )}
      </span>
    </>
  );
  const cls = "flex h-11 min-w-0 items-center gap-2.5 rounded-[6px] px-3 transition-colors duration-100";
  return t.available ? (
    <AppLink to={`/automations/new?template=${t.id}`} className={cn(cls, "hover:bg-secondary")} data-slot="automation-template" data-template={t.id}>
      {content}
    </AppLink>
  ) : (
    <div className={cn(cls, "cursor-default opacity-70")} aria-disabled data-slot="automation-template" data-template={t.id}>
      {content}
    </div>
  );
}
