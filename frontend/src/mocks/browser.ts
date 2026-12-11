import { http, HttpResponse } from 'msw'
import { setupWorker } from 'msw/browser'
import { API_BASE } from '../api/client'
import type { components } from '../api/schema'
import fixtures from './auth-fixtures.json'

type Schema = components['schemas']

export const mockInitData = fixtures.request.initData
const session: Schema['AuthSession'] = fixtures.session

let authenticated = false

function unauthorized() {
  const problem: Schema['Problem'] = fixtures.unauthorized
  return HttpResponse.json(problem, {
    status: problem.status,
    headers: { 'Content-Type': 'application/problem+json' },
  })
}

export const worker = setupWorker(
  http.post(API_BASE + '/auth/telegram', async ({ request }) => {
    const body: unknown = await request.json().catch(() => null)
    authenticated = false

    if (
      typeof body !== 'object' ||
      body === null ||
      !('initData' in body) ||
      body.initData !== mockInitData
    ) {
      return unauthorized()
    }

    authenticated = true
    return HttpResponse.json(session)
  }),

  http.delete(API_BASE + '/auth/session', () => {
    authenticated = false
    return new HttpResponse(null, { status: 204 })
  }),

  http.get(API_BASE + '/me', () => {
    if (!authenticated) return unauthorized()

    return HttpResponse.json(session.user)
  }),
)
