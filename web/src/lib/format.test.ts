import { describe, expect, it } from 'vitest'
import { compactURL, errorText, formatDate, levelClass } from './format'

describe('formatDate', () => {
  it('returns a dash for empty input', () => {
    expect(formatDate('')).toBe('—')
    expect(formatDate(undefined)).toBe('—')
  })
  it('returns a dash for invalid input', () => {
    expect(formatDate('not-a-date')).toBe('—')
  })
  it('formats an ISO timestamp', () => {
    expect(formatDate('2026-12-09T21:00:00Z')).toMatch(/\d{2}\.\d{2}\.\d{4}/)
  })
})

describe('compactURL', () => {
  it('keeps short values', () => {
    expect(compactURL('https://bot.example.com/')).toBe('https://bot.example.com/')
  })
  it('truncates long values', () => {
    const out = compactURL('https://example.com/' + 'a'.repeat(100), 20)
    expect(out.length).toBeLessThanOrEqual(20)
    expect(out.endsWith('…')).toBe(true)
  })
  it('handles empty input', () => {
    expect(compactURL('')).toBe('—')
  })
})

describe('errorText', () => {
  it('uses the message of an Error', () => {
    expect(errorText(new Error('boom'))).toBe('boom')
  })
  it('falls back for unknown values', () => {
    expect(errorText('nope')).toBe('неизвестная ошибка')
  })
})

describe('levelClass', () => {
  it('maps levels to classes', () => {
    expect(levelClass('error')).toBe('err')
    expect(levelClass('warn')).toBe('warn')
    expect(levelClass('info')).toBe('ok')
  })
})
