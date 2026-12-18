import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { config, enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { reactive } from 'vue'

vi.stubGlobal('__', (text: string) => text)
config.global.mocks = { __: (text: string) => text }
enableAutoUnmount(afterEach)

const {
	createResourceMock,
	createDocumentResourceMock,
	getCachedListResourceMock,
	getCachedResourceMock,
	updateOnboardingStepMock,
	toastMock,
	capturedSubmits,
} = vi.hoisted(() => {
	window.matchMedia ??= (() => ({
		matches: false,
		addEventListener: () => {},
		removeEventListener: () => {},
	})) as unknown as typeof window.matchMedia
	return {
		createResourceMock: vi.fn(),
		createDocumentResourceMock: vi.fn(),
		getCachedListResourceMock: vi.fn(),
		getCachedResourceMock: vi.fn(),
		updateOnboardingStepMock: vi.fn(),
		toastMock: { success: vi.fn(), error: vi.fn() },
		capturedSubmits: [] as Record<string, unknown>[],
	}
})

vi.mock('@/components/HeaderButton.vue', () => ({
	default: {
		inheritAttrs: false,
		props: ['label', 'loading'],
		template: `<button v-bind="$attrs">{{ label }}</button>`,
	},
}))

vi.mock('frappe-ui', () => ({
	createResource: createResourceMock,
	createDocumentResource: createDocumentResourceMock,
	getCachedListResource: getCachedListResourceMock,
	getCachedResource: getCachedResourceMock,
	toast: toastMock,
	call: vi.fn().mockResolvedValue({}),
	Combobox: { template: '<div />' },
	FormControl: { template: '<div />' },
	Dialog: {
		name: 'Dialog',
		props: ['open', 'title', 'size'],
		emits: ['update:open'],
		template: `<div v-if="open" role="dialog"><slot /><slot name="actions" /></div>`,
	},
}))

vi.mock('frappe-ui/experimental', () => ({
	InputLabel: { template: '<label />' },
	useInputLabeling: () => ({ inputId: 'id', labelId: 'label-id' }),
}))

vi.mock('@framework/ui/components/Onboarding/index', () => ({
	useOnboarding: () => ({ updateOnboardingStep: updateOnboardingStepMock }),
}))

vi.mock('@/components/Controls/Link.vue', () => ({
	default: {
		props: ['modelValue', 'doctype', 'label'],
		emits: ['update:modelValue'],
		template: `<label :data-testid="'link-' + doctype">
			<input :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" />
		</label>`,
	},
}))

vi.mock('@/components/Controls/BooleanSwitch.vue', () => ({
	default: { inheritAttrs: false, template: '<input type="checkbox" />' },
}))
vi.mock('@/components/Controls/Uploader.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Controls/VideoPreviewField.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Controls/MultiLink.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Controls/Select.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/RichTextEditor.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/pages/Batches/components/BatchCourses.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/pages/Batches/components/Assessments.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/components/Modals/NewMemberModal.vue', () => ({
	default: { template: '<div />' },
}))
vi.mock('@/utils', () => ({
	createLMSCategory: vi.fn(),
	getMetaInfo: vi.fn(),
	openSettings: vi.fn(),
	updateMetaInfo: vi.fn(),
}))
vi.mock('@/utils/format', () => ({
	getDateFormat: () => 'YYYY-MM-DD',
}))
vi.mock('@/composables/useKeyboardShortcuts', () => ({
	useKeyboardShortcuts: vi.fn(),
	saveShortcut: (fn: () => void) => fn,
}))

// @ts-expect-error JS SFC
import BatchCourseForm from '@/pages/Forms/BatchCourseForm.vue'
// @ts-expect-error JS SFC
import AssessmentForm from '@/pages/Forms/AssessmentForm.vue'
import BatchForm from '@/pages/Batches/BatchForm.vue'

describe('Batch course and batch settings save regression', () => {
	let listReload: ReturnType<typeof vi.fn>
	let overviewReload: ReturnType<typeof vi.fn>
	let detailsReload: ReturnType<typeof vi.fn>

	beforeEach(() => {
		capturedSubmits.length = 0
		toastMock.success.mockReset()
		toastMock.error.mockReset()
		updateOnboardingStepMock.mockReset()
		createResourceMock.mockReset()
		createDocumentResourceMock.mockReset()

		listReload = vi.fn()
		overviewReload = vi.fn()
		detailsReload = vi.fn()
		getCachedListResourceMock.mockReturnValue({ reload: listReload })
		getCachedResourceMock.mockReturnValue({ reload: overviewReload })
		;(window as unknown as Record<string, unknown>).read_only_mode = false
	})

	it('allows Batch Evaluator in BatchCourseForm, swallows onboarding error, and reloads caches', async () => {
		const router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/batches/:batchName', name: 'BatchDetail', component: { template: '<div />' } },
				{ path: '/batches/:batchName/course/new', name: 'NewBatchCourse', component: BatchCourseForm },
			],
		})
		await router.push('/batches/ai-master/course/new#settings')

		let capturedMakeParams: (() => unknown) | undefined
		createResourceMock.mockImplementation((opts: { makeParams?: () => unknown }) => {
			capturedMakeParams = opts.makeParams
			return {
				loading: false,
				submit: vi.fn(async (_params, handlers) => {
					handlers?.onSuccess?.({ name: 'bc-1' })
				}),
			}
		})

		updateOnboardingStepMock.mockImplementation(() => {
			throw new Error('onboarding not set up')
		})

		const wrapper = mount(BatchCourseForm, {
			props: { batchName: 'ai-master' },
			global: {
				plugins: [router],
				provide: {
					$user: reactive({
						data: {
							name: 'eval@example.com',
							is_moderator: false,
							is_evaluator: true,
							is_instructor: false,
							is_system_manager: true,
						},
					}),
					reloadBatchDetails: detailsReload,
				},
			},
		})

		await wrapper.find('[data-testid="link-LMS Course"] input').setValue('course-1')
		await wrapper.find('button').trigger('click')
		await flushPromises()

		expect(capturedMakeParams?.()).toEqual({
			doc: {
				doctype: 'Batch Course',
				course: 'course-1',
				evaluator: null,
				parent: 'ai-master',
				parenttype: 'LMS Batch',
				parentfield: 'courses',
			},
		})
		expect(listReload).toHaveBeenCalled()
		expect(overviewReload).toHaveBeenCalled()
		expect(detailsReload).toHaveBeenCalled()
		expect(toastMock.success).toHaveBeenCalled()
	})

	it('allows Batch Evaluator in AssessmentForm too', async () => {
		const router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/batches/:batchName', name: 'BatchDetail', component: { template: '<div />' } },
				{ path: '/batches/:batchName/assessment/new', name: 'NewAssessment', component: AssessmentForm },
			],
		})
		await router.push('/batches/ai-master/assessment/new#settings')

		createResourceMock.mockImplementation(() => ({
			loading: false,
			submit: vi.fn(async (_p, handlers) => handlers?.onSuccess?.({})),
		}))

		const wrapper = mount(AssessmentForm, {
			props: { batchName: 'ai-master' },
			global: {
				plugins: [router],
				provide: {
					$user: reactive({
						data: {
							name: 'eval@example.com',
							is_moderator: false,
							is_evaluator: true,
							is_instructor: false,
						},
					}),
					reloadBatchDetails: detailsReload,
				},
			},
		})

		expect(wrapper.find('[data-testid="assessment-fields"]').exists()).toBe(true)
	})

	it('omits unowned child tables when BatchForm saves settings', async () => {
		const router = createRouter({
			history: createMemoryHistory(),
			routes: [{ path: '/batches/:batchName', name: 'BatchDetail', component: { template: '<div />' } }],
		})
		await router.push('/batches/ai-master#settings')

		createResourceMock.mockReturnValue({ data: null, loading: false })
		const docState = reactive({
			doc: {
				name: 'ai-master',
				title: 'AI Master',
				start_date: '2026-01-01',
				end_date: '2026-02-01',
				start_time: '09:00:00',
				end_time: '11:00:00',
				timezone: 'Asia/Jakarta',
				description: 'desc',
				batch_details: '<p>details</p>',
				instructors: [{ instructor: 'inst@example.com' }],
				courses: [],
				assessment: [],
				timetable: [],
				timetable_legends: [],
				modified: '2026-01-01 00:00:00',
			},
			setValue: {
				submit: vi.fn((payload: Record<string, unknown>, handlers?: { onSuccess?: (d: unknown) => void }) => {
					capturedSubmits.push(payload)
					handlers?.onSuccess?.({ ...docState.doc, modified: '2026-01-01 00:01:00' })
				}),
			},
		})
		createDocumentResourceMock.mockReturnValue(docState)

		const batchProp = {
			data: { name: 'ai-master' },
			loading: false,
			fetched: true,
			reload: vi.fn(),
			submit: vi.fn(),
		}

		const wrapper = mount(BatchForm, {
			props: { batch: batchProp as any },
			global: {
				plugins: [router],
				provide: {
					$user: reactive({ data: { name: 'mod@example.com', is_moderator: true } }),
				},
				config: {
					globalProperties: { $dialog: vi.fn() } as any,
				},
			},
		})

		await flushPromises()
		;(wrapper.vm as unknown as { submitBatch: () => void }).submitBatch()
		await flushPromises()

		expect(capturedSubmits).toHaveLength(1)
		expect(capturedSubmits[0]).not.toHaveProperty('courses')
		expect(capturedSubmits[0]).not.toHaveProperty('assessment')
		expect(capturedSubmits[0]).not.toHaveProperty('timetable')
		expect(capturedSubmits[0]).not.toHaveProperty('timetable_legends')
		expect(capturedSubmits[0]).not.toHaveProperty('modified')
		expect(capturedSubmits[0]).toHaveProperty('instructors', [{ instructor: 'inst@example.com' }])
	})
})
