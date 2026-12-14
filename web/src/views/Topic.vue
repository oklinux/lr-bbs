<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, fmtTime } from '../api'
import { ui } from '../state'

const route = useRoute()
const c = ref(null)
const replies = ref([])
const err = ref('')
const replyBody = ref('')
const busy = ref(false)
const msg = ref('')

const canReply = computed(() => !!ui.user)
const isAuthor = computed(() => c.value && ui.user && c.value.author_id === ui.user.id)

async function load() {
  err.value = ''
  try {
    const d = await api.get(route.params.id)
    c.value = d.content
    replies.value = d.replies || []
  } catch (e) {
    err.value = e.message
  }
}

async function submit() {
  if (!replyBody.value.trim()) return
  busy.value = true
  msg.value = ''
  try {
    await api.reply(c.value.id, replyBody.value)
    replyBody.value = ''
    await load()
    msg.value = '已回复'
  } catch (e) {
    msg.value = e.message
  } finally {
    busy.value = false
  }
}

async function del() {
  if (!confirm('删除这个主题？')) return
  try {
    await api.remove(c.value.id)
    location.href = '/forum'
  } catch (e) {
    msg.value = e.message
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link to="/forum" class="btn">返回列表</router-link>
      <router-link v-if="isAuthor || (ui.group && ui.group.is_staff)" :to="'/edit/forum/' + route.params.id" class="btn">编辑</router-link>
      <button v-if="isAuthor || (ui.group && ui.group.is_staff)" class="btn danger" @click="del">删除</button>
    </div>

    <p v-if="err" class="err">{{ err }}</p>

    <template v-if="c">
      <h1 class="article-title">{{ c.title }}</h1>
      <div class="article-meta">
        <span>{{ c.author_name }}</span>
        <span>{{ fmtTime(c.created_at) }}</span>
        <span>{{ c.reply_count }} 回复</span>
        <span v-if="c.is_pinned" class="badge pin">置顶</span>
        <span v-if="c.status === 'pending'" class="badge">待审核</span>
      </div>

      <div class="card" style="padding: 14px">
        <div class="prose" v-html="c.body_html"></div>
      </div>

      <div class="section-head">
        <h2>全部楼层（{{ replies.length }}）</h2>
      </div>
      <div class="card">
        <div v-for="r in replies" :key="r.id" class="floor">
          <div class="avatar">{{ (r.author || '匿').slice(0, 1) }}</div>
          <div class="floor-body">
            <div class="floor-head">
              <b>{{ r.author || '匿名' }}</b>
              <span>{{ fmtTime(r.created_at) }}</span>
              <span class="floor-no">#{{ r.position }}</span>
            </div>
            <div class="prose" v-html="r.body_html"></div>
          </div>
        </div>
        <div v-if="!replies.length" class="empty">还没有人回复</div>
      </div>

      <div class="section-head"><h2>回复</h2></div>
      <div v-if="canReply" class="card" style="padding: 12px">
        <textarea id="f-reply" v-model="replyBody" class="textarea" style="min-height: 110px" placeholder="说点什么……支持 [b]、[code]、[quote]"></textarea>
        <div class="toolbar" style="margin: 10px 0 0">
          <button id="f-reply-submit" class="btn primary" :disabled="busy" @click="submit">发表回复</button>
          <span class="row-sub">{{ msg }}</span>
        </div>
      </div>
      <div v-else class="card empty">
        <router-link to="/login" style="color: var(--accent)">登录</router-link> 后可回复
      </div>
    </template>
  </div>
</template>
