<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { refreshMe, ui } from '../state'

const tab = ref('overview')
const msg = ref('')
const err = ref('')

const ov = ref(null)
const items = ref([])
const total = ref(0)
const page = ref(1)
const q = ref('')
const fType = ref('')
const fStatus = ref('')

const users = ref([])
const uTotal = ref(0)
const uq = ref('')

const cats = ref([])
const groups = ref([])
const doms = ref([])
const domPrimary = ref('')
const domTLS = ref('off')
const nHost = ref('')
const nNote = ref('')
const mailInfo = ref(null)
const testTo = ref('')
const nType = ref('forum')
const nName = ref('')
const nParent = ref(0)

const isStaff = computed(() => !!(ui.group && ui.group.is_staff))
const typeName = { forum: '论坛', blog: '博客', wiki: 'Wiki', novel: '小说' }
const statusName = { published: '已发布', pending: '待审', draft: '草稿', deleted: '已删除' }

function say(t) { msg.value = t; err.value = ''; setTimeout(() => { if (msg.value === t) msg.value = '' }, 2500) }
function bad(e) { err.value = e.message || String(e); msg.value = '' }

async function loadOverview() {
  try { ov.value = await api.adminOverview() } catch (e) { bad(e) }
}

async function loadContent() {
  try {
    const d = await api.adminContent({ type: fType.value, status: fStatus.value, q: q.value, page: page.value })
    items.value = d.items || []
    total.value = d.total
  } catch (e) { bad(e) }
}

async function loadUsers() {
  try {
    const d = await api.adminUsers({ q: uq.value, page: 1 })
    users.value = d.items || []
    uTotal.value = d.total
  } catch (e) { bad(e) }
}

async function loadCats() {
  try { const d = await api.adminCategories(); cats.value = d.items || [] } catch (e) { bad(e) }
}

async function loadMail() {
  try { mailInfo.value = await api.adminMail() } catch (e) { bad(e) }
}

async function sendTest() {
  if (!testTo.value.trim()) return
  try {
    const d = await api.adminMailTest(testTo.value.trim())
    say(d.msg || '已发出'); await loadMail()
  } catch (e) { bad(e) }
}

async function verifyEmail(u) {
  try { await api.adminVerifyEmail(u.id); say(u.username + ' 已标记为已验证'); await loadUsers() } catch (e) { bad(e) }
}

async function loadDomains() {
  try {
    const d = await api.adminDomains()
    doms.value = d.items || []
    domPrimary.value = d.primary || ''
    domTLS.value = d.tls || 'off'
  } catch (e) { bad(e) }
}

async function addDomain() {
  const h = nHost.value.trim()
  if (!h) return
  try {
    await api.adminCreateDomain({ host: h, note: nNote.value.trim() })
    nHost.value = ''; nNote.value = ''
    say('已登记域名'); await loadDomains()
  } catch (e) { bad(e) }
}
async function setPrimary(d) {
  try { await api.adminSetPrimary(d.id); say(d.host + ' 设为主域名'); await loadDomains() } catch (e) { bad(e) }
}
async function delDomain(d) {
  if (!confirm('删除域名 ' + d.host + '？删掉之后用它访问会被 301 到主域名')) return
  try { await api.adminDeleteDomain(d.id); say('已删除'); await loadDomains() } catch (e) { bad(e) }
}

// 组列表要在用户页之前就有，否则改组下拉是空的
async function loadGroups() {
  try { const g = await api.adminGroups(); groups.value = g.items || [] } catch (e) { bad(e) }
}

async function setStatus(it, status) {
  try { await api.adminSetStatus(it.id, status); say('已改为' + statusName[status]); await loadContent(); await loadOverview() } catch (e) { bad(e) }
}
async function togglePin(it) {
  try { await api.adminPin(it.id, !it.is_pinned); await loadContent() } catch (e) { bad(e) }
}
async function purge(it) {
  if (!confirm('彻底删除《' + it.title + '》？回复和版本会一起清掉，不能恢复')) return
  try { await api.adminPurge(it.id); say('已彻底删除'); await loadContent(); await loadOverview() } catch (e) { bad(e) }
}
async function setUserGroup(u, gid) {
  const id = Number(gid)
  if (!id) return
  try { await api.adminUpdateUser(u.id, { group_id: id }); say(u.username + ' 已改组'); await loadUsers() } catch (e) { bad(e) }
}
async function toggleBan(u) {
  const next = u.status === 'banned' ? 'active' : 'banned'
  if (next === 'banned' && !confirm('封停 ' + u.username + '？其登录会话会立刻失效')) return
  try { await api.adminUpdateUser(u.id, { status: next }); say(u.username + ' → ' + next); await loadUsers() } catch (e) { bad(e) }
}
async function addCat() {
  if (!nName.value.trim()) return
  try {
    await api.adminCreateCategory({ type: nType.value, name: nName.value.trim(), parent_id: Number(nParent.value) || 0 })
    nName.value = ''; say('已新建分类'); await loadCats()
  } catch (e) { bad(e) }
}
async function renameCat(c) {
  const name = prompt('新名称', c.name)
  if (!name || !name.trim()) return
  try { await api.adminUpdateCategory(c.id, { name: name.trim(), parent_id: c.parent_id, sort_no: c.sort_no, description: c.description }); await loadCats() } catch (e) { bad(e) }
}
async function delCat(c) {
  if (!confirm('删除分类「' + c.name + '」？')) return
  try { await api.adminDeleteCategory(c.id); say('已删除'); await loadCats() } catch (e) { bad(e) }
}
function goPage(n) { if (n < 1 || (n - 1) * 30 >= total.value) return; page.value = n; loadContent() }

onMounted(async () => {
  if (!ui.user) await refreshMe()
  if (!isStaff.value) return
  await loadGroups(); await loadDomains(); await loadMail(); await loadOverview(); await loadContent()
})

function switchTab(t) {
  tab.value = t
  if (t === 'content') loadContent()
  if (t === 'users') { loadGroups(); loadUsers() }
  if (t === 'cats') loadCats()
  if (t === 'domains') loadDomains()
  if (t === 'mail') loadMail()
  if (t === 'overview') loadOverview()
}
</script>

<template>
  <div v-if="!isStaff" class="card" style="padding: 20px">
    <p style="margin: 0">后台只对管理员组开放。</p>
  </div>

  <div v-else>
    <div class="tabs">
      <button :class="['chip', tab === 'overview' ? 'primary' : '']" @click="switchTab('overview')">概览</button>
      <button :class="['chip', tab === 'content' ? 'primary' : '']" @click="switchTab('content')">内容</button>
      <button :class="['chip', tab === 'users' ? 'primary' : '']" @click="switchTab('users')">用户</button>
      <button :class="['chip', tab === 'cats' ? 'primary' : '']" @click="switchTab('cats')">版块</button>
      <button :class="['chip', tab === 'domains' ? 'primary' : '']" @click="switchTab('domains')">域名</button>
      <button :class="['chip', tab === 'mail' ? 'primary' : '']" @click="switchTab('mail')">邮件</button>
    </div>

    <div v-if="msg" class="toast ok">{{ msg }}</div>
    <div v-if="err" class="err">{{ err }}</div>

    <!-- 概览 -->
    <div v-if="tab === 'overview' && ov">
      <div class="card" style="padding: 16px">
        <div class="toolbar" style="margin: 0">
          <span class="badge">内容 {{ ov.total }}</span>
          <span class="badge warn">待审 {{ ov.pending }}</span>
          <span class="badge">用户 {{ ov.users }}</span>
          <span class="badge">回复 {{ ov.replies }}</span>
          <span class="badge" v-if="ov.deleted">已删 {{ ov.deleted }}</span>
        </div>
      </div>
      <div class="card" style="padding: 16px; margin-top: 12px">
        <div class="section-head">各类型发布情况</div>
        <div class="list">
          <div class="row" v-for="(v, k) in ov.by_type" :key="k">
            <div class="row-main">
              <div class="row-title">{{ typeName[k] || k }}</div>
              <div class="row-sub">
                <span>已发布 {{ v.published || 0 }}</span>
                <span v-if="v.pending">待审 {{ v.pending }}</span>
                <span v-if="v.draft">草稿 {{ v.draft }}</span>
                <span v-if="v.deleted">已删 {{ v.deleted }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 内容 -->
    <div v-if="tab === 'content'">
      <div class="card" style="padding: 12px">
        <div class="toolbar" style="margin: 0">
          <select class="input" v-model="fType" @change="page = 1; loadContent()">
            <option value="">全部类型</option>
            <option value="forum">论坛</option>
            <option value="blog">博客</option>
            <option value="wiki">Wiki</option>
          </select>
          <select class="input" v-model="fStatus" @change="page = 1; loadContent()">
            <option value="">未删除</option>
            <option value="pending">待审</option>
            <option value="published">已发布</option>
            <option value="draft">草稿</option>
            <option value="deleted">已删除</option>
          </select>
          <input class="input" v-model="q" placeholder="标题关键词" @keyup.enter="page = 1; loadContent()" />
          <button class="btn" @click="page = 1; loadContent()">查</button>
        </div>
      </div>
      <div class="card" style="margin-top: 12px">
        <div class="list">
          <div class="row" v-for="it in items" :key="it.id">
            <div class="row-main">
              <div class="row-title">
                <span class="badge" v-if="it.is_pinned">顶</span>
                {{ it.title }}
              </div>
              <div class="row-sub">
                <span>{{ typeName[it.type] || it.type }}</span>
                <span>{{ it.category || '未分类' }}</span>
                <span>{{ it.author || '—' }}</span>
                <span>{{ new Date(it.created_at * 1000).toLocaleDateString() }}</span>
                <span class="badge" :class="it.status === 'published' ? 'ok' : (it.status === 'pending' ? 'warn' : '')">
                  {{ statusName[it.status] || it.status }}
                </span>
              </div>
              <div class="toolbar" style="margin: 8px 0 0">
                <button class="btn" v-if="it.status !== 'published'" @click="setStatus(it, 'published')">通过</button>
                <button class="btn" v-if="it.status !== 'pending'" @click="setStatus(it, 'pending')">转待审</button>
                <button class="btn" v-if="it.status !== 'deleted'" @click="setStatus(it, 'deleted')">下架</button>
                <button class="btn" @click="togglePin(it)">{{ it.is_pinned ? '取消置顶' : '置顶' }}</button>
                <button class="btn danger" @click="purge(it)">彻底删除</button>
              </div>
            </div>
          </div>
          <div class="empty" v-if="!items.length">没有内容</div>
        </div>
        <div class="pager">
          <button class="btn" :disabled="page <= 1" @click="goPage(page - 1)">上一页</button>
          <span>{{ page }} / {{ Math.max(1, Math.ceil(total / 30)) }} · 共 {{ total }}</span>
          <button class="btn" :disabled="page * 30 >= total" @click="goPage(page + 1)">下一页</button>
        </div>
      </div>
    </div>

    <!-- 用户 -->
    <div v-if="tab === 'users'">
      <div class="card" style="padding: 12px">
        <div class="toolbar" style="margin: 0">
          <input class="input" v-model="uq" placeholder="用户名或邮箱" @keyup.enter="loadUsers()" />
          <button class="btn" @click="loadUsers()">查</button>
          <span class="row-sub">共 {{ uTotal }} 人</span>
        </div>
      </div>
      <div class="card" style="margin-top: 12px">
        <div class="list">
          <div class="row" v-for="u in users" :key="u.id">
            <div class="row-main">
              <div class="row-title">
                {{ u.username }}
                <span class="badge" v-if="u.status === 'banned'">已封停</span>
              </div>
              <div class="row-sub">
                <span>{{ u.email || '无邮箱' }}</span>
                <span>{{ u.group_title }}</span>
                <span>{{ new Date(u.created_at * 1000).toLocaleDateString() }}</span>
              </div>
              <div class="toolbar" style="margin: 8px 0 0">
                <select class="input" :value="u.group_id" @change="setUserGroup(u, $event.target.value)">
                  <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.title }}</option>
                </select>
                <button class="btn" :class="u.status === 'banned' ? '' : 'danger'" @click="toggleBan(u)">
                  {{ u.status === 'banned' ? '解封' : '封停' }}
                </button>
                <button class="btn" v-if="!u.email_verified && u.email" @click="verifyEmail(u)">标记已验证</button>
              </div>
            </div>
          </div>
          <div class="empty" v-if="!users.length">没有用户</div>
        </div>
      </div>
    </div>

    <!-- 邮件 -->
    <div v-if="tab === 'mail' && mailInfo">
      <div class="card" style="padding: 16px">
        <div class="toolbar" style="margin: 0 0 10px">
          <span class="badge" :class="mailInfo.enabled ? 'ok' : 'warn'">
            {{ mailInfo.enabled ? '发信已启用' : '发信未启用' }}
          </span>
          <span class="badge">{{ mailInfo.mode }}</span>
          <span class="badge" v-if="mailInfo.require_activation">注册需激活</span>
          <span class="badge warn" v-if="mailInfo.unverified">待验证 {{ mailInfo.unverified }} 人</span>
        </div>
        <div class="row-sub" style="margin-bottom: 10px">
          <span>{{ mailInfo.host || '未配置服务器' }}<template v-if="mailInfo.port">:{{ mailInfo.port }}</template></span>
          <span>{{ mailInfo.security }}</span>
          <span>{{ mailInfo.from || '未配置发件人' }}</span>
          <span v-if="mailInfo.has_pass">已设口令</span>
        </div>
        <div class="toolbar" style="margin: 0">
          <input class="input" v-model="testTo" placeholder="收件地址，测一下通不通" @keyup.enter="sendTest" />
          <button class="btn primary" @click="sendTest">发测试信</button>
        </div>
        <p class="row-sub" style="margin: 10px 0 0">
          配置写在 ofm.conf 的 mail_* 与 require_activation，改完重启生效；这里只做体检和试发。
        </p>
      </div>

      <div class="card" style="margin-top: 12px">
        <div class="section-head">最近 50 封</div>
        <div class="list">
          <div class="row" v-for="l in mailInfo.logs" :key="l.id">
            <div class="row-main">
              <div class="row-title">
                <span class="badge" :class="l.ok ? 'ok' : 'warn'">{{ l.ok ? '成功' : '失败' }}</span>
                {{ l.to }}
              </div>
              <div class="row-sub">
                <span>{{ l.subject }}</span>
                <span>{{ l.kind }}</span>
                <span>{{ new Date(l.created_at * 1000).toLocaleString() }}</span>
              </div>
              <div class="row-sub" v-if="!l.ok && l.err"><span class="err">{{ l.err }}</span></div>
            </div>
          </div>
          <div class="empty" v-if="!mailInfo.logs.length">还没有发过信</div>
        </div>
      </div>
    </div>

    <!-- 域名 -->
    <div v-if="tab === 'domains'">
      <div class="card" style="padding: 12px">
        <div class="row-sub" style="margin: 0 0 8px">
          当前主域名：<b>{{ domPrimary || '未设置' }}</b>
          <span class="badge" :class="domTLS === 'off' ? 'warn' : 'ok'">
            {{ domTLS === 'off' ? 'HTTPS 未开' : 'HTTPS 已开（' + domTLS + '）' }}
          </span>
        </div>
        <div class="toolbar" style="margin: 0">
          <input class="input" v-model="nHost" placeholder="子域名，例如 m.example.com" @keyup.enter="addDomain" />
          <input class="input" v-model="nNote" placeholder="备注（可选）" />
          <button class="btn primary" @click="addDomain">添加</button>
        </div>
        <div class="row-sub" style="margin: 8px 0 0">
          登记过的域名都能访问；没登记的会 301 到主域名。tls=auto 时只给这里登记过的域名签证书。
        </div>
      </div>
      <div class="card" style="margin-top: 12px">
        <div class="list">
          <div class="row" v-for="d in doms" :key="d.id">
            <div class="row-main">
              <div class="row-title">
                {{ d.host }}
                <span class="badge ok" v-if="d.is_primary">主域名</span>
              </div>
              <div class="row-sub">
                <span v-if="d.note">{{ d.note }}</span>
                <span>{{ new Date(d.created_at * 1000).toLocaleDateString() }}</span>
              </div>
              <div class="toolbar" style="margin: 8px 0 0">
                <button class="btn" v-if="!d.is_primary" @click="setPrimary(d)">设为主域名</button>
                <button class="btn danger" @click="delDomain(d)">删除</button>
              </div>
            </div>
          </div>
          <div class="empty" v-if="!doms.length">还没有登记域名，站点按 IP 或配置里的 domain 走</div>
        </div>
      </div>
    </div>

    <!-- 版块 -->
    <div v-if="tab === 'cats'">
      <div class="card" style="padding: 12px">
        <div class="toolbar" style="margin: 0">
          <select class="input" v-model="nType">
            <option value="forum">论坛版块</option>
            <option value="blog">博客分类</option>
            <option value="wiki">Wiki 分类</option>
          </select>
          <select class="input" v-model="nParent">
            <option :value="0">顶级</option>
            <option v-for="c in cats.filter(x => x.type === nType)" :key="c.id" :value="c.id">{{ c.name }}</option>
          </select>
          <input class="input" v-model="nName" placeholder="新分类名" @keyup.enter="addCat" />
          <button class="btn primary" @click="addCat">新建</button>
        </div>
      </div>
      <div class="card" style="margin-top: 12px">
        <div class="list">
          <div class="row" v-for="c in cats" :key="c.id">
            <div class="row-main">
              <div class="row-title">
                <span class="badge" v-if="c.parent_id">子</span>
                {{ c.name }}
              </div>
              <div class="row-sub">
                <span>{{ typeName[c.type] || c.type }}</span>
                <span>{{ c.slug }}</span>
                <span>{{ c.used }} 篇</span>
                <span v-if="c.parent_id">父 #{{ c.parent_id }}</span>
              </div>
              <div class="toolbar" style="margin: 8px 0 0">
                <button class="btn" @click="renameCat(c)">改名</button>
                <button class="btn danger" @click="delCat(c)">删除</button>
              </div>
            </div>
          </div>
          <div class="empty" v-if="!cats.length">没有分类</div>
        </div>
      </div>
    </div>
  </div>
</template>