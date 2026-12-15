let csrf = ''

export function setCsrf(v) { csrf = v || '' }
export function getCsrf() { return csrf }

async function req(path, opts = {}) {
  const headers = { ...(opts.headers || {}) }
  if (opts.body && typeof opts.body !== 'string' && !(opts.body instanceof FormData)) {
    opts.body = JSON.stringify(opts.body)
    headers['Content-Type'] = 'application/json'
  }
  if (csrf) headers['X-CSRF'] = csrf
  const r = await fetch(path, { ...opts, headers, credentials: 'same-origin' })
  const ct = r.headers.get('content-type') || ''
  const data = ct.includes('json') ? await r.json() : await r.text()
  if (!r.ok) throw new Error((data && data.error) || '请求失败 ' + r.status)
  return data
}

export const api = {
  me: () => req('/api/auth/me'),
  login: (username, password) => req('/api/auth/login', { method: 'POST', body: { username, password } }),
  register: (username, email, password) => req('/api/auth/register', { method: 'POST', body: { username, email, password } }),
  logout: () => req('/api/auth/logout', { method: 'POST', body: {} }),
  activate: (token) => req('/api/auth/activate?token=' + encodeURIComponent(token)),
  forgot: (email) => req('/api/auth/forgot', { method: 'POST', body: { email } }),
  reset: (token, password) => req('/api/auth/reset', { method: 'POST', body: { token, password } }),
  resendActivation: (email) => req('/api/auth/resend-activation', { method: 'POST', body: { email } }),

  categories: (type) => req('/api/categories' + (type ? '?type=' + type : '')),
  list: (params) => req('/api/content?' + new URLSearchParams(params).toString()),
  get: (id) => req('/api/content/' + id),
  page: (type, slug) => req('/api/page?type=' + type + '&slug=' + encodeURIComponent(slug)),
  create: (body) => req('/api/content', { method: 'POST', body }),
  update: (id, body) => req('/api/content/' + id, { method: 'PUT', body }),
  remove: (id) => req('/api/content/' + id, { method: 'DELETE' }),

  replies: (cid) => req('/api/reply?content_id=' + cid),
  reply: (content_id, body) => req('/api/reply', { method: 'POST', body: { content_id, body } }),

  revisions: (cid) => req('/api/revision?content_id=' + cid),
  rollback: (content_id, rev_no) => req('/api/revision/rollback', { method: 'POST', body: { content_id, rev_no } }),

  search: (q) => req('/api/search?q=' + encodeURIComponent(q)),
  stats: () => req('/api/stats'),
  // cid 有值时后端直接落到该帖目录，没有就先放 tmp，发帖时再归位
  upload: (file, cid) => {
    const fd = new FormData()
    fd.append('file', file)
    if (cid) fd.append('cid', String(cid))
    return req('/api/upload', { method: 'POST', body: fd })
  },
  feedUrl: '/api/feed',

  // 后台。服务端按 groups.is_staff 拦，前端只是不显示入口
  adminOverview: () => req('/api/admin/overview'),
  adminContent: (p) => req('/api/admin/content?' + new URLSearchParams(Object.fromEntries(Object.entries(p).filter(([, v]) => v !== '' && v != null))).toString()),
  adminSetStatus: (id, status) => req('/api/admin/content/' + id + '/status', { method: 'POST', body: { status } }),
  adminPin: (id, is_pinned) => req('/api/admin/content/' + id + '/pin', { method: 'POST', body: { is_pinned } }),
  adminPurge: (id) => req('/api/admin/content/' + id, { method: 'DELETE' }),
  adminUsers: (p) => req('/api/admin/users?' + new URLSearchParams(Object.fromEntries(Object.entries(p).filter(([, v]) => v !== '' && v != null))).toString()),
  adminUpdateUser: (id, body) => req('/api/admin/users/' + id, { method: 'POST', body }),
  adminCategories: () => req('/api/admin/categories'),
  adminCreateCategory: (body) => req('/api/admin/categories', { method: 'POST', body }),
  adminUpdateCategory: (id, body) => req('/api/admin/categories/' + id, { method: 'PUT', body }),
  adminDeleteCategory: (id) => req('/api/admin/categories/' + id, { method: 'DELETE' }),
  adminGroups: () => req('/api/admin/groups'),
  adminMail: () => req('/api/admin/mail'),
  adminMailTest: (to) => req('/api/admin/mail/test', { method: 'POST', body: { to } }),
  adminVerifyEmail: (id) => req('/api/admin/users/' + id + '/verify-email', { method: 'POST', body: {} }),
  adminDomains: () => req('/api/admin/domains'),
  adminCreateDomain: (body) => req('/api/admin/domains', { method: 'POST', body }),
  adminSetPrimary: (id) => req('/api/admin/domains/' + id + '/primary', { method: 'POST', body: {} }),
  adminDeleteDomain: (id) => req('/api/admin/domains/' + id, { method: 'DELETE' })
}

export function plain(text, n = 90) {
  if (!text) return ''
  let t = String(text)
    .replace(/\r/g, '')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/^#{1,6}\s*/gm, '')
    .replace(/^\s*[-*+]\s+/gm, '')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*_`~>]/g, '')
    .replace(/\[\/?[a-z]+[^\]]*\]/gi, '')
    .replace(/\s+/g, ' ')
    .trim()
  return t.length > n ? t.slice(0, n) + '…' : t
}

export function fmtTime(ts) {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  const now = Date.now()
  const diff = (now - d.getTime()) / 1000
  if (diff < 60) return '刚刚'
  if (diff < 3600) return Math.floor(diff / 60) + ' 分钟前'
  if (diff < 86400) return Math.floor(diff / 3600) + ' 小时前'
  if (diff < 86400 * 7) return Math.floor(diff / 86400) + ' 天前'
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
