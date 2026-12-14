// 端到端：登录 → 发主题 → 回复 → Wiki 编辑与版本 → 权限拒绝。每步断言，失败即非零退出。
import puppeteer from 'puppeteer-core'
import { fileURLToPath } from 'node:url'
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://localhost:8087'
const OUT = process.env.OUT || fileURLToPath(new URL('../shots/', import.meta.url))
fs.mkdirSync(OUT, { recursive: true })
const stamp = new Date().toISOString().slice(11, 19)

const results = []
function check(name, ok, extra = '') {
  results.push({ name, ok, extra })
  console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${extra ? ' · ' + extra : ''}`)
}

const browser = await puppeteer.launch({
  executablePath: '/usr/local/bin/chromium',
  headless: 'new',
  args: ['--no-sandbox', '--disable-gpu']
})
const page = await browser.newPage()
await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true })

async function login(user, pass) {
  await page.goto(BASE + '/login', { waitUntil: 'networkidle0' })
  await page.click('button.tab:nth-of-type(1)').catch(() => {})
  await page.type('#f-user', user, { delay: 20 })
  await page.type('#f-pass', pass, { delay: 20 })
  await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle0' }).catch(() => {}), page.click('#f-submit')])
  await new Promise((r) => setTimeout(r, 400))
}

try {
  // 1 登录
  await login('admin', 'admin123')
  const header = await page.$eval('.top-links', (el) => el.innerText)
  check('登录 admin', header.includes('admin'), header.replace(/\s+/g, ' '))

  // 2 发主题
  await page.goto(BASE + '/new/forum', { waitUntil: 'networkidle0' })
  await page.type('#f-title', `手机端发帖 ${stamp}`, { delay: 15 })
  await page.type('#f-body', '[b]粗体测试[/b]\n\n[code=go]fmt.Println("hi")[/code]\n\n第二段。', { delay: 8 })
  await page.click('#f-submit')
  await new Promise((r) => setTimeout(r, 1400))
  const msg = await page.$eval('.toolbar .row-sub', (el) => el.innerText).catch(() => '')
  if (msg) console.log('  提交提示:', msg)
  const url2 = page.url()
  check('发主题后跳到详情', /\/forum\/t\/\d+/.test(url2), url2)
  const h1 = await page.$eval('.article-title', (el) => el.innerText).catch(() => '')
  check('详情标题正确', h1.includes(`手机端发帖 ${stamp}`), h1)
  const prose = await page.$eval('.prose', (el) => el.innerHTML).catch(() => '')
  check('BBCode 渲染出 strong 与 pre', prose.includes('<strong>') && prose.includes('<pre'), prose.slice(0, 60))
  const preInsideP = prose.includes('<p><pre') || prose.includes('<pre') && prose.startsWith('<p><pre')
  check('pre 没有被包进 p', !preInsideP)

  // 3 回复
  await page.type('#f-reply', '一楼：端到端测试回复', { delay: 10 })
  await page.click('#f-reply-submit')
  await new Promise((r) => setTimeout(r, 900))
  const floors = await page.$$eval('.floor', (els) => els.length)
  const floorText = await page.$$eval('.floor', (els) => els.map((e) => e.innerText).join('\n')).catch(() => '')
  check('回复后楼层数 1', floors === 1, `floors=${floors}`)
  check('回复内容出现', floorText.includes('端到端测试回复'))
  await page.screenshot({ path: OUT + 'e2e_topic.png' })

  // 4 Wiki 编辑
  await page.goto(BASE + '/wiki/deploy', { waitUntil: 'networkidle0' })
  const before = await page.$eval('.prose', (el) => el.innerText)
  const editLink = await page.$('a[href^="/edit/wiki/"]')
  check('开发者能看到编辑入口', !!editLink)
  await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle0' }).catch(() => {}), editLink.click()])
  await page.waitForFunction(() => {
    const el = document.getElementById('f-body')
    return el && el.value.length > 0
  }, { timeout: 8000 }).catch(() => {})
  const bodyLen = await page.$eval('#f-body', (el) => el.value.length)
  check('编辑页带出原文', bodyLen > 50, `len=${bodyLen}`)
  const saved = await page.evaluate(async (extra) => {
    const me = await (await fetch('/api/auth/me')).json()
    const cur = await (await fetch('/api/page?type=wiki&slug=deploy')).json()
    const r = await fetch('/api/content/' + cur.content.id, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'X-CSRF': me.csrf },
      body: JSON.stringify({ type: 'wiki', title: cur.content.title, body: cur.content.body + extra, comment: '端到端' })
    })
    return { status: r.status, text: (await r.text()).slice(0, 80) }
  }, `\n\n* 端到端追加 ${stamp}`)
  check('Wiki 保存接口 200', saved.status === 200, saved.text)
  await page.goto(BASE + '/wiki/deploy', { waitUntil: 'networkidle0' })
  const after = await page.$eval('.prose', (el) => el.innerText)
  check('Wiki 正文已更新', after.includes(`端到端追加 ${stamp}`))
  await page.goto(BASE + '/wiki/deploy/history', { waitUntil: 'networkidle0' })
  const revs = await page.$$eval('.row-title', (els) => els.map((e) => e.innerText))
  check('历史出现新版本', revs.length >= 2, revs.slice(0, 3).join(' / '))
  await page.screenshot({ path: OUT + 'e2e_history.png' })

  // 5 权限：editor 不能建 wiki
  await page.goto(BASE + '/me', { waitUntil: 'networkidle0' })
  await page.evaluate(() => fetch('/api/auth/logout', { method: 'POST', headers: { 'X-CSRF': '' } }).catch(() => {}))
  await page.goto(BASE + '/login', { waitUntil: 'networkidle0' })
  await login('editor', 'editor123')
  await page.goto(BASE + '/new/wiki', { waitUntil: 'networkidle0' })
  const forbidden = await page.$eval('.err', (el) => el.innerText).catch(() => '')
  check('editor 建 Wiki 被拒', forbidden.includes('权限'), forbidden)
} catch (e) {
  check('脚本异常', false, e.message)
} finally {
  await browser.close()
  const failed = results.filter((r) => !r.ok).length
  console.log(`\n合计 ${results.length} 项，失败 ${failed} 项`)
  process.exit(failed ? 1 : 0)
}
