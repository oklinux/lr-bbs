<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, fmtTime } from '../api'
import { ui } from '../state'

const route = useRoute()
const c = ref(null)
const err = ref('')

const isAuthor = computed(() => c.value && ui.user && c.value.author_id === ui.user.id)

async function load() {
  err.value = ''
  try {
    const d = await api.page('blog', route.params.slug)
    c.value = d.content
  } catch (e) {
    err.value = e.message
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link to="/blog" class="btn">返回博客</router-link>
      <router-link v-if="isAuthor || (ui.group && ui.group.is_staff)" :to="'/edit/blog/' + (c ? c.id : '')" class="btn">编辑</router-link>
    </div>
    <p v-if="err" class="err">{{ err }}</p>

    <template v-if="c">
      <h1 class="article-title">{{ c.title }}</h1>
      <div class="article-meta">
        <span>{{ c.author_name }}</span>
        <span>{{ fmtTime(c.created_at) }}</span>
        <span v-if="c.tags">{{ c.tags }}</span>
      </div>
      <div class="card" style="padding: 16px">
        <div class="prose" v-html="c.body_html"></div>
      </div>
    </template>
  </div>
</template>
