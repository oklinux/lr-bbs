<script setup>
import { onMounted, ref } from 'vue'
import { api, fmtTime } from '../api'

const forum = ref([])
const blog = ref([])
const wiki = ref([])
const stats = ref({})
const err = ref('')

onMounted(async () => {
  try {
    const [f, b, w, s] = await Promise.all([
      api.list({ type: 'forum', size: 6 }),
      api.list({ type: 'blog', size: 5 }),
      api.list({ type: 'wiki', size: 5 }),
      api.stats()
    ])
    forum.value = f.items
    blog.value = b.items
    wiki.value = w.items
    stats.value = s.stats || {}
  } catch (e) {
    err.value = e.message
  }
})
</script>

<template>
  <div>
    <section class="hero">
      <h1>一个进程，三种内容</h1>
      <p>
        论坛、博客、Wiki 共用一套内容模型与权限。主题 {{ stats.forum || 0 }} ·
        文章 {{ stats.blog || 0 }} · 页面 {{ stats.wiki || 0 }} · 回复 {{ stats.reply || 0 }}
      </p>
    </section>

    <p v-if="err" class="err">{{ err }}</p>

    <div class="section-head">
      <h2>最新主题</h2>
      <router-link to="/forum">全部</router-link>
    </div>
    <div class="card list">
      <router-link v-for="it in forum" :key="it.id" :to="'/forum/t/' + it.id" class="row">
        <div class="row-main">
          <div class="row-title">
            <span v-if="it.is_pinned" class="badge pin">置顶</span>
            {{ it.title }}
          </div>
          <div class="row-sub">
            <span>{{ it.author_name || '匿名' }}</span>
            <span>{{ fmtTime(it.last_reply_at || it.created_at) }}</span>
            <span>{{ it.reply_count }} 回复</span>
          </div>
        </div>
      </router-link>
      <div v-if="!forum.length" class="empty">还没有主题</div>
    </div>

    <div class="section-head">
      <h2>最新文章</h2>
      <router-link to="/blog">全部</router-link>
    </div>
    <div class="card list">
      <router-link v-for="it in blog" :key="it.id" :to="'/blog/' + it.slug" class="row">
        <div class="row-main">
          <div class="row-title">{{ it.title }}</div>
          <div class="row-sub">
            <span>{{ it.author_name || '匿名' }}</span>
            <span>{{ fmtTime(it.created_at) }}</span>
            <span v-if="it.tags">{{ it.tags }}</span>
          </div>
        </div>
      </router-link>
      <div v-if="!blog.length" class="empty">还没有文章</div>
    </div>

    <div class="section-head">
      <h2>最近改动</h2>
      <router-link to="/wiki">全部</router-link>
    </div>
    <div class="card list">
      <router-link v-for="it in wiki" :key="it.id" :to="'/wiki/' + it.slug" class="row">
        <div class="row-main">
          <div class="row-title">{{ it.title }}</div>
          <div class="row-sub"><span>{{ fmtTime(it.updated_at) }}</span></div>
        </div>
      </router-link>
      <div v-if="!wiki.length" class="empty">还没有页面</div>
    </div>
  </div>
</template>
