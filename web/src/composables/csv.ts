// A list exported as CSV the way its filter gives it, every page of it, not only the one on screen.
import { saveBlob } from './download'

// The server's largest page, so an export takes as few requests as it can.
const PAGE = 200

// A spreadsheet runs a cell that starts like a formula, and a name is what its uploader says it is.
const FORMULA = /^[=+\-@\t\r]/

function cell(v: unknown): string {
  let s = v == null ? '' : String(v)
  if (FORMULA.test(s)) s = `'${s}`

  return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s
}

/** Every item of a paged list, page by page until the total or an empty page. */
export async function allPages<T>(
  fetch: (page: { limit: number; offset: number }) => Promise<{ items: T[]; total: number }>,
): Promise<T[]> {
  const all: T[] = []
  for (;;) {
    const { items, total } = await fetch({ limit: PAGE, offset: all.length })
    all.push(...items)
    if (items.length === 0 || all.length >= total) return all
  }
}

/** Saves rows under a header row as a CSV file. The BOM makes Excel read it as UTF-8. */
export function saveCSV(filename: string, header: string[], rows: unknown[][]) {
  const text = [header, ...rows].map((r) => r.map(cell).join(',')).join('\r\n')
  saveBlob(new Blob(['﻿', text, '\r\n'], { type: 'text/csv' }), filename)
}
