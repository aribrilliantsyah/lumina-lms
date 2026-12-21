import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { reactive } from 'vue'
import dayjs from 'dayjs'

vi.stubGlobal('__', (text: string) => text)
enableAutoUnmount(afterEach)

const { saveSubmit, getSingleSubmit, insertTemplateSubmit, toastSuccess, toastError, settingsState } =
	vi.hoisted(() => ({
		saveSubmit: vi.fn(),
		getSingleSubmit: vi.fn(),
		insertTemplateSubmit: vi.fn(),
		toastSuccess: vi.fn(),
		toastError: vi.fn(),
		settingsState: {
			data: { default_certificate_design: '' } as Record<string, any>,
			reload: vi.fn(),
		},
	}))

vi.mock('@/components/HeaderButton.vue', () => ({
	default: {
		inheritAttrs: false,
		props: ['label'],
		template: `<button v-bind="$attrs">{{ label }}</button>`,
	},
}))
vi.mock('@/stores/settings', () => ({
	useSettings: () => ({ settings: settingsState }),
}))
vi.mock('@/stores/session', () => ({
	sessionStore: () => ({ brand: { favicon: '' } }),
}))
vi.mock('@/utils', () => ({ validateFile: vi.fn() }))

vi.mock('@/components/Controls/BooleanSwitch.vue', () => ({
	default: {
		props: ['modelValue', 'label', 'description'],
		emits: ['update:modelValue'],
		template: `<label>{{ label }}<input type="checkbox" :checked="modelValue" @change="$emit('update:modelValue', $event.target.checked)" /></label>`,
	},
}))

vi.mock('frappe-ui', () => ({
	Button: {
		inheritAttrs: false,
		props: ['disabled', 'loading'],
		template: `<button v-bind="$attrs"><slot name="prefix" /><slot /></button>`,
	},
	FormControl: {
		props: ['modelValue', 'label'],
		emits: ['update:modelValue'],
		template: `<label>{{ label }}<input :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" /></label>`,
	},
	FileUploader: {
		name: 'FileUploader',
		props: ['private', 'fileTypes', 'validateFile'],
		template: `<div data-testid="uploader"><slot :openFileSelector="() => {}" :uploading="false" /></div>`,
	},
	createDocumentResource: vi.fn(() => undefined),
	createResource: vi.fn((opts: any) => {
		if (opts.url === 'frappe.client.get_single_value') {
			return { loading: false, submit: getSingleSubmit }
		}
		if (opts.url === 'frappe.client.insert') {
			return { loading: false, submit: insertTemplateSubmit }
		}
		return { loading: false, submit: saveSubmit }
	}),
	toast: { success: toastSuccess, error: toastError },
	usePageMeta: vi.fn(),
}))

import CertificateDesignEditor from '@/components/CertificateDesignEditor.vue'
import CertificateSettings from '@/pages/CertificateSettings.vue'
import CertificateTemplateForm from '@/pages/Forms/CertificateTemplateForm.vue'
import {
	createDefaultCertificateDesign,
	parseCertificateDesignJson,
	previewCertificateNumber,
	serializeCertificateDesign,
} from '@/utils/certificateDesign'

describe('certificateDesign helpers', () => {
	it('parses legacy and full DAK design payloads cleanly', () => {
		const legacy = parseCertificateDesignJson(
			JSON.stringify({
				layout: 'frame',
				paper: 'A4 landscape',
				accent: '#b7791f',
				title: 'Honorary',
				logos: [{ url: '/files/l1.png' }],
				signatures: [{ name: 'Alice', title: 'Director', image: '/files/s1.png' }],
			})
		)
		expect(legacy.templateKey).toBe('frame')
		expect(legacy.paperSize).toBe('a4_landscape')
		expect(legacy.templateColor).toBe('gold')
		expect(legacy.titleText).toBe('Honorary')
		expect(legacy.logos[0].url).toBe('/files/l1.png')
		expect(legacy.signatures[0].signerName).toBe('Alice')
	})

	it('formats certificate number tokens accurately', () => {
		const num = previewCertificateNumber(
			'CERT/{YEAR}/{EVENT}/{SEQ}',
			'Pelatihan Digital Marketing',
			new Date(2026, 4, 15)
		)
		expect(num).toBe('CERT/2026/PDM/0001')
	})
})

describe('CertificateDesignEditor', () => {
	it('renders full editor controls when enabled and emits serialized JSON', async () => {
		const emitted: string[] = []
		const wrapper = mount(CertificateDesignEditor, {
			props: {
				modelValue: '',
				courseTitle: 'Pelatihan K3',
				'onUpdate:modelValue': (v: string) => emitted.push(v),
			},
			global: { mocks: { __: (t: string) => t } },
		})

		await wrapper.find('[data-testid="enable-custom-design"]').trigger('click')
		expect(emitted.length).toBeGreaterThan(0)
		const parsed = JSON.parse(emitted[emitted.length - 1])
		expect(parsed.templateKey).toBe('classic')
		expect(parsed.paperSize).toBe('a4_landscape')
		expect(parsed.showQrCode).toBe(true)
		expect(Object.keys(parsed.textStyles)).toHaveLength(13)
	})

	it('supports alwaysOpen mode with enable toggle, multi-TTD, and multi-logo', async () => {
		const state = reactive({
			val: serializeCertificateDesign(createDefaultCertificateDesign()),
		})
		const wrapper = mount(CertificateDesignEditor, {
			props: {
				modelValue: state.val,
				alwaysOpen: true,
				showEnableToggle: true,
				courseTitle: 'Bootcamp Go',
				'onUpdate:modelValue': (v: string) => {
					state.val = v
				},
			},
			global: { mocks: { __: (t: string) => t } },
		})

		expect(wrapper.text()).toContain('Classic Center')
		expect(wrapper.text()).toContain('Bold Diagonal')
		expect(wrapper.text()).toContain('Appearance & Style per Text Element')
		expect(wrapper.text()).toContain('Signatures (Multi-Signature)')
		expect(wrapper.text()).toContain('Certificate Logos (Multi-Logo)')
		expect(wrapper.text()).toContain('Show Verification QR Code')
	})
})

describe('CertificateSettings page', () => {
	it('blocks non-moderators from saving LMS certificate settings', async () => {
		const router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/certificates', name: 'Certificates', component: { template: '<div />' } },
				{ path: '/certificates/settings', name: 'CertificateSettings', component: CertificateSettings },
			],
		})
		await router.push({ name: 'CertificateSettings' })

		const wrapper = mount(CertificateSettings, {
			global: {
				plugins: [router],
				provide: {
					$user: { data: { name: 'inst@example.com', is_instructor: true } },
					$dayjs: dayjs,
				},
				mocks: { __: (t: string) => t },
			},
		})
		await flushPromises()
		expect(wrapper.text()).toContain('Hanya Moderator atau System Manager')
		expect(wrapper.find('[data-testid="certificate-settings-save"]').exists()).toBe(false)
	})

	it('allows moderators to save default_certificate_design to LMS Settings', async () => {
		saveSubmit.mockReset()
		saveSubmit.mockImplementation(async (_params: any, opts: any) => {
			opts?.onSuccess?.({})
			return {}
		})
		toastSuccess.mockReset()
		settingsState.data.default_certificate_design = ''

		const router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/certificates', name: 'Certificates', component: { template: '<div />' } },
				{ path: '/certificates/settings', name: 'CertificateSettings', component: CertificateSettings },
			],
		})
		await router.push({ name: 'CertificateSettings' })

		const wrapper = mount(CertificateSettings, {
			global: {
				plugins: [router],
				provide: {
					$user: { data: { name: 'mod@example.com', is_moderator: true } },
					$dayjs: dayjs,
				},
				mocks: { __: (t: string) => t },
			},
		})
		await flushPromises()

		await wrapper.find('[data-testid="certificate-settings-save"]').trigger('click')
		await flushPromises()
		expect(saveSubmit).toHaveBeenCalledTimes(1)
		expect(toastSuccess).toHaveBeenCalled()
	})
})

describe('CertificateTemplateForm', () => {
	it('creates a reusable certificate template without requiring a member', async () => {
		insertTemplateSubmit.mockReset()
		insertTemplateSubmit.mockImplementation(async (_params: any, opts: any) => {
			opts?.onSuccess?.({})
			return {}
		})
		toastSuccess.mockReset()
		toastError.mockReset()

		const router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/certificates', name: 'Certificates', component: { template: '<div />' } },
				{ path: '/certificates/templates/new', name: 'NewCertificateTemplate', component: CertificateTemplateForm },
			],
		})
		await router.push({ name: 'NewCertificateTemplate' })

		const wrapper = mount(CertificateTemplateForm, {
			global: {
				plugins: [router],
				provide: {
					$user: { data: { name: 'inst@example.com', is_instructor: true } },
				},
				mocks: { __: (t: string) => t },
			},
		})
		await flushPromises()

		// No member field required
		expect(wrapper.text()).not.toContain('Member')
		const titleInput = wrapper.find('[data-testid="certificate-template-title"] input')
		await titleInput.setValue('Sertifikat Pelatihan K3')
		await wrapper.find('[data-testid="certificate-template-save"]').trigger('click')
		await flushPromises()

		expect(toastError).not.toHaveBeenCalled()
		expect(insertTemplateSubmit).toHaveBeenCalledTimes(1)
		expect(toastSuccess).toHaveBeenCalled()
	})
})
