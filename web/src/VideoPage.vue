<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import DetailNavigation from './DetailNavigation.vue'
import NoteCard from './NoteCard.vue'
import MarkControls from './MarkControls.vue'
import { bilibiliVideoURL, collectionURL, listingContext, listingURL } from './videoLinks'

const props = defineProps({ uid: { type: String, required: true }, bvid: { type: String, required: true } })
const video = ref(null)
const groupURL = computed(() => listingURL(collectionURL(video.value), listingContext(props.uid)))
const error = ref('')
const identifying = ref(false)
const identificationError = ref('')
const showStoreSearch = ref(false)
const storeSearchLinks = computed(() => {
  const match = video.value?.gameMatch
  if (!match?.game) return []
  const term = encodeURIComponent(match.searchTitle?.trim() || match.game)
  return [
    { name: 'Steam', url: `https://store.steampowered.com/search/?term=${term}` },
    { name: 'PlayStation Store（港区）', url: `https://store.playstation.com/zh-hant-hk/search/${term}` },
    { name: 'Nintendo（美区）', url: `https://www.nintendo.com/us/search/?cat=gme&q=${term}` },
    { name: 'IsThereAnyDeal', url: `https://isthereanydeal.com/search/?q=${term}` },
  ]
})
const controller = new AbortController()
const published = computed(() => {
  if (!video.value?.created) return ''
  const date = new Date(video.value.created * 1000)
  return Number.isNaN(date.getTime()) ? '' : new Intl.DateTimeFormat('zh-CN', { dateStyle: 'long', timeStyle: 'short' }).format(date)
})
const platformLinks = computed(() => {
  const match = video.value?.gameMatch
  if (!match?.game) return []
  const keys = match.productIds
  if (!keys) return []
  return [
    { name: 'IsThereAnyDeal', key: keys.itad, url: `https://isthereanydeal.com/game/${encodeURIComponent(keys.itad)}/info/` },
    { name: 'Steam', key: keys.steam, url: `https://store.steampowered.com/app/${encodeURIComponent(keys.steam)}/` },
    { name: 'PlayStation Store（PS5）', key: keys.playStation, url: `https://store.playstation.com/zh-hant-hk/product/${encodeURIComponent(keys.playStation)}` },
    { name: 'Nintendo Switch', key: keys.nintendo, url: `https://www.nintendo.com/us/store/products/${encodeURIComponent(keys.nintendo)}/` },
  ].filter(({ key }) => key)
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

async function identifyGame() {
  identifying.value = true
  identificationError.value = ''
  try {
    const response = await fetch('/api/analyze', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: video.value.uid, bvid: video.value.bvid }),
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(100000)]),
    })
    const result = await response.json().catch(() => null)
    if (!response.ok || !result) throw new Error(result?.error || `识别游戏失败（HTTP ${response.status}）`)
    if (video.value.gameMatch?.game !== result.game) {
      const detail = await fetch(`/api/creators/${props.uid}/videos/${props.bvid}`)
      if (!detail.ok) throw new Error('无法刷新游戏兴趣度')
      video.value = await detail.json()
    } else video.value.gameMatch = result
  } catch (err) {
    if (!controller.signal.aborted) identificationError.value = err.message
  } finally {
    identifying.value = false
  }
}
</script>

<template>
  <header class="topbar">
    <a class="wordmark detail-link" href="/"><span class="mark" aria-hidden="true">▶</span>Bili2Wish</a>
    <DetailNavigation :uid="uid" :bvid="video?.bvid" :collection-id="video?.collectionId">
      <a v-if="video?.collectionId" class="secondary detail-link" :href="groupURL">查看合集</a>
    </DetailNavigation>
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
        <MarkControls :record="video" @saved="Object.assign(video, $event)" />
        <dl class="detail-metadata">
          <div><dt>UP 主</dt><dd>{{ video.author || video.uid }}</dd></div>
          <div><dt>BV 号</dt><dd>{{ video.bvid }}</dd></div>
          <div v-if="published"><dt>发布时间</dt><dd>{{ published }}</dd></div>
          <div v-if="video.length"><dt>时长</dt><dd>{{ video.length }}</dd></div>
          <div v-if="video.collectionId"><dt>所属合集</dt><dd><a :href="groupURL">{{ video.collectionTitle || `合集 #${video.collectionId}` }}</a></dd></div>
        </dl>
        <section class="description" aria-labelledby="video-description">
          <h2 id="video-description">简介</h2>
          <p v-if="video.description?.trim()">{{ video.description }}</p>
          <p v-else class="muted">暂无简介</p>
        </section>
        <section class="game-section" aria-labelledby="video-game">
          <div class="game-heading">
            <h2 id="video-game">相关游戏</h2>
            <button v-if="video.aiConfigured" class="secondary" :disabled="identifying" @click="identifyGame">
              {{ identifying ? '正在识别…' : video.gameMatch ? '重新识别' : '识别游戏' }}
            </button>
          </div>
          <p v-if="identificationError" class="notice error" role="alert">{{ identificationError }}</p>
          <template v-if="video.gameMatch?.game">
            <p class="game-name">{{ video.gameMatch.game }}</p>
            <nav v-if="platformLinks.length" class="platform-links" aria-label="游戏商品详情页">
              <a v-for="platform in platformLinks" :key="platform.name" class="secondary detail-link" :href="platform.url" target="_blank" rel="noopener noreferrer">{{ platform.name }} ↗</a>
            </nav>
            <p v-else class="muted">暂无商品链接</p>
            <button class="secondary store-search" :aria-expanded="showStoreSearch" aria-controls="store-search-links" @click="showStoreSearch = !showStoreSearch">查询商店</button>
            <nav v-if="showStoreSearch" id="store-search-links" class="platform-links" aria-label="按游戏名称搜索商店">
              <a v-for="store in storeSearchLinks" :key="store.name" class="secondary detail-link" :href="store.url" target="_blank" rel="noopener noreferrer">{{ store.name }} ↗</a>
            </nav>
          </template>
          <p v-else-if="video.gameMatch" class="muted">无法仅凭标题判断游戏。</p>
          <p v-else-if="!video.aiConfigured" class="muted">配置 AI 服务后可识别游戏。</p>
        </section>
      </div>
      <NoteCard class="detail-note" label="视频备注" :note="video.note" :endpoint="`/api/creators/${uid}/videos/${encodeURIComponent(bvid)}/note`" />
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
.detail-note { grid-column: 1 / -1; }
.detail-content h1 { overflow-wrap: anywhere; }
.detail-metadata { display: flex; flex-wrap: wrap; gap: 14px 30px; margin: 20px 0 26px; }
.detail-metadata div { min-width: 70px; }
.detail-metadata dt { color: var(--muted); font-size: 13px; }
.detail-metadata dd { margin: 4px 0 0; overflow-wrap: anywhere; }
.description { border-top: 1px solid var(--line); padding-top: 17px; }
.description h2 { margin-bottom: 9px; font-size: 18px; }
.description p { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.65; }
.game-section { margin-top: 24px; border-top: 1px solid var(--line); padding-top: 17px; }
.game-heading { display: flex; align-items: center; flex-wrap: wrap; justify-content: space-between; gap: 10px; margin-bottom: 10px; }
.game-heading h2 { font-size: 18px; }
.game-name { font-weight: 650; overflow-wrap: anywhere; }
.platform-links { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
.store-search { margin-top: 10px; }
@media (max-width: 760px) {
  .detail-layout { grid-template-columns: minmax(0, 1fr); }
}
</style>
