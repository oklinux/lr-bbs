<script setup>
import { onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, fmtTime, plain } from '../api'
import { canWrite, ui } from '../state'

const route = useRoute()
const cats = ref([])
const items = ref([])
const total = ref(0)
const page = ref(1)
const size = 20
const activeCat = ref('')
const err = ref('')

async function load() {
  err.value = ''
  try {
    const c = await api.categories('blog')
    cats.value = c.categories
    const d = await api.list({ type: 'blog', page: page.value, size, ...(activeCat.value ? { cat: activeCat.value } : {}) })
    items.value = d.items
    total.value = d.total
  } catch (e) {
    err.value = e.message
  }
}

function pick(slug) {
  activeCat.value = slug
  page.value = 1
  load()
}

onMounted(load)
watch(page, load)
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link v-if="canWrite('blog')" to="/new/blog" class="btn primary">写文章</router-link>
      <a class="btn" :href="'/api/feed'" target="_blank" rel="noopener">RSS</a>
      <span v-if="ui.user && !canWrite('blog')" class="row-sub">博客发文只对编辑组开放</span>
    </div>

    <div class="tabs">
      <button class="tab" :class="{ active: !activeCat }" @click="pick('')">全部</button>
      <button v-for="c in cats" :key="c.id" class="tab" :class="{ active: activeCat === c.slug }" @click="pick(c.slug)">
        {{ c.name }}
      </button>
    </div>

    <p v-if="err" class="err">{{ err }}</p>

    <div class="card list">
      <router-link v-for="it in items" :key="it.id" :to="'/blog/' + it.slug" class="row">
        <div class="row-main">
          <div class="row-title">{{ it.title }}</div>
          <div class="row-excerpt">{{ plain(it.body, 80) }}</div>
          <div class="row-sub">
            <span>{{ it.author_name || '匿名' }}</span>
            <span>{{ fmtTime(it.created_at) }}</span>
            <span v-if="it.tags">{{ it.tags }}</span>
          </div>
        </div>
      </router-link>
      <div v-if="!items.length && !err" class="empty">还没有文章</div>
    </div>

    <div class="pager" v-if="total > size">
      <button class="btn" :disabled="page <= 1" @click="page--">上一页</button>
      <span class="row-sub">{{ page }} / {{ Math.ceil(total / size) }}</span>
      <button class="btn" :disabled="page * size >= total" @click="page++">下一页</button>
    </div>
  </div>
</template>
