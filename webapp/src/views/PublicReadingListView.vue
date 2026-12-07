<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { getPublicReadingList, type PublicReadingList } from '@/utils/readingListsApi'

const route = useRoute()
const list = ref<PublicReadingList | null>(null)
const loading = ref(true)
const notFound = ref(false)
const error = ref<string | null>(null)

const base = import.meta.env.BASE_URL || '/'

async function load(slug: string) {
  loading.value = true
  error.value = null
  notFound.value = false
  try {
    list.value = await getPublicReadingList(slug)
  } catch (err) {
    list.value = null
    if (err instanceof Error && /not found/i.test(err.message)) {
      notFound.value = true
    } else {
      error.value = err instanceof Error ? err.message : 'Failed to load reading list'
    }
  } finally {
    loading.value = false
  }
}

onMounted(() => load(String(route.params.slug ?? '')))
watch(() => route.params.slug, (slug) => load(String(slug ?? '')))

function bookmarkHref(id: number, kind: 'content' | 'thumb' | 'archive' | 'ebook'): string {
  return `${base}bookmark/${id}/${kind}`
}
</script>

<template>
  <div class="min-h-screen bg-gray-50 dark:bg-gray-900 text-gray-900 dark:text-gray-100">
    <main class="max-w-3xl mx-auto px-5 py-8">
      <nav class="text-sm mb-6">
        <RouterLink to="/lists" class="text-gray-500 hover:text-red-600">← All reading lists</RouterLink>
      </nav>

      <div v-if="loading" class="text-gray-400 py-16 text-center">Loading…</div>

      <div v-else-if="notFound" class="rounded-2xl border border-dashed border-gray-300 p-12 text-center">
        <p class="text-gray-500 mb-4">Reading list not found.</p>
        <RouterLink to="/lists" class="text-red-600 hover:underline text-sm">Back to all lists</RouterLink>
      </div>

      <div v-else-if="error" class="rounded-xl border border-red-200 bg-red-50 text-red-700 p-4 text-sm">
        {{ error }}
      </div>

      <template v-else-if="list">
        <header class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-2xl p-7 mb-6">
          <h1 class="text-3xl font-bold leading-tight mb-2">{{ list.title }}</h1>
          <p v-if="list.description" class="text-gray-500 dark:text-gray-400 whitespace-pre-wrap mb-3">
            {{ list.description }}
          </p>
          <div class="flex flex-wrap gap-2 items-center text-xs text-gray-500">
            <span class="bg-red-50 dark:bg-red-900/30 text-red-600 font-semibold rounded-full px-3 py-1">
              {{ list.items.length }} curated bookmark(s)
            </span>
            <span>Curated order · updated {{ list.updatedAt }}</span>
          </div>
        </header>

        <div v-if="list.items.length === 0"
          class="bg-white dark:bg-gray-800 border border-dashed border-gray-300 rounded-2xl p-10 text-center text-gray-500">
          This reading list has no public entries yet.
        </div>

        <ol v-else class="list-none m-0 p-0 counter-reset-entry">
          <li
            v-for="item in list.items"
            :key="item.id"
            class="flex gap-4 bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-2xl p-5 mb-3"
          >
            <span
              class="counter-entry w-8 h-8 shrink-0 rounded-lg bg-red-50 dark:bg-red-900/30 text-red-600 font-bold flex items-center justify-center text-sm"
            ></span>
            <a
              v-if="item.hasThumbnail"
              :href="bookmarkHref(item.id, 'content')"
              class="shrink-0"
              :aria-label="`Open ${item.title}`"
            >
              <img
                :src="item.imageURL ?? bookmarkHref(item.id, 'thumb')"
                alt=""
                loading="lazy"
                class="w-24 h-16 object-cover rounded-lg border border-gray-200 dark:border-gray-700 bg-gray-100"
              />
            </a>
            <div class="min-w-0 flex-1">
              <h2 class="text-lg font-semibold mb-1">
                <a
                  :href="bookmarkHref(item.id, 'content')"
                  class="hover:text-red-600"
                >{{ item.title }}</a>
              </h2>
              <p v-if="item.excerpt"
                class="text-sm text-gray-500 dark:text-gray-400 mb-2 line-clamp-3 overflow-hidden">
                {{ item.excerpt }}
              </p>
              <div class="flex flex-wrap gap-4 text-xs">
                <a :href="bookmarkHref(item.id, 'content')" class="text-red-600 hover:underline">Read on Shiori →</a>
                <a :href="item.url" target="_blank" rel="noopener noreferrer" class="text-red-600 hover:underline">
                  Original site ↗
                </a>
                <a v-if="item.hasArchive" :href="bookmarkHref(item.id, 'archive')" class="text-red-600 hover:underline">
                  Archived copy
                </a>
                <a v-if="item.hasEbook" :href="bookmarkHref(item.id, 'ebook')" class="text-red-600 hover:underline">
                  Ebook
                </a>
              </div>
            </div>
          </li>
        </ol>

        <footer class="mt-8 text-center text-xs text-gray-400">
          Curated with <a :href="base" class="text-red-600 hover:underline">Shiori</a> · Only currently public
          bookmarks are shown.
        </footer>
      </template>
    </main>
  </div>
</template>

<style scoped>
.counter-reset-entry {
  counter-reset: entry;
}
.counter-entry::before {
  counter-increment: entry;
  content: counter(entry);
}
</style>
