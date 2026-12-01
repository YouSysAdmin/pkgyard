// One date formatter for the whole console, so a missing date and a timestamp
// read the same on every page.
//
// A timestamp is ISO 8601 with a visible zone, 2026-10-30 17:30:23 UTC: one order of fields for every
// operator, sortable, read at a glance. Times in PkgYard are UTC throughout, so UTC is the default, and
// the account menu switches to the viewer's own zone, shown with its offset, 2026-10-30 19:30:23 +02:00.
// The choice is the browser's, kept in localStorage, and every date follows it at once: the mode is a
// ref, so a template that formats a date re-renders when it changes.
//
// The placeholder is a parameter because the two readings are both right - a column that may simply
// have no value wants "-", one that says whether something has ever happened wants "Never".
import { ref } from 'vue'

export type ZoneMode = 'utc' | 'local'

const ZONE_KEY = 'pkgyard_time_zone'

function readZone(): ZoneMode {
  try {
    return localStorage.getItem(ZONE_KEY) === 'local' ? 'local' : 'utc'
  } catch {
    return 'utc'
  }
}

/** How dates are shown, UTC or the viewer's zone. */
export const zoneMode = ref<ZoneMode>(readZone())

export function setZoneMode(mode: ZoneMode) {
  zoneMode.value = mode
  try {
    localStorage.setItem(ZONE_KEY, mode)
  } catch {
    // A browser refusing storage keeps the choice for this page only.
  }
}

export function formatDate(value?: string | null, empty = '-'): string {
  if (!value) return empty
  const d = new Date(value)
  if (zoneMode.value === 'utc') {
    return `${formatDay(d)} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())} UTC`
  }

  const offset = -d.getTimezoneOffset()
  const sign = offset < 0 ? '-' : '+'
  const abs = Math.abs(offset)

  return `${formatDay(d)} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())} ${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`
}

// The ISO 8601 date in the zone shown, 2026-10-30.
function formatDay(d: Date): string {
  if (zoneMode.value === 'utc') {
    return `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`
  }

  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

function pad(n: number): string {
  return String(n).padStart(2, '0')
}

/**
 * How long ago, in words. '' or undefined gives `empty`.
 *
 * PAST A WEEK it stops counting and gives the date. "just now" through
 * "6d ago" is an interval a reader holds in their head. Beyond that the
 * date is the more useful answer and the shorter one to read, where
 * "42d ago" is a number nobody converts.
 */
export function timeAgo(value?: string | null, empty = 'never'): string {
  if (!value) return empty

  const seconds = Math.max(0, (Date.now() - new Date(value).getTime()) / 1000)
  if (seconds < 90) return 'just now'
  if (seconds < 3600) return `${Math.round(seconds / 60)}m ago`
  if (seconds < 86400) return `${Math.round(seconds / 3600)}h ago`
  if (seconds < 604800) return `${Math.round(seconds / 86400)}d ago`

  return formatDay(new Date(value))
}

/**
 * Whether a moment has passed. Missing is NOT past - an invitation with
 * no expiry never expires, and reading it as expired would hide a live
 * one.
 *
 * Here rather than in the one view that asks, because reading the clock
 * is what this file is for: a view that computes its own time is how the
 * console ended up with three different wordings of "5 minutes ago".
 */
export function isPast(value?: string | null): boolean {
  if (!value) return false

  return new Date(value).getTime() < Date.now()
}
