import { usersStore } from '@/stores/user'

/** Scopes an API key can hold, with the words shown next to each checkbox. */
export const apiScopes = [
	{
		value: 'courses:read',
		label: 'Read courses',
		description: 'List published courses with their outline, to show them on another website.',
	},
	{
		value: 'participants:read',
		label: 'Read participants',
		description: 'List participants and see their enrollments.',
	},
	{
		value: 'participants:write',
		label: 'Manage participants',
		description: 'Create, update and deactivate participant accounts.',
	},
	{
		value: 'enrollments:write',
		label: 'Manage enrollments',
		description: 'Enroll participants in courses and batches, or remove them.',
	},
] as const

export type ApiScope = (typeof apiScopes)[number]['value']

export interface ApiKey {
	id: number
	name: string
	prefix: string
	scopes: ApiScope[]
	allowed_ips: string[]
	allowed_origins: string[]
	rate_limit: number
	expires_at: string | null
	revoked_at: string | null
	revoked_reason: string
	last_used_at: string | null
	last_used_ip: string
	created_by: string
	created_at: string
}

export interface ApiKeyRow {
	key: ApiKey
	status: 'active' | 'revoked' | 'expired'
	calls_24h: number
	failures_24h: number
}

export interface ApiLogRow {
	id: number
	at: string
	key_id: number | null
	key_prefix: string
	key_name: string
	method: string
	path: string
	status: number
	outcome: string
	ip: string
	user_agent: string
	duration_ms: number
	error: string
}

export interface ApiAlert {
	level: 'warning' | 'danger'
	kind: string
	key_id?: number
	key?: string
	ip?: string
	count: number
	message: string
}

/** Human words for each log outcome. */
export const outcomeLabels: Record<string, string> = {
	ok: 'OK',
	missing_key: 'No key',
	invalid_key: 'Invalid key',
	revoked: 'Revoked key',
	expired: 'Expired key',
	ip_denied: 'IP blocked',
	origin_denied: 'Website blocked',
	scope_denied: 'No permission',
	rate_limited: 'Rate limited',
	client_error: 'Bad request',
	error: 'Server error',
}

export const outcomeTheme = (outcome: string): 'green' | 'orange' | 'red' | 'gray' => {
	if (outcome === 'ok') return 'green'
	if (outcome === 'client_error' || outcome === 'rate_limited') return 'orange'
	if (outcome === 'error') return 'gray'
	return 'red'
}

/** API keys live behind System Manager, like the Google integrations. */
export const canManageApiKeys = (): boolean => {
	const { userResource } = usersStore()
	return Boolean(userResource?.data?.is_system_manager)
}

/** Parse the allowlist textarea: one IP or CIDR per line or comma. */
export const parseIpList = (text: string): string[] =>
	text
		.split(/[\s,]+/)
		.map((s) => s.trim())
		.filter(Boolean)

/** A bare origin: scheme and host (and port), no path. */
export const invalidOrigins = (list: string[]): string[] =>
	list.filter((s) => {
		try {
			const u = new URL(s)
			return !['http:', 'https:'].includes(u.protocol) || (u.pathname !== '/' && u.pathname !== '') || !!u.search || !!u.username || !/^https?:\/\/[^/]+\/?$/i.test(s)
		} catch {
			return true
		}
	})

/** Browser keys may only read courses: a web page shows its key to every visitor. */
export const browserUnsafeScopes = (scopes: string[], origins: string[]): string[] =>
	origins.length ? scopes.filter((s) => s !== 'courses:read') : []

const ipv4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/([0-9]|[12]\d|3[0-2]))?$/
const ipv6 = /^[0-9a-f:]+(\/(\d|[1-9]\d|1[01]\d|12[0-8]))?$/i

/** The entries that are neither an IP nor a CIDR range. */
export const invalidIps = (list: string[]): string[] =>
	list.filter((s) => !ipv4.test(s) && !(s.includes(':') && ipv6.test(s)))
