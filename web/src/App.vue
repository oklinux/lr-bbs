<script setup>
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ui } from './state'

const route = useRoute()
const router = useRouter()
const q = ref('')

const section = computed(() => {
  const p = route.path
  if (p.startsWith('/forum')) return 'forum'
  if (p.startsWith('/blog')) return 'blog'
  if (p.startsWith('/wiki')) return 'wiki'
  if (p.startsWith('/me') || p.startsWith('/login')) return 'me'
  return 'home'
})

function goSearch() {
  if (!q.value.trim()) return
  router.push('/search?q=' + encodeURIComponent(q.value.trim()))
}

const tabs = [
  { key: 'home', label: '首页', ico: '◎', to: '/' },
  { key: 'forum', label: '论坛', ico: '▤', to: '/forum' },
  { key: 'blog', label: '博客', ico: '✎', to: '/blog' },
  { key: 'wiki', label: 'Wiki', ico: '❏', to: '/wiki' },
  { key: 'me', label: '我的', ico: '◍', to: '/me' }
]
</script>

<template>
  <div class="app">
    <header class="top">
      <div class="top-inner">
        <router-link to="/" class="brand">Linux人<span>社区</span></router-link>
        <div class="top-links">
          <input
            v-model="q"
            class="input"
            style="width: 118px; min-height: 34px; padding: 5px 10px; font-size: 13px"
            placeholder="搜索"
            @keyup.enter="goSearch"
          />
          <router-link v-if="ui.user" to="/me" class="chip">{{ ui.user.username }}</router-link>
          <router-link v-else to="/login" class="chip">登录</router-link>
        </div>
      </div>
    </header>

    <main class="main">
      <router-view />
    </main>

    <nav class="nav">
      <div class="nav-inner">
        <router-link
          v-for="t in tabs"
          :key="t.key"
          :to="t.to"
          class="nav-item"
          :class="{ active: section === t.key }"
        >
          <span class="ico">{{ t.ico }}</span>
          <span>{{ t.label }}</span>
        </router-link>
      </div>
    </nav>
  </div>
</template>
