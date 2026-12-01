// WHICH COLOUR A STATUS IS, decided once, so a status added to the API is added in one place
// and the same badge reads the same on every page.

export type StatusScope =
  | 'audit'
  | 'user'
  | 'factor'
  | 'mark'
  | 'replica'
  | 'token'
  | 'visibility'
  | 'permission'
  | 'delivery'

const scopes: Record<StatusScope, Record<string, string>> = {
  // How a recorded request ended: done, refused by a permission, rejected by a check, or failed.
  audit: {
    ok: 'badge-success',
    refused: 'badge-warning',
    rejected: 'badge-warning',
    failed: 'badge-danger',
  },
  user: {
    active: 'badge-success',
    disabled: 'badge-danger',
  },
  // A second factor of the account.
  factor: {
    on: 'badge-success',
    off: 'badge-neutral',
  },
  // A read replica, in use or left out for lag or an error.
  replica: {
    'in use': 'badge-success',
    'left out': 'badge-danger',
  },
  token: {
    active: 'badge-success',
    spent: 'badge-neutral',
    expired: 'badge-neutral',
    revoked: 'badge-secondary',
    // A service account's token within two weeks of its end.
    expiring: 'badge-warning',
  },
  // Where a webhook delivery is: posted, waiting for a try, or given up on.
  delivery: {
    delivered: 'badge-success',
    pending: 'badge-warning',
    failed: 'badge-danger',
  },
  // Who reads a repository: anyone is the one to notice.
  visibility: {
    public: 'badge-warning',
    private: 'badge-success',
  },
  // What an access token may do.
  permission: {
    read: 'badge-neutral',
    write: 'badge-warning',
    delete: 'badge-danger',
  },
  // A row that is the reader's own or the one in use: this account, this session, the current
  // project, a project's owner, an administrator.
  mark: {
    you: 'badge-info',
    current: 'badge-info',
    admin: 'badge-info',
    here: 'badge-success',
    owner: 'badge-success',
  },
}

/** A run's status in its mode's words: a plan or a check that found changes says what an apply would do. */
export function runStatusLabel(status: string, mode?: string): string | undefined {
  return status === 'changed' && mode && mode !== 'apply' ? 'would change' : undefined
}

// An unknown status is a bare badge rather than a guess.
export function statusBadgeClass(status: string, scope: StatusScope): string {
  const variant = scopes[scope][status]

  return variant ? `badge ${variant}` : 'badge'
}
