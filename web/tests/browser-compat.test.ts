import { afterEach, describe, expect, it, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import postcss from 'postcss'
import vm from 'node:vm'
import viewportUnitFallback from '../scripts/viewport-unit-fallback.mjs'
import { api } from '../src/api/http'
import { installPolyfills } from '../src/polyfills'

// The platform runs in Chromium-based Edge and Chrome from version 88 (sites keep older Edge releases). Edge 100
// showed the page shell only as tall as its content (100dvh), lost the :has styles, and sent every request without
// its query parameters (URLSearchParams.size). These tests keep such features out of the source.
const root = path.resolve(__dirname, '../src')
function sources(dir = root): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) return sources(full)
    return /\.(vue|ts|scss|css)$/.test(entry.name) ? [full] : []
  })
}
// Feature → first Chromium version with it. Built-ins with a polyfill in src/polyfills.ts (at, findLast, Object.hasOwn)
// are allowed; viewport units dvh/svh/lvh get a vh fallback from scripts/viewport-unit-fallback.mjs.
const forbidden: [RegExp, string][] = [
  [/:has\(/, ':has() selector (Chrome 105)'],
  [/color-mix\(/, 'color-mix() (Chrome 111)'],
  [/@layer\b/, '@layer (Chrome 99)'],
  [/@media[^{]*\((?:width|height)\s*[<>]/, 'media range syntax (Chrome 104)'],
  [/\bstructuredClone\(/, 'structuredClone (Chrome 98)'],
  [/\.(?:toSorted|toReversed|toSpliced)\(/, 'toSorted/toReversed/toSpliced (Chrome 110)'],
  [/\b(?:Object|Map)\.groupBy\(/, 'groupBy (Chrome 117)'],
  [/Promise\.withResolvers/, 'Promise.withResolvers (Chrome 119)'],
  [/Array\.fromAsync/, 'Array.fromAsync (Chrome 121)'],
  [/AbortSignal\.(?:timeout|any)\(/, 'AbortSignal.timeout/any (Chrome 103/116)'],
  [/URL\.(?:canParse|parse)\(/, 'URL.canParse/parse (Chrome 120/126)'],
  [/crypto\.randomUUID/, 'crypto.randomUUID (Chrome 92, https only)'],
  [/\b(?:query|params|search|searchParams|urlParams)\.size\b/, 'URLSearchParams.size (Chrome 113)'],
]

describe('旧版 Edge / Chrome 兼容', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('源码不使用 Chrome 88 之后才有且没有兜底的选择器与接口', () => {
    const hits: string[] = []
    for (const file of sources()) {
      if (file.endsWith(path.join('src', 'polyfills.ts'))) continue
      const lines = fs.readFileSync(file, 'utf8').split('\n')
      lines.forEach((line, index) => {
        for (const [pattern, name] of forbidden) if (pattern.test(line)) hits.push(`${path.relative(root, file)}:${index + 1} ${name}`)
      })
    }
    expect(hits).toEqual([])
  })

  it('样式表以外不写 dvh 等动态视口单位（构建只处理样式表，行内样式在旧浏览器里整条失效）', () => {
    const hits: string[] = []
    for (const file of sources()) {
      if (!/\.(vue|ts)$/.test(file)) continue
      const text = fs.readFileSync(file, 'utf8')
      const code = file.endsWith('.vue') ? text.split(/<style[\s>]/)[0]! : text
      code.split('\n').forEach((line, index) => {
        if (/\d(?:d|s|l)v[hw]\b/.test(line)) hits.push(`${path.relative(root, file)}:${index + 1}`)
      })
    }
    expect(hits).toEqual([])
  })

  it('没有 URLSearchParams.size 的浏览器里查询参数照常带上', async () => {
    const original = Object.getOwnPropertyDescriptor(URLSearchParams.prototype, 'size')
    Object.defineProperty(URLSearchParams.prototype, 'size', { configurable: true, get: () => undefined })
    try {
      const fetcher = vi.fn().mockResolvedValue(new Response('{"items":[]}', { status: 200 }))
      vi.stubGlobal('fetch', fetcher)
      await api.get('/api/environments/2/resources', { include_requirements: 1, limit: 20, empty: '', none: undefined })
      expect(fetcher.mock.calls[0]?.[0]).toBe('/api/environments/2/resources?include_requirements=1&limit=20')
      await api.get('/api/auth/me')
      expect(fetcher.mock.calls[1]?.[0]).toBe('/api/auth/me')
    } finally {
      if (original) Object.defineProperty(URLSearchParams.prototype, 'size', original)
    }
  })

  it('dvh 等动态视口单位改为 vh，原值放进 @supports 里只给认得的浏览器', async () => {
    const css = ':root{--edge:clamp(12px,3dvh,24px);--x:1px}.layout{height:100dvh;display:flex}'
      + '.dialog{max-height:calc(100dvh - 2 * var(--edge));padding:0}@media (max-width:767px){.list{max-height:min(46dvh,400px)}}.plain{height:100vh}'
    const out = (await postcss([viewportUnitFallback()]).process(css, { from: undefined })).css
    expect(out).toBe(':root{--edge:clamp(12px,3vh,24px);--x:1px}@supports (height: 1dvh){:root{--edge:clamp(12px,3dvh,24px)}}'
      + '.layout{height:100vh;display:flex}@supports (height: 1dvh){.layout{height:100dvh}}'
      + '.dialog{max-height:calc(100vh - 2 * var(--edge));padding:0}@supports (height: 1dvh){.dialog{max-height:calc(100dvh - 2 * var(--edge))}}'
      + '@media (max-width:767px){.list{max-height:min(46vh,400px)}@supports (height: 1dvh){.list{max-height:min(46dvh,400px)}}}.plain{height:100vh}')
    // Running it again changes nothing.
    expect((await postcss([viewportUnitFallback()]).process(out, { from: undefined })).css).toBe(out)
  })

  it('补齐 at、findLast 与 Object.hasOwn，且与原生一致', () => {
    // A separate realm without those built-ins stands for an older browser; the test realm keeps its own.
    const realm = vm.runInNewContext(`
      delete Array.prototype.at; delete String.prototype.at; delete Object.getPrototypeOf(Int8Array.prototype).at
      delete Array.prototype.findLast; delete Array.prototype.findLastIndex; delete Object.hasOwn;
      ({ Array, String, Object, Int8Array })`)
    installPolyfills(realm)
    const check = vm.runInNewContext(`(() => {
      const list = [1, 2, 3]
      return [list.at(-1), list.at(0), list.at(5), list.at(-4), 'abc'.at(-1), new Int8Array([4, 5]).at(-1),
        list.findLast(n => n < 3), list.findLastIndex(n => n > 5), Object.hasOwn({ a: 1 }, 'a'), Object.keys(Array.prototype).length]
    })()`, realm)
    expect(check).toEqual([3, 1, undefined, undefined, 'c', 5, 2, -1, true, 0])
    // Where the browser has them, its own methods stay.
    const native = Array.prototype.at
    installPolyfills(globalThis)
    expect(Array.prototype.at).toBe(native)
  })
})
