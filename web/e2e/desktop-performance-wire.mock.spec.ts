import { expect, test, type WebSocketRoute } from '@playwright/test'
import { readFileSync } from 'node:fs'

// Local protocol peers exercise the actual packaged WASM without Windows or
// real credentials. Performance tests stop at Client Info; resize completes
// activation and deliberately holds the reactivation acknowledgement.
const certificate = Buffer.from(readFileSync(new URL('./fixtures/rdp-handshake-cert.pem', import.meta.url), 'utf8').replace(/-----[^-]+-----|\s/g, ''), 'base64')
const bytes = (hex: string) => Buffer.from(hex.replace(/\s/g, ''), 'hex')
const concat = (...items: Uint8Array[]) => Buffer.concat(items)
const der = (tag: number | Buffer, payload: Buffer): Buffer => concat(
  typeof tag === 'number' ? Buffer.from([tag]) : tag,
  payload.length < 128 ? Buffer.from([payload.length]) : payload.length < 256 ? Buffer.from([0x81, payload.length]) : Buffer.from([0x82, payload.length >> 8, payload.length & 255]),
  payload,
)
const tpkt = (payload: Buffer) => {
  const header = bytes('03 00 00 00 02 f0 80')
  header.writeUInt16BE(header.length + payload.length, 2)
  return concat(header, payload)
}
const perLength = (size: number) => size < 128 ? Buffer.from([size]) : Buffer.from([0x80 | size >> 8, size & 255])

function cleanPathResponse() {
  return der(0x30, concat(
    der(0xa0, der(0x02, bytes('0d 3e'))),
    der(0xa6, der(0x04, bytes('03 00 00 13 0e d0 00 00 00 00 00 02 00 08 00 01 00 00 00'))),
    der(0xa7, der(0x30, der(0x04, certificate))),
    der(0xa9, der(0x0c, Buffer.from('127.0.0.1'))),
  ))
}

function connectResponse() {
  // MS-RDPBCGR server core, network (no static channels) and security (TLS).
  const gcc = bytes('01 0c 0c 00 04 00 08 00 01 00 00 00 03 0c 08 00 eb 03 00 00 02 0c 0c 00 00 00 00 00 00 00 00 00')
  const conference = concat(bytes('14 76 0a 01 01 00 01 c0 00 4d 63 44 6e'), perLength(gcc.length), gcc)
  const userData = concat(bytes('00 05 00 14 7c 00 01'), perLength(conference.length), conference)
  const parameters = der(0x30, bytes('02 01 22 02 01 03 02 01 00 02 01 01 02 01 00 02 01 01 02 03 00 ff ff 02 01 02'))
  return tpkt(der(bytes('7f 66'), concat(bytes('0a 01 00 02 01 00'), parameters, der(0x04, userData))))
}

function readPerformanceFlags(mcs: Buffer) {
  // MCS SendDataRequest: tag, initiator, channel, priority, PER user-data size.
  const dataOffset = 6 + ((mcs[6]! & 0x80) ? 2 : 1)
  expect(mcs.readUInt16LE(dataOffset) & 0x40).toBe(0x40) // SEC_INFO_PKT
  const info = mcs.subarray(dataOffset + 4)
  const terminator = (info.readUInt32LE(4) & 0x10) ? 2 : 1 // INFO_UNICODE
  let offset = 18
  for (let field = 0; field < 5; field++) offset += info.readUInt16LE(8 + field * 2) + terminator
  offset += 2 // addressFamily
  offset += 2 + info.readUInt16LE(offset) // clientAddress, including terminator
  offset += 2 + info.readUInt16LE(offset) // clientDir, including terminator
  offset += 172 + 4 // TS_TIME_ZONE_INFORMATION + clientSessionId
  return info.readUInt32LE(offset)
}

const sendData = (payload: Buffer) => tpkt(concat(bytes('68 00 01 03 eb 70'), perLength(payload.length), payload))
const fontMap = () => sendData(bytes('1a 00 17 00 ea 03 ea 03 01 00 00 02 08 00 28 00 00 00 00 00 00 00 03 00 04 00'))

function demandActive(width: number, height: number) {
  // TS_GENERAL_CAPABILITYSET and TS_BITMAP_CAPABILITYSET; no graphics codecs.
  const general = bytes('01 00 18 00 01 00 03 00 00 02 00 00 00 00 1d 04 00 00 00 00 00 00 01 01')
  const bitmap = bytes('02 00 1c 00 18 00 01 00 01 00 01 00 00 05 00 04 00 00 01 00 01 00 00 00 01 00 00 00')
  bitmap.writeUInt16LE(width, 12); bitmap.writeUInt16LE(height, 14)
  const pdu = concat(bytes('00 00 11 00 ea 03 ea 03 01 00 04 00 38 00 52 44 50 00 02 00 00 00'), general, bitmap, bytes('00 00 00 00'))
  pdu.writeUInt16LE(pdu.length, 0)
  return sendData(pdu)
}

function bottomRightBitmap(width: number, height: number) {
  // Uncompressed 8×8 RGB rectangle at the negotiated desktop's bottom right.
  const bitmap = Buffer.alloc(4 + 18 + 8 * 8 * 3)
  const fields = [1, 1, width - 8, height - 8, width - 1, height - 1, 8, 8, 24, 0, 192]
  fields.forEach((value, index) => bitmap.writeUInt16LE(value, index * 2))
  for (let i = 22; i < bitmap.length; i += 3) bitmap.set([0x33, 0x66, 0xcc], i)
  const update = concat(bytes('01 00 00'), bitmap)
  update.writeUInt16LE(bitmap.length, 1)
  return concat(bytes('00'), perLength(update.length + 3), update)
}

test('真实 WASM 只在重激活完成后同步画布、会话分辨率和回调，采用服务端确认值', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop-1440', 'Protocol behavior is viewport-independent')
  let peer: WebSocketRoute | undefined, activated = 0, holdFinalization = false, clientInfoSeen = false
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.route('**/rdp-resize-fixture', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html><body><canvas id="screen"></canvas></body></html>' }))
  await page.routeWebSocket('**/rdp-resize-peer', socket => {
    peer = socket
    socket.onMessage(data => {
      const message = Buffer.from(data)
      if (message[0] === 0x30) { socket.send(cleanPathResponse()); return }
      for (let offset = 0; offset < message.length;) {
        const length = message.readUInt16BE(offset + 2)
        const mcs = message.subarray(offset + 7, offset + length)
        offset += length
        if (mcs[0] === 0x7f) socket.send(connectResponse())
        else if (mcs[0] === 0x28) socket.send(tpkt(bytes('2e 00 00 06')))
        else if (mcs[0] === 0x38) socket.send(tpkt(concat(bytes('3e 00'), mcs.subarray(1), mcs.subarray(3))))
        else if (mcs[0] === 0x64) {
          if (!clientInfoSeen) {
            clientInfoSeen = true
            socket.send(sendData(bytes('80 00 00 00 ff 03 14 00 07 00 00 00 02 00 00 00 04 00 00 00')))
            socket.send(demandActive(800, 600))
          } else {
            const pdu = mcs.subarray(6 + ((mcs[6]! & 0x80) ? 2 : 1))
            if ((pdu.readUInt16LE(2) & 0xf) === 7 && pdu[14] === 0x27) {
              activated++
              if (!holdFinalization) socket.send(fontMap())
            }
          }
        }
      }
    })
  })
  await page.goto('/rdp-resize-fixture')
  await page.evaluate(async () => {
    const backend = await import(/* @vite-ignore */ '/node_modules/@devolutions/iron-remote-desktop-rdp/iron-remote-desktop-rdp.js')
    await backend.init('OFF')
    const state = (window as any).resizeWire = { error: '', session: undefined, callbacks: [] }
    const canvas = document.querySelector('canvas')!
    const snapshot = () => {
      const size = state.session.desktopSize()
      return { width: size.width, height: size.height, canvasWidth: canvas.width, canvasHeight: canvas.height }
    }
    state.snapshot = snapshot
    const builder = new backend.Backend.SessionBuilder()
      .username('fixture-user').password('fixture-password').destination('fixture.invalid:3389')
      .proxyAddress(`ws://${location.host}/rdp-resize-peer`).authToken('fixture-token')
      .desktopSize(new backend.Backend.DesktopSize(1920, 1080)).renderCanvas(canvas)
      .setCursorStyleCallback(() => {}).setCursorStyleCallbackContext({})
      .canvasResizedCallback(() => state.callbacks.push(snapshot()))
      .extension(backend.enableCredssp(false))
    void builder.connect().then((session: any) => { state.session = session; return session.run() })
      .catch((error: any) => { state.error = typeof error.backtrace === 'function' ? error.backtrace() : String(error) })
  })
  const snapshot = () => page.evaluate(() => {
    const state = (window as any).resizeWire
    return { ...(state.session ? state.snapshot() : {}), error: state.error, callbacks: state.callbacks }
  })
  await expect.poll(snapshot).toMatchObject({ width: 800, height: 600, canvasWidth: 800, canvasHeight: 600, error: '' })
  // Even without Display Control, servers may initiate a size change. Keep
  // the previous canvas until the server's complete activation sequence.
  holdFinalization = true
  peer!.send(sendData(bytes('0c 00 16 00 ea 03 ea 03 01 00 00 00')))
  peer!.send(demandActive(1280, 1000))
  await expect.poll(() => activated).toBe(2)
  expect(await snapshot()).toEqual({ width: 800, height: 600, canvasWidth: 800, canvasHeight: 600, callbacks: [], error: '' })
  peer!.send(fontMap())
  await expect.poll(snapshot).toEqual({ width: 1280, height: 1000, canvasWidth: 1280, canvasHeight: 1000, callbacks: [{ width: 1280, height: 1000, canvasWidth: 1280, canvasHeight: 1000 }], error: '' })
  // A second, differently shaped size must also propagate, not the initial size.
  peer!.send(sendData(bytes('0c 00 16 00 ea 03 ea 03 01 00 00 00')))
  peer!.send(demandActive(1928, 1118))
  await expect.poll(() => activated).toBe(3)
  peer!.send(fontMap())
  await expect.poll(snapshot).toMatchObject({ width: 1928, height: 1118, canvasWidth: 1928, canvasHeight: 1118, error: '' })
  expect((await snapshot()).callbacks).toHaveLength(2)
  // Verify the decoding image AND softbuffer stride, not just canvas attributes.
  peer!.send(bottomRightBitmap(1928, 1118))
  await expect.poll(() => page.evaluate(() => Array.from(document.querySelector('canvas')!.getContext('2d')!.getImageData(1927, 1117, 1, 1).data))).toEqual([204, 102, 51, 255])
  expect(errors).toEqual([])
  peer!.close()
})

for (const [mode, flags] of [['low_bandwidth', 0xaf], ['high_quality', 0x180]] as const) {
  test(`真实 WASM 在 ${mode} 握手中发送正确的性能标志`, async ({ page }, testInfo) => {
    test.skip(testInfo.project.name !== 'desktop-1440', 'Wire encoding is viewport-independent')
    let sentFlags: number | undefined
    const receivedTypes: string[] = []
    await page.route('**/rdp-performance-fixture', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html><body></body></html>' }))
    await page.routeWebSocket('**/rdp-performance-peer', socket => {
      socket.onMessage(data => {
        const message = Buffer.from(data)
        if (message[0] === 0x30) { receivedTypes.push('cleanpath'); socket.send(cleanPathResponse()); return }
        for (let offset = 0; offset < message.length;) {
          const length = message.readUInt16BE(offset + 2)
          const mcs = message.subarray(offset + 7, offset + length)
          offset += length
          receivedTypes.push(mcs[0]!.toString(16))
          if (mcs[0] === 0x7f) socket.send(connectResponse())
          else if (mcs[0] === 0x28) socket.send(tpkt(bytes('2e 00 00 06')))
          else if (mcs[0] === 0x38) socket.send(tpkt(concat(bytes('3e 00'), mcs.subarray(1), mcs.subarray(3))))
          else if (mcs[0] === 0x64) { sentFlags = readPerformanceFlags(mcs); socket.close() }
        }
      })
    })
    await page.goto('/rdp-performance-fixture')
    await page.evaluate(async flags => {
      // Vite serves the real npm archive's bundled JS and embedded WASM here.
      const path = '/node_modules/@devolutions/iron-remote-desktop-rdp/iron-remote-desktop-rdp.js'
      const backend = await import(/* @vite-ignore */ path)
      await backend.init('OFF')
      const builder = new backend.Backend.SessionBuilder()
        .username('fixture-user').password('fixture-password').destination('fixture.invalid:3389')
        .proxyAddress(`ws://${location.host}/rdp-performance-peer`).authToken('fixture-token')
        .desktopSize(new backend.Backend.DesktopSize(1920, 1080))
        .renderCanvas(document.createElement('canvas'))
        .setCursorStyleCallback(() => {}).setCursorStyleCallbackContext({})
        // NLA is disabled only for this local mock peer; production keeps NLA.
        .extension(backend.enableCredssp(false))
        .extension(backend.performanceFlags(flags))
      ;(window as any).rdpHandshakeError = ''
      void builder.connect().catch((error: any) => { (window as any).rdpHandshakeError = typeof error.backtrace === 'function' ? error.backtrace() : String(error) })
    }, flags)
    await expect.poll(async () => ({ flags: sentFlags, trace: receivedTypes, error: await page.evaluate(() => (window as any).rdpHandshakeError) }), { timeout: 10_000 }).toMatchObject({ flags })
  })
}
