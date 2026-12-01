// The glyphs on the dashboard's stat cards.
//
// NOT layouts/icons.ts, and deliberately so. That map is the NAVIGATION set:
// 18x18 at stroke 1.5, drawn for a row of menu items. These are 24-viewBox at stroke 2,
// which is what a 20px card icon wants, and the two do not mix - a nav glyph placed here reads
// as a thinner drawing of the same thing rather than as the same weight.
//
// Merging the two sets is a DESIGN decision, not a refactor: it means redrawing these glyphs onto
// the other grid and accepting a different weight on this page.
//
// Feather geometry, like the rest of the product - see layouts/icons.ts
// for the licence note that covers both.

/** Inner shapes only. The svg wrapper is StatCard's, identical for all. */
export const STAT_ICONS: Record<string, string> = {
  // Activity, a pulse: uploads and publishes happening over time
  activity: `
    <polyline points="22 12 18 12 15 21 9 3 6 12 2 12" />
  `,
  // Something done, a tick
  ok: `
    <polyline points="20 6 9 17 4 12" />
  `,
  // Something waiting, a clock
  waiting: `
    <circle cx="12" cy="12" r="10" />
    <polyline points="12 6 12 12 16 14" />
  `,
  // Something failed, a cross
  failed: `
    <circle cx="12" cy="12" r="10" />
    <line x1="15" y1="9" x2="9" y2="15" />
    <line x1="9" y1="9" x2="15" y2="15" />
  `,
}
