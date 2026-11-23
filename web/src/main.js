import { createApp } from 'vue'
import App from './App.vue'
import CollectionPage from './CollectionPage.vue'
import VideoPage from './VideoPage.vue'
import './style.css'

const collection = window.location.pathname.match(/^\/collections\/([1-9]\d*)$/)
const video = window.location.pathname.match(/^\/videos\/([1-9]\d*)\/([^/]+)$/)

if (collection) {
  createApp(CollectionPage, { id: collection[1] }).mount('#app')
} else if (video) {
  createApp(VideoPage, { uid: video[1], bvid: video[2] }).mount('#app')
} else {
  createApp(App).mount('#app')
}
