// Short forms of what the console shows long: an id by its first 8, a hash by its first 12 (what
// the CLI prints too), a run's length, JSON indented, a byte count.

export function shortId(id?: string | null): string {
  return (id ?? '').slice(0, 8)
}

export function shortHash(hash?: string | null): string {
  return (hash ?? '').slice(0, 12)
}

/** How long something took, in ms under a second, else in seconds. Empty while it is not finished. */
export function elapsed(started: string, finished?: string | null): string {
  if (!finished) return ''
  return durationText(new Date(finished).getTime() - new Date(started).getTime())
}

/** A length of time given in milliseconds, in ms under a second, else in seconds. */
export function durationText(ms: number): string {
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(1)} s`
}

export function prettyJSON(v: unknown): string {
  return JSON.stringify(v, null, 2)
}

/** A byte count the way a person reads one. */
export function humanSize(n?: number): string {
  if (!n || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }

  return `${i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}

/** "1 package", "3 packages": a count with its noun, the plural an s unless given. */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`
}

/** A span given in seconds as a person says it: "45 s", "30 min", "1 h 30 min", "2 h", "1 day", "30 days". */
export function spanText(seconds: number): string {
  const s = Math.round(seconds)
  if (s < 60) return `${s} s`
  if (s < 3600) {
    const m = Math.floor(s / 60)
    const rest = s % 60

    return rest ? `${m} min ${rest} s` : `${m} min`
  }

  if (s < 86400 || s % 86400 !== 0) {
    const h = Math.floor(s / 3600)
    const m = Math.round((s % 3600) / 60)
    if (h >= 24 && m === 0) return plural(h, 'hour')

    return m ? `${h} h ${m} min` : `${h} h`
  }

  return plural(s / 86400, 'day')
}

/** "an apply run", "a plan run": a run of a mode with its article, for a question or a title. */
export function aRun(mode: string): string {
  return `${/^[aeiou]/.test(mode) ? 'an' : 'a'} ${mode} run`
}
