// A form in a dialog: null while closed, opened with what it starts from, sent through the page's
// one action, a refused field shown under its input and the dialog closed once it went through.
// Every message stays at the call site, this holds the shape every form wrote by hand.
//
// A page with two dialogs calls it twice. Both share the page's action and field errors: there is
// one busy mark on a page, and FormField finds one set of errors per component.
import { getCurrentInstance, ref, type Ref } from 'vue'
import { useAction, type ActionOptions } from './useAction'
import { useFieldErrors } from './fieldErrors'

export interface SubmitOptions {
  /** The toast when it worked, none when empty. A function reads state as it is after the call. */
  success?: string | (() => string)
  /** The toast when it failed, before the server's reason. */
  error: string
  /** Runs after a success, a reload for one, still marked busy. */
  after?: () => unknown
  /** The action's name in busy, save unless the page has another form. */
  key?: string
  /** Leaves the dialog open after a success, for a page that closes it its own way. */
  keep?: boolean
  /** Asked first, the form is sent only on a yes. */
  confirm?: ActionOptions['confirm']
}

interface Shared {
  action: ReturnType<typeof useAction>
  errors: ReturnType<typeof useFieldErrors>
}

const shared = new WeakMap<object, Shared>()

function sharedOf(): Shared {
  const instance = getCurrentInstance()
  const known = instance && shared.get(instance)
  if (known) return known

  const made: Shared = { action: useAction(), errors: useFieldErrors() }
  if (instance) shared.set(instance, made)

  return made
}

export function useFormDialog<T extends object>() {
  const { action, errors } = sharedOf()
  const form = ref<T | null>(null) as Ref<T | null>

  /** Opens the dialog on initial, with no error left from an earlier attempt. */
  function open(initial: T) {
    errors.clear()
    form.value = initial
  }

  function close() {
    form.value = null
  }

  /**
   * Sends the form through send. A change the server files as an approval to sign closes the dialog
   * too: it is announced where it was filed.
   */
  function submit(send: (f: T) => Promise<unknown>, o: SubmitOptions) {
    const f = form.value
    if (!f) return
    errors.clear()

    return action.act(
      o.key ?? 'save',
      async () => {
        await send(f)
        if (!o.keep) form.value = null
      },
      {
        capture: errors.capture,
        success: o.success,
        error: o.error,
        after: o.after,
        confirm: o.confirm,
      },
    )
  }

  return {
    form,
    open,
    close,
    submit,
    /** The page's action, for what it does beside the form: a delete, a revoke. */
    busy: action.busy,
    act: action.act,
    clear: errors.clear,
    capture: errors.capture,
  }
}
