<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { listPublicReadingLists, type PublicReadingListSummary } from '@/utils/readingListsApi'

const lists = ref<PublicReadingListSummary[]>([])
const loading = ref(true)
const error = ref<string | null>(null)
const base = import.meta.env.BASE_URL || '/'

onMounted(async () => {
  try {
    const data = await listPublicReadingLists()
    lists.value = data.lists ?? []
  } catch (err) {
    error.value = err instanceof Error ? err.message : 'Failed to load reading lists'
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="min-h-screen bg-gray-50 dark:bg-gray-900 text-gray-900 dark:text-gray-100">
    <main class="max-w-3xl mx-auto px-5 py-10">
      <header class="mb-8">
        <h1 class="text-3xl font-bold mb-1">Reading lists</h1>
        <p class="text-gray-500 dark:text-gray-400">Curated, ordered collections of public bookmarks.</p>
      </header>

      <div v-if="loading" class="text-gray-400">Loading…</div>
      <div v-else-if="error" class="rounded-xl border border-red-200 bg-red-50 text-red-700 p-4 text-sm">
        {{ error }}
      </div>
      <div v-else-if="lists.length === 0" class="rounded-2xl border border-dashed border-gray-300 p-10 text-center text-gray-500">
        No public reading lists have been published yet.
      </div>

      <RouterLink
        v-for="list in lists"
        :key="list.id"
        :to="`/lists/${list.slug}`"
        class="block bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-2xl p-6 mb-4 hover:border-red-400 transition-colors"
      >
        <h2 class="text-xl font-semibold mb-1">{{ list.title }}</h2>
        <p v-if="list.description" class="text-sm text-gray-500 dark:text-gray-400 whitespace-pre-wrap mb-3">
          {{ list.description }}
        </p>
        <div class="flex items-center gap-3 text-xs text-gray-500">
          <span class="bg-red-50 dark:bg-red-900/30 text-red-600 font-semibold rounded-full px-3 py-1">
            {{ list.publicItemCount }} public bookmark(s)
          </span>
          <span>Updated {{ list.updatedAt }}</span>
        </div>
      </RouterLink>

      <footer class="mt-10 text-center text-xs text-gray-400">
        Curated with <a :href="base" class="text-red-600 hover:underline">Shiori</a>
      </footer>
    </main>
  </div>
</template>
