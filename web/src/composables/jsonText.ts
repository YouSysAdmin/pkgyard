import { useNotificationStore } from '../stores/notification'

// JSON with numbers as they were written. JavaScript has one number type, so 20.0 parses to 20 and
// an integer beyond 2^53 is rounded, and an attribute saved back would change. Such a number is
// kept as a JSONNumber holding its text, which JSON.stringify writes out unchanged, a page shows as
// written and arithmetic reads as a number. Every other number stays a number.

type RawJSON = { rawJSON?: (text: string) => unknown }

const raw = JSON as unknown as RawJSON

/** A number kept as its JSON text. A class, not a plain object, so axios does not copy it apart. */
export class JSONNumber {
  constructor(readonly source: string) {}

  toJSON(): unknown {
    // Without raw JSON in the browser the number goes out as JavaScript has it.
    return raw.rawJSON ? raw.rawJSON(this.source) : Number(this.source)
  }

  toString(): string {
    return this.source
  }

  valueOf(): number {
    return Number(this.source)
  }
}

type Reviver = (
  this: unknown,
  key: string,
  value: unknown,
  context?: { source?: string },
) => unknown

const keepNumbers: Reviver = function (_key, value, context) {
  const src = context?.source
  if (typeof value !== 'number' || !src) return value

  const floatWritten = /[.eE]/.test(src) && Number.isInteger(value)
  const unsafeInteger = !/[.eE]/.test(src) && !Number.isSafeInteger(value)

  return floatWritten || unsafeInteger ? new JSONNumber(src) : value
}

export function parseJSON(text: string): unknown {
  return JSON.parse(text, keepNumbers as (this: unknown, key: string, value: unknown) => unknown)
}

/**
 * The attributes a form holds as text, an empty text being none. Throws with the toast's words
 * when the text is not JSON or not an object: an array or null is refused like a syntax error.
 */
export function parseAttrs(text: string): Record<string, unknown> {
  let attrs: unknown
  try {
    attrs = parseJSON(text || '{}')
  } catch {
    attrs = null
  }

  if (attrs === null || typeof attrs !== 'object' || Array.isArray(attrs)) {
    throw new Error('Attributes must be a JSON object')
  }

  return attrs as Record<string, unknown>
}

/** A number parseJSON kept as written, a leaf for anything that walks the value. */
export function isJSONNumber(v: unknown): v is JSONNumber {
  return v instanceof JSONNumber
}

/** parseAttrs for a form: what is wrong with the text goes into a toast and the answer is null. */
export function attrsOrToast(text: string): Record<string, unknown> | null {
  try {
    return parseAttrs(text)
  } catch (e) {
    useNotificationStore().error((e as Error).message)

    return null
  }
}
