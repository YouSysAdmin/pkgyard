// A form's own check, run on submit in place of the browser's popup. A form marked novalidate calls
// it: every refused control says why under itself, through FormField, which reads the check when the
// focus leaves a field, and the first one takes the focus. True when the form may be sent.
export function formReady(event: Event): boolean {
  const form = (event.target as HTMLElement).closest('form')
  if (!form) return true

  const refused = [...form.elements].filter(
    (el): el is HTMLInputElement =>
      'checkValidity' in el && !(el as HTMLInputElement).checkValidity(),
  )
  if (refused.length === 0) return true

  for (const el of refused) el.dispatchEvent(new FocusEvent('focusout', { bubbles: true }))
  refused[0]!.focus()

  return false
}
