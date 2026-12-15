import puppeteer from 'puppeteer-core'
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://127.0.0.1:8090'
const OUT = '/tmp/impshots/'
fs.mkdirSync(OUT, { recursive: true })

const pages = [
  ['forum', '/forum'],
  ['topic-code', '/forum/t/1'],
  ['topic-xss', '/forum/t/7'],
  ['wiki-list', '/wiki'],
  ['wiki-page', '/wiki/' + encodeURIComponent('首页')],
  ['blog', '/blog'],
]

const b = await puppeteer.launch({
  executablePath: '/usr/local/bin/chromium', headless: 'new',
  args: ['--no-sandbox', '--disable-gpu']
})
for (const [name, path] of pages) {
  const p = await b.newPage()
  await p.setUserAgent('Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1')
  await p.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true })
  const errs = []
  p.on('pageerror', e => errs.push(e.message))
  await p.goto(BASE + path, { waitUntil: 'networkidle0', timeout: 20000 })
  await new Promise(r => setTimeout(r, 250))
  const d = await p.evaluate(() => ({
    sw: document.documentElement.scrollWidth,
    vw: document.documentElement.clientWidth,
    h1: document.querySelector('h1')?.textContent.trim().slice(0, 30) || '',
    text: document.body.innerText.slice(0, 80).replace(/\n/g, ' | ')
  }))
  console.log(`${name.padEnd(12)} vw=${d.vw} scrollW=${d.sw} ${d.sw > d.vw ? '!!溢出' : 'ok'} | ${d.h1 || d.text}${errs.length ? ' | JS错误: ' + errs[0] : ''}`)
  await p.screenshot({ path: OUT + name + '.png', fullPage: false })
  await p.close()
}
await b.close()
