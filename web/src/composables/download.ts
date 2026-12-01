import { apiErrorMessage } from '../api/client'
import { useNotificationStore } from '../stores/notification'

/** Hands a blob to the browser as a file to save. */
export function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

/**
 * A request made with responseType blob gets its JSON error as a blob
 * too. This reads it back so apiErrorMessage sees the server's message.
 */
export async function blobError(e: unknown): Promise<unknown> {
  const res = (e as { response?: { data?: unknown } })?.response
  if (res?.data instanceof Blob) {
    try {
      res.data = JSON.parse(await res.data.text())
    } catch {
      // Not JSON, the status text stands.
    }
  }
  return e
}

/** Fetches a blob and hands it over as a file, the server's refusal as a toast after error. */
export async function downloadBlob(
  fetch: () => Promise<{ data: Blob }>,
  filename: string,
  error: string,
) {
  try {
    saveBlob((await fetch()).data, filename)
  } catch (e) {
    useNotificationStore().error(apiErrorMessage(await blobError(e), error))
  }
}
