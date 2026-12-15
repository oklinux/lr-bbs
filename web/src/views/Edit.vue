<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { canWrite, ready, ui } from '../state'

const route = useRoute()
const router = useRouter()
const type = computed(() => route.params.type || 'forum')
const editId = computed(() => route.params.id || '')

const title = ref('')
const body = ref('')
const slug = ref('')
const tags = ref('')
const cat = ref(0)
const cats = ref([])
const status = ref('published')
const busy = ref(false)
const uploading = ref(false)
const fileInput = ref(null)
const maxMB = ref(2)
const msg = ref('')
const err = ref('')
const needLogin = ref(false)
const loading = ref(true)

const tips = {
  forum: '支持 [b] [i] [url] [img] [quote] [code] [list][*] 这些 BBCode',
  blog: 'Markdown：## 小标题、- 列表、**粗体**、```代码```',
  wiki: 'wikitext：== 标题 ==、\'\'\'粗体\'\'\'、[[页面|显示文字]]、* 列表'
}

// pickFile 打开系统选文件框；选完直接上传并插到正文里。
// 三种正文格式各插各的标记：forum 用 [img]，blog 用 markdown，wiki 用 [[File:]]。
function pickFile() {
  if (fileInput.value) fileInput.value.click()
}

async function onFile(e) {
  const f = e.target.files && e.target.files[0]
  if (!f) return
  uploading.value = true
  msg.value = ''
  try {
    const d = await api.upload(f)
    const isImg = /^image\//.test(f.type)
    let snippet
    if (isImg) {
      if (type.value === 'forum') snippet = '[img]' + d.url + '[/img]'
      else if (type.value === 'blog') snippet = '![' + f.name + '](' + d.url + ')'
      else snippet = '[[File:' + d.url.split('/').pop() + '|' + f.name + ']]'
    } else {
      if (type.value === 'forum') snippet = '[url=' + d.url + ']' + f.name + '[/url]'
      else if (type.value === 'blog') snippet = '[' + f.name + '](' + d.url + ')'
      else snippet = '[[File:' + d.url.split('/').pop() + '|' + f.name + ']]'
    }
    const ta = document.getElementById('f-body')
    if (ta) {
      const at = ta.selectionStart || body.value.length
      const before = body.value.slice(0, at)
      const after = body.value.slice(at)
      const pad = before && !before.endsWith('\n') ? '\n' : ''
      body.value = before + pad + snippet + '\n' + after
    } else {
      body.value = body.value + '\n' + snippet + '\n'
    }
    msg.value = '已插入：' + d.url
  } catch (err) {
    msg.value = '上传失败：' + err.message
  } finally {
    uploading.value = false
    e.target.value = ''
  }
}

async function load() {
  await ready
  try {
    await loadForm()
  } finally {
    loading.value = false
  }
}

async function loadForm() {
  if (!ui.user) {
    needLogin.value = true
    err.value = '请先登录，登录后再发帖'
    return
  }
  if (!canWrite(type.value)) {
    err.value = '当前账号没有这个入口的发文权限'
    return
  }
  try {
    const c = await api.categories(type.value)
    cats.value = c.categories
    if (cats.value.length) cat.value = cats.value[0].id
    if (editId.value) {
      const det = await api.get(editId.value)
      const it = det.content
      title.value = it.title
      body.value = it.body
      slug.value = it.slug
      tags.value = it.tags
      cat.value = it.category_id
      status.value = it.status
    }
  } catch (e) {
    err.value = e.message
  }
}

async function submit() {
  busy.value = true
  msg.value = ''
  try {
    if (editId.value) {
      await api.update(editId.value, { type: type.value, title: title.value, body: body.value, slug: slug.value, tags: tags.value, category_id: cat.value, status: status.value, comment: '网页编辑' })
      msg.value = '已保存'
      const det = await api.get(editId.value)
      const it = det.content
      if (type.value === 'forum') router.push('/forum/t/' + it.id)
      else if (type.value === 'blog') router.push('/blog/' + it.slug)
      else router.push('/wiki/' + it.slug)
    } else {
      const r = await api.create({ type: type.value, title: title.value, body: body.value, slug: slug.value, tags: tags.value, category_id: cat.value, status: status.value })
      if (type.value === 'forum') router.push('/forum/t/' + r.id)
      else if (type.value === 'blog') router.push('/blog/' + (r.slug || ''))
      else router.push('/wiki/' + (r.slug || ''))
    }
  } catch (e) {
    msg.value = e.message
  } finally {
    busy.value = false
  }
}

onMounted(async () => {
  // 上限以后端配置为准，前端不写死数字
  api.stats().then((d) => {
    const v = d && d.stats && d.stats.max_upload_mb
    if (v) maxMB.value = v
  }).catch(() => {})
  load()
})
</script>

<template>
  <div>
    <div class="toolbar">
      <button class="btn" @click="router.back()">返回</button>
      <span class="row-sub">{{ tips[type] }}</span>
    </div>

    <div v-if="err" class="card" style="padding: 14px">
      <p class="err" style="margin: 0 0 10px">{{ err }}</p>
      <router-link v-if="needLogin" to="/login" class="btn primary">去登录</router-link>
    </div>

    <div v-if="loading && !err" class="card empty">正在读取…</div>

    <div class="card" style="padding: 14px" v-else-if="!err">
      <div class="field">
        <label class="label">标题</label>
        <input id="f-title" v-model="title" class="input" placeholder="写个标题" maxlength="120" />
      </div>

      <div class="field" v-if="type !== 'forum'">
        <label class="label">路径（留空自动生成）</label>
        <input v-model="slug" class="input" placeholder="my-page" />
      </div>

      <div class="field" v-if="type === 'blog'">
        <label class="label">标签（逗号分隔）</label>
        <input v-model="tags" class="input" placeholder="go,sqlite" />
      </div>

      <div class="field">
        <label class="label">分类</label>
        <select id="f-cat" v-model="cat" class="select">
          <option v-for="c in cats" :key="c.id" :value="c.id">{{ c.name }}</option>
        </select>
      </div>

      <div class="field">
        <label class="label">正文</label>
        <textarea id="f-body" v-model="body" class="textarea" :placeholder="tips[type]"></textarea>
        <div class="toolbar" style="margin: 8px 0 0">
          <button class="btn" :disabled="uploading" @click="pickFile">{{ uploading ? '上传中…' : '插入图片 / 附件' }}</button>
          <span class="row-sub">png jpg gif webp pdf zip txt md，最大 {{ maxMB }}MB</span>
        </div>
        <input ref="fileInput" id="f-file" type="file" style="display: none"
               accept=".png,.jpg,.jpeg,.gif,.webp,.pdf,.zip,.txt,.md" @change="onFile" />
      </div>

      <div class="field">
        <label class="label">状态</label>
        <select v-model="status" class="select">
          <option value="published">发布</option>
          <option value="draft">草稿</option>
        </select>
      </div>

      <div class="toolbar" style="margin-bottom: 0">
        <button id="f-submit" class="btn primary" :disabled="busy" @click="submit">{{ editId ? '保存' : '发布' }}</button>
        <span class="row-sub">{{ msg }}</span>
      </div>
    </div>
  </div>
</template>
