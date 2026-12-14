<script setup>
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, fmtTime } from '../api'

const route = useRoute()
const q = ref(route.query.q || '')
const items = ref([])
const total = ref(0)
const busy = ref(false)
const err = ref('')

async function run() {
  if (!q.value.trim()) return
  busy.value = true
  err.value = ''
  try {
    const d = await api.search(q.value.trim())
    items.value = d.items
    total.value = d.total
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}

function link(it) {
  if (it.type === 'forum') return '/forum/t/' + it.id
  if (it.type === 'wiki') return '/wiki/' + it.slug
  return '/blog/' + it.slug
}

onMounted(run)
</script>

<template>
  <div>
    <div class="toolbar">
      <input v-model="q" class="input" style="flex: 1; min-width: 140px" placeholder="搜标题和正文" @keyup.enter="run" />
      <button class="btn primary" :disabled="busy" @click="run">搜索</button>
    </div>

    <p v-if="err" class="err">{{ err }}</p>
    <div class="section-head" v-if="total"><h2>命中 {{ total }} 条</h2></div>

    <div class="card list">
      <router-link v-for="it in items" :key="it.id" :to="link(it)" class="row">
        <div class="row-main">
          <div class="row-title">{{ it.title }}</div>
          <div class="row-sub">
            <span class="badge">{{ it.type }}</span>
            <span>{{ it.author_name || '匿名' }}</span>
            <span>{{ fmtTime(it.created_at) }}</span>
          </div>
        </div>
      </router-link>
      <div v-if="!items.length && !err" class="empty">没有命中</div>
    </div>
  </div>
</template>
