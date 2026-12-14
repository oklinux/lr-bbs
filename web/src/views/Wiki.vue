<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, fmtTime } from '../api'
import { canWrite, ready, ui } from '../state'

const route = useRoute()
const router = useRouter()
const pages = ref([])
const c = ref(null)
const err = ref('')
const slug = computed(() => route.params.slug || '')

async function load() {
  err.value = ''
  try {
    if (!slug.value) {
      const d = await api.list({ type: 'wiki', size: 60 })
      pages.value = d.items
      c.value = null
      return
    }
    const det = await api.page('wiki', slug.value)
    c.value = det.content
  } catch (e) {
    err.value = e.message
  }
}

onMounted(load)
watch(() => route.fullPath, load)
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link to="/wiki" class="btn">全部页面</router-link>
      <router-link v-if="canWrite('wiki')" to="/new/wiki" class="btn primary">新建页面</router-link>
      <router-link v-if="c && canWrite('wiki')" :to="'/edit/wiki/' + c.id" class="btn">编辑</router-link>
      <router-link v-if="c" :to="'/wiki/' + c.slug + '/history'" class="btn">历史</router-link>
      <span v-if="ui.user && !canWrite('wiki')" class="row-sub">Wiki 编辑只对开发者组开放</span>
    </div>

    <p v-if="err" class="err">{{ err }}</p>

    <template v-if="!slug">
      <div class="section-head"><h2>页面（{{ pages.length }}）</h2></div>
      <div class="card list">
        <router-link v-for="p in pages" :key="p.id" :to="'/wiki/' + p.slug" class="row">
          <div class="row-main">
            <div class="row-title">{{ p.title }}</div>
            <div class="row-sub"><span>更新于 {{ fmtTime(p.updated_at) }}</span></div>
          </div>
        </router-link>
        <div v-if="!pages.length" class="empty">还没有页面</div>
      </div>
    </template>

    <template v-if="c">
      <h1 class="article-title">{{ c.title }}</h1>
      <div class="article-meta">
        <span>{{ c.author_name }}</span>
        <span>更新于 {{ fmtTime(c.updated_at) }}</span>
      </div>
      <div class="card" style="padding: 16px">
        <div class="prose" v-html="c.body_html"></div>
      </div>
    </template>
  </div>
</template>
