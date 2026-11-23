import { createApp } from 'vue'
import App from './App.vue'
import CollectionPage from './CollectionPage.vue'
import './style.css'

const collection = window.location.pathname.match(/^\/collections\/([1-9]\d*)$/)
createApp(collection ? CollectionPage : App, collection ? { id: collection[1] } : null).mount('#app')
