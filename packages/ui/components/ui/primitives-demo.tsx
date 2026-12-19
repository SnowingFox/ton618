"use client"

import * as React from "react"
import {
  Check,
  ChevronDown,
  CircleHelp,
  Copy,
  Ellipsis,
  Heart,
  MoreHorizontal,
  Plus,
  Settings2,
  Sparkles,
  X,
} from "lucide-react"

import { cn } from "../../lib/utils"
import { DotGridLoader } from "../glass/dot-grid-loader"
import { Badge } from "./badge"
import { Button, type ButtonProps } from "./button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "./dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./dropdown-menu"
import { FilterChip } from "./filter-chip"
import { Input } from "./input"
import { IconButton } from "./icon-button"
import { MenuItem } from "./menu-item"
import { Pill } from "./pill"
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "./popover"
import { PropertyChip } from "./property-chip"
import { RowButton } from "./row"
import { Switch } from "./switch"

const BUTTON_VARIANTS: readonly ButtonProps["variant"][] = ["primary", "secondary", "ghost", "destructive"]

const BUTTON_SIZES: readonly ButtonProps["size"][] = ["xs", "sm", "default"]
const BUTTON_STATES = ["rest", "hover", "pressed", "focus", "disabled", "loading"] as const
type ButtonPreviewState = (typeof BUTTON_STATES)[number]

function DemoSection({
  eyebrow,
  title,
  children,
}: {
  eyebrow: string
  title: string
  children: React.ReactNode
}): React.JSX.Element {
  return (
    <section className="flex flex-col gap-4 rounded-(--radius-panel) border-[0.5px] border-border-1 bg-card p-5 shadow-card">
      <div className="flex items-baseline justify-between gap-3">
        <div>
          <p className="text-micro font-medium uppercase tracking-[0.14em] text-muted-foreground-3">{eyebrow}</p>
          <h2 className="mt-1 text-title-sm font-medium tracking-[-0.015em] text-foreground">{title}</h2>
        </div>
        <span className="text-micro text-muted-foreground-3">base-ui · CVA</span>
      </div>
      {children}
    </section>
  )
}

function ButtonSample({
  variant,
  size,
  previewState = "rest",
}: {
  variant: ButtonProps["variant"]
  size: ButtonProps["size"]
  previewState?: ButtonPreviewState
}): React.JSX.Element {
  const label = variant === "destructive" ? "Delete" : variant
  const stateClasses = {
    rest: "",
    hover:
      variant === "primary"
        ? "bg-primary-hover"
        : variant === "secondary"
          ? "bg-button-hover"
          : variant === "destructive"
            ? "bg-destructive-soft/40"
            : "bg-secondary",
    pressed: "scale-[.97] brightness-97 shadow-none",
    focus: "ring-2 ring-foreground/20 ring-offset-1 ring-offset-background",
    disabled: "pointer-events-none opacity-55",
    loading: "",
  }[previewState]
  return (
    <Button
      variant={variant}
      size={size}
      disabled={previewState === "disabled"}
      loading={previewState === "loading"}
      aria-label={`${variant ?? "default"} ${size ?? "default"} ${previewState}`}
      className={cn("w-fit justify-self-start", stateClasses)}
    >
      {variant === "primary" && previewState !== "loading" && <Sparkles />}
      {label}
    </Button>
  )
}

function AvatarStack(): React.JSX.Element {
  const colours = ["bg-[#d6a27d]", "bg-[#8fa9cf]", "bg-[#9cc3c0]", "bg-[#c6a6c7]"]
  return (
    <div className="flex items-center pl-2" aria-label="Four people">
      {colours.map((colour, index) => (
        <span
          key={colour}
          className={cn("-ml-2 grid size-7 place-items-center rounded-full border-2 border-card text-[10px] font-semibold text-foreground", colour)}
          title={`Person ${index + 1}`}
        >
          {String.fromCharCode(65 + index)}
        </span>
      ))}
    </div>
  )
}

/** Dev-only visual contract for the shared primitives. Mount from any local dev route. */
export function PrimitivesDemo(): React.JSX.Element {
  const [dark, setDark] = React.useState(false)
  const [checked, setChecked] = React.useState(true)
  const [removed, setRemoved] = React.useState(false)

  return (
    <main className={cn("min-h-screen bg-chrome p-4 text-foreground sm:p-8", dark && "dark")} data-slot="primitives-demo">
      <div className="mx-auto flex max-w-6xl flex-col gap-5">
        <header className="flex flex-wrap items-end justify-between gap-4 rounded-(--radius-panel) border-[0.5px] border-border-1 bg-card p-5 shadow-card">
          <div>
            <p className="text-micro font-medium uppercase tracking-[0.16em] text-muted-foreground-3">UI quality bar</p>
            <h1 className="mt-1 text-2xl font-semibold tracking-[-0.03em]">Primitives, made pressable</h1>
            <p className="mt-2 max-w-xl text-label text-muted-foreground-1">
              Flat surfaces, pill controls, a soft focus ring, and motion that settles quickly. Hover, press, focus, disabled and loading are all live.
            </p>
          </div>
          <Button variant="outline" size="sm" onClick={() => setDark((value) => !value)}>
            {dark ? "Light mode" : "Dark mode"}
          </Button>
        </header>

        <DemoSection eyebrow="Button" title="Four roles, natural proportions">
          <div className="overflow-x-auto rounded-(--radius-card) border-[0.5px] border-border-1">
            <div className="min-w-max divide-y-[0.5px] divide-border-1">
              {BUTTON_VARIANTS.map((variant) => (
                <div key={variant} className="grid grid-cols-[9rem_repeat(3,max-content)] items-center gap-3 px-4 py-3">
                  <span className="font-mono text-caption text-muted-foreground-1">{variant}</span>
                  {BUTTON_SIZES.map((size) => (
                    <ButtonSample key={`${variant}-${size}`} variant={variant} size={size} />
                  ))}
                </div>
              ))}
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            {BUTTON_VARIANTS.map((variant) => (
              <div key={`${variant}-states`} className="flex flex-col gap-2 rounded-(--radius-card) bg-secondary/60 p-3">
                <span className="font-mono text-caption text-muted-foreground-1">{variant} states</span>
                <div className="flex flex-wrap gap-2">
                  {BUTTON_STATES.map((state) => (
                    <span key={`${variant}-${state}`} className="flex flex-col items-start gap-1">
                      <ButtonSample variant={variant} size="sm" previewState={state} />
                      <span className="text-[10px] text-muted-foreground-3">{state}</span>
                    </span>
                  ))}
                </div>
              </div>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="mr-1 text-caption text-muted-foreground-1">Icon circles</span>
            <Button variant="primary" size="icon-xs" aria-label="Add"><Plus /></Button>
            <Button variant="outline" size="icon-sm" aria-label="Help"><CircleHelp /></Button>
            <Button variant="ghost" size="icon" aria-label="More"><MoreHorizontal /></Button>
            <Button variant="primary" size="sm" loading><Sparkles />Start workstream</Button>
          </div>
        </DemoSection>

        <DemoSection eyebrow="Overlays" title="Menus, dialogs and popovers">
          <div className="flex flex-wrap items-center gap-2">
            <DropdownMenu>
              <DropdownMenuTrigger render={<Button variant="outline" size="sm" />}>
                Menu <ChevronDown />
              </DropdownMenuTrigger>
              <DropdownMenuContent>
                <MenuItem leading={<Copy />}>Copy link</MenuItem>
                <MenuItem leading={<Heart />}>React</MenuItem>
                <DropdownMenuSeparator />
                <MenuItem leading={<X />} destructive>Close</MenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <Dialog>
              <DialogTrigger render={<Button variant="primary" size="sm" />}>Open dialog</DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>Start a workstream</DialogTitle>
                  <DialogDescription>Everything stays calm while it gets ready.</DialogDescription>
                </DialogHeader>
                <Input placeholder="Workstream name" />
                <DialogFooter>
                  <Button variant="ghost" size="sm">Cancel</Button>
                  <Button variant="primary" size="sm"><Check />Start</Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
            <Popover>
              <PopoverTrigger render={<Button variant="plate" size="sm" />}>Popover</PopoverTrigger>
              <PopoverContent>
                <PopoverHeader>
                  <PopoverTitle>Quiet details</PopoverTitle>
                  <PopoverDescription>A small surface with the same motion clock.</PopoverDescription>
                </PopoverHeader>
                <Button variant="ghost" size="xs">Dismiss</Button>
              </PopoverContent>
            </Popover>
          </div>
        </DemoSection>

        <DemoSection eyebrow="Supporting primitives" title="Switches, chips and avatars">
          <div className="flex flex-wrap items-center gap-3">
            <Switch checked={checked} onCheckedChange={setChecked} aria-label="Enable notifications" />
            <span className="text-label text-muted-foreground-1">Notifications {checked ? "on" : "off"}</span>
            <Badge variant="secondary"><Sparkles />Recommended</Badge>
            <Pill tone="outline">Cloud</Pill>
            <Pill tone="success"><Check />Connected</Pill>
            {!removed && <FilterChip field="People" value="Everyone" onRemove={() => setRemoved(true)} />}
            <PropertyChip onClick={() => undefined}><Ellipsis />More</PropertyChip>
            <AvatarStack />
            <DotGridLoader label="Working" />
          </div>
        </DemoSection>

        <DemoSection eyebrow="Composition" title="Icon actions and list rows">
          <div className="grid gap-3 sm:grid-cols-[auto_minmax(0,1fr)]">
            <div className="flex items-center gap-2 rounded-(--radius-card) bg-secondary/60 p-3">
              <IconButton label="Settings" tooltip="Settings"><Settings2 /></IconButton>
              <IconButton label="More actions" pressed><MoreHorizontal /></IconButton>
              <IconButton label="Add item" size="icon-xs" variant="primary"><Plus /></IconButton>
            </div>
            <div className="flex flex-col gap-1 rounded-(--radius-card) bg-secondary/60 p-2">
              <RowButton leading={<Sparkles />} title="New workstream" description="Created just now" trailing={<Pill tone="success">Ready</Pill>} selected />
              <RowButton leading={<CircleHelp />} title="Need a hand?" trailing={<MoreHorizontal className="size-4" />} />
            </div>
          </div>
        </DemoSection>

        <footer className="flex items-center gap-2 px-1 text-micro text-muted-foreground-3">
          <span className="size-1.5 rounded-full bg-success" />
          <span>Motion honours prefers-reduced-motion · primary uses one flat inset highlight</span>
        </footer>
      </div>
    </main>
  )
}
