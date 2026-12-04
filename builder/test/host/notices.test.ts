/**
 * Host notices: discarding a restored draft needs a second confirmation, permanent autosave errors
 * stop retrying and are reported once, and the notice strings are translated (host/notices-tr.ts).
 */
import fs from 'node:fs'
import path from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/builder/i18n'
import { AUTOSAVE_RETRY_MS, createCmsHost, isPermanentSaveError } from '../../host/cms-host'
import { NOTICES_TR, tn } from '../../host/notices-tr'
import { messageFor } from '../../host/rest'
import { strippedText, successMessage } from '../../host/publish'
import { PAGE, makeBoot, makeDoc, mockFetch, restErr } from './helpers'

const AUTOSAVE = 'web-builder/v2/documents/42/autosave'
const base = { 'GET web-builder/v2/prefs': { json: {} }, 'GET web-builder/v2/library': { json: [] }, 'POST web-builder/v2/documents/42/lock': { json: { lock: null, expires: '' } } }
const draft = { doc: makeDoc('draft'), page: PAGE, baseRev: 3, savedAt: '2026-11-02T09:00:00Z' }

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-11-06T12:00:00Z'))
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  setLocale('en_US')
})

const draftPrompt = (host: ReturnType<typeof createCmsHost>) => host.ui.getState().notices.find((x) => x.key === 'draft')!

describe('discarding a restored draft', () => {
  it('asks a second time and keeps the draft when the user backs out', async () => {
    const m = mockFetch({ ...base, [`DELETE ${AUTOSAVE}`]: { json: { deleted: true } } })
    const reload = vi.fn()
    const host = createCmsHost(makeBoot({ draft }), { fetch: m.fetch, local: null, reload })
    await host.start()
    host.ui.answer(draftPrompt(host).id, 'discard')
    await vi.advanceTimersByTimeAsync(0)
    const sure = draftPrompt(host)
    expect(sure.tone).toBe('error')
    expect(sure.message).toMatch(/cannot be undone/)
    host.ui.answer(sure.id, 'cancel')
    await vi.advanceTimersByTimeAsync(0)
    expect(m.find('DELETE', AUTOSAVE)).toHaveLength(0)
    expect(reload).not.toHaveBeenCalled()
    expect(host.session.stopped).toBeFalsy()
    host.dispose()
  })

  it('shows an error instead of reloading when the DELETE fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    const m = mockFetch({ ...base, [`DELETE ${AUTOSAVE}`]: restErr(500, 'db_error') })
    const reload = vi.fn()
    const host = createCmsHost(makeBoot({ draft }), { fetch: m.fetch, local: null, reload })
    await host.start()
    host.ui.answer(draftPrompt(host).id, 'discard')
    await vi.advanceTimersByTimeAsync(0)
    host.ui.answer(draftPrompt(host).id, 'discard')
    await vi.advanceTimersByTimeAsync(0)
    expect(m.find('DELETE', AUTOSAVE)).toHaveLength(1)
    expect(reload).not.toHaveBeenCalled()
    const err = draftPrompt(host)
    expect(err.title).toBe('Your changes could not be discarded')
    host.ui.answer(err.id, 'reload')
    await vi.advanceTimersByTimeAsync(0)
    expect(reload).toHaveBeenCalledTimes(1)
    host.dispose()
  })
})

describe('autosave: permanent errors', () => {
  it('classifies statuses', () => {
    for (const s of [400, 404, 413, 422]) expect(isPermanentSaveError(s)).toBe(true)
    for (const s of [0, 401, 403, 408, 409, 429, 500, 503]) expect(isPermanentSaveError(s)).toBe(false)
  })

  it('stops retrying on 413, reports once, and tries again after the next change', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    const m = mockFetch({ [`PUT ${AUTOSAVE}`]: [restErr(413, 'wb_too_large'), restErr(413, 'wb_too_large'), { json: { savedAt: 'x', rev: 3 } }] })
    const host = createCmsHost(makeBoot(), { fetch: m.fetch, local: null })
    const p = host.autosaver.save(makeDoc('big'), PAGE).then(() => 'resolved', (e: unknown) => e)
    await vi.advanceTimersByTimeAsync(0)
    // Rejected so the editor shows "not saved", but quiet: no second toast, the host notice says it.
    expect(await p).toMatchObject({ quiet: true })
    const notices = () => host.ui.getState().notices.filter((n) => n.key === 'autosave')
    expect(notices()).toHaveLength(1)
    expect(notices()[0].message).toBe('This page is too large to save. Remove large images or some sections and try again.')
    expect(notices()[0].timeout).toBeUndefined()
    expect(host.autosaver.pending).toBe(true)
    await vi.advanceTimersByTimeAsync(AUTOSAVE_RETRY_MS.reduce((a, b) => a + b, 0) * 3)
    expect(m.find('PUT', AUTOSAVE)).toHaveLength(1)

    // The next edit tries once more; the same failure does not stack another notice.
    host.autosaver.save(makeDoc('big2'), PAGE).catch(() => undefined)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(m.find('PUT', AUTOSAVE)).toHaveLength(2)
    expect(notices()).toHaveLength(1)
    const firstId = notices()[0].id
    expect(firstId).toBeGreaterThan(0)

    // A smaller page saves and clears the notice.
    void host.autosaver.save(makeDoc('small'), PAGE)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(m.find('PUT', AUTOSAVE)).toHaveLength(3)
    expect(notices()).toHaveLength(0)
    expect(host.autosaver.pending).toBe(false)
  })
})

describe('Turkish notices', () => {
  it('translates host notices in the tr locale', () => {
    setLocale('tr_TR')
    expect(messageFor(413)).toBe('Bu sayfa kaydedilemeyecek kadar büyük. Büyük görselleri ya da bazı bölümleri kaldırıp tekrar deneyin.')
    expect(messageFor(503)).toBe('Bir sorun oldu. Çalışmanız güvende; birazdan tekrar deneyin.')
    expect(messageFor(401)).toBe('Oturumunuz kapandı. Başka bir sekmede yeniden giriş yapın; değişiklikleriniz burada duruyor.')
    expect(strippedText('html-sections')).toBe('Hesabınız özel kod yayınlayamıyor; kod bölümleri kaldırıldı. Bir yönetici sizin için yayınlayabilir.')
    expect(strippedText('css')).toBe('Güvenlik için bazı stiller kaldırıldı. Bir şey bozuk görünürse yöneticinize sorun.')
    expect(successMessage('publish')).toBe('Sayfa yayınlandı')
    expect(tn('{n} images', { n: 3 })).toBe('3 görsel')
    setLocale('en_US')
    expect(successMessage('publish')).toBe('Page published')
  })

  it('every literal tn() call has an entry with the same placeholders', () => {
    const dir = path.resolve(__dirname, '../../host')
    const files = fs.readdirSync(dir).filter((f) => /\.tsx?$/.test(f) && f !== 'notices-tr.ts')
    const used = new Set<string>()
    for (const f of files) {
      const src = fs.readFileSync(path.join(dir, f), 'utf8')
      for (const m of src.matchAll(/\btn\((?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)")/g)) used.add(m[1] ?? m[2])
    }
    expect(used.size).toBeGreaterThan(50)
    const ph = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((x) => x[1]).sort().join(',')
    for (const s of used) {
      expect(NOTICES_TR[s], s).toBeTypeOf('string')
      expect(ph(NOTICES_TR[s]), s).toBe(ph(s))
    }
  })
})
