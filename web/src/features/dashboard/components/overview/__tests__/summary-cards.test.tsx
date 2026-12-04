/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { QuotaDataItem } from '@/features/dashboard/types'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { SummaryCards } from '../summary-cards'

let client: QueryClient
let quotaDataItems: QuotaDataItem[]

beforeEach(() => {
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'dashboard-user',
    role: 1,
    quota: 1_000_000,
    used_quota: 250_000,
    request_count: 12,
  })
  quotaDataItems = []
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    switch (url) {
      case '/api/status':
        return {
          data: {
            success: true,
            data: {
              display_in_currency: true,
            },
          },
        }
      case '/api/data/self':
        return {
          data: {
            success: true,
            data: quotaDataItems,
          },
        }
      default:
        throw new Error(`Unexpected summary cards request: ${url}`)
    }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  window.localStorage.clear()
  vi.restoreAllMocks()
})

async function renderSummaryCards() {
  const router = createRouter({
    routeTree: createRootRoute({ component: SummaryCards }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('SummaryCards credit remaining panel', () => {
  it('uses theme-consistent surfaces and shared StatusBadge without hardcoded dark background', async () => {
    const { container } = await renderSummaryCards()
    await screen.findByText('Credit remaining')

    const panel = container.querySelector<HTMLElement>(
      '[data-slot="credit-remaining-panel"]'
    )
    expect(panel).not.toBeNull()
    expect(panel).not.toHaveClass('bg-[#080d19]')

    const html = panel?.outerHTML ?? ''
    expect(html).not.toContain('bg-[#080d19]')
    expect(html).not.toMatch(/\btext-slate-/)
    expect(html).not.toMatch(/\bborder-white\//)

    const statusBadge = panel?.querySelector('[data-slot="status-badge"]')
    expect(statusBadge).not.toBeNull()
    expect(statusBadge).toHaveTextContent('Healthy')
  })

  it('displays healthy status, no-recent-usage runway, and wallet link when balance is positive without recent usage', async () => {
    const { container } = await renderSummaryCards()
    await screen.findByText('No recent usage')

    const panel = container.querySelector<HTMLElement>(
      '[data-slot="credit-remaining-panel"]'
    )
    const statusBadge = panel?.querySelector('[data-slot="status-badge"]')
    expect(statusBadge).toHaveTextContent('Healthy')
    expect(statusBadge).toHaveClass('text-success')

    const walletLink = screen.getByRole('button', { name: 'Wallet' })
    expect(walletLink).toHaveAttribute('href', '/wallet')
  })

  it('displays low-balance caution state when 24h usage leaves less than 3 days of runway', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'dashboard-user',
      role: 1,
      quota: 500_000,
      used_quota: 1_000_000,
      request_count: 20,
    })
    quotaDataItems = [
      {
        created_at: Math.floor(Date.now() / 1000) - 600,
        quota: 1_000_000,
        count: 5,
      },
    ]

    const { container } = await renderSummaryCards()

    await waitFor(() => {
      const panel = container.querySelector<HTMLElement>(
        '[data-slot="credit-remaining-panel"]'
      )
      const statusBadge = panel?.querySelector('[data-slot="status-badge"]')
      expect(statusBadge).toHaveTextContent('Low balance')
      expect(statusBadge).toHaveClass('text-warning')
    })

    const runwayValue = screen.getByText('Less than 1 day left')
    expect(runwayValue).toHaveClass('text-warning')
  })

  it('displays balance-depleted critical state when remaining quota is zero', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'dashboard-user',
      role: 1,
      quota: 0,
      used_quota: 500_000,
      request_count: 5,
    })

    const { container } = await renderSummaryCards()
    await screen.findByText('Credit remaining')

    const panel = container.querySelector<HTMLElement>(
      '[data-slot="credit-remaining-panel"]'
    )
    const statusBadge = panel?.querySelector('[data-slot="status-badge"]')
    expect(statusBadge).toHaveTextContent('Balance depleted')
    expect(statusBadge).toHaveClass('text-destructive')

    const depletedMatches = screen.getAllByText('Balance depleted')
    const runwayValue = depletedMatches.find(
      (element) => element.closest('[data-slot="status-badge"]') === null
    )
    expect(runwayValue).toBeDefined()
    expect(runwayValue).toHaveClass('text-destructive')
  })
})
