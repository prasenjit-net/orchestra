import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { HealthResponse } from '../types'
import { ApiError, healthApi } from './api'

const fetchMock = vi.fn<typeof fetch>()

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('API client responses', () => {
  it('returns the decoded body on success', async () => {
    const payload: HealthResponse = {
      status: 'ok',
      service: 'orchestra',
      env: 'test',
      time: '2026-01-01T00:00:00Z',
      version: { version: 'dev', commit: '', buildDate: '' },
      documents: [],
    }
    fetchMock.mockResolvedValueOnce(Response.json(payload))

    await expect(healthApi.get()).resolves.toEqual(payload)
  })

  it('preserves the status, error message, and code returned by the API', async () => {
    fetchMock.mockResolvedValueOnce(Response.json(
      { error: 'Service unavailable', code: 'service_unavailable' },
      { status: 503 },
    ))

    await expect(healthApi.get()).rejects.toEqual(expect.objectContaining({
      name: 'ApiError',
      status: 503,
      message: 'Service unavailable',
      code: 'service_unavailable',
    }))
  })

  it('reports the HTTP status when the error response is not JSON', async () => {
    fetchMock.mockResolvedValueOnce(new Response('<h1>Bad Gateway</h1>', { status: 502 }))

    await expect(healthApi.get()).rejects.toEqual(expect.objectContaining({
      name: 'ApiError',
      status: 502,
      message: 'HTTP 502',
    }))
  })

  it('notifies the UI of an unauthorized response and still rejects the request', async () => {
    const eventTarget = new EventTarget()
    const onUnauthorized = vi.fn()
    eventTarget.addEventListener('orchestra:unauthorized', onUnauthorized)
    vi.stubGlobal('window', eventTarget)
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'Unauthorized' }, { status: 401 }))

    await expect(healthApi.get()).rejects.toBeInstanceOf(ApiError)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })
})
