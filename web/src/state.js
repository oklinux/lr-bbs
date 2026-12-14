import { reactive } from 'vue'
import { api, setCsrf } from './api'

export const ui = reactive({
  user: null,
  group: null,
  ready: false
})

export async function refreshMe() {
  try {
    const d = await api.me()
    ui.user = d.user
    ui.group = d.group
    setCsrf(d.csrf || '')
  } catch (e) {
    ui.user = null
  } finally {
    ui.ready = true
  }
}

export function applySession(d) {
  ui.user = d.user
  ui.group = d.group || null
  setCsrf(d.csrf || '')
}

export const ready = refreshMe()

export function canWrite(type) {
  if (!ui.user) return false
  if (type === 'wiki') return !!(ui.group && ui.group.wiki_writable)
  if (type === 'blog') return !!(ui.group && ui.group.blog_writable)
  return true
}
