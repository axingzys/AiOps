import { describe, expect, it, vi } from 'vitest'
import {
  createTransferSpeedTracker,
  extractDroppedEntries,
  formatTransferEta,
  formatTransferSpeed,
  sha256Hex,
  sha256HexSync,
} from './desktopTransferControl'

describe('desktopTransferControl', () => {
  it('computes NIST SHA-256 vectors identically in pure-TS HTTP fallback and WebCrypto', async () => {
    const empty = new Uint8Array(0)
    const abc = new TextEncoder().encode('abc')
    expect(sha256HexSync(empty)).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855')
    expect(sha256HexSync(abc)).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
    await expect(sha256Hex(abc)).resolves.toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')

    vi.stubGlobal('crypto', { subtle: undefined })
    await expect(sha256Hex(abc)).resolves.toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
    vi.unstubAllGlobals()
  })

  it('recursively extracts dropped folders and files with Windows backslash relative paths', async () => {
    const rootFile = new File(['abc'], 'readme.txt')
    const nestedFile = new File(['binary'], 'agent.exe')

    const makeDirReader = (entries: any[]) => {
      let called = false
      return {
        readEntries: (cb: (items: any[]) => void) => {
          if (!called) {
            called = true
            cb(entries)
          } else {
            cb([])
          }
        },
      }
    }

    const folderEntry = {
      isFile: false,
      isDirectory: true,
      name: 'deploy',
      createReader: () => makeDirReader([
        {
          isFile: false,
          isDirectory: true,
          name: 'bin',
          createReader: () => makeDirReader([
            {
              isFile: true,
              isDirectory: false,
              name: 'agent.exe',
              file: (cb: (f: File) => void) => cb(nestedFile),
            },
          ]),
        },
      ]),
    }
    const rootFileEntry = {
      isFile: true,
      isDirectory: false,
      name: 'readme.txt',
      file: (cb: (f: File) => void) => cb(rootFile),
    }

    const dt = {
      items: [
        { kind: 'file', webkitGetAsEntry: () => folderEntry, getAsFile: () => null },
        { kind: 'file', webkitGetAsEntry: () => rootFileEntry, getAsFile: () => rootFile },
      ],
      files: [],
    } as unknown as DataTransfer

    const result = await extractDroppedEntries(dt)
    expect(result.directoryCount).toBe(2)
    expect(result.fileCount).toBe(2)
    expect(result.totalBytes).toBe(9)
    expect(result.entries).toMatchObject([
      { name: 'deploy', isDirectory: true },
      { name: 'bin', path: 'deploy', isDirectory: true },
      { name: 'agent.exe', path: 'deploy\\bin', size: 6 },
      { name: 'readme.txt', size: 3 },
    ])
  })

  it('tracks smoothed throughput and formats speed and ETA', () => {
    expect(formatTransferSpeed(2 * 1024 * 1024)).toBe('2.0 MiB/s')
    expect(formatTransferEta(45)).toBe('剩余 45 秒')
    expect(formatTransferEta(125)).toBe('剩余 2 分 5 秒')

    const tracker = createTransferSpeedTracker()
    tracker.update(0, 10 * 1024 * 1024, 1000)
    const snap = tracker.update(2 * 1024 * 1024, 10 * 1024 * 1024, 2000)
    expect(snap.speedLabel).toBe('2.0 MiB/s')
    expect(snap.etaLabel).toBe('剩余 4 秒')
  })
})
