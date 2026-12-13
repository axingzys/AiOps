import { afterAll, afterEach, beforeAll } from 'vitest'
import { setupServer } from 'msw/node'

/**
 * Unit tests opt in to handlers per suite. Any accidental live request fails so
 * CI cannot become dependent on a developer cluster or another external API.
 */
export const unitTestServer = setupServer()

beforeAll(() => unitTestServer.listen({ onUnhandledRequest: 'error' }))
afterEach(() => unitTestServer.resetHandlers())
afterAll(() => unitTestServer.close())
