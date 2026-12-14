<script setup>
import { onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, fmtTime } from '../api'
import { canWrite, ui } from '../state'

const route = useRoute()
const router = useRouter()
const cats = ref([])
const items = ref([])
const total = ref(0)
const page = ref(1)
const size = 20
const err = ref('')
const activeSlug = ref('')

async function load() {
  err.value = ''
  activeSlug.value = (route.params.slug || '')
  try {
    const c = await api.categories('forum')
    cats.value = c.categories
    const d = await api.list({ type: 'forum', page: page.value, size, ...(activeSlug.value ? { cat: activeSlug.value } : {}) })
    items.value = d.items
    total.value = d.total
  } catch (e) {
    err.value = e.message
  }
}

function pick(slug) {
  page.value = 1
  router.push(slug ? '/forum/' + slug : '/forum')
}

onMounted(load)
watch(() => route.fullPath, () => { page.value = 1; load() })
watch(page, load)

function prev() { if (page.value > 1) page.value-- }
function next() { if (page.value * size < total.value) page.value++ }
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link v-if="canWrite('forum')" to="/new/forum" class="btn primary">发主题</router-link>
      <span v-else-if="!ui.user" class="row-sub">登录后可发帖</span>
    </div>

    <div class="tabs">
      <button class="tab" :class="{ active: !activeSlug }" @click="pick('')">全部</button>
      <button
        v-for="c in cats"
        :key="c.id"
        class="tab"
        :class="{ active: activeSlug === c.slug }"
        @click="pick(c.slug)"
      >
        {{ c.name }}
      </button>
    </div>

    <p v-if="err" class="err">{{ err }}</p>

    <div class="card list">
      <router-link v-for="it in items" :key="it.id" :to="'/forum/t/' + it.id" class="row">
        <div class="row-main">
          <div class="row-title">
            <span v-if="it.is_pinned" class="badge pin">置顶</span>
            {{ it.title }}
          </div>
          <div class="row-sub">
            <span>{{ it.author_name || '匿名' }}</span>
            <span>{{ fmtTime(it.last_reply_at || it.created_at) }}</span>
            <span>{{ it.reply_count }} 回复</span>
            <span>{{ it.view_count }} 浏览</span>
          </div>
        </div>
      </router-link>
      <div v-if="!items.length && !err" class="empty">这个版块还没有主题</div>
    </div>

    <div class="pager" v-if="total > size">
      <button class="btn" :disabled="page <= 1" @click="prev">上一页</button>
      <span class="row-sub">{{ page }} / {{ Math.ceil(total / size) }}</span>
      <button class="btn" :disabled="page * size >= total" @click="next">下一页</button>
    </div>
  </div>
</template>
