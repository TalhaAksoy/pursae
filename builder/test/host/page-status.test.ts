import { afterEach, describe, expect, it } from 'vitest'
import { doneLabel, isUnpublished, statusLabel } from '@/builder/pageStatus'
import { setLocale } from '@/builder/i18n'

afterEach(() => setLocale('en'))

describe('top bar page status (patch 0025)', () => {
  it('never calls a draft page published', () => {
    expect(statusLabel('draft', false)).toEqual({ text: 'Draft', tone: 'draft' })
    expect(statusLabel('auto-draft', true).text).toBe('Draft')
    expect(isUnpublished('draft')).toBe(true)
    expect(isUnpublished('auto-draft')).toBe(true)
    expect(isUnpublished('publish')).toBe(false)
    expect(isUnpublished(undefined)).toBe(false)
  })

  it('shows the real status and unpublished changes separately', () => {
    expect(statusLabel('publish', false)).toEqual({ text: 'Published', tone: 'live' })
    expect(statusLabel('publish', true)).toEqual({ text: 'Published · unpublished changes', tone: 'pending' })
    expect(statusLabel('future', false).text).toBe('Scheduled')
    expect(statusLabel('pending', false).text).toBe('Pending review')
    expect(statusLabel('pending', true).text).toBe('Pending review · unpublished changes')
    expect(doneLabel('future')).toBe('Scheduled')
    expect(doneLabel('pending')).toBe('Pending review')
    expect(doneLabel('publish')).toBe('Published')
  })

  it('keeps the old dirty-only labels without a host status', () => {
    expect(statusLabel(undefined, true).text).toBe('Draft')
    expect(statusLabel(undefined, false).text).toBe('Published')
  })

  it('is translated', () => {
    setLocale('tr')
    expect(statusLabel('draft', false).text).toBe('Taslak')
    expect(statusLabel('publish', true).text).toBe('Yayında · yayınlanmamış değişiklik var')
    expect(statusLabel('pending', false).text).toBe('İncelemede')
  })
})
