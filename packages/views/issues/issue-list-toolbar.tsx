import * as React from "react";
import { Plus, Search } from "lucide-react";
import {
  Button, Tooltip, TooltipContent, TooltipTrigger, ViewTabs, cn,
} from "@ton618/ui";
import { HeaderIconButton } from "../shell/topbar";

export function ListHeaderActions({
  entity, searchOpen, toggleSearch, onCreate,
}: {
  entity: "issue" | "workstream";
  searchOpen: boolean;
  toggleSearch: () => void;
  onCreate: () => void;
}): React.JSX.Element {
  const createLabel = `New ${entity}`;
  return (
    <>
      <HeaderIconButton label={`Search ${entity}s`} pressed={searchOpen} onClick={toggleSearch}>
        <Search />
      </HeaderIconButton>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant="ghost" size="icon-sm" className="size-7" aria-label={createLabel}
              aria-keyshortcuts={entity === "issue" ? "c" : undefined}
              onClick={onCreate}
            />
          }
        >
          <Plus />
        </TooltipTrigger>
        <TooltipContent side="bottom">
          {createLabel}
          {entity === "issue" && <kbd className="ml-2 font-sans text-muted-foreground-2">C</kbd>}
        </TooltipContent>
      </Tooltip>
    </>
  );
}

export function ListToolbarButton({
  active, className, ...props
}: React.ComponentProps<typeof Button> & { active?: boolean }): React.JSX.Element {
  return (
    <Button
      variant="plate" size="icon-sm"
      className={cn(
        "size-7 p-0 text-caption text-muted-foreground-1 shadow-plate hover:text-foreground [&_svg]:size-3.5",
        active && "bg-secondary-hover text-foreground shadow-none", className,
      )}
      {...props}
    />
  );
}

interface ScopeTab<T> {
  id: T;
  label: string;
  count?: number | string;
}

export function IssueListToolbar<T extends string>({
  label, value, onChange, items, children,
}: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  items: readonly ScopeTab<T>[];
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div data-slot="issue-list-toolbar" className="flex min-h-11 shrink-0 items-center gap-2 px-2">
      <ViewTabs<T>
        label={label}
        value={value}
        onValueChange={onChange}
        className={cn(
          "flex-1 [&_[role=tab]]:h-7 [&_[role=tab]]:gap-1",
          "[&_[aria-selected=true]]:bg-secondary-hover [&_[aria-selected=true]]:shadow-none",
          "max-sm:gap-1 max-sm:[&_[role=tab]]:px-1",
        )}
        items={items.map((tab) => ({
          id: tab.id,
          label: (
            <>
              {tab.id === "assigned" || tab.id === "created" ? (
                <>
                  <span className="sm:hidden">{tab.id === "assigned" ? "Mine" : "Created"}</span>
                  <span className="hidden sm:inline">{tab.label}</span>
                </>
              ) : tab.label}
              {tab.count !== undefined && (
                <span className="min-w-[1ch] text-muted-foreground-3 tabular-nums max-sm:sr-only">
                  {tab.count}
                </span>
              )}
            </>
          ),
        }))}
      />
      <div className="flex shrink-0 items-center gap-1.5">{children}</div>
    </div>
  );
}

export const LIST_SECTION_HEADER =
  "h-9 rounded-(--radius-card) bg-section pr-0 duration-100 [&>button]:gap-2 [&>button]:px-2";
