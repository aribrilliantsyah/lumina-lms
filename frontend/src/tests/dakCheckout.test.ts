/** Paid courses are bought on dak.co.id when the server sets dak_checkout_url. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { dakCheckoutUrl } from '@/utils/dakCheckout'
import CourseCardOverlay from '@/components/CourseCardOverlay.vue'
import Billing from '@/pages/Billing.vue'

const { submitted } = vi.hoisted(() => ({ submitted: [] as string[] }))

vi.mock('frappe-ui', () => ({
	Badge: { template: '<span><slot /></span>' },
	Button: {
		props: ['route', 'href'],
		template: `<a v-if="href" :href="href" data-testid="btn"><slot /></a><span v-else-if="route" data-testid="route-btn" :data-route="route.name"><slot /></span><button v-else><slot /></button>`,
	},
	Breadcrumbs: { template: '<div />' },
	FormControl: { template: '<span />' },
	Combobox: { template: '<span />' },
	call: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
	usePageMeta: vi.fn(),
	createResource: (opts: { url: string }) =>
		reactive({
			data: null,
			loading: false,
			reload: vi.fn(),
			submit: vi.fn(() => submitted.push(opts.url)),
		}),
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@framework/ui/telemetry/index', () => ({
	useTelemetry: () => ({ capture: vi.fn() }),
}))
vi.mock('@/components/CertificationLinks.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/VideoPreview.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Courses/CourseCover.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Layouts/pages/PageHeader.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Layouts/pages/PageBody.vue', () => ({
	default: { template: '<div><slot /></div>' },
}))
vi.mock('@/components/NotPermitted.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Controls/Link.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/stores/session', () => ({
	sessionStore: () => ({ brand: { favicon: '' } }),
}))

vi.stubGlobal('__', (s: string) => s)

type W = Window & { dak_checkout_url?: string }

afterEach(() => {
	delete (window as W).dak_checkout_url
	submitted.length = 0
})

describe('dakCheckoutUrl', () => {
	it('builds {base}/{course}/beli, trimming a trailing slash', () => {
		;(window as W).dak_checkout_url = 'https://dak.co.id/kursus/'
		expect(dakCheckoutUrl('go-basics')).toBe(
			'https://dak.co.id/kursus/go-basics/beli'
		)
	})
	it('encodes the course name', () => {
		;(window as W).dak_checkout_url = 'https://dak.co.id/kursus'
		expect(dakCheckoutUrl('a b/c')).toBe(
			'https://dak.co.id/kursus/a%20b%2Fc/beli'
		)
	})
	it('is null without the boot key', () => {
		expect(dakCheckoutUrl('go-basics')).toBeNull()
	})
})

const paidCourse = () => ({
	data: {
		name: 'go-basics',
		paid_course: true,
		price: 'Rp 150.000',
		instructors: [],
	},
})

const mountOverlay = () =>
	mount(CourseCardOverlay, {
		props: { course: paidCourse() as never },
		global: {
			provide: { $user: { data: { name: 's@x.com', is_moderator: false } } },
			mocks: { __: (s: string) => s },
		},
	})

describe('CourseCardOverlay buy button', () => {
	it('links a paid course to the DAK checkout when configured', () => {
		;(window as W).dak_checkout_url = 'https://dak.co.id/kursus/'
		const w = mountOverlay()
		const a = w.get('[data-testid="btn"]')
		expect(a.attributes('href')).toBe('https://dak.co.id/kursus/go-basics/beli')
		expect(w.find('[data-testid="route-btn"]').exists()).toBe(false)
	})
	it('keeps the Billing route without the boot key', () => {
		const w = mountOverlay()
		expect(w.get('[data-testid="route-btn"]').attributes('data-route')).toBe(
			'Billing'
		)
		expect(w.find('[data-testid="btn"]').exists()).toBe(false)
	})
})

describe('Billing page with DAK checkout', () => {
	const mountBilling = (type: string) =>
		mount(Billing, {
			props: { type, name: 'go-basics' },
			global: {
				provide: { $user: { data: { name: 's@x.com' } } },
				mocks: { __: (s: string) => s },
				stubs: { RouterLink: true },
			},
		})

	it('sends a direct course billing URL to DAK', async () => {
		;(window as W).dak_checkout_url = 'https://dak.co.id/kursus'
		const replace = vi.fn()
		vi.stubGlobal('location', { ...window.location, replace })
		mountBilling('course')
		await flushPromises()
		expect(replace).toHaveBeenCalledWith(
			'https://dak.co.id/kursus/go-basics/beli'
		)
		expect(submitted).not.toContain('lms.lms.api.validate_billing_access')
		vi.unstubAllGlobals()
		vi.stubGlobal('__', (s: string) => s)
	})
	it('leaves batch billing alone', async () => {
		;(window as W).dak_checkout_url = 'https://dak.co.id/kursus'
		const replace = vi.fn()
		vi.stubGlobal('location', { ...window.location, replace })
		mountBilling('batch')
		await flushPromises()
		expect(replace).not.toHaveBeenCalled()
		expect(submitted).toContain('lms.lms.api.validate_billing_access')
		vi.unstubAllGlobals()
		vi.stubGlobal('__', (s: string) => s)
	})
})
