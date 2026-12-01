<script setup lang="ts">
// An OCI repository's images, each a path inside it, with their tags: what each points at, the platforms of a
// multi-architecture one, what pulling it fetches. A mirror lists what it has cached of its upstream, when each tag
// was fetched and last pulled, and forgets a tag or an image, fetched again at the next pull.
import { computed, ref } from 'vue'
import { reposApi, type OCIImage, type OCITag } from '../../api/repos'
import type { RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { formatDate } from '../../composables/formatDate'
import { humanSize, plural, shortHash } from '../../composables/format'
import EmptyState from '../../components/EmptyState.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const mirror = computed(() => !!props.info.upstream)
const canDelete = computed(() => project.can('packages:delete'))

const images = ref<OCIImage[]>([])
const { loading, load } = useLoad(async (stale) => {
  const res = (await reposApi.images(repo.value.id)).data.images ?? []
  if (!stale()) images.value = res
}, 'Failed to load the images')

const total = computed(() => images.value.reduce((n, i) => n + i.size, 0))

// The images whose path holds what is searched, whole, or those with tags that do, those tags alone.
const search = ref('')
const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return images.value

  return images.value
    .map((img) =>
      img.image.toLowerCase().includes(q)
        ? img
        : { ...img, tags: img.tags.filter((t) => t.tag.toLowerCase().includes(q)) },
    )
    .filter((img) => img.image.toLowerCase().includes(q) || img.tags.length > 0)
})

function short(digest: string): string {
  return shortHash(digest.replace(/^sha256:/, ''))
}

// A long list of platforms is cut to its first two, the rest counted, the whole of it in the title.
function platformsText(platforms: string[]): string {
  if (platforms.length <= 3) return platforms.join(', ')

  return `${platforms.slice(0, 2).join(', ')} +${platforms.length - 2} more`
}

function kind(t: OCITag): string {
  return t.media_type.includes('index') || t.media_type.includes('list') ? 'multi-arch' : 'image'
}

function changed() {
  emit('changed')

  return load(true)
}

function removeTag(img: OCIImage, t: OCITag) {
  return act(
    `tag-${img.image}-${t.tag}`,
    () => reposApi.deleteTag(repo.value.id, img.image, t.tag),
    {
      confirm: mirror.value
        ? {
            title: 'Forget tag',
            message: `Forget ${img.reference}:${t.tag}? The next pull asks the upstream for it again, the layers stay cached.`,
            confirmText: 'Forget',
          }
        : {
            title: 'Remove tag',
            message: `Remove ${img.reference}:${t.tag}? The image stays, pulled by its digest.`,
            confirmText: 'Remove',
            variant: 'danger',
          },
      success: mirror.value ? 'Tag forgotten' : 'Tag removed',
      error: 'Failed to remove the tag',
      after: changed,
    },
  )
}

function removeManifest(img: OCIImage, t: OCITag) {
  return act(
    `manifest-${img.image}-${t.digest}`,
    () => reposApi.deleteManifest(repo.value.id, img.image, t.digest),
    {
      confirm: {
        title: 'Delete manifest',
        message: `Delete ${img.reference}@${short(t.digest)} and every tag on it? Its layers go once nothing else uses them.`,
        confirmText: 'Delete',
        variant: 'danger',
      },
      success: 'Manifest deleted',
      error: 'Failed to delete the manifest',
      after: changed,
    },
  )
}

function removeImage(img: OCIImage) {
  return act(`image-${img.image}`, () => reposApi.deleteImage(repo.value.id, img.image), {
    confirm: mirror.value
      ? {
          title: 'Remove from cache',
          message: `Remove ${img.reference} from the cache, ${humanSize(img.size)}? The next pull fetches it from the upstream again.`,
          confirmText: 'Remove',
          variant: 'danger',
        }
      : {
          title: 'Delete image',
          message: `Delete ${img.reference} with its ${plural(img.tags.length, 'tag')} and ${plural(img.manifests, 'manifest')}? Machines pulling it fail from now on.`,
          confirmText: 'Delete',
          variant: 'danger',
        },
    success: mirror.value ? 'Removed from the cache' : 'Image deleted',
    error: 'Failed to remove the image',
    after: changed,
  })
}
</script>

<template>
  <div>
    <Notice v-if="mirror" kind="info" class="mb-4">
      What the mirror has cached of <span class="code-font">{{ info.upstream?.url }}</span>,
      {{ humanSize(total) }} in all. Images are pulled by the upstream's name under
      <span class="code-font">{{ info.url }}/</span>, a tag is asked for again every ten minutes,
      layers are kept until they go unused. Settings clears the whole cache.
    </Notice>
    <Notice v-else kind="info" class="mb-4">
      Images come with <span class="code-font">docker push</span>, named under
      <span class="code-font">{{ info.url }}/</span>, any path inside it, as the Set up a machine
      tab says.
    </Notice>

    <div v-if="images.length > 1 || search" class="filter-bar">
      <input
        v-model="search"
        type="search"
        class="form-input w-search"
        placeholder="Image or tag"
        aria-label="Image or tag"
      />
    </div>

    <LoadingBlock v-if="loading && images.length === 0" />
    <div v-else-if="images.length === 0" class="card">
      <EmptyState
        :title="mirror ? 'Nothing cached yet' : 'No images yet'"
        :text="mirror ? 'Images are cached as they are pulled.' : 'They come with the first push.'"
      />
    </div>
    <div v-else-if="shown.length === 0" class="card">
      <EmptyState title="Nothing matches" :text="`No image or tag holds ${search}.`" />
    </div>
    <div v-for="img in shown" :key="img.image" class="card mb-4">
      <div class="card-header">
        <h2 class="code-font">{{ img.image || repo.name }}</h2>
        <span class="text-sm text-muted ml-2"
          >{{ plural(img.tags.length, 'tag') }}, {{ plural(img.manifests, 'manifest') }},
          {{ humanSize(img.size) }}</span
        >
        <button
          v-if="canDelete"
          class="btn btn-secondary btn-sm ml-auto"
          :disabled="busy === `image-${img.image}`"
          @click="removeImage(img)"
        >
          {{ mirror ? 'Remove from cache' : 'Delete image' }}
        </button>
      </div>
      <div class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Tag</th>
              <th>Digest</th>
              <th>Kind</th>
              <th class="text-right">Size</th>
              <th>{{ mirror ? 'Fetched' : 'Pushed' }}</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="img.tags.length === 0">
              <td colspan="6" class="text-muted">
                {{ mirror ? 'Pulled by digest alone' : 'Untagged, pulled by digest' }}
              </td>
            </tr>
            <tr v-for="t in img.tags" :key="t.tag">
              <td>
                <div class="flex items-center gap-2 text-nowrap">
                  <span class="code-font">{{ t.tag }}</span>
                  <span
                    v-if="t.pinned"
                    class="badge badge-neutral badge-sm"
                    title="A sync rule keeps it"
                    >synced</span
                  >
                </div>
              </td>
              <td class="code-font" :title="t.digest">{{ short(t.digest) }}</td>
              <td>
                {{ kind(t) }}
                <div
                  v-if="t.platforms.length"
                  class="text-sm text-muted"
                  :title="t.platforms.join(', ')"
                >
                  {{ platformsText(t.platforms) }}
                </div>
              </td>
              <td class="text-right text-nowrap">{{ humanSize(t.size) }}</td>
              <td class="text-nowrap">
                {{ formatDate(t.updated_at) }}
                <div v-if="t.pushed_by" class="text-sm text-muted">{{ t.pushed_by }}</div>
                <div v-if="mirror" class="text-sm text-muted">
                  pulled {{ formatDate(t.last_used_at) }}
                </div>
              </td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <CopyButton
                    :value="`docker pull ${img.reference}:${t.tag}`"
                    variant="action-menu-item"
                    label="Copy pull command"
                    announce="Pull command copied"
                  />
                  <template v-if="canDelete">
                    <button
                      class="action-menu-item action-menu-item-danger"
                      :disabled="busy === `tag-${img.image}-${t.tag}`"
                      @click="removeTag(img, t)"
                    >
                      {{ mirror ? 'Forget tag' : 'Remove tag' }}
                    </button>
                    <button
                      v-if="!mirror"
                      class="action-menu-item action-menu-item-danger"
                      :disabled="busy === `manifest-${img.image}-${t.digest}`"
                      @click="removeManifest(img, t)"
                    >
                      Delete manifest
                    </button>
                  </template>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
