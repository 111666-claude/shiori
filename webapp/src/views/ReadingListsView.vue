<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAuthStore } from '@/stores/auth'
import {
  createReadingList,
  deleteReadingList,
  getReadingList,
  listReadingLists,
  reorderReadingListItems,
  searchBookmarks,
  updateReadingList,
  ReadingListConflictError,
  type BookmarkRef,
  type ReadingListDetail,
  type ReadingListSummary,
} from '@/utils/readingListsApi'

const router = useRouter()
const authStore = useAuthStore()

const summaries = ref<ReadingListSummary[]>([])
const detail = ref<ReadingListDetail | null>(null)
const draftIds = ref<number[]>([])
const bookmarkById = ref<Record<number, BookmarkRef>>({})

const loadingLists = ref(false)
const loadingDetail = ref(false)
const saving = ref(false)
const notice = ref<{ kind: 'error' | 'success'; text: string } | null>(null)

const newTitle = ref('')
const creating = ref(false)

const editTitle = ref('')
const editDescription = ref('')
const editSlug = ref('')

const showPicker = ref(false)
const pickerKeyword = ref('')
const pickerResults = ref<BookmarkRef[]>([])
const pickerLoading = ref(false)

const dirty = computed(() => {
  if (!detail.value) return false
  const serverIds = detail.value.items.map((i) => i.bookmark.id)
  return JSON.stringify(serverIds) !== JSON.stringify(draftIds.value)
})

function setNotice(kind: 'error' | 'success', text: string) {
  notice.value = { kind, text }
}

async function ensureAuth(): Promise<boolean> {
  if (authStore.isAuthenticated) return true
  const ok = await authStore.validateToken()
  if (!ok) {
    authStore.setRedirectDestination('/reading-lists')
    router.push('/login')
    return false
  }
  return true
}

async function loadSummaries(selectId?: number) {
  loadingLists.value = true
  try {
    const data = await listReadingLists()
    summaries.value = data.lists ?? []
    if (selectId != null) await openList(selectId)
  } catch (err) {
    if (isAuthError(err)) return redirectLogin()
    setNotice('error', `Failed to load reading lists: ${messageOf(err)}`)
  } finally {
    loadingLists.value = false
  }
}

async function openList(id: number) {
  loadingDetail.value = true
  notice.value = null
  try {
    const d = await getReadingList(id)
    applyDetail(d)
  } catch (err) {
    if (isAuthError(err)) return redirectLogin()
    setNotice('error', `Failed to open list: ${messageOf(err)}`)
  } finally {
    loadingDetail.value = false
  }
}

function applyDetail(d: ReadingListDetail) {
  detail.value = d
  draftIds.value = d.items.map((i) => i.bookmark.id)
  for (const item of d.items) {
    bookmarkById.value[item.bookmark.id] = item.bookmark
  }
  editTitle.value = d.title
  editDescription.value = d.description ?? ''
  editSlug.value = d.slug
}

async function createList() {
  const title = newTitle.value.trim()
  if (!title) {
    setNotice('error', 'Please enter a title for the new list.')
    return
  }
  creating.value = true
  try {
    const d = await createReadingList({ title })
    newTitle.value = ''
    setNotice('success', `List "${d.title}" created. Add bookmarks and arrange the order.`)
    await loadSummaries(d.id)
  } catch (err) {
    setNotice('error', `Could not create list: ${messageOf(err)}`)
  } finally {
    creating.value = false
  }
}

function move(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= draftIds.value.length) return
  const [id] = draftIds.value.splice(index, 1)
  draftIds.value.splice(target, 0, id)
}

function removeAt(index: number) {
  draftIds.value.splice(index, 1)
}

async function saveOrder() {
  if (!detail.value) return
  saving.value = true
  try {
    const d = await reorderReadingListItems(detail.value.id, detail.value.version, draftIds.value)
    applyDetail(d)
    setNotice('success', `Order saved — list is now version ${d.version}.`)
    await loadSummaries()
  } catch (err) {
    await handleConflict(err)
  } finally {
    saving.value = false
  }
}

async function saveMeta() {
  if (!detail.value) return
  if (!editTitle.value.trim()) {
    setNotice('error', 'Title must not be empty.')
    return
  }
  saving.value = true
  try {
    const d = await updateReadingList(detail.value.id, {
      version: detail.value.version,
      title: editTitle.value.trim(),
      description: editDescription.value,
      slug: editSlug.value.trim(),
    })
    applyDetail(d)
    setNotice('success', `Details saved — list is now version ${d.version}.`)
    await loadSummaries()
  } catch (err) {
    await handleConflict(err)
  } finally {
    saving.value = false
  }
}

async function deleteList() {
  if (!detail.value) return
  if (!window.confirm(`Delete reading list "${detail.value.title}"? This cannot be undone.`)) return
  try {
    await deleteReadingList(detail.value.id)
    detail.value = null
    draftIds.value = []
    setNotice('success', 'List deleted.')
    await loadSummaries()
  } catch (err) {
    setNotice('error', `Could not delete list: ${messageOf(err)}`)
  }
}

async function handleConflict(err: unknown) {
  if (err instanceof ReadingListConflictError && detail.value) {
    setNotice(
      'error',
      `This list was edited by someone else (current version ${err.currentVersion}). Reloading the latest state — please apply your changes again.`,
    )
    await openList(detail.value.id)
    await loadSummaries()
    return
  }
  if (isAuthError(err)) return redirectLogin()
  setNotice('error', messageOf(err))
}

async function runPickerSearch() {
  pickerLoading.value = true
  try {
    pickerResults.value = await searchBookmarks(pickerKeyword.value.trim())
    for (const b of pickerResults.value) bookmarkById.value[b.id] = b
  } catch (err) {
    setNotice('error', `Bookmark search failed: ${messageOf(err)}`)
  } finally {
    pickerLoading.value = false
  }
}

function addToDraft(id: number) {
  if (!draftIds.value.includes(id)) draftIds.value.push(id)
}

function openPicker() {
  showPicker.value = true
  pickerKeyword.value = ''
  pickerResults.value = []
}

function isAuthError(err: unknown): boolean {
  return err instanceof Error && /401|Authentication required/i.test(err.message)
}

function redirectLogin() {
  authStore.setRedirectDestination('/reading-lists')
  router.push('/login')
}

function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

onMounted(async () => {
  if (await ensureAuth()) await loadSummaries()
})
</script>

<template>
  <AppLayout>
    <div class="max-w-6xl mx-auto">
      <div class="flex items-center justify-between mb-6 flex-wrap gap-3">
        <div>
          <h1 class="text-2xl font-bold text-gray-800 dark:text-gray-100">Reading lists</h1>
          <p class="text-sm text-gray-500 dark:text-gray-400">
            Curate existing bookmarks into stable, ordered public lists.
          </p>
        </div>
        <RouterLink to="/lists" class="text-sm text-red-600 hover:underline" target="_blank">
          View public index ↗
        </RouterLink>
      </div>

      <div
        v-if="notice"
        :class="[
          'rounded-lg px-4 py-3 mb-4 text-sm border',
          notice.kind === 'error'
            ? 'bg-red-50 border-red-200 text-red-700 dark:bg-red-900/30 dark:border-red-800 dark:text-red-300'
            : 'bg-green-50 border-green-200 text-green-700 dark:bg-green-900/30 dark:border-green-800 dark:text-green-300',
        ]"
      >
        {{ notice.text }}
      </div>

      <div class="grid grid-cols-1 lg:grid-cols-[320px_1fr] gap-6 items-start">
        <!-- Lists column -->
        <section class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-xl p-5">
          <h2 class="font-semibold text-gray-800 dark:text-gray-100 mb-3">Lists</h2>
          <div class="flex gap-2 mb-4">
            <input
              v-model="newTitle"
              @keydown.enter="createList"
              type="text"
              placeholder="New list title…"
              class="flex-1 min-w-0 rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-900 px-3 py-2 text-sm"
            />
            <button
              @click="createList"
              :disabled="creating"
              class="rounded-lg bg-red-600 hover:bg-red-700 disabled:opacity-50 text-white px-4 py-2 text-sm font-semibold"
            >
              New
            </button>
          </div>

          <div v-if="loadingLists" class="text-sm text-gray-400">Loading…</div>
          <p v-else-if="summaries.length === 0" class="text-sm text-gray-500">
            No reading lists yet.
          </p>
          <button
            v-for="list in summaries"
            :key="list.id"
            @click="openList(list.id)"
            :class="[
              'w-full text-left rounded-lg border px-3 py-2.5 mb-2 transition-colors',
              detail?.id === list.id
                ? 'border-red-400 bg-red-50 dark:bg-red-900/20 dark:border-red-700'
                : 'border-gray-200 dark:border-gray-700 hover:border-red-300 hover:bg-gray-50 dark:hover:bg-gray-700/50',
            ]"
          >
            <span class="block font-semibold text-sm text-gray-800 dark:text-gray-100 truncate">
              {{ list.title }}
            </span>
            <span class="block text-xs text-gray-500 dark:text-gray-400 truncate">
              /{{ list.slug }} · {{ list.publicItemCount }}/{{ list.itemCount }} public · v{{ list.version }}
            </span>
          </button>
        </section>

        <!-- Editor column -->
        <section class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-xl p-5">
          <div v-if="loadingDetail" class="text-sm text-gray-400">Loading list…</div>

          <div v-else-if="!detail" class="text-sm text-gray-500 py-10 text-center">
            Select a list or create a new one to curate bookmarks.
          </div>

          <div v-else>
            <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
              <label class="block text-sm font-semibold text-gray-700 dark:text-gray-200 md:col-span-2">
                Title
                <input
                  v-model="editTitle"
                  type="text"
                  class="mt-1 w-full rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-900 px-3 py-2 font-normal"
                />
              </label>
              <label class="block text-sm font-semibold text-gray-700 dark:text-gray-200 md:col-span-2">
                Description
                <textarea
                  v-model="editDescription"
                  rows="2"
                  class="mt-1 w-full rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-900 px-3 py-2 font-normal"
                ></textarea>
              </label>
              <label class="block text-sm font-semibold text-gray-700 dark:text-gray-200">
                Public slug
                <input
                  v-model="editSlug"
                  type="text"
                  pattern="[a-z0-9-]+"
                  class="mt-1 w-full rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-900 px-3 py-2 font-normal"
                />
              </label>
              <div class="flex items-end gap-2">
                <button
                  @click="saveMeta"
                  :disabled="saving"
                  class="rounded-lg border border-gray-300 dark:border-gray-600 px-4 py-2 text-sm font-semibold hover:border-red-400 disabled:opacity-50"
                >
                  Save details
                </button>
                <RouterLink
                  :to="`/lists/${detail.slug}`"
                  class="text-sm text-red-600 hover:underline px-2 py-2"
                >
                  Public page ↗
                </RouterLink>
              </div>
            </div>

            <div class="flex items-center justify-between mt-6 mb-3 flex-wrap gap-2">
              <h2 class="font-semibold text-gray-800 dark:text-gray-100">
                Curated order <span class="text-gray-400 font-normal">({{ draftIds.length }})</span>
              </h2>
              <div class="flex gap-2">
                <button
                  @click="openPicker"
                  class="rounded-lg bg-red-600 hover:bg-red-700 text-white px-4 py-2 text-sm font-semibold"
                >
                  + Add existing bookmarks
                </button>
                <button
                  @click="saveOrder"
                  :disabled="saving || !dirty"
                  class="rounded-lg border border-red-300 text-red-700 dark:text-red-300 dark:border-red-800 px-4 py-2 text-sm font-semibold hover:bg-red-50 dark:hover:bg-red-900/20 disabled:opacity-40"
                >
                  Save order
                </button>
                <button
                  @click="openList(detail.id)"
                  class="rounded-lg border border-gray-300 dark:border-gray-600 px-3 py-2 text-sm"
                >
                  Reload
                </button>
                <button
                  @click="deleteList"
                  class="rounded-lg border border-red-200 text-red-600 hover:bg-red-50 dark:border-red-900 dark:hover:bg-red-900/20 px-3 py-2 text-sm"
                >
                  Delete
                </button>
              </div>
            </div>
            <p class="text-xs text-gray-500 mb-3">
              Reorder with ↑/↓ then save. If another editor saves first, your stale edit is rejected with a
              version conflict and the list reloads. Current version: <strong>v{{ detail.version }}</strong>
              <span v-if="dirty" class="text-amber-600"> · unsaved changes</span>
            </p>

            <div v-if="draftIds.length === 0" class="text-sm text-gray-500 border border-dashed border-gray-300 rounded-lg p-6 text-center">
              No bookmarks in this list yet.
            </div>
            <div
              v-for="(id, index) in draftIds"
              :key="id"
              class="flex items-center gap-3 border border-gray-200 dark:border-gray-700 rounded-lg px-3 py-2 mb-2 bg-white dark:bg-gray-900/40"
            >
              <span class="w-7 h-7 shrink-0 rounded-lg bg-red-50 dark:bg-red-900/30 text-red-600 font-bold flex items-center justify-center text-sm">
                {{ index + 1 }}
              </span>
              <div class="min-w-0 flex-1">
                <div class="font-semibold text-sm text-gray-800 dark:text-gray-100 truncate">
                  {{ bookmarkById[id]?.title ?? `Bookmark #${id}` }}
                  <span
                    :class="[
                      'ml-2 text-[10px] font-bold rounded-full px-2 py-0.5 align-middle',
                      bookmarkById[id]?.public === 1
                        ? 'bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300'
                        : 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
                    ]"
                  >
                    {{ bookmarkById[id]?.public === 1 ? 'public' : 'private' }}
                  </span>
                </div>
                <div class="text-xs text-gray-500 truncate">{{ bookmarkById[id]?.url ?? '' }}</div>
              </div>
              <div class="flex gap-1 shrink-0">
                <button
                  @click="move(index, -1)"
                  :disabled="index === 0"
                  class="rounded border border-gray-300 dark:border-gray-600 px-2 py-1 text-xs disabled:opacity-30"
                  title="Move up"
                >↑</button>
                <button
                  @click="move(index, 1)"
                  :disabled="index === draftIds.length - 1"
                  class="rounded border border-gray-300 dark:border-gray-600 px-2 py-1 text-xs disabled:opacity-30"
                  title="Move down"
                >↓</button>
                <button
                  @click="removeAt(index)"
                  class="rounded border border-red-200 text-red-600 px-2 py-1 text-xs"
                  title="Remove from list"
                >✕</button>
              </div>
            </div>
          </div>
        </section>
      </div>
    </div>

    <!-- Bookmark picker dialog -->
    <div
      v-if="showPicker"
      class="fixed inset-0 bg-black/45 z-50 flex items-center justify-center p-4"
      @click.self="showPicker = false"
    >
      <div class="bg-white dark:bg-gray-800 rounded-2xl shadow-xl w-full max-w-2xl max-h-[80vh] flex flex-col p-5 gap-3">
        <h3 class="text-lg font-bold text-gray-800 dark:text-gray-100">Select existing bookmarks</h3>
        <div class="flex gap-2">
          <input
            v-model="pickerKeyword"
            @keydown.enter="runPickerSearch"
            type="search"
            placeholder="Search by title or URL…"
            class="flex-1 rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-900 px-3 py-2 text-sm"
          />
          <button
            @click="runPickerSearch"
            :disabled="pickerLoading"
            class="rounded-lg bg-gray-800 dark:bg-gray-200 text-white dark:text-gray-900 px-4 py-2 text-sm font-semibold disabled:opacity-50"
          >
            Search
          </button>
        </div>
        <div class="overflow-auto border border-gray-200 dark:border-gray-700 rounded-lg">
          <div v-if="pickerLoading" class="p-4 text-sm text-gray-400">Searching…</div>
          <div v-else-if="pickerResults.length === 0" class="p-4 text-sm text-gray-500">
            Type a keyword and search.
          </div>
          <div
            v-for="bm in pickerResults"
            :key="bm.id"
            class="flex items-center gap-3 px-3 py-2.5 border-b border-gray-100 dark:border-gray-700 last:border-0"
          >
            <div class="min-w-0 flex-1">
              <div class="text-sm font-semibold text-gray-800 dark:text-gray-100 truncate">{{ bm.title }}</div>
              <div class="text-xs text-gray-500 truncate">{{ bm.url }}</div>
            </div>
            <button
              @click="addToDraft(bm.id)"
              :disabled="draftIds.includes(bm.id)"
              class="rounded-lg border border-red-300 text-red-700 dark:text-red-300 px-3 py-1.5 text-xs font-semibold disabled:opacity-40"
            >
              {{ draftIds.includes(bm.id) ? 'Added' : 'Add' }}
            </button>
          </div>
        </div>
        <div class="flex justify-end gap-2">
          <button
            @click="showPicker = false"
            class="rounded-lg border border-gray-300 dark:border-gray-600 px-4 py-2 text-sm"
          >
            Done
          </button>
        </div>
      </div>
    </div>
  </AppLayout>
</template>
