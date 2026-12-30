// 界面检查用的模拟后端：给出内容齐全的状态，不接触真实串口与网络。
// 单独运行 `node tests/mock.mjs` 可以在 http://127.0.0.1:7999 看界面。
import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { extname, join, normalize, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const dist = resolve(fileURLToPath(import.meta.url), '../../../internal/web/dist')
const ago = (sec) => new Date(Date.now() - sec * 1000).toISOString()
const capture = { active: false, rxBytes: 0, txBytes: 0 }

const serial = (id, name, port, params, more = {}) => ({
  config: { id, name, port, match: null, baud: Number(params.split(' ')[0]), dataBits: 8, parity: params.split(' ')[1][1], stopBits: 1, mode: 'rfc2217', tcpPort: more.tcpPort, localPort: more.localPort, clientPolicy: 'replace', idleTimeoutSec: 0, enabled: true },
  status: { id, name, port, resolvedPort: port, mode: 'rfc2217', baud: Number(params.split(' ')[0]), active: params, paramsBy: 'config', dtr: true, rts: true, enabled: true, state: 'Listening', deviceOpen: true, viewers: 0, capture, fromDevice: 0, toDevice: 0, ...more },
})
const bridges = [
  serial('b1', 'Main board console', 'COM3', '115200 8N1', { tcpPort: 2217, localPort: 2217, state: 'Connected', client: 'service-laptop', clientKind: 'tailnet', clientSince: ago(7500), fromDevice: 4404019, toDevice: 317440, rateFromDevice: 11571, rateToDevice: 410, viewers: 1 }),
  serial('b2', 'Inverter', 'COM7', '9600 8E1', { tcpPort: 2219 }),
  serial('b3', 'Barcode scanner', 'COM9', '9600 8N1', { tcpPort: 2220, state: 'WaitingDevice', deviceOpen: false, problem: { code: 'serial.portMissing' } }),
  serial('b4', 'A very long device name that has to be cut off somewhere', '/dev/serial/by-id/usb-FTDI_FT232R_USB_UART_A50285BI-if00-port0', '1500000 8N1', { tcpPort: 2221, state: 'Connected', client: 'engineering-workstation-with-a-long-name', clientKind: 'remote', clientSince: ago(95), fromDevice: 1 << 20, toDevice: 2048, rateFromDevice: 130000, rateToDevice: 90 }),
  serial('b5', 'Energy meter', 'rfc2217://meter-gateway.plant-network.example:2217', '9600 8E1', { tcpPort: 2224, virtual: true, virtualPort: 'COM12' }),
  serial('b6', 'Scale', 'socket://192.168.10.10:4001', '9600 8N1', { tcpPort: 2225, active: '', state: 'WaitingDevice', deviceOpen: false, problem: { code: 'serial.unreachable', args: { address: '192.168.10.10:4001' }, detail: 'connection refused' } }),
]
const demoSerials = ['b1', 'b2', 'b3']
const device = (id, name, port, params, more) => ({ kind: 'serial', id, name, port, params, ...more })
const forward = (deviceId, name, port, more) => ({ target: 'serial', device: deviceId, name, port, form: 'control', enabled: true, listening: true, clients: 0, ...more })

const forwards = [
  { id: 'f1a2', name: 'PLC', protocol: 'tcp', target: '192.168.10.5:502', port: 2222, enabled: true, state: 'ready', clients: 3 },
  { id: 'f3b4', name: 'Syslog of a machine with a rather long name', protocol: 'udp', target: 'collector.plant-network.example:514', port: 2217, enabled: true, state: 'ready', clients: 0, problem: { code: 'forward.unreachable', args: { target: 'collector.plant-network.example:514' }, detail: 'lookup collector.plant-network.example: no such host' } },
  { id: 'f5c6', name: 'Camera', protocol: 'tcp', target: '192.168.10.8:80', port: 2223, enabled: false, state: 'off', clients: 0 },
]

export const status = {
  host: 'LINE-A', version: '0.7.0', commit: '8bc8cab', mode: 'service', platform: 'windows', uptimeSec: 273900, dataDir: 'C:\\ProgramData\\RemoteSerial', listen: '127.0.0.1:7890', source: 'local', webPort: 80,
  tailscale: { state: 'Running', hostname: 'line-a', controlURL: '', hasState: true, ip: '100.64.0.12', ipv6: 'fd7a:115c:a1e0::12', dnsName: 'line-a.example.ts.net', tailnet: 'example.com', tags: ['tag:serial-agent'], homeRelay: 'Sydney', since: ago(273000), backend: 'embedded' },
  bridges: bridges.map((b) => b.status),
  forwards,
  usb: [
    { id: 'u1', name: 'J-Link', vid: '1366', pid: '0101', serial: '000123456789', bus: '2-3', enabled: true, state: 'used' },
    { id: 'u2', name: 'Licence dongle of a machine with a rather long name', vid: '0529', pid: '0001', bus: '1-1.4.2', enabled: true, state: 'absent', problem: { code: 'usb.takeOverFailed', detail: 'USB/IP status 3' } },
  ],
  usbShare: { supported: true, installed: true },
  usbUse: { supported: true, installed: true },
  update: { available: true, latest: '0.8.0' },
  access: {
    channels: { tailscale: { enabled: true }, tailcat: { enabled: true }, direct: { enabled: true, port: 7891 } },
    tailcat: { state: 'online', key: 'A41C-7F02', region: 'Sydney' },
    direct: { state: 'online', listen: '0.0.0.0:7891', fingerprint: '5B0E-C913' },
    pending: [{ id: 'p1', name: 'Engineer laptop', channel: 'tailcat', key: '7C1E-90AB', since: ago(60) }, { id: 'p2', name: 'desktop-4f2k.example.ts.net', channel: 'tailscale', since: ago(360) }],
    grants: [
      { id: 'g1', name: 'engineering-workstation-with-a-long-name', kind: 'key', channel: 'tailcat', key: '90AC-1B2D', created: ago(900000), lastSeen: ago(5) },
      { id: 'ts:n1', name: 'office-pc.example.ts.net', kind: 'key', channel: 'tailscale', once: true, created: ago(3900), lastSeen: ago(8) },
      { id: 'g2', name: 'Office desktop', kind: 'token', created: ago(500000), lastSeen: ago(260000) },
      { id: 'g3', name: 'Spare tablet', kind: 'token', created: ago(300000) },
      { id: 'g4', name: 'Unknown', kind: 'key', channel: 'direct', key: '11AA-22BB', blocked: true, created: ago(100000) },
    ],
    sessions: [{ id: 'g1', name: 'engineering-workstation-with-a-long-name', channel: 'tailcat', target: 'serial', device: 'b4', relay: 'Sydney', since: ago(95) }, { id: 'g1', name: 'engineering-workstation-with-a-long-name', channel: 'tailcat', target: 'web', relay: 'Sydney', since: ago(60) }, { id: 'g1', name: 'engineering-workstation-with-a-long-name', channel: 'tailcat', target: 'forward', device: 'f1a2', relay: 'Sydney', since: ago(40), count: 3 }, { id: 'ts:n1', name: 'office-pc.example.ts.net', channel: 'tailscale', target: 'serial', device: 'b1', remote: '100.64.0.12:50122', since: ago(3900) }, { id: 'ts:n1', name: 'office-pc.example.ts.net', channel: 'tailscale', target: 'usb', device: 'u1', remote: '100.64.0.12:50124', since: ago(300) }],
  },
  virtualSerial: { supported: true, installed: true, optional: false },
  firewallBlocks: true,
  remotes: [
    {
      id: 'r1', name: 'Workshop 3', channel: 'tailcat', address: 'tc…GQEu', key: '4E19-C02B', hasToken: false, enabled: true, state: 'online', since: ago(11520), rttMs: 4.2, path: { addr: '203.0.113.8:41641' },
      updateTo: '0.8.0', update: { phase: 'sending', version: '0.8.0', sent: 13000000, total: 31457280 },
      info: { name: 'WORKSHOP-3', version: '0.7.0', os: 'windows', update: 'remote', devices: [device('b1', 'PLC programming port', 'COM1', '19200 8E1'), device('b2', 'Temperature meter', 'COM4', '9600 8N1', { user: 'night shift' }), device('b3', 'Printer', 'COM5', '9600 8N1', { code: 'DEVICE_STOPPED' }), device('b4', 'Weighing scale', 'COM6', '9600 8N1', { code: 'DEVICE_ABSENT' })], forwards: [{ id: 'f1', name: 'Gateway admin page', protocol: 'tcp', target: '192.168.20.1:443' }, { id: 'f2', name: 'Sensor broadcast', protocol: 'udp', target: '192.168.20.255:5005' }], usb: [{ id: 'd1', name: 'ST-Link', device: '0483:3748' }, { id: 'd2', name: 'Backup drive', device: '0781:5581', code: 'DEVICE_ABSENT' }] },
      forwards: [forward('b1', 'PLC programming port', 2230, { enabled: false, listening: false, virtual: true, virtualPort: 'COM5', virtualOpen: true }), forward('b2', 'Temperature meter', 2231, { virtual: true, virtualPort: '/Users/someone/.rsagent/RS0123456789AB', problem: { code: 'link.BUSY' } }), { ...forward('f1', 'Gateway admin page', 2233, { clients: 2 }), target: 'forward', form: 'tcp' }, { ...forward('f2', 'Sensor broadcast', 2234, { problem: { code: 'link.TARGET_UNREACHABLE' } }), target: 'forward', form: 'udp' }, { target: 'usb', device: 'd1', name: 'ST-Link', port: 0, form: 'usbip', enabled: false, virtual: true, virtualOpen: true, listening: false, clients: 0 }],
    },
    { id: 'r2', name: 'Test bench', channel: 'direct', address: '192.0.2.40:7891', hasToken: true, enabled: true, state: 'offline', problem: { code: 'remote.unreachable', detail: 'dial tcp 192.0.2.40:7891: i/o timeout' }, path: {}, updateTo: '0.8.0', update: { phase: 'failed', version: '0.8.0', problem: { code: 'update.rolledBack', args: { version: '0.8.0' } } }, info: { name: 'BENCH', version: '0.7.0', os: 'linux', update: 'remote', devices: [device('b1', 'Load cell', 'ttyUSB0', '57600 8N1')] }, forwards: [forward('b1', 'Load cell', 2232)] },
    { id: 'r3', name: 'New site', channel: 'tailcat', address: 'tc…9fKa', hasToken: false, enabled: true, state: 'pairing', problem: { code: 'link.PAIRING_REQUIRED' }, path: {}, forwards: [] },
  ],
}

const config = { version: 1, listen: '127.0.0.1:7890', logLevel: 'info', tailscale: { hostname: 'line-a', controlURL: '', udpPort: 41641, webPort: 80, advertiseRoutes: ['192.0.2.0/24'], tags: ['tag:serial-agent'] }, access: {}, update: { url: 'https://example.com/releases/latest/download/manifest.json', autoCheck: true }, bridges: bridges.map((b) => b.config) }
const peer = (name, ip, os, online, more) => ({ name: name + '.example.ts.net', hostName: name, ip, os, online, direct: false, lastHandshake: '', rxBytes: 0, txBytes: 0, ...more })
const log = (sec, level, msg, attrs) => ({ time: ago(sec), level, msg, attrs })

const replies = {
  'session': { source: 'local', authenticated: true, passwordSet: false, lan: false },
  'status': status,
  'version': { version: '0.7.0', commit: '8bc8cab', date: '2026-12-27T09:00:00Z', dependencies: [{ name: 'Tailscale', version: '1.106.8' }, { name: 'Tailcat', version: '0.8.0', latest: '0.8.1' }, { name: 'Go', version: '1.27.5' }] },
  'settings': config,
  'bridges': { bridges },
  'serial/ports': { ports: [{ name: 'COM3', isUSB: true, vid: '1A86', pid: '7523', chip: 'CH340', serialNumber: '5&2A1B', usedBy: 'Main board console' }, { name: 'COM7', isUSB: true, vid: '0403', pid: '6001', chip: 'FT232R', serialNumber: 'A50285BI', usedBy: 'Inverter' }, { name: 'COM12', isUSB: true, vid: '10C4', pid: 'EA60', chip: 'CP2102', serialNumber: '0001' }] },
  'captures': { files: [{ name: 'capture-b1-20261227-170211.rx.bin', size: 1258291, modTime: ago(3600) }, { name: 'capture-b1-20261227-170211.tx.bin', size: 88064, modTime: ago(3600) }, { name: 'capture-b9-20261220-101500.rx.bin', size: 5120, modTime: ago(600000) }] },
  'logs': { entries: [log(400, 'INFO', 'node online', 'ip=100.64.0.12'), log(300, 'INFO', 'serial port opened', 'bridge=b1 port=COM3 baud=115200'), log(200, 'WARN', 'serial port disconnected; waiting to reconnect', 'bridge=b3 port=COM9 err="The system cannot find the file specified."'), log(100, 'ERROR', 'update check failed', 'url=https://example.com/releases/latest/download/manifest.json err="Get \\"https://example.com/releases/latest/download/manifest.json\\": dial tcp: lookup example.com: no such host"'), log(20, 'DEBUG', 'client connected', 'bridge=b1 client=service-laptop')] },
  'network/interfaces': { interfaces: [{ name: 'Ethernet', ip: '192.0.2.15', cidr: '192.0.2.0/24', hidden: false }, { name: 'Wi-Fi', ip: '198.51.100.7', cidr: '198.51.100.0/24', hidden: false }, { name: 'vEthernet (Default Switch)', ip: '172.20.0.1', cidr: '172.20.0.0/20', hidden: true }] },
  'tailscale/routes': { advertised: ['192.0.2.0/24'], approved: ['192.0.2.0/24'] },
  'tailscale/local': { online: true, name: 'office-pc.example.ts.net', ip: '100.64.0.30', version: '1.106.8' },
  'tailscale/system/job': { running: false, ok: false, log: '' },
  'tailscale/peers': { searching: false, peers: [peer('workshop-3', '100.64.0.21', 'windows', true, { direct: true, curAddr: '203.0.113.9:41641', address: 'ts://workshop-3.example.ts.net:80', remote: 'r1' }), peer('service-laptop', '100.64.0.3', 'windows', true, { address: 'ts://service-laptop.example.ts.net:80', direct: true, curAddr: '203.0.113.8:41641', rxBytes: 2202009, txBytes: 14680064 }), peer('inspection-tablet', '100.64.0.5', 'iOS', true, { relay: 'Sydney', rxBytes: 317440, txBytes: 1887436 }), peer('a-server-with-a-rather-long-name-production-01', '100.64.0.9', 'linux', false)] },
  'tailscale/netcheck': { udp: true, ipv4: true, ipv6: false, hardNAT: false, upnp: true, globalV4: '203.0.113.20:41641', preferredDERP: 'Sydney', tookMs: 5200, regions: [['Sydney', 12], ['Singapore', 96], ['Tokyo', 108], ['San Francisco', 148], ['Frankfurt', 262]].map(([name, latencyMs], id) => ({ id, code: name.slice(0, 3).toLowerCase(), name, latencyMs, preferred: !id })) },
  'access': status.access,
  'access/channels/tailcat/address': { addresses: ['tcExampleAddressOnly'] },
  'access/channels/direct/address': { addresses: ['192.0.2.15', '198.51.100.7'].map((h) => `direct://${h}:7891#5b0ec9137f0de9b1c2a84d6630fe1b7a5b0ec9137f0de9b1c2a84d6630fe1b7a`) },
  'access/tokens': { id: 'g9', token: 'rs_ExampleTokenOnlyExampleTokenOnlyExampleTokenOnly' },
  'console': { port: 7890, lan: false, listen: '127.0.0.1:7890', bind: '', webPort: 80, passwordSet: true, live: true },
  'proxy': { url: '', update: false, tailscale: false, backend: 'embedded', system: false, systemHooked: false, packageHttpOnly: false },
  'update/status': { current: '0.7.0', platform: 'windows-amd64', url: config.update.url, autoCheck: true, checking: false, lastCheck: ago(5000), available: true, latest: { version: '0.8.0', notes: 'Virtual serial ports\nRemote updates', size: 31457280, url: '', sha256: '' }, downloading: false, received: 0, total: 0 },
  'usb/devices': { devices: [{ vid: '0483', pid: '3748', serial: '066DFF', bus: '2-4', name: 'STMicroelectronics ST-LINK/V2.1' }, { vid: '0403', pid: '6001', bus: '1-1.4.2', name: 'USB Serial Converter with a rather long description text' }] },
  'deploy/status': { os: 'windows', platform: 'windows', elevated: false, exePath: 'C:\\Program Files\\RemoteSerial\\rsagent.exe', dataDir: status.dataDir, mode: 'service', hasShell: true, task: { supported: true, installed: true, runLevel: 'Highest' }, service: { supported: true, installed: true, running: true }, firewall: { supported: true, installed: false, udpPort: 41641 }, webview2: { supported: true, installed: true, version: '142.0.3595.80' }, usbip: { supported: true, installed: true, version: '0.9.8.1' }, usbShare: { supported: true, installed: true, version: '5.3.0' }, autoLogon: { supported: true, enabled: false }, app: { supported: true, bundle: '/Applications/RemoteSerial Agent.app' } },
}

// 远端的串口，编号与本机的无关
const far = serial('b1', 'PLC programming port', 'COM1', '19200 8E1', { tcpPort: 2217, state: 'Connected', client: 'laptop', clientKind: 'remote', clientSince: ago(640), fromDevice: 90112, toDevice: 4096, rateFromDevice: 1890, rateToDevice: 64, viewers: 1 })
Object.assign(replies, {
  'remotes/r1/bridges': { patch: true, bridges: [far] },
  'remotes/r1/serial/ports': { ports: [{ name: 'COM1', isUSB: true, vid: '0403', pid: '6001', chip: 'FT232R', serialNumber: 'A7003XYZ' }] },
})

/** 登录前的样子：检查登录、二维码与空表格。 */
const fresh = structuredClone(status)
Object.assign(fresh, { bridges: [], forwards: [], usb: [], remotes: [], update: { available: false }, firewallBlocks: false })
fresh.tailscale = { state: 'NeedsLogin', hostname: 'line-a', controlURL: '', hasState: false, since: ago(10), backend: 'embedded', authURL: 'https://login.tailscale.com/a/0123456789ab' }
Object.assign(fresh.access, { channels: { tailscale: { enabled: false }, tailcat: { enabled: false }, direct: { enabled: false, port: 7891 } }, tailcat: { state: 'off' }, direct: { state: 'off' }, pending: [], grants: [], sessions: [] })
const freshReplies = { 'status': fresh, 'access': fresh.access, 'bridges': { bridges: [] }, 'captures': { files: [] }, 'logs': { entries: [] }, 'tailscale/routes': { advertised: [], approved: [] }, 'settings': { ...config, access: {}, bridges: [] } }

/** README 配图用：去掉专为检查布局而设的极端内容。 */
const demo = structuredClone(status)
Object.assign(demo, { bridges: demo.bridges.filter((b) => demoSerials.includes(b.id)), update: { available: false }, firewallBlocks: false })
Object.assign(demo.access, { pending: demo.access.pending.slice(0, 1), sessions: [] })
const scenes = { full: { status }, old: { status, 'remotes/r1/bridges': { bridges: [far] } }, fresh: freshReplies, demo: { 'status': demo, 'access': demo.access, 'bridges': { bridges: bridges.filter((b) => demoSerials.includes(b.config.id)) } } }

function frame(op, payload) {
  const head = payload.length < 126 ? Buffer.from([0x80 | op, payload.length]) : Buffer.from([0x80 | op, 126, payload.length >> 8, payload.length & 255])
  return Buffer.concat([head, payload])
}
function record(dir, ms, data) {
  const head = Buffer.alloc(13)
  head[0] = dir
  head.writeBigUInt64BE(BigInt(ms) * 1000n, 1)
  head.writeUInt32BE(data.length, 9)
  return Buffer.concat([head, data])
}
function gap(bytes) {
  const data = Buffer.alloc(8)
  data.writeBigUInt64BE(BigInt(bytes))
  return record(4, Date.now(), data)
}
function traffic(text, long) {
  const hex = (line) => Buffer.from(line + '\r\n').toString('hex')
  const boot = [[0, hex('U-Boot 2024.01 (board rev C)')], [0, hex('DRAM:  512 MiB')], [0, hex('Loading kernel from eMMC ... done')], [0, hex('Starting application 3.2.1')], [0, hex('temp=41.8C  vin=24.1V  state=READY')], [1, hex('version')], [0, hex('app 3.2.1  build 1184  uptime 00:02:07')], [1, hex('get speed')], [0, hex('speed=1450 rpm')], [0, hex('temp=42.0C  vin=24.1V  state=RUN')]]
  if (long) boot.splice(4, 0, [0, hex('I (720) psram: Adding pool of 35K of PSRAM memory gap generated due to end address alignment of irom to the heap allocator')])
  const rows = text ? boot : [[1, '01 03 00 00 00 0A C5 CD'], [0, '01 03 14 00 64 00 C8 01 2C 01 90 01 F4 02 58 02 BC 03 20 03 84 03 E8 A1 7C'], [1, '01 06 00 10 00 01 49 CF'], [0, '01 06 00 10 00 01 49 CF']]
  const start = Date.UTC(2026, 11, 27, 6, 2, 11, 204)
  return Buffer.concat(rows.map(([dir, hex], i) => record(dir, start + i * 480, Buffer.from(hex.replaceAll(' ', ''), 'hex'))))
}

const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png' }

export function start(port = 0) {
  let scene = 'full'
  const events = new Set()
  const terms = new Set()
  const writes = [] // 收到的改动，供检查
  let line = 0
  let flooding
  let restarted = false
  // 断开正在监看的页面；again 为真时，重连后像是程序重启过
  const dropTerms = (again) => {
    restarted = again
    terms.forEach((s) => s.destroy())
  }
  const lines = (n) => frame(2, Buffer.concat(Array.from({ length: n }, () => record(0, Date.now(), Buffer.from(`line ${String(line++).padStart(7, '0')}\r\n`)))))
  // 一开始就有 count 行，之后不停地来新的；count 为 0 时停止
  const flood = (count) => {
    clearInterval(flooding)
    if (!count) return
    for (const s of terms) for (let i = 0; i < count; i += 1000) s.write(lines(1000))
    flooding = setInterval(() => terms.forEach((s) => s.write(lines(20))), 20)
  }
  const setRates = (rx, tx) => {
    const status = structuredClone(scenes[scene].status)
    Object.assign(status.bridges[0], { rateFromDevice: rx, rateToDevice: tx })
    for (const s of events) s.write(frame(1, Buffer.from(JSON.stringify({ type: 'status', status }))))
  }
  const server = createServer(async (req, res) => {
    const path = new URL(req.url, 'http://x').pathname
    if (path.startsWith('/api/')) {
      const key = path.slice(5)
      // 改动要一点时间才有答复，与真的程序一样
      const write = req.method !== 'GET'
      if (write) {
        let sent = ''
        for await (const part of req) sent += part
        writes.push([req.method, path, sent])
        await new Promise((ok) => setTimeout(ok, 120))
      }
      const body = scenes[scene][key] ?? replies[key] ?? (write ? {} : undefined)
      res.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
      return res.end(JSON.stringify(body ?? { error: 'not mocked: ' + path }))
    }
    const file = normalize(path)
    try {
      const data = await readFile(join(dist, file))
      res.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' }).end(data)
    } catch {
      res.writeHead(200, { 'Content-Type': 'text/html' }).end(await readFile(join(dist, 'index.html')))
    }
  })
  server.on('upgrade', (req, sock) => {
    const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64')
    sock.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`)
    sock.on('error', () => {})
    const set = req.url.startsWith('/ws/events') ? events : terms
    set.add(sock)
    sock.on('close', () => set.delete(sock))
    if (set === events) return sock.write(frame(1, Buffer.from(JSON.stringify({ type: 'status', status: scenes[scene].status }))))
    // 第一次从头发起；之后断线重连，能接上就只补一处缺失
    const from = new URL(req.url, 'http://x').searchParams.get('from')
    sock.write(frame(1, Buffer.from(JSON.stringify({ type: 'start', log: 'm', pos: 0, resumed: !!from && !restarted, time: Date.now() }))))
    sock.write(frame(1, Buffer.from(JSON.stringify({ type: 'status', deviceOpen: true, dtr: true, rts: true, client: 'service-laptop', viewers: 1 }))))
    if (from) return sock.write(frame(2, Buffer.concat([gap(12480), record(0, Date.now(), Buffer.from('back again\r\n'))])))
    sock.write(frame(2, traffic(req.url.includes('b1'), scene !== 'demo')))
  })
  return new Promise((ok) => server.listen(port, '127.0.0.1', () => ok({ url: `http://127.0.0.1:${server.address().port}`, writes, setScene: (s) => (scene = s), flood, dropTerms, setRates, close: () => (flood(0), server.closeAllConnections(), server.close()) })))
}

if (process.argv[1] === fileURLToPath(import.meta.url)) console.log((await start(7999)).url)
