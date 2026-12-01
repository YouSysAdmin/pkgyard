<script setup lang="ts">
// Everywhere this account is currently signed in.
//
// Revoking takes effect on the next request that session makes, so this is the control
// for a laptop left behind - not an audit trail. The device column is a guess at the user agent,
// good enough to answer the only question a reader has: which one of these is me.
import { ref } from 'vue'
import { sessionsApi } from '../../api/sessions'
import type { UserSession } from '../../api/types'
import { useAction } from '../../composables/useAction'
import { formatDate } from '../../composables/formatDate'
import { beginLeaving, cancelLeaving, leaveConsole } from '../../composables/session'
import { useAuthStore } from '../../stores/auth'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import { useLoad } from '../../composables/useLoad'
import StatusBadge from '../../components/StatusBadge.vue'

const auth = useAuthStore()
// busy holds the id of the session being revoked.
const { busy, act } = useAction()

const sessions = ref<UserSession[]>([])

const { loading, load } = useLoad(
  async () => {
    sessions.value = (await sessionsApi.list()).data.sessions ?? []
  },
  'Failed to load the sessions',
  { mount: false },
)

function revoke(s: UserSession) {
  return act(
    s.id,
    async () => {
      // Our own session is a sign-out and goes the way the account menu's does. beginLeaving before
      // the request, or the interceptor reports the interrupted requests as an expired session.
      // The cached profile is dropped, or the login page sees a signed-in user and sends
      // the tab straight back into the console.
      if (s.current) beginLeaving()
      try {
        await sessionsApi.revoke(s.id)
      } catch (e) {
        if (s.current) cancelLeaving()
        throw e
      }

      if (s.current) {
        auth.clearSession()
        leaveConsole()
      }
    },
    {
      confirm: {
        title: s.current ? 'Sign out here' : 'Revoke this session',
        message: s.current
          ? 'This signs you out on this device, now.'
          : `Sign out ${describe(s)}? That device has to sign in again.`,
        confirmText: s.current ? 'Sign out' : 'Revoke',
        variant: 'danger',
      },
      // Leaving the console says nothing, the sign-in page is what follows.
      success: s.current ? '' : 'Session revoked',
      error: 'Failed to revoke the session',
      after: s.current ? undefined : load,
    },
  )
}

/**
 * A user agent, as something a person recognises.
 *
 * Deliberately crude. It only has to answer "is this me?", and a real
 * parser here would be a dependency and a table of regexes to keep
 * current for a string nobody acts on except by recognising it.
 */
function describe(s: UserSession): string {
  const ua = s.user_agent || ''

  // The CLI says which machine it runs on, pkgyard-cli/VERSION (HOST).
  const cli = ua.match(/^pkgyard-cli\/\S+ \((.*)\)$/)
  if (cli) return cli[1] ? `PkgYard CLI on ${cli[1]}` : 'PkgYard CLI'
  if (ua === 'pkgyard-cli (not used yet)') return 'PkgYard CLI, not used yet'

  const browser =
    [
      ['Firefox/', 'Firefox'],
      ['Edg/', 'Edge'],
      ['Chrome/', 'Chrome'],
      ['Safari/', 'Safari'],
    ].find(([token]) => ua.includes(token))?.[1] ??
    ua.split(' ')[0] ??
    'Unknown client'

  const os =
    [
      ['Mac OS X', 'macOS'],
      ['Windows', 'Windows'],
      ['Android', 'Android'],
      ['iPhone', 'iOS'],
      ['iPad', 'iOS'],
      ['Linux', 'Linux'],
    ].find(([token]) => ua.includes(token))?.[1] ?? ''

  return os ? `${browser} on ${os}` : browser
}

/** Called by the page when something invalidated the list. */
defineExpose({ reload: load })

void load()
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Signed in</h2>
    </div>

    <LoadingBlock v-if="loading" />

    <EmptyState v-else-if="sessions.length === 0" text="No active sessions." />

    <template v-else>
      <div class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Device</th>
              <th>Address</th>
              <th>Since</th>
              <th>Last seen</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in sessions" :key="s.id">
              <td>
                <strong>{{ describe(s) }}</strong>
                <StatusBadge
                  v-if="s.current"
                  status="here"
                  scope="mark"
                  label="This device"
                  class="ml-2"
                />
              </td>
              <td>
                <code>{{ s.ip || '-' }}</code>
              </td>
              <td>{{ formatDate(s.created_at) }}</td>
              <td>{{ formatDate(s.last_seen_at) }}</td>
              <td class="text-right">
                <button
                  class="btn btn-secondary btn-sm"
                  :disabled="busy === s.id"
                  @click="revoke(s)"
                >
                  {{ s.current ? 'Sign out' : 'Revoke' }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="card-body">
        <p class="text-sm text-muted">
          The address is where that session last connected from, which behind a proxy is the proxy.
          Changing your password signs out everything except this device.
        </p>
      </div>
    </template>
  </div>
</template>
