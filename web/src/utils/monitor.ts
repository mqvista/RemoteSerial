// 网页终端的流量记录与“监看”视图渲染。
//
// 服务端二进制帧由若干记录拼成：方向(1) + Unix 微秒(8，大端) + 长度(4，大端) + 数据。
// 方向为 DIR_GAP 的不是数据，说明这里缺了一段，内容是缺失的字节数（8 字节，大端）。
// 监看视图把记录排成带时间戳与 RX/TX 标记的行，输出 xterm 能直接写入的 ANSI 文本。

export const DIR_RX = 0
export const DIR_TX = 1 // TCP 客户端写入
export const DIR_TX_WEB = 2 // 网页终端写入
export const DIR_RX_WEB = 3 // 网页终端发给 TCP 客户端

export const DIR_GAP = 4 // 监看缺了一段

export interface TrafficRecord {
  dir: number
  time: number // 毫秒，含小数
  data: Uint8Array
  missed?: number // DIR_GAP：缺失的字节数，数不出来时没有
}

export function parseFrame(buf: ArrayBuffer): TrafficRecord[] {
  const view = new DataView(buf)
  const out: TrafficRecord[] = []
  let off = 0
  while (off + 13 <= buf.byteLength) {
    const dir = view.getUint8(off)
    const us = view.getBigUint64(off + 1)
    const len = view.getUint32(off + 9)
    off += 13
    if (off + len > buf.byteLength) break
    const time = Number(us) / 1000
    if (dir === DIR_GAP) out.push({ dir, time, data: new Uint8Array(), missed: Number(view.getBigUint64(off)) })
    else out.push({ dir, time, data: new Uint8Array(buf, off, len) })
    off += len
  }
  return out
}

export interface MonitorOptions {
  showRx: boolean
  showTx: boolean
  timestamp: boolean
  hex: boolean
  gapMs: number // 同方向闲置超过这么久另起一行，0 表示不按闲置断行
  gapText: (missed?: number) => string // 缺失处显示的文字
  cols: number // 画面宽度，放不下的行折到正文之下；0 表示不折
}

const ESC = '\x1b['
const DIM = ESC + '2m'
const UNDIM = ESC + '22m'
const RESET = ESC + '0m'
const TAG: Record<number, string> = {
  [DIR_RX]: ESC + '32mRX' + RESET, // 绿
  [DIR_TX]: ESC + '33mTX' + RESET, // 黄
  [DIR_TX_WEB]: ESC + '36mTX' + RESET, // 青：本页送到串口
  [DIR_RX_WEB]: ESC + '35mRX' + RESET, // 洋红：本页送到 TCP 客户端
}
const HEX_PER_LINE = 16
const HEX_WIDTH = HEX_PER_LINE * 3 - 1
const HEX_GAP = 2 // 十六进制与右侧字符之间的空列
const MIN_TEXT = 20 // 正文剩下不到这么宽时不再对齐，交给 xterm 折行

/** 每行开头时间与方向所占的列数。 */
export const prefixWidth = (o: { timestamp: boolean }) => (o.timestamp ? 15 : 0) + 3

/** 一个字符占几列，与 xterm 默认的宽度表一致（表情符号按一列）。 */
function cellWidth(code: number): number {
  if (code < 0x300) return 1
  if (code <= 0x36f || (code >= 0x200b && code <= 0x200f) || (code >= 0xfe00 && code <= 0xfe0f)) return 0
  const wide =
    (code >= 0x1100 && code <= 0x115f) ||
    (code >= 0x2e80 && code <= 0xa4cf && code !== 0x303f) ||
    (code >= 0xac00 && code <= 0xd7a3) ||
    (code >= 0xf900 && code <= 0xfaff) ||
    (code >= 0xfe30 && code <= 0xfe6f) ||
    (code >= 0xff00 && code <= 0xff60) ||
    (code >= 0xffe0 && code <= 0xffe6) ||
    (code >= 0x20000 && code <= 0x3fffd)
  return wide ? 2 : 1
}

function pad(n: number, w = 2) {
  return String(n).padStart(w, '0')
}

export function formatClock(ms: number): string {
  const d = new Date(ms)
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`
}

export function isTx(dir: number) {
  return dir === DIR_TX || dir === DIR_TX_WEB
}

// MonitorRenderer 保存跨记录的行状态：当前行属于哪个方向、最后一次数据的时间、
// 当前行已写了几个字节（十六进制）或几列（文字）、刚以 CR 结束的行后面紧跟的 LF 要吞掉。
export class MonitorRenderer {
  private open = false
  private dir = -1
  private last = 0
  private col = 0
  private skipLF = false
  private decoders = new Map<number, TextDecoder>()

  private o: MonitorOptions

  constructor(o: MonitorOptions) {
    this.o = o
  }

  visible(dir: number) {
    return dir === DIR_RX || dir === DIR_RX_WEB ? this.o.showRx : this.o.showTx
  }

  private prefix(time: number, cont = false): string {
    let s = ''
    if (cont) return ' '.repeat(prefixWidth(this.o))
    if (this.o.timestamp) s += `${DIM}[${formatClock(time)}]${UNDIM} `
    return s + TAG[this.dir] + ' '
  }

  private endLine(): string {
    if (!this.open) return ''
    this.open = false
    this.col = 0
    return '\r\n'
  }

  private decoder(dir: number) {
    let d = this.decoders.get(dir)
    if (!d) {
      d = new TextDecoder('utf-8', { fatal: false })
      this.decoders.set(dir, d)
    }
    return d
  }

  /** 缺失单独占一行，不论正在看哪个方向。行首不留空白：空白开头的行是上一行折下来的。 */
  private gap(r: TrafficRecord): string {
    const out = this.endLine()
    this.dir = -1
    this.skipLF = false
    this.decoders.clear() // 缺口前没收完的字符不能与后面的拼起来
    const time = this.o.timestamp ? `${DIM}[${formatClock(r.time)}]${UNDIM} ` : ''
    return `${out}${time}${ESC}31m-- ${this.o.gapText(r.missed)}${RESET}\r\n`
  }

  render(r: TrafficRecord): string {
    if (r.dir === DIR_GAP) return this.gap(r)
    if (!this.visible(r.dir) || r.data.length === 0) return ''
    let out = ''
    // 方向变化（同为 TX 但来源不同也算）或闲置超时就另起一行
    if (this.open && (r.dir !== this.dir || (this.o.gapMs > 0 && r.time - this.last > this.o.gapMs))) {
      out += this.endLine()
    }
    if (r.dir !== this.dir) this.skipLF = false
    this.dir = r.dir
    this.last = r.time
    const start = () => {
      if (!this.open) {
        out += this.prefix(r.time)
        this.open = true
        this.col = 0
      }
    }

    if (this.o.hex) {
      // 右侧的字符放得下才显示。一行可能分几次收到，所以每次写完十六进制后跳到右侧补上字符，再跳回来接着写
      const left = prefixWidth(this.o)
      const right = left + HEX_WIDTH + HEX_GAP
      const side = this.o.cols >= right + HEX_PER_LINE
      let chars = ''
      const flush = () => {
        if (side && chars) out += `${ESC}${right + this.col - chars.length + 1}G${chars}${ESC}${left + this.col * 3}G`
        chars = ''
      }
      for (const b of r.data) {
        if (this.open && this.col >= HEX_PER_LINE) {
          flush()
          out += '\r\n' + this.prefix(r.time, true)
          this.col = 0
        }
        start()
        out += (this.col ? ' ' : '') + b.toString(16).padStart(2, '0').toUpperCase()
        this.col++
        chars += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.'
      }
      flush()
      return out
    }

    const left = prefixWidth(this.o)
    const room = this.o.cols - left >= MIN_TEXT ? this.o.cols - left : Infinity
    const put = (s: string, width: number) => {
      if (this.col + width > room) {
        out += '\r\n' + this.prefix(r.time, true)
        this.col = 0
      }
      out += s
      this.col += width
    }
    const text = this.decoder(r.dir).decode(r.data, { stream: true })
    for (const ch of text) {
      if (ch === '\n' && this.skipLF) {
        this.skipLF = false
        continue
      }
      this.skipLF = false
      if (ch === '\r' || ch === '\n') {
        // 空行也保留一行，保持与设备输出一致
        start()
        out += this.endLine()
        this.skipLF = ch === '\r'
        continue
      }
      start()
      const code = ch.codePointAt(0)!
      if (ch === '\t') put(ch, 8 - ((left + this.col) % 8))
      else if (code < 0x20 || code === 0x7f) put(`${DIM}<${code.toString(16).padStart(2, '0').toUpperCase()}>${UNDIM}`, 4)
      else put(ch, cellWidth(code))
    }
    return out
  }
}

interface Rows {
  getLine(y: number): { isWrapped: boolean; translateToString(trim?: boolean, from?: number, to?: number): string } | undefined
}
interface Range {
  start: { x: number; y: number }
  end: { x: number; y: number } // x 不含
}

/**
 * 从画面取回文字：折下来的行接回上一行。left 为行首时间与方向的列数，终端视图为 0；withPrefix 为 false 时不取这一段。
 * 折行与十六进制的续行行首都是空白，后者本来就是一行一行的，由 hex 区分。
 */
export function readRows(buf: Rows, { start, end }: Range, o: { left: number; withPrefix: boolean; hex: boolean }): string[] {
  const lines: string[] = []
  for (let y = start.y; y <= end.y; y++) {
    const row = buf.getLine(y)
    if (!row) continue
    const from = y === start.y ? start.x : 0
    const to = y === end.y ? end.x : undefined
    const cut = (min: number) => (to !== undefined && to <= Math.max(from, min) ? '' : row.translateToString(true, Math.max(from, min), to))
    if (row.isWrapped) {
      if (lines.length) lines[lines.length - 1] += cut(0)
      else lines.push(cut(0))
      continue
    }
    const cont = o.left > 0 && !row.translateToString(false, 0, o.left).trim() && !!row.translateToString(true)
    if (cont && !o.hex) {
      if (lines.length) lines[lines.length - 1] += cut(o.left)
      else lines.push(cut(o.left))
      continue
    }
    // 只选到最后一行行首的时间，不算选了这一行
    if (!o.withPrefix && y > start.y && to !== undefined && to <= o.left) continue
    lines.push(cut(o.withPrefix ? 0 : o.left))
  }
  return lines
}

// parseHex 接受 "01 03 0A"、"01030A"、"0x01,0x03" 等写法。
export function parseHex(s: string): Uint8Array<ArrayBuffer> | null {
  const clean = s.replace(/0x/gi, '').replace(/[\s,;:-]/g, '')
  if (clean.length === 0 || clean.length % 2 !== 0 || /[^0-9a-f]/i.test(clean)) return null
  const out = new Uint8Array(clean.length / 2)
  for (let i = 0; i < out.length; i++) out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16)
  return out
}
