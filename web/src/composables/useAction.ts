// One button's action: asked first when it must be, marked busy while it runs, a toast for how it went. Every
// message stays at the call site, this only holds the shape every page wrote by hand.
import { ref } from 'vue'
import { apiErrorMessage } from '../api/client'
import { useNotificationStore } from '../stores/notification'
import { useConfirm, type ConfirmRequest } from './useConfirm'

export interface ActionOptions {
  /** The toast when it worked, none when empty. A function reads state as it is after the call. */
  success?: string | (() => string)
  /** The toast when it failed, before the server's reason. */
  error: string
  /** Asked first, the action runs only on a yes. */
  confirm?: ConfirmRequest
  /** Takes a refusal that names a field, so it shows under its input instead of a toast. */
  capture?: (e: unknown) => boolean
  /**
   * Runs after a success, a reload for one, still marked busy. The action went through whatever it
   * does: a failure here is said as a refresh that failed, never as the action's own failure.
   */
  after?: () => unknown
}

export function useAction() {
  const notify = useNotificationStore()
  const { confirm } = useConfirm()
  const busy = ref('')

  /** Runs fn as the action key, true when it went through. */
  async function act(key: string, fn: () => Promise<unknown>, o: ActionOptions): Promise<boolean> {
    if (o.confirm && !(await confirm(o.confirm))) return false

    busy.value = key
    try {
      await fn()
      const text = typeof o.success === 'function' ? o.success() : o.success
      if (text) notify.success(text)
      try {
        await o.after?.()
      } catch (e) {
        notify.error(apiErrorMessage(e, 'It went through, but the page could not be refreshed'))
      }

      return true
    } catch (e) {
      if (!o.capture?.(e)) notify.error(apiErrorMessage(e, o.error))

      return false
    } finally {
      busy.value = ''
    }
  }

  return { busy, act }
}

/** The act of a page's action, handed to a part of the page that runs under the same busy mark. */
export type Act = ReturnType<typeof useAction>['act']
