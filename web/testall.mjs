// 全功能回归：认证、论坛、博客、Wiki、权限、附件、后台、静态与边界。
// 只调 HTTP 接口，不依赖浏览器；跑完会清掉自己建的内容、分类、域名。
const BASE = process.env.BASE || 'http://127.0.0.1:8087'
const STAMP = Date.now().toString(36).slice(-6)
const rows = []
let pass = 0
let fail = 0

function ok(name, cond, extra = '') {
  rows.push({ name, ok: !!cond, extra })
  cond ? pass++ : fail++
  console.log(`${cond ? 'PASS' : 'FAIL'} ${name}${extra ? ' · ' + extra : ''}`)
}

class Sess {
  constructor() { this.jar = new Map(); this.csrf = '' }
  cookie() { return [...this.jar].map(([k, v]) => `${k}=${v}`).join('; ') }
  save(res) {
    for (const c of res.headers.getSetCookie ? res.headers.getSetCookie() : []) {
      const [pair] = c.split(';')
      const i = pair.indexOf('=')
      const k = pair.slice(0, i).trim()
      const v = pair.slice(i + 1).trim()
      if (v === '' || /Max-Age=0/i.test(c)) this.jar.delete(k)
      else this.jar.set(k, v)
    }
  }
  async req(method, path, body, opts = {}) {
    const headers = { ...(opts.headers || {}) }
    if (this.jar.size) headers['Cookie'] = this.cookie()
    if (body !== undefined && !(body instanceof FormData)) headers['Content-Type'] = 'application/json'
    if (method !== 'GET' && this.csrf) headers['X-CSRF'] = this.csrf
    const res = await fetch(BASE + path, {
      method, headers, redirect: 'manual',
      body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body)
    })
    this.save(res)
    const text = await res.text()
    let json = null
    try { json = JSON.parse(text) } catch {}
    return { status: res.status, text, json, headers: res.headers }
  }
  async login(username, password) {
    const r = await this.req('POST', '/api/auth/login', { username, password })
    if (r.json && r.json.csrf) this.csrf = r.json.csrf
    return r
  }
  async logout() { await this.req('POST', '/api/auth/logout'); this.csrf = '' }
}

const anon = new Sess()
const admin = new Sess()
const editor = new Sess()
const member = new Sess()
const created = { contents: [], categories: [], domains: [] }

try {
  // ---------- A 认证 ----------
  let r = await anon.req('GET', '/api/health')
  ok('健康检查', r.status === 200 && r.json && r.json.ok === true, r.json && r.json.site)

  r = await anon.req('GET', '/api/auth/me')
  ok('未登录 me 无用户', r.status === 200 && !(r.json && r.json.user), `status=${r.status}`)

  r = await anon.login('admin', 'wrong-pass')
  ok('错误密码被拒', r.status === 401, `status=${r.status}`)

  r = await admin.login('admin', 'admin123')
  ok('admin 登录', r.status === 200 && !!admin.csrf, `status=${r.status}`)

  // 未带 CSRF 的写请求
  const noCsrf = await fetch(BASE + '/api/reply', {
    method: 'POST', headers: { 'Content-Type': 'application/json', Cookie: admin.cookie() },
    body: JSON.stringify({ content_id: 1, body: 'x' })
  })
  ok('缺 CSRF 头被拒', noCsrf.status === 403, `status=${noCsrf.status}`)

  const uname = 't' + STAMP
  const reg = new Sess()
  r = await reg.req('POST', '/api/auth/register', { username: uname, password: 'test1234', email: uname + '@example.com' })
  ok('注册新用户', r.status === 200, `status=${r.status} ${(r.json && (r.json.msg || r.json.error)) || ''}`)

  r = await member.login(uname, 'test1234')
  ok('新用户登录', r.status === 200 && !!member.csrf, `status=${r.status}`)

  r = await reg.req('POST', '/api/auth/register', { username: uname, password: 'test1234', email: 'x' + uname + '@example.com' })
  ok('重复用户名被拒', r.status === 400, `status=${r.status}`)

  r = await editor.login('editor', 'editor123')
  ok('editor 登录', r.status === 200 && !!editor.csrf)

  const tmp = new Sess()
  await tmp.login(uname, 'test1234')
  await tmp.logout()
  r = await tmp.req('GET', '/api/auth/me')
  ok('登出后会话失效', r.status === 200 && !(r.json && r.json.user), `status=${r.status}`)

  // ---------- B 论坛 ----------
  r = await anon.req('GET', '/api/categories')
  ok('分类列表', r.status === 200 && Array.isArray(r.json && r.json.categories) && r.json.categories.length > 0,
    `${(r.json && r.json.categories || []).length} 个`)

  r = await anon.req('GET', '/api/content?type=forum')
  ok('论坛列表', r.status === 200 && Array.isArray(r.json && r.json.items))

  const title = `回归主题 ${STAMP}`
  r = await admin.req('POST', '/api/content', {
    type: 'forum', category_id: 1, title,
    body: '[b]粗体[/b]\n[code=go]fmt.Println(1)[/code]\n<script>alert(1)</script>',
    format: 'bbcode'
  })
  const postID = r.json && r.json.id
  ok('发论坛主题', r.status === 200 && !!postID, `id=${postID}`)
  if (postID) created.contents.push(postID)

  r = await anon.req('GET', '/api/content/' + postID)
  const html = (r.json && r.json.content && r.json.content.body_html) || ''
  ok('详情渲染 BBCode', html.includes('<strong>') && html.includes('<pre'), html.slice(0, 48))
  ok('正文里的 script 被转义', html.includes('&lt;script&gt;') && !html.includes('<script>alert'))

  r = await admin.req('POST', '/api/reply', { content_id: postID, body: '回归回复 ' + STAMP })
  ok('发回复', r.status === 200, `status=${r.status}`)
  r = await anon.req('GET', '/api/content/' + postID)
  ok('回复出现在详情', JSON.stringify(r.json).includes('回归回复 ' + STAMP))

  r = await admin.req('PUT', '/api/content/' + postID, {
    type: 'forum', category_id: 1, title: title + '（改）', body: '[b]改过的正文[/b]', format: 'bbcode'
  })
  ok('编辑自己的帖子', r.status === 200, `status=${r.status}`)
  r = await anon.req('GET', '/api/content/' + postID)
  ok('编辑生效', ((r.json.content || {}).title || '').includes('（改）'))

  r = await anon.req('GET', '/api/search?q=' + encodeURIComponent('改过的正文'))
  ok('搜索命中新帖', r.status === 200 && JSON.stringify(r.json).includes(String(postID)))

  r = await anon.req('GET', '/api/content?type=forum&page=2')
  ok('列表翻页', r.status === 200)

  r = await anon.req('GET', '/api/feed')
  ok('RSS 输出', r.status === 200 && (r.text.includes('<rss') || r.text.includes('<feed')))

  r = await anon.req('GET', '/api/stats')
  ok('统计接口字段齐全', r.status === 200 && r.json.stats && ['blog', 'forum', 'wiki', 'user', 'reply', 'max_upload_mb'].every((k) => k in r.json.stats))

  // ---------- C 权限 ----------
  r = await member.req('POST', '/api/content', { type: 'blog', title: 'member 建博客', body: 'x' })
  ok('member 建博客被拒', r.status === 403, `status=${r.status}`)

  r = await member.req('POST', '/api/content', { type: 'wiki', title: 'member 建 wiki', body: 'x' })
  ok('member 建 wiki 被拒', r.status === 403, `status=${r.status}`)

  r = await anon.req('POST', '/api/content', { type: 'forum', title: '匿名发帖', body: 'x' })
  ok('未登录发帖被拒', r.status === 401, `status=${r.status}`)

  r = await member.req('DELETE', '/api/admin/content/' + postID)
  ok('member 调后台删除被拒', r.status === 403, `status=${r.status}`)

  r = await member.req('GET', '/api/admin/overview')
  ok('member 进后台被拒', r.status === 403, `status=${r.status}`)

  // ---------- D 博客 / Wiki ----------
  r = await editor.req('POST', '/api/content', { type: 'blog', title: '回归博客 ' + STAMP, body: '## 小标题\n\n正文一段。' })
  const blogID = r.json && r.json.id
  const blogSlug = r.json && r.json.slug
  ok('editor 发博客', r.status === 200 && !!blogID, `id=${blogID} slug=${blogSlug}`)
  if (blogID) created.contents.push(blogID)
  r = await anon.req('GET', '/api/page?type=blog&slug=' + blogSlug)
  ok('博客能按 slug 打开', r.status === 200 && JSON.stringify(r.json).includes('回归博客'))

  r = await admin.req('POST', '/api/content', { type: 'wiki', title: '回归页面 ' + STAMP, body: '第一版\n\n[[File:abc1234567890abc.png|示意图]]' })
  const wikiID = r.json && r.json.id
  const wikiSlug = r.json && r.json.slug
  ok('开发者建 wiki', r.status === 200 && !!wikiID, `id=${wikiID} slug=${wikiSlug}`)
  if (wikiID) created.contents.push(wikiID)

  r = await anon.req('GET', '/api/page?type=wiki&slug=' + wikiSlug)
  const wikiHTML = (r.json && r.json.content && r.json.content.body_html) || ''
  ok('wiki 的 [[File:]] 渲染成图', wikiHTML.includes('<img') && wikiHTML.includes('/uploads/abc1234567890abc.png'), wikiHTML.slice(0, 60))

  r = await admin.req('PUT', '/api/content/' + wikiID, { type: 'wiki', title: '回归页面 ' + STAMP, body: '第二版\n\n改了一段。', comment: '回归测试' })
  ok('wiki 保存新版', r.status === 200)
  r = await anon.req('GET', '/api/revision?content_id=' + wikiID)
  const revs = (r.json && r.json.revisions) || []
  ok('wiki 历史里有新版本', revs.length >= 2, `${revs.length} 个版本`)

  r = await admin.req('POST', '/api/revision/rollback', { content_id: wikiID, rev_no: 1 })
  ok('wiki 回滚接口可用', r.status === 200, `status=${r.status}`)

  // ---------- E 附件 ----------
  const png = Buffer.from('89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c4890000000d4944415478da63f8cfc0f01f00050001ff5b0d0d0a0000000049454e44ae426082', 'hex')
  let fd = new FormData()
  fd.append('file', new Blob([png], { type: 'image/png' }), 't.png')
  r = await admin.req('POST', '/api/upload', fd)
  const tmpURL = r.json && r.json.url
  ok('上传图片进 tmp', r.status === 200 && /^\/uploads\/tmp\/[0-9a-f]{16}\.png$/.test(tmpURL || ''), tmpURL)

  fd = new FormData()
  fd.append('file', new Blob([Buffer.from('MZ')], { type: 'application/octet-stream' }), 'bad.exe')
  r = await admin.req('POST', '/api/upload', fd)
  ok('拒绝 .exe', r.status === 400, `status=${r.status}`)

  fd = new FormData()
  fd.append('file', new Blob([Buffer.alloc(3 * 1024 * 1024)], { type: 'image/png' }), 'big.png')
  r = await admin.req('POST', '/api/upload', fd)
  ok('超 2MB 被拒', r.status === 400, `status=${r.status} ${(r.json && r.json.error) || ''}`)

  r = await admin.req('POST', '/api/content', { type: 'forum', category_id: 1, title: '附件归位 ' + STAMP, body: `看图[img]${tmpURL}[/img]`, format: 'bbcode' })
  const attID = r.json && r.json.id
  if (attID) created.contents.push(attID)
  r = await anon.req('GET', '/api/content/' + attID)
  const attBody = (r.json.content || {}).body || ''
  ok('正文地址改成帖子目录', attBody.includes(`/uploads/${attID}/`), attBody.slice(0, 60))
  const finalURL = (/\/uploads\/\d+\/[0-9a-f]{16}\.png/.exec(attBody) || [])[0]
  r = await anon.req('GET', finalURL)
  ok('归位后的图能访问', r.status === 200, `${finalURL} → ${r.status}`)
  r = await anon.req('GET', tmpURL)
  ok('旧 tmp 地址已失效', r.status === 404, `status=${r.status}`)

  r = await anon.req('GET', '/uploads/11/..%2f..%2fsession.key')
  ok('编码穿越被拒', r.status === 404, `status=${r.status}`)

  // ---------- F 后台 ----------
  r = await admin.req('GET', '/api/admin/overview')
  ok('后台概览', r.status === 200, `status=${r.status}`)
  r = await admin.req('GET', '/api/admin/content')
  ok('后台内容列表', r.status === 200)
  r = await admin.req('GET', '/api/admin/users')
  ok('后台用户列表', r.status === 200)
  r = await admin.req('GET', '/api/admin/groups')
  ok('后台分组列表', r.status === 200)
  r = await admin.req('GET', '/api/admin/mail')
  ok('后台邮件设置', r.status === 200)

  r = await admin.req('POST', '/api/admin/categories', { type: 'forum', name: '回归分类' + STAMP })
  const catID = r.json && r.json.id
  ok('后台建分类', r.status === 200 && !!catID, `id=${catID}`)
  if (catID) created.categories.push(catID)
  r = await admin.req('PUT', '/api/admin/categories/' + catID, { type: 'forum', name: '回归分类' + STAMP })
  ok('后台改分类', r.status === 200)
  if (catID) {
    r = await admin.req('DELETE', '/api/admin/categories/' + catID)
    ok('后台删分类', r.status === 200, `status=${r.status}`)
    if (r.status === 200) created.categories = created.categories.filter((x) => x !== catID)
  }

  r = await admin.req('GET', '/api/admin/domains')
  const before = ((r.json && r.json.domains) || []).map((d) => d.host).sort().join(',')
  r = await admin.req('POST', '/api/admin/domains', { host: 'test-' + STAMP + '.example.com', note: '回归' })
  const domID = r.json && r.json.id
  ok('后台加域名', r.status === 200 && !!domID, `id=${domID}`)
  if (domID) {
    created.domains.push(domID)
    r = await admin.req('POST', `/api/admin/domains/${domID}/primary`)
    ok('设为主域名', r.status === 200, `status=${r.status}`)
    r = await admin.req('DELETE', '/api/admin/domains/' + domID)
    ok('删除测试域名', r.status === 200)
    if (r.status === 200) created.domains = created.domains.filter((x) => x !== domID)
  }
  r = await admin.req('GET', '/api/admin/domains')
  const after = ((r.json && r.json.domains) || []).map((d) => d.host).sort().join(',')
  ok('域名列表回到原状', before === after, `${before || '(空)'} → ${after || '(空)'}`)

  r = await admin.req('POST', `/api/admin/content/${attID}/status`, { status: 'deleted' })
  ok('后台隐藏内容', r.status === 200, `status=${r.status}`)
  r = await anon.req('GET', '/api/content/' + attID)
  ok('隐藏后前台看不到', r.status === 404 || r.status === 403, `status=${r.status}`)
  r = await admin.req('POST', `/api/admin/content/${attID}/status`, { status: 'published' })
  ok('恢复发布', r.status === 200)

  r = await admin.req('POST', `/api/admin/content/${postID}/pin`, { is_pinned: true })
  ok('后台置顶接口', r.status === 200, `status=${r.status}`)

  // ---------- G 站点与边界 ----------
  r = await anon.req('GET', '/')
  ok('首页可访问', r.status === 200 && r.text.includes('<div id="app"'), `status=${r.status}`)
  r = await anon.req('GET', '/forum/t/' + postID)
  ok('SPA 深链回退', r.status === 200 && r.text.includes('<div id="app"'))
  r = await anon.req('GET', '/api/not-exist')
  ok('未知接口 404', r.status === 404, `status=${r.status}`)
  r = await anon.req('GET', '/uploads/tmp/0000000000000000.png')
  ok('不存在的附件 404', r.status === 404)
} catch (e) {
  ok('脚本异常', false, e.message)
}

// ---------- 清理 ----------
for (const id of created.contents) {
  const r = await admin.req('DELETE', '/api/admin/content/' + id)
  if (r.status !== 200) console.log(`  清理内容 ${id} 失败: ${r.status}`)
}
for (const id of created.categories) await admin.req('DELETE', '/api/admin/categories/' + id)
for (const id of created.domains) await admin.req('DELETE', '/api/admin/domains/' + id)

console.log(`\n合计 ${pass + fail} 项，通过 ${pass}，失败 ${fail}`)
process.exit(fail ? 1 : 0)
