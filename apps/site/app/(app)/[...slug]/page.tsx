/**
 * Every path that isn't a landing page belongs to the product: /new, /threads/:id, /captains/:id,
 * /workstreams/:id, /fleet, /issues, /machines/:id, /projects/:id, /settings/*, /admin/*, /signin, ...
 *
 * The app itself is mounted by the (app) layout, which Next keeps alive across URL changes, so
 * react-router can own navigation inside it without the app remounting. This page only claims
 * the paths.
 */
export default function AppCatchAll() {
  return null
}

// The document is identical for every app path: prerender one and serve it for all of them.
export const dynamicParams = true
export function generateStaticParams() {
  return [{ slug: ["new"] }]
}
