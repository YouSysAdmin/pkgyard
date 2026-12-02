// What the console says about each format a repository holds: its name and what a dist and a component mean in it.
// How a machine is pointed at a repository is the server's, GET /repos/:repo/setup, which the CLI prints too.
import type { RepoFormat } from '../api/types'

export interface FormatInfo {
  value: RepoFormat
  label: string
  /** The systems that read it, how a person picks a machine to set up. */
  systems: string
  hint: string
  /** Has dists, the dist column, --dist in the CLI. */
  dist: boolean
  distExample: string
  /** Has components, the component column, --component in the CLI, and its default. */
  component: boolean
  componentDefault: string
  /** The file names an upload of this format takes. */
  accept: string
  /** Served from an upstream alone, nothing is uploaded to it. */
  mirrorOnly?: boolean
  /** The upstream a mirror of it is usually of. */
  upstreamExample?: string
}

export const FORMATS: FormatInfo[] = [
  {
    value: 'apt',
    systems: 'Debian, Ubuntu',
    label: 'apt (Debian, Ubuntu)',
    hint: '.deb packages by suite and component, read by apt.',
    dist: true,
    distExample: 'bookworm',
    component: true,
    componentDefault: 'main',
    accept: '.deb',
  },
  {
    value: 'rpm',
    systems: 'Fedora, RHEL, Rocky',
    label: 'rpm (Fedora, RHEL, Rocky, SUSE)',
    hint: '.rpm packages by release, read by dnf, yum and zypper. Uploads are signed with the repository key.',
    dist: true,
    distExample: 'el9',
    component: false,
    componentDefault: '',
    accept: '.rpm',
  },
  {
    value: 'arch',
    systems: 'Arch Linux',
    label: 'pacman (Arch Linux)',
    hint: '.pkg.tar.zst packages, read by pacman. Uploads are signed beside their file with the repository key.',
    dist: false,
    distExample: '',
    component: false,
    componentDefault: '',
    accept: '.zst,.xz,.gz',
  },
  {
    value: 'apk',
    systems: 'Alpine',
    label: 'apk (Alpine)',
    hint: '.apk packages by branch and repository, read by apk. Needs an RSA signing key.',
    dist: true,
    distExample: 'v3.20',
    component: true,
    componentDefault: 'main',
    accept: '.apk',
  },
]

/** The formats a repository mirrors from an upstream. */
export const MIRRORS: FormatInfo[] = [
  {
    value: 'gem',
    systems: 'Ruby (Bundler)',
    label: 'gem (Ruby)',
    hint: 'A mirror of a RubyGems source, Bundler pointed at it in place of rubygems.org.',
    dist: false,
    distExample: '',
    component: false,
    componentDefault: '',
    accept: '.gem',
    mirrorOnly: true,
    upstreamExample: 'https://rubygems.org',
  },
  {
    value: 'npm',
    systems: 'Node (npm, yarn, pnpm)',
    label: 'npm (Node.js)',
    hint: 'An npm registry: packages published with npm publish, and with an upstream every other package from it.',
    dist: false,
    distExample: '',
    component: false,
    componentDefault: '',
    accept: '.tgz',
    upstreamExample: 'https://registry.npmjs.org',
  },
  {
    value: 'pypi',
    systems: 'Python (pip, uv)',
    label: 'pypi (Python)',
    hint: 'A Python package index: files uploaded with twine, and with an upstream every other project from it.',
    dist: false,
    distExample: '',
    component: false,
    componentDefault: '',
    accept: '.whl,.tar.gz',
    upstreamExample: 'https://pypi.org/simple',
  },
  {
    value: 'oci',
    systems: 'Containers (docker, podman, containerd)',
    label: 'oci (containers)',
    hint: 'An OCI registry: images and artifacts pushed with docker, podman, crane, oras or helm.',
    dist: false,
    distExample: '',
    component: false,
    componentDefault: '',
    accept: '',
    upstreamExample: '',
  },
]

export function formatInfo(format: RepoFormat): FormatInfo {
  return [...FORMATS, ...MIRRORS].find((f) => f.value === format) ?? FORMATS[0]!
}

export function formatLabel(format: RepoFormat): string {
  return formatInfo(format).label.replace(/ \(.*\)$/, '')
}

// The credentials an upstream's address carries, as a Gemfile source does, taken out of it: the
// address without them, and the user and password, null when it carries none.
export function takeCredentials(
  address: string,
): { address: string; username: string; password: string } | null {
  let u: URL
  try {
    u = new URL(address)
  } catch {
    return null
  }

  if (!u.username && !u.password) return null
  const username = decodeURIComponent(u.username)
  const password = decodeURIComponent(u.password)
  u.username = ''
  u.password = ''

  return { address: u.toString().replace(/\/$/, ''), username, password }
}

// What the upstream's user and password are, the same for every type.
export const CREDENTIALS_HINT =
  'Optional, for an upstream that signs in or limits who does not: a user and its password are sent as basic auth, a token alone as a bearer, as npm sends its _authToken. Machines use a token of this repository, these stay on the server.'
