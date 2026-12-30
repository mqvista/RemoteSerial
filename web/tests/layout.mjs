// 布局检查：每页在宽、中、窄窗口与各语言下不横向溢出、不裁剪、不重叠。
// 先 `npm run build`。用本机的 Chrome 或 Edge；--shots <目录> 同时保存截图，--only <文字> 只看路径含该文字的页。
// --readme 重取 README 的配图。
import { spawn } from 'node:child_process'
import { existsSync } from 'node:fs'
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { start } from './mock.mjs'

const arg = (name) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : '')
const readme = process.argv.includes('--readme')
const shots = readme ? fileURLToPath(new URL('../../docs/images', import.meta.url)) : arg('--shots')
const only = arg('--only')
const scale = readme ? 2 : Number(arg('--scale') || 1)

const pages = ['/', '/serial/b1', '/serial/b3', '/serial/b4', '/serial/b1/recordings', '/serial/b1/settings', '/serial/b5', '/serial/b5/settings', '/serial/b6', '/serial/b6/settings', '/serial/new', '/forwards/f1a2', '/forwards/f3b4', '/forwards/new', '/usb/u1', '/usb/u2', '/usb/new', '/subnets/192.0.2.0_24', '/subnets/new', '/remotes/r1', '/remotes/r1/serial/b1', '/remotes/r1/serial/b1/settings', '/remotes/r2/serial/b1', '/remotes/r2', '/remotes/r1/settings', '/remotes/r2/settings', '/remotes/new', '/tailscale', '/tailscale/peers', '/tailscale/settings', '/tailcat', '/direct', '/access', '/settings', '/logs', '/about']
const freshPages = ['/', '/tailscale', '/tailcat', '/direct', '/access', '/logs']
const readmeShots = { '/': 'overview', '/serial/b1': 'serial', '/remotes/r1': 'remote' }
const scenes = readme ? [['demo', Object.keys(readmeShots)]] : [['full', pages], ['fresh', freshPages]]
const widths = readme ? [1280] : [1280, 900, 390]
const locales = readme ? ['zh-TW'] : ['en', 'zh-TW']
const groups = Object.keys(JSON.parse(await readFile(new URL('../../locales/en.json', import.meta.url), 'utf8')))

const candidates = [
  process.env.CHROME,
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
]
const chrome = candidates.find((p) => p && existsSync(p))
if (!chrome) {
  console.error('Chrome or Edge not found; set CHROME to its path')
  process.exit(2)
}

// 在页面里运行，返回发现的问题
function inspect(groups) {
  const out = []
  const name = (el) => (el.tagName.toLowerCase() + '.' + [...el.classList].join('.') + ' "' + (el.getAttribute('aria-label') || el.textContent.trim()).slice(0, 40) + '"')
  const visible = (el) => el.checkVisibility({ visibilityProperty: true }) && el.getClientRects().length > 0
  const scrolls = (el) => /auto|scroll/.test(getComputedStyle(el).overflowX)
  if (document.scrollingElement.scrollWidth > innerWidth) out.push('page is wider than the window')
  for (const el of document.querySelectorAll('main .view, main .split > *, dialog')) if (visible(el) && el.scrollWidth > el.clientWidth + 1) out.push('overflows sideways: ' + name(el))
  // 省略号只允许出现在带全文的地方；其余文字必须放得下
  // 单元格的内边距会掩盖放不下的几个像素，表头另按文字宽度量
  for (const th of document.querySelectorAll('main th')) {
    if (!visible(th) || !th.textContent) continue
    const range = document.createRange()
    range.selectNodeContents(th)
    const s = getComputedStyle(th)
    if (range.getBoundingClientRect().width > th.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) + 0.5) out.push('heading does not fit: ' + name(th))
  }
  for (const el of document.querySelectorAll('main *, nav *')) {
    if (!visible(el) || el.closest('.xterm') || el.scrollWidth <= el.clientWidth + 1 || !el.clientWidth) continue
    const s = getComputedStyle(el)
    if (s.display === 'inline' || scrolls(el)) continue
    const cut = s.overflowX !== 'visible'
    const full = el.title || el.closest('[title]') || el.matches('input,select,.more')
    if (el.matches('button:not(.more),th')) out.push('text does not fit: ' + name(el))
    else if (cut && !full) out.push('cut off without the full text: ' + name(el))
    else if (!cut && !el.querySelector(':scope > *')) out.push('text spills out: ' + name(el))
  }
  // 可点的东西不能互相盖住，也不能跑到窗口外
  const scrolledOut = (el) => {
    const box = el.closest('nav .tree')?.getBoundingClientRect(), r = el.getBoundingClientRect()
    return !!box && (r.bottom > box.bottom || r.top < box.top)
  }
  const hits = [...document.querySelectorAll('main :is(a,button,input,select), nav :is(a,button)')].filter((el) => visible(el) && !el.closest('.xterm') && !el.closest('.save') && !scrolledOut(el))
  const boxes = hits.map((el) => ({ el, r: el.getBoundingClientRect() }))
  for (const [i, a] of boxes.entries()) {
    if (a.el.closest('main') && (a.r.right > innerWidth + 1 || a.r.left < -1)) out.push('outside the window: ' + name(a.el))
    for (const b of boxes.slice(i + 1)) {
      if (a.el.contains(b.el) || b.el.contains(a.el) || a.el.closest('nav') !== b.el.closest('nav')) continue
      const w = Math.min(a.r.right, b.r.right) - Math.max(a.r.left, b.r.left)
      const h = Math.min(a.r.bottom, b.r.bottom) - Math.max(a.r.top, b.r.top)
      if (w > 1 && h > 1) out.push('overlap: ' + name(a.el) + ' and ' + name(b.el))
    }
  }
  // 同一列的文字左边对齐；前面有图标、状态灯的不比
  for (const table of document.querySelectorAll('main table')) {
    const last = [...table.querySelectorAll('th')].filter(visible).at(-1)
    if (last && Math.abs(last.getBoundingClientRect().right - table.getBoundingClientRect().right) > 1) out.push('columns do not fill the table: ' + name(last))
    const cols = []
    for (const row of table.rows)
      for (const cell of row.cells) {
        const s = getComputedStyle(cell)
        const text = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT, (n) => (n.data.trim() ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP)).nextNode()
        if (!text || s.display !== 'table-cell' || /right|end|center/.test(s.textAlign) || cell.querySelector('svg,i,button:not(.more),input')) continue
        const range = document.createRange()
        range.selectNodeContents(text)
        // 下拉框里的文字量不到位置，由边框与内边距算出
        const sel = cell.querySelector('select')
        const x = sel ? sel.getBoundingClientRect().left + parseFloat(getComputedStyle(sel).borderLeftWidth) + parseFloat(getComputedStyle(sel).paddingLeft) : range.getBoundingClientRect().left
        const first = (cols[cell.cellIndex] ??= { x, cell })
        if (Math.abs(first.x - x) > 1) out.push('not aligned with its column: ' + name(cell) + ' is off by ' + Math.round(x - first.x) + 'px')
      }
  }
  // 没有译文时会原样显示键名
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
  while (walker.nextNode()) if (new RegExp('^(' + groups.join('|') + ')\\.\\w+$').test(walker.currentNode.data.trim())) out.push('missing text: ' + walker.currentNode.data)
  return out
}

const profile = await mkdtemp(join(tmpdir(), 'rsagent-layout-'))
const proc = spawn(chrome, ['--headless=new', '--disable-gpu', '--no-first-run', '--hide-scrollbars', '--remote-debugging-port=0', '--user-data-dir=' + profile, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] })
const endpoint = await new Promise((ok, fail) => {
  let text = ''
  proc.stderr.on('data', (d) => {
    text += d
    const m = /ws:\/\/\S+/.exec(text)
    if (m) ok(m[0])
  })
  proc.on('exit', () => fail(new Error('the browser did not start: ' + text)))
})
const ws = new WebSocket(endpoint)
await new Promise((ok) => (ws.onopen = ok))
let seq = 0
const waiting = new Map()
const listeners = new Set()
ws.onmessage = (e) => {
  const msg = JSON.parse(e.data)
  if (msg.id) {
    const w = waiting.get(msg.id)
    waiting.delete(msg.id)
    msg.error ? w.fail(new Error(msg.error.message)) : w.ok(msg.result)
  } else for (const l of listeners) l(msg)
}
const call = (method, params = {}, sessionId) => new Promise((ok, fail) => (waiting.set(++seq, { ok, fail }), ws.send(JSON.stringify({ id: seq, method, params, sessionId }))))

const mock = await start()
const { targetId } = await call('Target.createTarget', { url: 'about:blank' })
const { sessionId } = await call('Target.attachToTarget', { targetId, flatten: true })
const page = (method, params) => call(method, params, sessionId)
const run = async (expression) => {
  const r = await page('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text)
  return r.result.value
}
await page('Page.enable')
await page('Runtime.enable')
await page('Log.enable')
let errors = []
listeners.add((m) => {
  if (m.method === 'Runtime.exceptionThrown') errors.push('script error: ' + (m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text))
  if (m.method === 'Runtime.consoleAPICalled' && /error|warning/.test(m.params.type)) errors.push('console: ' + m.params.args.map((a) => a.value ?? a.description).join(' '))
  if (m.method === 'Log.entryAdded' && m.params.entry.level === 'error') errors.push(m.params.entry.text + ' ' + (m.params.entry.url ?? ''))
})

let bad = 0
let count = 0
if (shots) await mkdir(shots, { recursive: true })
for (const [scene, list] of scenes) {
  mock.setScene(scene)
  for (const locale of locales) {
    await page('Page.navigate', { url: mock.url + '/favicon.svg' })
    await new Promise((ok) => setTimeout(ok, 200))
    await run(`localStorage.setItem('rsagent.locale', '${locale}')`)
    for (const width of widths) {
      await page('Emulation.setDeviceMetricsOverride', { width, height: 800, deviceScaleFactor: scale, mobile: false })
      for (const path of list) {
        if (only && !path.includes(only)) continue
        errors = []
        await page('Page.navigate', { url: mock.url + path })
        // 等内容出现且不再变化
        await run(`new Promise((ok) => { let last = '', same = 0; const t = setInterval(() => { const h = document.querySelector('main .view')?.innerHTML ?? ''; same = h && h === last ? same + 1 : 0; last = h; if (same >= 3) { clearInterval(t); ok() } }, 60); setTimeout(ok, 5000) })`)
        const found = [...new Set([...(await run(`(${inspect})(${JSON.stringify(groups)})`)), ...errors])]
        const label = [scene, locale, width, path].join(' ')
        count++
        if (found.length) {
          bad++
          console.log(label + '\n  ' + found.slice(0, 12).join('\n  '))
        }
        if (shots) {
          const { data } = await page('Page.captureScreenshot', { format: 'png' })
          await writeFile(join(shots, (readmeShots[path] && readme ? readmeShots[path] : label.replaceAll(/[ /]+/g, '-').replace(/-$/, '-home')) + '.png'), Buffer.from(data, 'base64'))
        }
      }
    }
  }
}
// 侧栏的展开与收起：右侧内容要始终贴着侧栏一起移动，先快后慢
if (!readme && !only) {
  mock.setScene('full')
  const size = (width) => page('Emulation.setDeviceMetricsOverride', { width, height: 800, deviceScaleFactor: 1, mobile: false })
  await size(1000)
  await page('Page.navigate', { url: mock.url + '/' })
  await run("new Promise((ok) => setTimeout(ok, 800))")
  const record = "(window.moves = [], new Promise((ok) => { const t0 = performance.now(); const f = () => { const s = document.querySelector('#side').getBoundingClientRect(), m = document.querySelector('main').getBoundingClientRect(); moves.push([performance.now() - t0, s.right, m.left]); performance.now() - t0 < 700 ? requestAnimationFrame(f) : ok(moves) }; f() }))"
  const steps = [
    ['narrowing the window', () => size(700), 0],
    ['opening the menu', () => run("document.querySelector('.menu').click()"), 248],
    ['closing the menu', () => run("document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))"), 0],
    ['widening the window', () => size(1000), 248],
  ]
  for (const [what, act, end] of steps) {
    const rec = run(record)
    await act()
    const moves = await rec
    if (shots && what === 'opening the menu') await writeFile(join(shots, 'menu-open.png'), Buffer.from((await page('Page.captureScreenshot', { format: 'png' })).data, 'base64'))
    const between = moves.filter(([, x]) => x > 2 && x < 246)
    const found = []
    if (between.length < 4) found.push('jumps instead of moving (' + between.length + ' frames)')
    if (moves.some(([, a, b]) => Math.abs(a - b) > 1)) found.push('the content does not move with the sidebar')
    if (Math.abs(moves.at(-1)[1] - end) > 1) found.push('stops at ' + moves.at(-1)[1] + ' instead of ' + end)
    if (process.argv.includes('--moves')) console.log(what, between.map(([t, x]) => Math.round(t) + 'ms:' + Math.round(x)).join(' '))
    count++
    if (found.length) {
      bad++
      console.log(what + '\n  ' + found.join('\n  '))
    }
  }
}
// 很快完成的操作不能让旁边的按钮闪一下
if (!readme && !only) {
  mock.setScene('full')
  await page('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false })
  for (const [what, path, target] of [
    ['switching a serial port', '/remotes/r1', 'td .sw'],
    ['declining a request', '/access', 'td .btn:nth-child(3)'],
  ]) {
    await page('Page.navigate', { url: mock.url + path })
    await run("new Promise((ok) => setTimeout(ok, 800))")
    const looks = await run(`new Promise((ok) => { const seen = new Set(), t0 = performance.now(); const f = () => { seen.add([...document.querySelectorAll('main .btn')].map((b) => { const s = getComputedStyle(b); return s.color + s.backgroundColor + s.borderColor }).join()); performance.now() - t0 < 500 ? requestAnimationFrame(f) : ok(seen.size) }; f(); document.querySelector('main ${target}').click() })`)
    count++
    if (looks !== 1) {
      bad++
      console.log(what + '\n  the buttons change their look ' + (looks - 1) + ' times')
    }
  }
}
// 改远端串口的设置：有人在用时先问，同意后只提交改过的一项；远端版本旧时不能改
if (!readme && !only) {
  mock.setScene('full')
  await page('Page.navigate', { url: mock.url + '/remotes/r1/serial/b1/settings' })
  await run("new Promise((ok) => setTimeout(ok, 800))")
  const found = []
  const click = (scope, text) => run(`[...document.querySelectorAll('${scope} button')].find((b) => b.textContent.trim() === '${text}').click(); new Promise((ok) => setTimeout(ok, 400))`)
  mock.writes.length = 0
  await click('main', '拒絕')
  await click('main .save', '儲存')
  const asked = await run("document.querySelector('dialog')?.textContent ?? ''")
  if (!asked.includes('laptop')) found.push('did not say who is interrupted: ' + asked)
  if (mock.writes.length) found.push('saved before the answer')
  await click('dialog', '取消')
  if (mock.writes.length) found.push('saved after cancelling')
  await click('main .save', '儲存')
  await click('dialog', '儲存')
  const got = JSON.stringify(mock.writes)
  if (got !== JSON.stringify([['PATCH', '/api/remotes/r1/bridges/b1', '{"clientPolicy":"reject"}']])) found.push('sent ' + got)
  mock.setScene('old')
  await page('Page.navigate', { url: mock.url + '/remotes/r1/serial/b1/settings' })
  await run("new Promise((ok) => setTimeout(ok, 800))")
  const free = await run("[...document.querySelectorAll('main .view :is(input,select,button)')].filter((e) => !e.matches(':disabled')).length")
  if (free) found.push(free + ' settings of an old version can be changed')
  if (shots) await writeFile(join(shots, 'old-version.png'), Buffer.from((await page('Page.captureScreenshot', { format: 'png' })).data, 'base64'))
  mock.setScene('full')
  count++
  if (found.length) {
    bad++
    console.log('changing a remote serial port\n  ' + found.join('\n  '))
  }
}
// 新增网络串口：粘贴完整的地址时形式跟着它，参数停用；没有填地址时不提交；换回本机时恢复原来选的串口
if (!readme && !only) {
  mock.setScene('full')
  await page('Page.navigate', { url: mock.url + '/serial/new' })
  await run("new Promise((ok) => setTimeout(ok, 800))")
  const found = []
  const click = (scope, text) => run(`[...document.querySelectorAll('${scope} button')].find((b) => b.textContent.trim() === '${text}').click(); new Promise((ok) => setTimeout(ok, 400))`)
  const picked = "document.querySelector('main .combo').textContent.trim()"
  const before = await run(picked)
  mock.writes.length = 0
  await click('main', 'RFC2217')
  await click('main .save', '新增')
  if (mock.writes.length) found.push('saved without an address')
  await click('main', '本機')
  if ((await run(picked)) !== before) found.push('forgot the serial port that was chosen')
  await click('main', 'RFC2217')
  await run("(() => { const e = document.querySelector('input[placeholder^=\"192.168.10.10\"]'); e.value = 'socket://192.0.2.9:4001'; e.dispatchEvent(new Event('input')) })(); new Promise((ok) => setTimeout(ok, 400))")
  const open = await run("[...document.querySelectorAll('main .view select')].filter((e) => !e.disabled).length")
  if (open) found.push(open + ' parameters of a raw port can be changed')
  await click('main .save', '新增')
  const sent = mock.writes.length === 1 ? JSON.parse(mock.writes[0][2]).bridges.find((b) => b.port.includes('192.0.2.9')) : undefined
  if (sent?.port !== 'socket://192.0.2.9:4001' || sent.match !== null || sent.name !== '192.0.2.9:4001') found.push('sent ' + JSON.stringify(mock.writes))
  count++
  if (found.length) {
    bad++
    console.log('adding a network serial port\n  ' + found.join('\n  '))
  }
}
// 数据不停地来的时候，监看的滑块也要跟着鼠标走；速率变化时后面的内容不能移动
if (!readme && !only) {
  mock.setScene('full')
  await page('Page.navigate', { url: mock.url + '/serial/b1' })
  await run("new Promise((ok) => setTimeout(ok, 800))")
  const check = (what, found) => {
    count++
    if (found.length) {
      bad++
      console.log(what + '\n  ' + found.join('\n  '))
    }
  }
  // 折行后仍与正文对齐；复制时折行接回去，时间与方向按开关取舍
  const rows = await run("[...document.querySelectorAll('.xterm-rows > div')].map((e) => e.textContent.replace(/\\xa0/g, ' ').trimEnd()).filter(Boolean)")
  const at = rows.findIndex((r) => r.includes('Adding pool'))
  const found0 = []
  if (!/^ {18}\S/.test(rows[at + 1] ?? '')) found0.push('the wrapped part is not under the text: ' + JSON.stringify(rows.slice(at, at + 2)))
  const edges = await run("(() => { const t = document.querySelector('.term').getBoundingClientRect(), s = document.querySelector('.xterm-screen').getBoundingClientRect(); return [t.right - s.right, t.bottom - s.bottom] })()")
  if (edges[0] < 14) found0.push('the text runs under the scroll bar by ' + (14 - edges[0]) + ' px')
  if (edges[1] < 0) found0.push('the last row is cut off')
  const box = await run("(() => { const r = document.querySelector('.xterm-screen').getBoundingClientRect(); return { x: r.left, y: r.top, h: r.height / document.querySelectorAll('.xterm-rows > div').length } })()")
  const press = (type, x, y, buttons = 1) => page('Input.dispatchMouseEvent', { type, x, y, button: 'left', buttons, clickCount: 1 })
  await run("navigator.clipboard.writeText = (s) => ((window.copied = s), Promise.resolve())")
  for (const [name, want] of [
    ['with the time', /^\[[\d:.]+\] RX I \(720\) .*alignment of irom to the heap allocator\n\[[\d:.]+\] RX temp=41/],
    ['without the time', /^I \(720\) .*alignment of irom to the heap allocator\ntemp=41/],
  ]) {
    await press('mousePressed', box.x + 1, box.y + (at + 0.5) * box.h)
    await press('mouseMoved', box.x + 400, box.y + (at + 2.5) * box.h)
    await press('mouseReleased', box.x + 400, box.y + (at + 2.5) * box.h, 0)
    await page('Input.dispatchKeyEvent', { type: 'keyDown', key: 'c', code: 'KeyC', windowsVirtualKeyCode: 67, modifiers: 2 })
    await page('Input.dispatchKeyEvent', { type: 'keyUp', key: 'c', code: 'KeyC', windowsVirtualKeyCode: 67, modifiers: 2 })
    await run("new Promise((ok) => setTimeout(ok, 100))")
    const got = await run('window.copied')
    if (process.argv.includes('--moves')) console.log('copied', name, JSON.stringify(got))
    if (!want.test(got ?? '')) found0.push('copying ' + name + ' gives ' + JSON.stringify(got))
    await run("document.querySelectorAll('.icons button')[1].click()")
    await run("new Promise((ok) => setTimeout(ok, 600))") // 免得下一次按下算作双击
  }
  check('a wrapped line', found0)
  // 断线重连：画面不清空，缺了多少写在那个位置
  const lost = []
  const shown = () => run("[...document.querySelectorAll('.xterm-rows > div')].map((e) => e.textContent.replace(/\\xa0/g, ' ').trimEnd()).filter(Boolean).join('\\n')")
  const total = () => run("[...document.querySelectorAll('.info .kv')].map((e) => e.textContent).join(' | ')")
  for (const [again, text, sum] of [
    [false, /uptime[^]*\n\[[\d:.]+\] -- 缺漏 12,480 位元組\n\[[\d:.]+\] RX back again$/, /缺漏12\.2 KB/],
    [true, /back again\n\[[\d:.]+\] -- 記錄中斷\n/, /缺漏24\.4 KB，中斷 1 次/],
  ]) {
    mock.dropTerms(again)
    await run("new Promise((ok) => setTimeout(ok, 2600))")
    const [screen, info] = [await shown(), await total()]
    if (!text.test(screen)) lost.push('the screen shows ' + JSON.stringify(screen.split('\n').slice(-4)))
    if (!sum.test(info)) lost.push('the total is not right: ' + info)
    if (shots) await writeFile(join(shots, again ? 'interrupted.png' : 'missing.png'), Buffer.from((await page('Page.captureScreenshot', { format: 'png' })).data, 'base64'))
  }
  check('missing traffic', lost)
  const places = []
  for (const [rx, tx] of [[0, 0], [6144, 1048064], [1048064, 6144]]) {
    mock.setRates(rx, tx)
    await run("new Promise((ok) => setTimeout(ok, 150))")
    places.push(await run("[...document.querySelectorAll('.link .rt > span, .link .end')].map((e) => Math.round(e.getBoundingClientRect().left)).join()"))
  }
  check('changing rates', new Set(places).size > 1 ? ['the content moves: ' + places.join(' | ')] : [])

  mock.flood(25000)
  await run("new Promise((ok) => setTimeout(ok, 1500))")
  const bar = () => run("(() => { const t = document.querySelector('.xterm .scrollbar.vertical'), s = t.querySelector('.slider'), a = t.getBoundingClientRect(), b = s.getBoundingClientRect(); return { x: b.left + b.width / 2, y: b.top + b.height / 2, top: a.top, room: a.height - b.height, half: b.height / 2, at: (b.top - a.top) / (a.height - b.height), width: b.width } })()")
  const mouse = (type, x, y, buttons = 1) => page('Input.dispatchMouseEvent', { type, x, y, button: buttons ? 'left' : 'none', buttons: type === 'mouseReleased' ? 0 : buttons, clickCount: 1 })
  // 滚动条在鼠标移进来时才出现
  await mouse('mouseMoved', 600, 400, 0)
  await run("new Promise((ok) => setTimeout(ok, 300))")
  const b = await bar()
  await mouse('mouseMoved', b.x, b.y, 0)
  const found = []
  await mouse('mousePressed', b.x, b.y)
  for (const want of [0, 1, 0.5, 0.1, 0.9, 0]) {
    await mouse('mouseMoved', b.x, b.top + b.half + b.room * want)
    for (const wait of [60, 400]) {
      await run(`new Promise((ok) => setTimeout(ok, ${wait}))`)
      const { at } = await bar()
      if (process.argv.includes('--moves')) console.log('slider', want, wait + 'ms', at.toFixed(3))
      if (Math.abs(at - want) > 0.03) found.push(`the slider is at ${at.toFixed(2)} instead of ${want} after ${wait} ms`)
    }
  }
  await mouse('mouseReleased', b.x, b.top + b.half)
  if (shots) await writeFile(join(shots, 'slider.png'), Buffer.from((await page('Page.captureScreenshot', { format: 'png' })).data, 'base64'))
  mock.flood(0)
  check('dragging the slider', found)
}
mock.close()
ws.close()
proc.kill()
await new Promise((ok) => proc.once('exit', ok))
await rm(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }).catch(() => {})
console.log(`${count} layouts checked, ${bad} with problems`)
process.exit(bad ? 1 : 0)
