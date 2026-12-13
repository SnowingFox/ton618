import Image from "next/image"
import { cn } from "cn"

import { SHOTS, type ShotName } from "@/components/site/shots"

/**
 * A real product screenshot in a quiet device frame: a hairline border, a
 * soft surface mat and a long shadow. `sizes` defaults to a two-column layout.
 */
export function Screenshot({
  name,
  darkName,
  alt,
  className,
  imageClassName,
  priority = false,
  sizes = "(min-width: 1024px) 640px, 100vw",
  mat = true,
}: {
  name: ShotName
  /** Shown instead of `name` in dark mode (same dimensions). */
  darkName?: ShotName
  alt: string
  className?: string
  imageClassName?: string
  priority?: boolean
  sizes?: string
  mat?: boolean
}) {
  return (
    <figure
      className={cn(
        "relative overflow-hidden rounded-2xl border border-border-2 bg-surface",
        mat ? "p-1.5 sm:p-2" : "",
        className
      )}
      style={{ boxShadow: "var(--shot-shadow)" }}
    >
      <Image
        src={SHOTS[name]}
        alt={alt}
        sizes={sizes}
        priority={priority}
        placeholder="blur"
        className={cn(
          "h-auto w-full rounded-[10px] border border-border",
          darkName && "dark:hidden",
          imageClassName
        )}
      />
      {darkName ? (
        <Image
          src={SHOTS[darkName]}
          alt={alt}
          sizes={sizes}
          priority={priority}
          placeholder="blur"
          className={cn(
            "hidden h-auto w-full rounded-[10px] border border-border dark:block",
            imageClassName
          )}
        />
      ) : null}
    </figure>
  )
}

/**
 * A detail crop of a screenshot: the image is scaled up inside a fixed
 * aspect box and shifted so the interesting region fills it. `x` and `y` are
 * the percentage of the overflow to pan by (0 = left/top, 100 = right/bottom).
 */
export function ShotCrop({
  name,
  alt,
  scale = 1.8,
  x = 50,
  y = 50,
  aspect = "4 / 3",
  className,
  sizes = "(min-width: 1024px) 600px, 100vw",
}: {
  name: ShotName
  alt: string
  scale?: number
  x?: number
  y?: number
  aspect?: string
  className?: string
  sizes?: string
}) {
  return (
    <div
      className={cn(
        "relative overflow-hidden rounded-xl border border-border bg-surface",
        className
      )}
      style={{ aspectRatio: aspect }}
    >
      <Image
        src={SHOTS[name]}
        alt={alt}
        sizes={sizes}
        placeholder="blur"
        className="absolute max-w-none"
        style={{
          width: `${scale * 100}%`,
          height: "auto",
          left: `${-(scale - 1) * x}%`,
          top: `${y}%`,
          transform: `translateY(-${y}%)`,
        }}
      />
    </div>
  )
}
