import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import {
	createMemoryHistory,
	createRouter,
	RouterView,
	type Router,
} from 'vue-router'
import { defineComponent, h } from 'vue'
import type { FrappeResourceError } from 'frappe-ui'

vi.stubGlobal('__', (text: string) => text)
enableAutoUnmount(afterEach)

String.prototype.format = function (this: string, ...args: unknown[]): string {
	return this.replace(/{(\d+)}/g, (match, index) =>
		args[Number(index)] === undefined ? match : String(args[Number(index)])
	)
}

const {
	programResource,
	enrollSubmit,
	programsReload,
	createResourceMock,
	toastSuccess,
	toastError,
} = vi.hoisted(() => {
	window.matchMedia ??= (() => ({
		matches: false,
		addEventListener: () => {},
		removeEventListener: () => {},
	})) as unknown as typeof window.matchMedia
	return {
		programResource: {
			data: null as Record<string, unknown> | null,
			error: null as FrappeResourceError | null,
			loading: false,
			fetch: vi.fn(),
			reload: vi.fn(),
		},
		enrollSubmit: vi.fn(),
		programsReload: vi.fn(),
		createResourceMock: vi.fn(),
		toastSuccess: vi.fn(),
		toastError: vi.fn(),
	}
})

vi.mock('frappe-ui', () => ({
	createResource: createResourceMock,
	toast: { success: toastSuccess, error: toastError },
	usePageMeta: vi.fn(),
	Badge: { template: `<span><slot /></span>` },
	Button: {
		inheritAttrs: false,
		props: ['loading', 'variant', 'route'],
		template: `<button v-bind="$attrs"><slot /></button>`,
	},
	Tooltip: { inheritAttrs: false, template: `<div><slot /></div>` },
}))

vi.mock('@/stores/session', () => ({
	sessionStore: () => ({
		brand: { favicon: '/favicon.png' },
	}),
}))

vi.mock('@/stores/settings', () => ({
	useSettings: () => ({
		programs: { reload: programsReload },
	}),
}))

vi.mock('@/components/Layouts/pages/PageHeader.vue', () => ({
	default: { template: `<div data-testid="page-header"><slot /></div>` },
}))

vi.mock('@/components/Layouts/pages/PageBody.vue', () => ({
	default: {
		template: `<div><slot name="name" /><slot /></div>`,
	},
}))

vi.mock('@/components/SkeletonLoader.vue', () => ({
	default: { template: `<div data-testid="skeleton-loader" />` },
}))

vi.mock('@/components/CourseCard.vue', () => ({
	default: {
		props: ['course'],
		emits: ['click'],
		template: `<div data-testid="course-card" @click="$emit('click')">{{ course.title }}</div>`,
	},
}))

import ProgramDetail from '@/pages/Programs/ProgramDetail.vue'

const PROGRAM_URL = 'lms.lms.utils.get_program_details'
const ENROLL_URL = 'lms.lms.utils.enroll_in_program'

const makeRouter = (): Router =>
	createRouter({
		history: createMemoryHistory(),
		routes: [
			{
				path: '/programs',
				name: 'Programs',
				component: defineComponent({ render: () => h('div', 'PROGRAMS') }),
			},
			{
				path: '/programs/:programName',
				name: 'ProgramDetail',
				component: ProgramDetail,
				props: true,
			},
			{
				path: '/courses/:courseName',
				name: 'CourseDetail',
				component: defineComponent({ render: () => h('div', 'COURSE DETAIL') }),
			},
		],
	})

const mountPage = async (
	router: Router,
	user: Record<string, unknown> | null
) => {
	const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
		global: {
			plugins: [router],
			provide: { $user: { data: user } },
			mocks: { __: (text: string) => text },
		},
	})
	await flushPromises()
	return wrapper
}

describe('ProgramDetail', () => {
	beforeEach(() => {
		programResource.data = null
		programResource.error = null
		programResource.loading = false
		programResource.fetch.mockReset()
		programResource.reload.mockReset()
		enrollSubmit.mockReset()
		programsReload.mockReset()
		toastSuccess.mockReset()
		toastError.mockReset()
		createResourceMock.mockReset()
		createResourceMock.mockImplementation((options: { url: string }) => {
			if (options.url === PROGRAM_URL) {
				return Object.assign(programResource, {
					makeParams: options.makeParams,
				})
			}
			if (options.url === ENROLL_URL) {
				return {
					submit: enrollSubmit,
					loading: false,
					makeParams: options.makeParams,
				}
			}
			return { submit: vi.fn(), loading: false }
		})
	})

	it('renders courses and enroll banner for an unenrolled student arriving via deep link', async () => {
		programResource.data = {
			name: 'AI Destination',
			is_enrolled: false,
			enforce_course_order: 1,
			courses: [
				{ name: 'intro-ai', title: 'Intro to AI', eligible: true },
				{ name: 'ml-ops', title: 'MLOps', eligible: false },
			],
		}
		const router = makeRouter()
		await router.push('/programs/AI%20Destination')
		const wrapper = await mountPage(router, {
			name: 'budi@example.com',
			is_student: true,
		})

		expect(programResource.fetch).toHaveBeenCalledTimes(1)
		expect(router.currentRoute.value.name).toBe('ProgramDetail')
		expect(
			wrapper.find('[data-testid="program-enroll-banner"]').exists()
		).toBe(true)
		expect(wrapper.html()).toContain('Intro to AI')
		expect(wrapper.html()).toContain('MLOps')

		enrollSubmit.mockImplementation(
			(_values: unknown, options: { onSuccess: () => void }) =>
				options.onSuccess()
		)
		await wrapper.find('[data-testid="program-detail-enroll"]').trigger('click')
		expect(enrollSubmit).toHaveBeenCalledTimes(1)
		expect(programResource.reload).toHaveBeenCalledTimes(1)
		expect(programsReload).toHaveBeenCalledTimes(1)
		expect(toastSuccess).toHaveBeenCalled()
	})

	it('hides enroll banner and shows progress for an enrolled student', async () => {
		programResource.data = {
			name: 'AI Destination',
			is_enrolled: true,
			progress: 50,
			enforce_course_order: 1,
			courses: [
				{ name: 'intro-ai', title: 'Intro to AI', eligible: true },
				{ name: 'ml-ops', title: 'MLOps', eligible: false },
			],
		}
		const router = makeRouter()
		await router.push('/programs/AI%20Destination')
		const wrapper = await mountPage(router, {
			name: 'budi@example.com',
			is_student: true,
		})

		expect(
			wrapper.find('[data-testid="program-enroll-banner"]').exists()
		).toBe(false)
		expect(wrapper.html()).toContain('50% completed')

		// Locked course cannot be opened when enforce_course_order is on
		const cards = wrapper.findAll('[data-testid="course-card"]')
		await cards[1].trigger('click')
		await flushPromises()
		expect(router.currentRoute.value.name).toBe('ProgramDetail')

		// Eligible course navigates to CourseDetail
		await cards[0].trigger('click')
		await flushPromises()
		expect(router.currentRoute.value.name).toBe('CourseDetail')
		expect(router.currentRoute.value.params.courseName).toBe('intro-ai')
	})

	it('shows error state instead of blank page when program fails to load', async () => {
		programResource.error = Object.assign(
			new Error('You are not authorized to view the details of this program.'),
			{
				messages: [
					'You are not authorized to view the details of this program.',
				],
			}
		)
		const router = makeRouter()
		await router.push('/programs/AI%20Destination')
		const wrapper = await mountPage(router, null)

		expect(wrapper.html()).toContain('Program unavailable')
		expect(wrapper.html()).toContain(
			'You are not authorized to view the details of this program.'
		)
	})
})
