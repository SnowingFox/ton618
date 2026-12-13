/**
 * A product screenshot from the shared master set in the repo's `docs/images/`
 * (copied into `public/images/` by `scripts/sync-images.ts` before dev and build).
 * Rendered in a hairline frame with an optional caption.
 */
export function Screenshot({
  src,
  alt,
  caption,
  narrow,
}: {
  /** File name inside docs/images, e.g. "fleet.webp". */
  src: string
  alt: string
  caption?: string
  narrow?: boolean
}) {
  return (
    <figure className={narrow ? "not-prose mx-auto my-8 max-w-[300px]" : "not-prose my-8"}>
      <div className="overflow-hidden rounded-xl border border-fd-border bg-fd-card shadow-[0_1px_0_0_var(--color-fd-border)]">
        {/* eslint-disable-next-line @next/next/no-img-element -- static webp, already sized */}
        <img src={`/images/${src}`} alt={alt} loading="lazy" decoding="async" className="block h-auto w-full" />
      </div>
      {caption ? (
        <figcaption className="mt-2.5 text-center text-[13px] leading-snug text-fd-muted-foreground">
          {caption}
        </figcaption>
      ) : null}
    </figure>
  )
}
