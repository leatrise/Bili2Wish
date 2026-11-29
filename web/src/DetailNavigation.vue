<script setup>
import { computed, ref, watchEffect } from 'vue'
import { libraryItemURL, listingContext, listingURL } from './videoLinks'

const props = defineProps({
  uid: String,
  bvid: String,
  collectionId: [Number, String],
})
const neighbors = ref(null)
const error = ref('')
const context = computed(() => listingContext(props.uid))
const homeURL = computed(() => listingURL('/', {
  ...context.value, page: neighbors.value?.page || context.value.page,
}))
const detailURL = (item) => listingURL(libraryItemURL(item), { ...context.value, page: item.page })

watchEffect(async (onCleanup) => {
  const { uid, search } = context.value
  const { bvid, collectionId } = props
  if (!uid || (!bvid && !collectionId)) return

  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const params = new URLSearchParams({ q: search })
  if (collectionId) params.set('collectionId', collectionId)
  else params.set('bvid', bvid)

  neighbors.value = null
  error.value = ''
  try {
    const response = await fetch(`/api/creators/${encodeURIComponent(uid)}/video-neighbors?${params}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    if (!response.ok) throw new Error('加载相邻条目失败')
    const result = await response.json()
    if (!controller.signal.aborted) neighbors.value = result
  } catch {
    if (!controller.signal.aborted) error.value = '加载相邻条目失败'
  }
})
</script>

<template>
  <nav class="topbar-controls" aria-label="详情导航">
    <template v-if="neighbors?.page">
      <a v-if="neighbors.previous" class="secondary" rel="prev" :href="detailURL(neighbors.previous)" :title="neighbors.previous.title">← 上一个</a>
      <button v-else class="secondary" type="button" disabled>← 上一个</button>
      <a v-if="neighbors.next" class="secondary" rel="next" :href="detailURL(neighbors.next)" :title="neighbors.next.title">下一个 →</a>
      <button v-else class="secondary" type="button" disabled>下一个 →</button>
    </template>
    <span v-if="error" class="muted" role="status">{{ error }}</span>
    <slot />
    <a class="secondary" :href="homeURL">返回视频库</a>
  </nav>
</template>

<style scoped>
.topbar-controls a.secondary { text-decoration: none; }
</style>
