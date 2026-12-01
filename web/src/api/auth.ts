import { appApi } from './client'
import type { ProjectAccess, User } from './types'

/** A sign-in whose password was right, waiting for its second step. */
export interface SecondFactorAsk {
  methods: ('passkey' | 'totp')[]
  expires_at: string
}

export interface LoginAnswer {
  expires_at?: string
  user?: User
  second_factor?: SecondFactorAsk
}

export interface Me {
  user: User
  session_id: string
  second_factor_required: boolean
  recovery_codes?: number
  projects: ProjectAccess[]
}

export interface Passkey {
  id: string
  /** The WebAuthn credential id. */
  credential_id: string
  name: string
  created_at: string
  last_used_at?: string
}

/** The shortest password the server takes, stated so a form can say it too. */
export const PASSWORD_MIN_LENGTH = 12

export const authApi = {
  options: () => appApi.get<{ oidc?: { name: string; start_url: string } }>('/auth/options'),
  login: (email: string, password: string) =>
    appApi.post<LoginAnswer>('/auth/login', { email, password }),
  pending: () => appApi.get<{ email: string; methods: SecondFactorAsk['methods'] }>('/auth/2fa'),
  secondFactor: (code: string) => appApi.post<LoginAnswer>('/auth/2fa', { code }),
  passkeyLoginBegin: () => appApi.post('/auth/2fa/passkey/begin', {}),
  passkeyLoginFinish: (credential: unknown) =>
    appApi.post<LoginAnswer>('/auth/2fa/passkey/finish', credential),
  logout: () => appApi.post('/auth/logout'),
  me: () => appApi.get<Me>('/auth/me'),
  changePassword: (currentPassword: string, password: string) =>
    appApi.post('/auth/password', { current_password: currentPassword, new_password: password }),
  cliToken: () => appApi.post<{ token: string; expires_at: string }>('/auth/cli-token', {}),
  totpSetup: (password: string) =>
    appApi.post<{ secret: string; otpauth_url: string }>('/auth/totp/setup', { password }),
  totpEnable: (code: string) =>
    appApi.post<{ totp_enabled: boolean; recovery_codes?: string[] }>('/auth/totp/enable', {
      code,
    }),
  totpDisable: (code: string) => appApi.post('/auth/totp/disable', { code }),
  recoveryCodes: (password: string) =>
    appApi.post<{ codes: string[] }>('/auth/recovery-codes', { password }),
  passkeyList: () => appApi.get<{ passkeys: Passkey[] }>('/auth/passkeys'),
  passkeyRegisterBegin: (password: string) => appApi.post('/auth/passkeys/begin', { password }),
  passkeyRegisterFinish: (name: string, credential: unknown) =>
    appApi.post<{ passkey: Passkey; recovery_codes?: string[] }>(
      `/auth/passkeys/finish?name=${encodeURIComponent(name)}`,
      credential,
    ),
  passkeyDelete: (id: string, password: string) =>
    appApi.delete(`/auth/passkeys/${id}`, { data: { password } }),
}
