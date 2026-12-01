// Entering or leaving a session crosses a DOCUMENT boundary.
//
// A `router.push` would keep the same document alive, and with it every Pinia store holding
// the signed-in person's world. A fresh document cannot carry anything stale.

import { safeReturnPath } from './useReturnPath'

// consoleBase is where the SPA is mounted - the same '/app/' vite is configured with.
const consoleBase = import.meta.env.BASE_URL || '/app/'

// leaving is true from the moment somebody presses Logout, so the 401s the sign-out produces
// are not reported as an expired session.
let leaving = false

export function isLeaving(): boolean {
  return leaving
}

// enterConsole starts a session. `next` is honored when it is a path on this origin.
export function enterConsole(next?: string | null) {
  window.location.href = safeReturnPath(next) ?? consoleBase
}

// leaveConsole ends one.
export function leaveConsole() {
  window.location.href = consoleBase + 'login'
}

export function beginLeaving() {
  leaving = true
}

export function cancelLeaving() {
  leaving = false
}

// sessionExpired is the other way a session ends: the reader is told why.
// Without a message the sign-in page opens plain, for a session that ended while nobody was looking.
export function sessionExpired(message: string) {
  window.location.href =
    consoleBase + 'login' + (message ? '?error=' + encodeURIComponent(message) : '')
}
