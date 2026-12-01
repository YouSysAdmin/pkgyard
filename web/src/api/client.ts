import axios from 'axios'
import { isLeaving, sessionExpired } from '../composables/session'
import { parseJSON } from '../composables/jsonText'

// Responses parse with numbers as written, so an attribute of 20.0 is shown and saved as 20.0.
function parseResponse(data: unknown): unknown {
  if (typeof data !== 'string' || data === '') return data
  try {
    return parseJSON(data)
  } catch {
    return data
  }
}

// Two base paths, because the server has two surfaces and they are split by what an operation
// IS rather than by who calls it.
//
//   api     -> /api/v1, the product surface the console and the CLI share.
//   appApi  -> /app/api, the console's own: sign-in, who am I, sessions,
//              the event stream.
//
// The session travels as an HttpOnly cookie the browser attaches to every same-origin request,
// so both work with no token handling here.
const api = axios.create({
  baseURL: '/api/v1',
  headers: {
    'Content-Type': 'application/json',
  },
  withCredentials: true,
  transformResponse: [parseResponse],
})

export const appApi = axios.create({
  baseURL: '/app/api',
  headers: {
    'Content-Type': 'application/json',
  },
  withCredentials: true,
  transformResponse: [parseResponse],
})

export const USER_KEY = 'pkgyard_user'

// The project the console is in, sent with every request.
// Empty is an administrator looking at every project.
export const PROJECT_KEY = 'pkgyard_project'
export const PROJECT_HEADER = 'X-Pkgyard-Project'

// Each tab keeps its own project in sessionStorage, so two tabs work in two projects. localStorage holds the last
// one chosen anywhere, where a new tab starts.
let tabProject = readProject()

function readProject(): string {
  try {
    const own = sessionStorage.getItem(PROJECT_KEY)
    if (own !== null) return own

    const last = localStorage.getItem(PROJECT_KEY) ?? ''
    sessionStorage.setItem(PROJECT_KEY, last)

    return last
  } catch {
    return ''
  }
}

/** The project of this tab. */
export function storedProject(): string {
  return tabProject
}

/** Puts this tab in a project and makes it where the next new tab starts. */
export function rememberProject(id: string) {
  tabProject = id
  try {
    sessionStorage.setItem(PROJECT_KEY, id)
    if (id) localStorage.setItem(PROJECT_KEY, id)
    else localStorage.removeItem(PROJECT_KEY)
  } catch {
    // A browser without storage stays in the project of this document.
  }
}

api.interceptors.request.use((config) => {
  // A request that names its own project keeps it.
  const project = storedProject()
  if (project && !config.headers[PROJECT_HEADER]) config.headers[PROJECT_HEADER] = project
  return config
})

// Whether this document has made a request the session answered. A session that ended while the tab
// was closed is no news on a fresh visit: the sign-in page opens without a red line then.
let answered = false

// Installed on both clients: the session-expiry redirect has to fire wherever the 401 arrives.
for (const client of [api, appApi]) {
  client.interceptors.response.use(
    (response) => {
      answered = true

      return response
    },
    (error) => {
      const status = error.response?.status
      const onLogin = window.location.pathname.endsWith('/login')
      // The router guard probes /auth/me on a fresh visit and handles the 401 itself - redirecting
      // here would flash a session-expired error at users who simply are not signed in yet.
      const isMeProbe = error.config?.url?.endsWith('/auth/me')
      // A deliberate sign-out is not an expired session, and the 401s it produces are the requests
      // it interrupted - see isLeaving().
      if (status === 401 && !onLogin && !isMeProbe && !isLeaving()) {
        localStorage.removeItem(USER_KEY)
        if (answered) sessionExpired(apiErrorMessage(error, 'Your session has expired'))
        else sessionExpired('')
      }
      return Promise.reject(error)
    },
  )
}

// The backend error envelope is {"error": "message", "fields": [...]}.
/** The HTTP status a refused request was answered with, undefined when no answer came. */
export function apiStatus(err: unknown): number | undefined {
  return (err as { response?: { status?: number } })?.response?.status
}

export function apiErrorMessage(err: unknown, fallback = 'Request failed'): string {
  const e = err as { response?: { data?: { error?: string } }; message?: string }
  return sentence(e?.response?.data?.error || e?.message || fallback)
}

/** A message as a sentence: the server and the browser often start one lower case. */
export function sentence(text: string): string {
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : text
}

export default api
