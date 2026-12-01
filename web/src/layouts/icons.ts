// The console's icon set, one glyph per nav entry or control, in one map.
// TestEveryNavIconExists refuses a glyph nothing renders and a name nothing defines.
//
// The glyphs are FEATHER ICONS, refitted to an 18px grid.
//
//   Feather - https://feathericons.com
//   https://github.com/feathericons/feather
//   MIT License, Copyright (c) 2013-2023 Cole Bemis
//
// Refitted rather than imported: Feather is drawn on a 24 viewBox at stroke 2,
// and this set is 18 at stroke 1.5. Some are the same shape scaled by exactly 0.75 (send, users).
// Others need their geometry adjusted, because a straight scale loses a shape at this size.
// A few have no Feather original (id-card) and are drawn on the grid in the same manner.
//
// Pasted rather than depended on: an icon font ships megabytes into the binary,
// where inline SVG for the glyphs actually used costs a few kilobytes.
//
// Adding one means matching the grid - 18x18 viewBox, 1.5 stroke, currentColor,
// round caps - or it reads as a different weight beside its neighbours.

// One glyph per line, keys quoted. Two guards parse this map by matching quoted keys,
// and prettier both reflows the SVG strings - leaving them unreadable as shapes - and strips
// quotes it considers unnecessary.
// prettier-ignore
export const ICONS: Record<string, string> = {
    'archive': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="1.5" y="2.25" width="15" height="3.75" rx="1" stroke="currentColor" stroke-width="1.5"/><path d="M3 6v9.75h12V6" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M7.5 9h3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'key': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><circle cx="6.4" cy="11.6" r="3.4" stroke="currentColor" stroke-width="1.5"/><path d="M8.8 9.2L15.5 2.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/><path d="M11.7 6.3l1.5 1.5M13.6 4.4l1.5 1.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'ticket': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M3 3.75h12a1.5 1.5 0 011.5 1.5V7.5a1.5 1.5 0 000 3v2.25a1.5 1.5 0 01-1.5 1.5H3a1.5 1.5 0 01-1.5-1.5V10.5a1.5 1.5 0 000-3V5.25A1.5 1.5 0 013 3.75z" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/><path d="M11.25 6.75v.01M11.25 9v.01M11.25 11.25v.01" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'send': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M16.5 1.5L8.25 9.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/><path d="M16.5 1.5l-5.25 15-3-6.75-6.75-3 15-5.25z" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'grid': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="1.5" y="1.5" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.5"/><rect x="10.5" y="1.5" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.5"/><rect x="1.5" y="10.5" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.5"/><rect x="10.5" y="10.5" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.5"/></svg>',
    'alert-triangle': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M7.86 2.87L1.21 14.25a1.31 1.31 0 001.14 1.97h13.3a1.31 1.31 0 001.14-1.97L10.14 2.87a1.31 1.31 0 00-2.28 0z" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/><path d="M9 6.75v3M9 12.75h.007" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'x-circle': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><circle cx="9" cy="9" r="7" stroke="currentColor" stroke-width="1.5"/><path d="M11.25 6.75l-4.5 4.5M6.75 6.75l4.5 4.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'info': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><circle cx="9" cy="9" r="7" stroke="currentColor" stroke-width="1.5"/><path d="M9 12v-3M9 6h.007" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'x': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M13.5 4.5l-9 9M4.5 4.5l9 9" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'menu': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M2.25 4.5h13.5M2.25 9h13.5M2.25 13.5h13.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'chevron-down': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M4.5 6.75L9 11.25l4.5-4.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'panel-open': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="2.25" y="2.25" width="13.5" height="13.5" rx="1.5" stroke="currentColor" stroke-width="1.5"/><path d="M6.75 2.25v13.5" stroke="currentColor" stroke-width="1.5"/><path d="M10.5 6.75L12.75 9l-2.25 2.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'panel-shut': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="2.25" y="2.25" width="13.5" height="13.5" rx="1.5" stroke="currentColor" stroke-width="1.5"/><path d="M6.75 2.25v13.5" stroke="currentColor" stroke-width="1.5"/><path d="M12 11.25L9.75 9 12 6.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'users': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M12.75 15.75v-1.5a3 3 0 00-3-3h-6a3 3 0 00-3 3v1.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/><circle cx="6.75" cy="5.25" r="3" stroke="currentColor" stroke-width="1.5"/><path d="M17.25 15.75v-1.5a3 3 0 00-2.25-2.9M12 2.33a3 3 0 010 5.84" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'user-plus': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M12 15.75v-1.5a3 3 0 00-3-3H3.75a3 3 0 00-3 3v1.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/><circle cx="6.375" cy="5.25" r="3" stroke="currentColor" stroke-width="1.5"/><path d="M15 6v4.5M17.25 8.25h-4.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'settings': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><circle cx="9" cy="9" r="2.25" stroke="currentColor" stroke-width="1.5"/><path d="M14.7 11.1a1.2 1.2 0 00.24 1.32l.04.04a1.46 1.46 0 11-2.06 2.06l-.04-.04a1.2 1.2 0 00-1.32-.24 1.2 1.2 0 00-.73 1.1v.12a1.46 1.46 0 01-2.91 0v-.06a1.2 1.2 0 00-.79-1.1 1.2 1.2 0 00-1.32.24l-.04.04a1.46 1.46 0 11-2.06-2.06l.04-.04a1.2 1.2 0 00.24-1.32 1.2 1.2 0 00-1.1-.73h-.12a1.46 1.46 0 010-2.91h.06a1.2 1.2 0 001.1-.79 1.2 1.2 0 00-.24-1.32l-.04-.04a1.46 1.46 0 112.06-2.06l.04.04a1.2 1.2 0 001.32.24h.06a1.2 1.2 0 00.73-1.1v-.12a1.46 1.46 0 012.91 0v.06a1.2 1.2 0 00.73 1.1 1.2 1.2 0 001.32-.24l.04-.04a1.46 1.46 0 112.06 2.06l-.04.04a1.2 1.2 0 00-.24 1.32v.06a1.2 1.2 0 001.1.73h.12a1.46 1.46 0 010 2.91h-.06a1.2 1.2 0 00-1.1.73z" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'list': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><path d="M6 4.5h9.75M6 9h9.75M6 13.5h9.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/><path d="M2.25 4.5h.01M2.25 9h.01M2.25 13.5h.01" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    'briefcase': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="1.5" y="5.25" width="15" height="10.5" rx="1.5" stroke="currentColor" stroke-width="1.5"/><path d="M12 15.75V3.75a1.5 1.5 0 0 0-1.5-1.5h-3a1.5 1.5 0 0 0-1.5 1.5v12" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    'id-card': '<svg width="18" height="18" viewBox="0 0 18 18" fill="none"><rect x="1.5" y="3.75" width="15" height="10.5" rx="1.5" stroke="currentColor" stroke-width="1.5"/><circle cx="6" cy="7.5" r="1.5" stroke="currentColor" stroke-width="1.5"/><path d="M3.75 12a2.25 2.25 0 014.5 0" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/><path d="M10.5 7.5h3.75M10.5 10.5h2.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
}

/**
 * getIcon returns the markup for a glyph, or an empty string when the
 * name is unknown.
 *
 * Empty rather than a fallback glyph: a wrong-but-present icon reads
 * as a deliberate choice, where a 17px gap is visibly missing. Neither
 * is good, which is why TestEveryNavIconExists checks the names in the
 * markup against this map instead of relying on either.
 */
export function getIcon(name: string): string {
  return ICONS[name] ?? ''
}
