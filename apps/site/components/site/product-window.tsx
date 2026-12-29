import type { StaticImageData } from "next/image"
import { cn } from "cn"

import { PHONE_WINDOW_SIZE, WINDOW_SIZE, windowShots, type WindowName } from "./product-windows"

const PHONE = "(max-width: 767px)"
const DESK = "(min-width: 768px)"

/** One theme of a window. The other one isn't drawn, and `lazy` keeps a browser from loading what isn't drawn. */
function Shot({ desk, phone, size, phoneSize, alt, first, className }: {
  desk: StaticImageData
  phone: StaticImageData
  size: readonly [number, number]
  phoneSize: readonly [number, number]
  alt: string
  first: boolean
  className: string
}) {
  return (
    <picture className={className}>
      <source media={PHONE} srcSet={phone.src} width={phoneSize[0]} height={phoneSize[1]} />
      <img src={desk.src} width={size[0]} height={size[1]} alt={alt} loading="lazy" fetchPriority={first ? "high" : undefined} decoding={first ? "sync" : "async"} className="block h-auto w-full" />
    </picture>
  )
}

/**
 * Asks for the first window of a page before the styles are there: it is the largest thing on the screen. The theme is that of
 * the system here; somebody who chose the other one gets their picture a moment later.
 */
function EarlyShots({ name }: { name: WindowName }) {
  const { light, dark, phoneLight, phoneDark } = windowShots(name)
  const shots = [[phoneLight, "light", PHONE], [phoneDark, "dark", PHONE], [light, "light", DESK], [dark, "dark", DESK]] as const
  return shots.map(([shot, theme, width]) => (
    <link key={shot.src} rel="preload" as="image" type="image/avif" href={shot.src} media={`${width} and (prefers-color-scheme: ${theme})`} fetchPriority="high" />
  ))
}

/** The soft plate a window stands on. The window runs off its lower edge. */
export function Plate({ children, className }: { children: React.ReactNode; className?: string }) {
  return (
    <div className={cn("overflow-hidden rounded-[20px] bg-[image:var(--plate)] px-3.5 pt-3.5 ring-1 ring-border ring-inset md:rounded-[28px] md:px-7 md:pt-7", className)}>
      {children}
    </div>
  )
}

/** A product window on its plate, with one line below. `first`: the one at the top of its page. */
export function ProductWindow({ name, caption, note, first = false, className }: { name: WindowName; caption?: string; note?: string; first?: boolean; className?: string }) {
  const { light, dark, phoneLight, phoneDark, alt, size = WINDOW_SIZE, phoneSize = PHONE_WINDOW_SIZE } = windowShots(name)
  const shared = { alt, first, size, phoneSize }
  return (
    <figure className={className}>
      {first ? <EarlyShots name={name} /> : null}
      <Plate>
        <div className="overflow-hidden rounded-t-[10px] shadow-[var(--window-shadow)] md:rounded-t-[13px]">
          <Shot desk={light} phone={phoneLight} {...shared} className="dark:hidden" />
          <Shot desk={dark} phone={phoneDark} {...shared} className="hidden dark:block" />
        </div>
      </Plate>
      {caption ? (
        <figcaption className="mt-4 flex flex-col gap-x-8 gap-y-1 text-[13px] leading-5 sm:flex-row sm:justify-between">
          <span className="text-foreground">{caption}</span>
          {note ? <span className="text-muted-foreground">{note}</span> : null}
        </figcaption>
      ) : null}
    </figure>
  )
}
