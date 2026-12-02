// TS mirrors of the wire types in internal/domain/*/types.go and the models they carry.
// Field names are the json tags, ids are strings.

export type UserRole = 'admin' | 'member'

export interface User {
  id: string
  email: string
  role: UserRole
  disabled: boolean
  account_type: 'local' | 'oidc'
  totp_enabled: boolean
  passkeys: number
  created_at: string
  last_login_at?: string
}

/** Left is a node whose agent left for good: the row and its history stay, its certificate is revoked. */
/** A reboot asked of a node. started_at null means it waits, for the window or for its groups' room. */
/** What a target or a secret is scoped to, the most specific winning per node. */
/** A scope, the object it names (none for global) and that object's name as the server read it. */
/** A window with whether it is open now and when it opens next. */
/** The window a node's reboots wait for, null for none: it reboots without waiting. */
/** Scheduled runs of its nodes are off until frozen_until, or until unfrozen when that is null. */
/** The slice of a list one request asks for. */
export interface Page {
  limit: number
  offset: number
}

/** The bundle one environment's nodes converge to instead of the policy's release. */
/** The definition a compile read, kept on the bundle so a rollback restores it. */
/** Where a running run is: compile, converge or notify, the resource running now, and what finished. */
/** A machine asking to join, waiting for an operator. */
/** An uploaded agent binary. */
/** The agent version a scope runs, the most specific winning per node. */
/** A node whose last agent self update failed, as its agent reported. */
/** What narrows any listing of nodes, the node list's selects. */
/** A node a bulk action left alone and why. */
/** One path two archives differ in. diff is left out for binary or oversized content. */
export interface AuditEntry {
  id: string
  at: string
  user_id?: string
  user_email: string
  /** The project the request was made in, the name as it was at the time. */
  project_id?: string
  project?: string
  summary: string
  outcome: 'ok' | 'refused' | 'rejected' | 'failed' | ''
  error?: string
  action: string
  method: string
  path: string
  target?: string
  status: number
  remote_addr?: string
  detail: Record<string, unknown>
}

/** One setting as the server runs with it. A secret is hidden, a connection string shown without its password. */
export interface ConfigSetting {
  name: string
  env: string
  type: string
  value: string
  set: boolean
  hidden?: boolean
}

export interface SystemInfo {
  version: string
  console_path: string
  public_url: string
  /** The blob backend, fs or s3. */
  storage: string
  replicas: ReplicaStatus[]
}

export interface ReplicaStatus {
  name: string
  healthy: boolean
  /** Nanoseconds. */
  lag: number
  error?: string
}

/** One version of a catalog command, mirrors models/runbook. */
/** What a run asks for: a runbook with its inputs, or a command of one's own. */
// Node inventory, mirrors models/inventory.
/** One installed version of a package across the fleet, with the update offered for it. */
/** One service unit across the fleet: nodes that have it, run it, have it failed, enabled. */
/** One port and protocol across the fleet, exposed being the nodes on an address other than loopback. */
/** One local account name across the fleet, uids the distinct ids it has. */
/** One local group name across the fleet, gids the distinct ids it has. */
/** A slice of the fleet a team owns. */
export interface Project {
  id: string
  name: string
  description: string
  created_at: string
}

/** What the signed-in user may do in one project. */
export interface ProjectAccess {
  project_id: string
  name: string
  owner: boolean
  permissions: string[]
}

/** A set of permissions a project writes for itself. */
export interface ProjectRole {
  id: string
  project_id: string
  name: string
  description: string
  permissions: string[]
  created_at: string
  members: number
}

/** A user in a project. */
export interface ProjectMember {
  project_id: string
  user_id: string
  email: string
  role_id?: string
  role_name?: string
  owner: boolean
  created_at: string
}

/** An account of one project that automation acts as, through a token. */
export interface ServiceAccount {
  id: string
  project_id: string
  name: string
  description: string
  role_id: string
  role: string
  created_by: string
  created_at: string
  tokens: ServiceAccountToken[]
}

/** A live token of a service account, the secret never included. */
export interface ServiceAccountToken {
  id: string
  name: string
  created_by: string
  created_at: string
  expires_at: string
  last_used_at?: string
}

/** One resource of the permission catalogue and the actions it allows. */
export interface PermissionDefinition {
  resource: string
  label: string
  description: string
  actions: string[]
}

/** What the server asks signatures for, and the fingerprints of the caller's registered SSH keys. */
/** A kind of change the server may ask a signature for. */
/** An operator's SSH public key, which signs changes as that operator. */
/** Who signs a kind of change in a project and how many. No signers is anyone who may make the change. */
/** A change asked for without a signature, made once an operator signs it. */
/** A sign-in of the account, a console session or a CLI token. */
export interface UserSession {
  id: string
  user_id: string
  user_agent?: string
  ip?: string
  created_at: string
  last_seen_at: string
  expires_at: string
  revoked: boolean
  // Marks the session making the request, so the UI can label it.
  current?: boolean
}

export type RepoFormat = 'apt' | 'rpm' | 'arch' | 'apk' | 'gem' | 'npm' | 'pypi' | 'oci'
export type Visibility = 'public' | 'private'
/** What a repository serves: system packages of every OS format, an npm registry, a RubyGems source. */
export type RepoType = 'system' | 'oci' | 'npm' | 'gem' | 'pypi'
export type SignPackages = 'off' | 'unsigned' | 'all'

/** A repository, its package count and size read with it. */
export interface Repo {
  id: string
  project_id: string
  project: string
  name: string
  type: RepoType
  visibility: Visibility
  description: string
  keep_versions: number
  /** The tags an OCI repository's retention never drops, globs. */
  protected_tags: string[]
  /** The architectures every dist is indexed for, in Debian's words, amd64 and arm64 when empty. */
  architectures: string[]
  /** Whether a browser is shown a listing of the repository's directories. */
  browse: boolean
  signing_key_id: string
  signing_key: string
  signing_key_fingerprint: string
  sign_packages: SignPackages
  created_by?: string
  created_at: string
  /** The formats of the packages it holds, each served under its own directory. */
  formats: RepoFormat[]
  package_count: number
  size: number
}

/** One place of a repository and how many packages it holds. */
export interface Dist {
  format: RepoFormat
  dist: string
  component: string
  arch: string
  packages: number
}

/** A dist whose index waits to be built, with why the last try failed. */
export interface PublishRequest {
  repo_id: string
  format: RepoFormat
  dist: string
  requested_at: string
  attempts: number
  last_error: string
}

/** A repository with where clients reach it, where it holds packages and what waits to be published. */
export interface RepoInfo {
  repo: Repo
  url: string
  /** The architectures the dists are indexed for, the defaults filled in. */
  arches: string[]
  /** An npm or gem repository's upstream, and what it has cached. */
  upstream?: {
    format: RepoFormat
    url: string
    private: string[]
    proxy: string
    username: string
    has_password: boolean
    /** The keys an OS mirror's upstream signs with. */
    key_fingerprints?: string[]
    /** An apt mirror signs the upstream's indexes again with the repository's key. */
    resign?: boolean
    created_at: string
  }
  cache?: { format: RepoFormat; entries: number; bytes: number }
  dists: Dist[]
  pending: PublishRequest[]
}

/** A package in a repository. Fields is what its format read from it, on a single read only. */
export interface Package {
  id: string
  repo_id: string
  format: RepoFormat
  dist: string
  component: string
  name: string
  version: string
  arch: string
  path: string
  sha256: string
  size: number
  md5: string
  sha1: string
  sha512: string
  summary: string
  fields?: Record<string, unknown>
  uploaded_by?: string
  created_at: string
}

/** An OpenPGP key a project signs its repositories with, its public half only. */
export interface SigningKey {
  id: string
  project_id: string
  name: string
  algorithm: string
  fingerprint: string
  identity: string
  public_key: string
  created_by?: string
  created_at: string
  repos: number
}

export type TokenPermission = 'read' | 'write' | 'delete'

/** An access token, without its secret. */
export interface AccessToken {
  id: string
  project_id: string
  repo_id?: string
  repo?: string
  name: string
  permission: TokenPermission
  created_by: string
  created_at: string
  expires_at?: string
  last_used_at?: string
}

export type DeliveryState = 'pending' | 'delivered' | 'failed'

/** A webhook, without its secret. Empty events take every event, no repo every repository. */
export interface Webhook {
  id: string
  project_id: string
  project: string
  repo_id?: string
  repo?: string
  name: string
  url: string
  events: string[]
  active: boolean
  /** The outbound proxy deliveries go through, empty for none. */
  proxy: string
  created_by: string
  created_at: string
  last_state?: DeliveryState
  last_at?: string
}

/** One event posted to a webhook, the response fields of its last try. */
export interface WebhookDelivery {
  id: string
  webhook_id: string
  event_id: string
  event: string
  state: DeliveryState
  attempts: number
  next_attempt_at: string
  response_status: number
  last_error: string
  duration_ms: number
  created_at: string
  finished_at?: string
}
