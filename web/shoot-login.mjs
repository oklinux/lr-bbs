// 登录态截图：登录 admin 后截发帖页与我的页，用于核对手机端表单。
import puppeteer from 'puppeteer-core'
import { fileURLToPath } from 'node:url'
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://localhost:8087'
const OUT = process.env.OUT || fileURLToPath(new URL('../shots/', import.meta.url))
fs.mkdirSync(OUT, { recursive: true })

const browser = await puppeteer.launch({
  executablePath: '/usr/local/bin/chromium',
  headless: 'new',
  args: ['--no-sandbox', '--disable-gpu']
})
const page = await browser.newPage()
await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true })

await page.goto(BASE + '/login', { waitUntil: 'networkidle0' })
await page.type('#f-user', 'admin', { delay: 20 })
await page.type('#f-pass', 'admin123', { delay: 20 })
await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle0' }).catch(() => {}), page.click('#f-submit')])
await new Promise((r) => setTimeout(r, 400))

for (const [name, path] of [
  ['me', '/me'],
  ['new-forum', '/new/forum'],
  ['new-blog', '/new/blog']
]) {
  await page.goto(BASE + path, { waitUntil: 'networkidle0' })
  await new Promise((r) => setTimeout(r, 250))
  await page.screenshot({ path: OUT + 'l_' + name + '.png' })
  console.log('shot', name)
}
await browser.close()
