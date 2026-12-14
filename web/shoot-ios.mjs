// iPhone 视口 + 深色模式截图，专门看底部安全区与配色。
import puppeteer from 'puppeteer-core'
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://47.236.139.20'
const OUT = process.env.OUT || '/tmp/jkshots/'
fs.mkdirSync(OUT, { recursive: true })

const browser = await puppeteer.launch({
  executablePath: '/usr/local/bin/chromium',
  headless: 'new',
  args: ['--no-sandbox', '--disable-gpu']
})

const iPhoneUA = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1'

for (const scheme of ['light', 'dark']) {
  const page = await browser.newPage()
  await page.setUserAgent(iPhoneUA)
  await page.setViewport({ width: 375, height: 812, deviceScaleFactor: 3, isMobile: true, hasTouch: true })
  await page.emulateMediaFeatures([{ name: 'prefers-color-scheme', value: scheme }])
  for (const [name, path] of [['home', '/'], ['topic', '/forum/t/3'], ['blog', '/blog']]) {
    await page.goto(BASE + path, { waitUntil: 'networkidle0', timeout: 20000 })
    await new Promise((r) => setTimeout(r, 250))
    const diag = await page.evaluate(() => {
      const vw = document.documentElement.clientWidth
      const nav = document.querySelector('.nav')
      const r = nav.getBoundingClientRect()
      const cs = getComputedStyle(nav)
      return {
        vw,
        sw: document.documentElement.scrollWidth,
        navBottom: Math.round(window.innerHeight - r.bottom),
        navPos: cs.position,
        bodyBg: getComputedStyle(document.body).backgroundColor
      }
    })
    console.log(`${scheme}/${name} vw=${diag.vw} scrollW=${diag.sw} nav底距=${diag.navBottom} nav=${diag.navPos} bg=${diag.bodyBg}`)
    await page.screenshot({ path: `${OUT}i_${scheme}_${name}.png` })
  }
  await page.close()
}
await browser.close()