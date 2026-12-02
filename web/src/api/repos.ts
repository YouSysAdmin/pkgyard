import api, { storedProject } from './client'
import type {
  Package,
  Page,
  Repo,
  RepoFormat,
  RepoInfo,
  RepoType,
  SignPackages,
  Visibility,
} from './types'

export interface CreateRepoPayload {
  name: string
  type: RepoType
  upstream?: string
  /** The format a system repository mirrors of its upstream, apt, rpm, arch or apk. */
  upstream_format?: string
  upstream_private?: string[]
  proxy?: string
  upstream_username?: string
  upstream_password?: string
  visibility: Visibility
  description?: string
  signing_key?: string
  sign_packages?: SignPackages
}

export interface UpdateRepoPayload {
  name?: string
  keep_versions?: number
  protected_tags?: string[]
  architectures?: string[]
  browse?: boolean
  /** An npm or gem repository's upstream, "" to drop it. */
  upstream?: string
  /** Names an npm repository never asks of its upstream, a scope for every name under it. */
  upstream_private?: string[]
  /** The outbound proxy the upstream is reached through, direct for none. */
  proxy?: string
  /** What an OCI repository signs in to its upstream with, "" for none. */
  upstream_username?: string
  upstream_password?: string
  /** The keys an OS mirror's upstream signs with, armored, or where the upstream publishes them. */
  upstream_key?: string
  upstream_key_url?: string
  /** An apt mirror signs the upstream's indexes again with the repository's key. */
  resign?: boolean
  visibility?: Visibility
  description?: string
  signing_key?: string
  sign_packages?: SignPackages
}

export interface PackageFilter extends Partial<Page> {
  format?: RepoFormat | string
  dist?: string
  component?: string
  arch?: string
  q?: string
}

/** How a machine is pointed at a repository, <TOKEN> where a private one's token goes. */
/** How an OS mirror is set up: its upstream replaced in the sources, or added as a repository. */
export type MirrorSetupMode = 'replace' | 'add'

export interface RepoSetup {
  format: RepoFormat
  mode?: MirrorSetupMode
  dist: string
  component: string
  steps: { title: string; code: string }[]
}

/** Packages copied from one dist to another, every one or those named, the target left with them alone on replace. */
export interface PromotePayload {
  format: RepoFormat
  from: string
  to: string
  packages?: string[]
  replace?: boolean
}

/** A tag of an image: the manifest it points at, the platforms of an index, what pulling it fetches. */
export interface OCITag {
  tag: string
  digest: string
  media_type: string
  platforms: string[]
  size: number
  pushed_by: string
  updated_at: string
  /** When a mirror's tag was last pulled. */
  last_used_at?: string
  /** A mirror's tag a sync rule keeps, never evicted. */
  pinned?: boolean
}

/** A file a mirror keeps of its upstream. */
export interface CachedFile {
  path: string
  name?: string
  version?: string
  /** The index a file kept by its digest is, Packages.xz for an apt by-hash file. */
  index?: string
  size: number
  kind: 'package' | 'index'
  immutable: boolean
  pinned: boolean
  fetched_at: string
  last_used_at: string
}

/** A package an OS mirror's upstream offers, read out of the indexes the mirror keeps. */
export interface UpstreamPackage {
  name: string
  version: string
  arch: string
  /** The index it is listed in, as a refresh target names it. */
  target: string
  path: string
  size: number
  /** The mirror keeps the package itself. */
  cached: boolean
}

/** What a mirror of an OS repository keeps fresh, and how its last run went. */
export interface MirrorRefresh {
  targets: string[]
  every_seconds: number
  next_run_at: string
  last_run_at: string | null
  last_error: string
  last_fetched: number
}

/** What an OCI mirror fetches ahead of any pull, and how its last run went. */
export interface SyncRule {
  id: string
  image: string
  tags: string
  keep: number
  platforms: string[]
  every_seconds: number
  next_run_at: string
  last_run_at: string | null
  last_error: string
  last_fetched: string[]
  created_by: string
  created_at: string
}

export interface SyncPayload {
  image: string
  tags: string
  keep?: number
  platforms?: string[]
  every_hours?: number
}

/** An image of an OCI repository, a path inside it, with its tags newest first. */
export interface OCIImage {
  image: string
  reference: string
  tags: OCITag[]
  manifests: number
  size: number
}

/** A dist frozen as a copy of another. */
export interface Snapshot {
  format: RepoFormat
  dist: string
  source: string
  created_by: string
  created_at: string
  packages: number
}

/** What the steps of a private repository carry in place of the token. */
export const TOKEN_PLACEHOLDER = '<TOKEN>'

const repoPath = (repo: string) => `/repos/${encodeURIComponent(repo)}`

export const reposApi = {
  list: () => api.get<{ repos: Repo[]; formats: RepoFormat[] }>('/repos'),
  get: (repo: string) => api.get<RepoInfo>(repoPath(repo)),
  create: (payload: CreateRepoPayload) => api.post<RepoInfo>('/repos', payload),
  update: (repo: string, payload: UpdateRepoPayload) =>
    api.patch<RepoInfo>(repoPath(repo), payload),
  remove: (repo: string) => api.delete(repoPath(repo)),
  publish: (repo: string) => api.post<RepoInfo>(`${repoPath(repo)}/publish`),
  setup: (
    repo: string,
    params: {
      format?: RepoFormat
      dist?: string
      component?: string
      mode?: MirrorSetupMode
      key?: string
    },
  ) => api.get<RepoSetup>(`${repoPath(repo)}/setup`, { params }),

  promote: (repo: string, body: PromotePayload) =>
    api.post<{ copied: number; skipped: number; removed: number }>(
      `${repoPath(repo)}/promote`,
      body,
    ),
  snapshots: (repo: string) => api.get<{ snapshots: Snapshot[] }>(`${repoPath(repo)}/snapshots`),
  createSnapshot: (repo: string, body: { format: RepoFormat; dist: string; name: string }) =>
    api.post<{ snapshot: Snapshot }>(`${repoPath(repo)}/snapshots`, body),
  deleteSnapshot: (repo: string, format: RepoFormat, dist: string) =>
    api.delete(`${repoPath(repo)}/snapshots/${format}/${encodeURIComponent(dist)}`),

  images: (repo: string) => api.get<{ images: OCIImage[] }>(`${repoPath(repo)}/images`),
  deleteTag: (repo: string, image: string, tag: string) =>
    api.delete(`${repoPath(repo)}/images/tag`, { params: { image, tag } }),
  cache: (repo: string, params: { limit: number; offset: number; q?: string; kind?: string }) =>
    api.get<{ files: CachedFile[]; total: number }>(`${repoPath(repo)}/cache`, { params }),
  upstreamPackages: (
    repo: string,
    params: { limit: number; offset: number; q?: string; cached?: string },
  ) =>
    api.get<{ packages: UpstreamPackage[]; total: number }>(`${repoPath(repo)}/upstream-packages`, {
      params,
    }),
  dropCachedFile: (repo: string, path: string) =>
    api.delete(`${repoPath(repo)}/cache/file`, { params: { path } }),
  refresh: (repo: string) =>
    api.get<{ refresh: MirrorRefresh | null; format: RepoFormat }>(`${repoPath(repo)}/refresh`),
  setRefresh: (repo: string, body: { targets: string[]; every_minutes: number }) =>
    api.put(`${repoPath(repo)}/refresh`, body),
  stopRefresh: (repo: string) => api.delete(`${repoPath(repo)}/refresh`),
  runRefresh: (repo: string) => api.post(`${repoPath(repo)}/refresh/run`),
  syncRules: (repo: string) => api.get<{ rules: SyncRule[] }>(`${repoPath(repo)}/sync`),
  createSync: (repo: string, body: SyncPayload) =>
    api.post<{ rule: SyncRule }>(`${repoPath(repo)}/sync`, body),
  updateSync: (repo: string, id: string, body: Partial<SyncPayload>) =>
    api.patch<{ rule: SyncRule }>(`${repoPath(repo)}/sync/${id}`, body),
  deleteSync: (repo: string, id: string) => api.delete(`${repoPath(repo)}/sync/${id}`),
  runSync: (repo: string, id: string) => api.post(`${repoPath(repo)}/sync/${id}/run`),
  deleteImage: (repo: string, image: string) =>
    api.delete(`${repoPath(repo)}/images/image`, { params: { image } }),
  clearCache: (repo: string) => api.delete<{ dropped: number }>(`${repoPath(repo)}/cache`),
  deleteManifest: (repo: string, image: string, digest: string) =>
    api.delete(`${repoPath(repo)}/images/manifest`, { params: { image, digest } }),

  packages: (repo: string, params: PackageFilter = {}) =>
    api.get<{ packages: Package[]; total: number }>(`${repoPath(repo)}/packages`, { params }),
  getPackage: (repo: string, id: string) =>
    api.get<{ package: Package }>(`${repoPath(repo)}/packages/${id}`),
  removePackage: (repo: string, id: string) => api.delete(`${repoPath(repo)}/packages/${id}`),

  /** Sends one file as the request body, reporting how much of it went. */
  upload: (
    repo: string,
    file: File,
    where: { format?: RepoFormat; dist?: string; component?: string },
    progress?: (fraction: number) => void,
  ) =>
    api.post<{ package: Package }>(`${repoPath(repo)}/packages`, file, {
      params: where,
      headers: { 'Content-Type': 'application/octet-stream' },
      // A large package takes as long as the link needs, not the default request timeout.
      timeout: 0,
      onUploadProgress: (e) => {
        if (progress && e.total) progress(e.loaded / e.total)
      },
    }),

  /** Where the browser downloads a package's file, with the project in the query a link cannot send as a header. */
  fileURL: (repoID: string, id: string) => {
    const project = storedProject()
    const qs = project ? `?project=${encodeURIComponent(project)}` : ''

    return `/api/v1/repos/${repoID}/packages/${id}/file${qs}`
  },
}
