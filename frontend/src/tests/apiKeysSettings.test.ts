import { describe, expect, it, vi } from 'vitest'

vi.hoisted(() => {
	// The settings tree pulls in plyr through @/utils; plyr reads matchMedia on import.
	window.matchMedia ??= (() => ({
		matches: false,
		addEventListener: () => {},
		removeEventListener: () => {},
	})) as unknown as typeof window.matchMedia
})
vi.stubGlobal('__', (s: string) => s)
vi.mock('@framework/ui/telemetry/index', () => ({}))
vi.mock('@framework/ui/components/Onboarding/index', () => ({}))
vi.mock('@/stores/user', () => ({
	usersStore: () => ({ userResource: { data: { is_system_manager: true } } }),
}))

import {
	apiScopes,
	browserUnsafeScopes,
	canManageApiKeys,
	invalidIps,
	invalidOrigins,
	outcomeLabels,
	outcomeTheme,
	parseIpList,
} from '@/components/Settings/ApiKeys/apiKeys'
import { settingsTree } from '@/components/Settings/settings'

describe('API key helpers', () => {
	it('splits the allowlist on lines, commas and spaces', () => {
		expect(parseIpList('203.0.113.10\n10.0.0.0/16,  192.168.1.1 \n\n')).toEqual([
			'203.0.113.10',
			'10.0.0.0/16',
			'192.168.1.1',
		])
	})

	it('flags entries that are not an IP or CIDR', () => {
		expect(invalidIps(['10.0.0.1', '10.0.0.0/8', '2001:db8::1', '2001:db8::/32'])).toEqual([])
		expect(invalidIps(['999.1.1.1', 'example.com', '10.0.0.0/33', 'localhost'])).toEqual([
			'999.1.1.1',
			'example.com',
			'10.0.0.0/33',
			'localhost',
		])
	})

	it('accepts only bare website origins', () => {
		expect(invalidOrigins(['https://www.example.com', 'http://localhost:5173', 'https://a.b.co/'])).toEqual([])
		expect(invalidOrigins(['example.com', 'https://x.com/page', 'ftp://x.com', 'https://x.com?a=1'])).toEqual([
			'example.com',
			'https://x.com/page',
			'ftp://x.com',
			'https://x.com?a=1',
		])
	})

	it('keeps browser keys read-only', () => {
		expect(browserUnsafeScopes(['courses:read'], ['https://x.com'])).toEqual([])
		expect(browserUnsafeScopes(['courses:read', 'participants:write'], ['https://x.com'])).toEqual([
			'participants:write',
		])
		expect(browserUnsafeScopes(['participants:write'], [])).toEqual([])
	})

	it('matches the scopes the server accepts', () => {
		expect(apiScopes.map((s) => s.value)).toEqual([
			'courses:read',
			'participants:read',
			'participants:write',
			'enrollments:write',
		])
	})

	it('labels every outcome the server records', () => {
		for (const o of [
			'ok',
			'missing_key',
			'invalid_key',
			'revoked',
			'expired',
			'ip_denied',
			'origin_denied',
			'scope_denied',
			'rate_limited',
			'client_error',
			'error',
		]) {
			expect(outcomeLabels[o]).toBeTruthy()
		}
		expect(outcomeTheme('ok')).toBe('green')
		expect(outcomeTheme('revoked')).toBe('red')
		expect(outcomeTheme('rate_limited')).toBe('orange')
	})

	it('is shown to system managers only', () => {
		expect(canManageApiKeys()).toBe(true)
		const group = settingsTree.find((g) => g.label === 'API')
		expect(group?.items.map((i) => i.slug)).toEqual(['api-keys', 'api-logs'])
		for (const item of group!.items) {
			expect(item.condition).toBe(canManageApiKeys)
			expect(item.page.kind).toBe('custom')
		}
	})

	it('has no Website (homepage) settings page any more', () => {
		const slugs = settingsTree.flatMap((g) => g.items.map((i) => i.slug))
		expect(slugs).not.toContain('website')
	})
})
