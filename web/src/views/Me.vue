<script setup>
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { refreshMe, ui } from '../state'

const router = useRouter()
const msg = ref('')
const file = ref(null)
const uploadUrl = ref('')

const groupTitle = computed(() => (ui.group ? ui.group.title : '访客'))

async function logout() {
  try {
    await api.logout()
  } catch (e) {
    msg.value = e.message
  }
  await refreshMe()
  router.push('/')
}

async function doUpload() {
  if (!file.value) return
  try {
    const d = await api.upload(file.value)
    uploadUrl.value = d.url
    msg.value = '已上传：' + d.url
    file.value = null
  } catch (e) {
    msg.value = e.message
  }
}
</script>

<template>
  <div>
    <div class="card" style="padding: 16px" v-if="ui.user">
      <div class="floor" style="border: none; padding: 0">
        <div class="avatar">{{ ui.user.username.slice(0, 1) }}</div>
        <div class="floor-body">
          <div class="floor-head"><b>{{ ui.user.username }}</b><span class="badge ok">{{ groupTitle }}</span></div>
          <div class="row-sub">
            <span v-if="ui.group && ui.group.wiki_writable">可编辑 Wiki</span>
            <span v-if="ui.group && ui.group.blog_writable">可发布博客</span>
            <span>{{ ui.user.email || '未填邮箱' }}</span>
          </div>
        </div>
      </div>
      <div class="toolbar" style="margin: 14px 0 0">
        <router-link to="/new/forum" class="btn">发主题</router-link>
        <router-link v-if="ui.group && ui.group.blog_writable" to="/new/blog" class="btn">写文章</router-link>
        <router-link v-if="ui.group && ui.group.wiki_writable" to="/new/wiki" class="btn">建页面</router-link>
        <router-link v-if="ui.group && ui.group.is_staff" to="/admin" class="btn primary">后台</router-link>
        <button class="btn danger" @click="logout">退出</button>
      </div>
    </div>

    <div class="card" style="padding: 16px" v-else>
      <p style="margin: 0 0 10px">还没有登录</p>
      <router-link to="/login" class="btn primary">去登录</router-link>
    </div>

    <div class="section-head"><h2>上传附件</h2></div>
    <div class="card" style="padding: 14px">
      <input type="file" @change="file = $event.target.files[0]" />
      <div class="toolbar" style="margin: 10px 0 0">
        <button class="btn" :disabled="!file" @click="doUpload">上传</button>
        <span class="row-sub">{{ msg }}</span>
      </div>
      <p v-if="uploadUrl" class="row-sub" style="word-break: break-all">链接：{{ uploadUrl }}</p>
    </div>
  </div>
</template>
