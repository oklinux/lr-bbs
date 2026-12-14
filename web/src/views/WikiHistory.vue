<script setup>
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, fmtTime } from '../api'
import { canWrite, ui } from '../state'

const route = useRoute()
const revs = ref([])
const c = ref(null)
const err = ref('')
const msg = ref('')

async function load() {
  err.value = ''
  try {
    const det = await api.page('wiki', route.params.slug)
    c.value = det.content
    revs.value = det.revisions || []
  } catch (e) {
    err.value = e.message
  }
}

async function rollback(no) {
  if (!confirm('回滚到 r' + no + '？')) return
  try {
    await api.rollback(c.value.id, no)
    msg.value = '已回滚到 r' + no
    await load()
  } catch (e) {
    msg.value = e.message
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="toolbar">
      <router-link v-if="c" :to="'/wiki/' + c.slug" class="btn">返回页面</router-link>
      <span v-if="msg" class="row-sub">{{ msg }}</span>
    </div>

    <p v-if="err" class="err">{{ err }}</p>

    <template v-if="c">
      <h1 class="article-title">{{ c.title }} · 历史</h1>
      <div class="card list">
        <div v-for="r in revs" :key="r.id" class="row">
          <div class="row-main">
            <div class="row-title">r{{ r.rev_no }} · {{ r.comment || '编辑' }}</div>
            <div class="row-sub">
              <span>{{ r.editor || '未知' }}</span>
              <span>{{ fmtTime(r.created_at) }}</span>
            </div>
          </div>
          <button v-if="canWrite('wiki')" class="btn" @click="rollback(r.rev_no)">回滚</button>
        </div>
        <div v-if="!revs.length" class="empty">还没有版本</div>
      </div>
      <p v-if="ui.user && !canWrite('wiki')" class="row-sub" style="margin-top: 10px">回滚只对开发者组开放</p>
    </template>
  </div>
</template>
