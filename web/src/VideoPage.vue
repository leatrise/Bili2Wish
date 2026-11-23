<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { bilibiliVideoURL } from './videoLinks'

const props = defineProps({ uid: { type: String, required: true }, bvid: { type: String, required: true } })
const video = ref(null)
const error = ref('')
const controller = new AbortController()
const published = computed(() => {
  if (!video.value?.created) return ''
  const date = new Date(video.value.created * 1000)
  return Number.isNaN(date.getTime()) ? '' : new Intl.DateTimeFormat('zh-CN', { dateStyle: 'long', timeStyle: 'short' }).format(date)
})

onMounted(async () => {
  try {
    const response = await fetch(`/api/creators/${props.uid}/videos/${props.bvid}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    const result = await response.json().catch(() => null)
    if (!response.ok || !result) throw new Error(result?.error || `加载视频详情失败（HTTP ${response.status}）`)
    video.value = result
    document.title = `${result.title || result.bvid} · Bili2Wish`
  } catch (err) {
    if (!controller.signal.aborted) error.value = err.message
  }
})
onUnmounted(() => controller.abort())
</script>

<template>
  <header class="topbar">
    <a class="wordmark detail-link" href="/"><span class="mark" aria-hidden="true">▶</span>Bili2Wish</a>
    <nav class="topbar-controls" aria-label="视频导航">
      <a v-if="video?.collectionId" class="secondary detail-link" :href="`/collections/${video.collectionId}`">查看合集</a>
      <a class="secondary detail-link" href="/">返回视频库</a>
    </nav>
  </header>

  <main class="video-detail">
    <p v-if="error" class="notice error" role="alert">{{ error }}</p>
    <p v-else-if="!video" class="notice" role="status">正在加载视频详情…</p>
    <article v-else class="detail-layout">
      <div class="detail-media">
        <div class="detail-cover">
          <span aria-hidden="true">▶</span>
          <img v-if="video.pic" :src="video.pic" alt="" referrerpolicy="no-referrer" @error="$event.target.hidden = true" />
        </div>
        <a class="primary detail-link play-link" :href="bilibiliVideoURL(video)" target="_blank" rel="noopener noreferrer">在 B 站播放 ↗</a>
      </div>
      <div class="detail-content">
        <h1>{{ video.title || video.bvid }}</h1>
        <dl class="detail-metadata">
          <div><dt>UP 主</dt><dd>{{ video.author || video.uid }}</dd></div>
          <div><dt>BV 号</dt><dd>{{ video.bvid }}</dd></div>
          <div v-if="published"><dt>发布时间</dt><dd>{{ published }}</dd></div>
          <div v-if="video.length"><dt>时长</dt><dd>{{ video.length }}</dd></div>
          <div v-if="video.collectionId"><dt>所属合集</dt><dd><a :href="`/collections/${video.collectionId}`">{{ video.collectionTitle || `合集 #${video.collectionId}` }}</a></dd></div>
        </dl>
        <section class="description" aria-labelledby="video-description">
          <h2 id="video-description">简介</h2>
          <p v-if="video.description?.trim()">{{ video.description }}</p>
          <p v-else class="muted">暂无简介</p>
        </section>
      </div>
    </article>
  </main>
</template>

<style scoped>
.detail-link { text-decoration: none; }
.video-detail { max-width: 1400px; margin: 0 auto; padding: 34px clamp(16px, 5vw, 66px) 52px; }
.detail-layout { display: grid; grid-template-columns: minmax(260px, .9fr) minmax(0, 1.1fr); align-items: start; gap: clamp(24px, 4vw, 56px); }
.detail-cover { position: relative; display: grid; place-items: center; aspect-ratio: 16 / 9; overflow: hidden; border-radius: 14px; background: var(--blue-tint); color: var(--blue); }
.detail-cover img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.play-link { display: inline-block; margin-top: 14px; }
.detail-content h1 { overflow-wrap: anywhere; }
.detail-metadata { display: flex; flex-wrap: wrap; gap: 14px 30px; margin: 20px 0 26px; }
.detail-metadata div { min-width: 70px; }
.detail-metadata dt { color: var(--muted); font-size: 13px; }
.detail-metadata dd { margin: 4px 0 0; overflow-wrap: anywhere; }
.description { border-top: 1px solid var(--line); padding-top: 17px; }
.description h2 { margin-bottom: 9px; font-size: 18px; }
.description p { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.65; }
@media (max-width: 760px) {
  .detail-layout { grid-template-columns: minmax(0, 1fr); }
}
</style>
