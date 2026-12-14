// 用 puppeteer-core 驱动本机 chromium，按真机视口截图，并输出横向溢出诊断。
import puppeteer from 'puppeteer-core'
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://localhost:8087'
const OUT = process.env.OUT || '../shots'

const pages = process.argv.slice(2).length
  ? process.argv.slice(2).map((s) => {
      const i = s.indexOf(':')
      return { name: s.slice(0, i), path: s.slice(i + 1) }
    })
  : [
      { name: 'home', path: '/' },
      { name: 'forum', path: '/forum' },
      { name: 'topic', path: '/forum/t/3' },
      { name: 'blog', path: '/blog' },
      { name: 'post', path: '/blog/%E4%B8%BA%E4%BB%80%E4%B9%88%E8%BF%99%E4%B8%AA%E7%AB%99%E7%94%A8-sqlite' },
      { name: 'wiki', path: '/wiki/home' },
      { name: 'wiki-list', path: '/wiki' },
      { name: 'history', path: '/wiki/deploy/history' },
      { name: 'search', path: '/search?q=SQLite' },
      { name: 'login', path: '/login' },
      { name: 'edit', path: '/new/forum' },
      { name: 'me', path: '/me' }
    ]

const browser = await puppeteer.launch({
  executablePath: '/usr/local/bin/chromium',
  headless: 'new',
  args: ['--no-sandbox', '--disable-gpu', '--font-render-hinting=none']
})

const page = await browser.newPage()
await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true })
fs.mkdirSync(OUT, { recursive: true })

for (const p of pages) {
  await page.goto(BASE + p.path, { waitUntil: 'networkidle0', timeout: 20000 })
  await new Promise((r) => setTimeout(r, 250))
  const diag = await page.evaluate(() => {
    const vw = document.documentElement.clientWidth
    const sw = document.documentElement.scrollWidth
    const offenders = []
    for (const el of document.querySelectorAll('*')) {
      const r = el.getBoundingClientRect()
      if (r.width > vw + 1) {
        offenders.push(`${el.tagName.toLowerCase()}.${el.className || ''} w=${Math.round(r.width)}`)
      }
    }
    const tabs = document.querySelectorAll('.nav-item').length
    return { vw, sw, offenders: offenders.slice(0, 6), tabs }
  })
  console.log(`${p.name} vw=${diag.vw} scrollW=${diag.sw} tabs=${diag.tabs} 超宽元素=${diag.offenders.join(' | ') || '无'}`)
  await page.screenshot({ path: `${OUT}/m_${p.name}.png` })
}

await browser.close()
