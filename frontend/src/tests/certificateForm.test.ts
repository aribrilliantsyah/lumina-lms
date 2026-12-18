import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import {
	createMemoryHistory,
	createRouter,
	RouterView,
	type Router,
} from 'vue-router'
import { defineComponent, h, reactive } from 'vue'
import dayjs from 'dayjs'

vi.stubGlobal('__', (text: string) => text)
enableAutoUnmount(afterEach)

const { docResource, insertOptions, insertSubmit, setValueSubmit, toastError } =
	vi.hoisted(() => {
		window.matchMedia ??= (() => ({
			matches: false,
			addEventListener: () => {},
			removeEventListener: () => {},
		})) as unknown as typeof window.matchMedia
		return {
			docResource: { current: null as any },
			insertOptions: { current: null as any },
			insertSubmit: vi.fn(),
			setValueSubmit: vi.fn(),
			toastError: vi.fn(),
		}
	})

vi.mock('@/components/HeaderButton.vue', () => ({
	default: {
		inheritAttrs: false,
		props: ['label'],
		template: `<button v-bind="$attrs">{{ label }}</button>`,
	},
}))
vi.mock('@/stores/settings', () => ({ useSettings: () => ({}) }))
vi.mock('@/stores/user', () => ({ usersStore: () => ({ userResource: {} }) }))
vi.mock('@/utils', () => ({ validateFile: vi.fn() }))
vi.mock('@/utils/format', () => ({ getDateFormat: () => 'DD-MM-YYYY' }))

vi.mock('frappe-ui', () => ({
	createDocumentResource: vi.fn((options: any) =>
		options.name ? docResource.current : undefined
	),
	createResource: vi.fn((options: any) => {
		insertOptions.current = options
		return { loading: false, submit: insertSubmit }
	}),
	toast: { success: vi.fn(), error: toastError },
	Dialog: {
		props: ['open', 'title', 'size'],
		template: `<div v-if="open" role="dialog"><h2>{{ title }}</h2><slot /><slot name="actions" /></div>`,
	},
	Button: { template: `<button><slot name="prefix" /><slot /></button>` },
	FileUploader: { template: `<div data-testid="uploader" />` },
	TabButtons: {
		props: ['modelValue', 'options'],
		emits: ['update:modelValue'],
		template: `<div><button v-for="o in options" :key="o.value" :data-tab="o.value" @click="$emit('update:modelValue', o.value)">{{ o.label }}</button></div>`,
	},
	FormControl: {
		props: ['modelValue', 'label', 'type'],
		emits: ['update:modelValue'],
		template: `<label>{{ label }}<input :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" /></label>`,
	},
}))
vi.mock('frappe-ui/experimental', () => ({
	InputLabel: { props: ['label'], template: `<span>{{ label }}</span>` },
}))
vi.mock('@/components/Controls/Link.vue', () => ({
	default: {
		props: ['modelValue', 'label', 'doctype'],
		emits: ['update:modelValue'],
		template: `<label>{{ label }}<input :data-doctype="doctype" :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" /></label>`,
	},
}))
vi.mock('@/components/Controls/BooleanSwitch.vue', () => ({
	default: { props: ['modelValue', 'label'], template: `<div />` },
}))

import CertificateForm from '@/pages/Forms/CertificateForm.vue'

const List = defineComponent({ render: () => h('div', [h(RouterView)]) })
const makeRouter = (): Router =>
	createRouter({
		history: createMemoryHistory(),
		routes: [
			{
				path: '/certificates',
				name: 'Certificates',
				component: List,
				children: [
					{ path: 'new', name: 'NewCertificate', component: CertificateForm },
					{
						path: 'edit/:certificateName',
						name: 'CertificateForm',
						component: CertificateForm,
						props: true,
					},
				],
			},
		],
	})

const mountAt = async (to: any, user: Record<string, unknown>) => {
	const router = makeRouter()
	await router.push(to)
	const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
		global: {
			plugins: [router],
			provide: { $user: { data: user }, $dayjs: dayjs },
			stubs: { teleport: true },
			mocks: { __: (t: string) => t },
		},
	})
	await flushPromises()
	return wrapper
}

const moderator = { name: 'mod@example.com', is_moderator: true }
const student = { name: 's@example.com' }

const setInput = async (wrapper: any, doctype: string, value: string) => {
	await wrapper.find(`input[data-doctype="${doctype}"]`).setValue(value)
}
const setByLabel = async (wrapper: any, label: string, value: string) => {
	const field = wrapper
		.findAll('label')
		.find((l: any) => l.text().startsWith(label))
	await field.find('input').setValue(value)
}
const save = async (wrapper: any) => {
	await wrapper.find('[data-testid="certificate-save"]').trigger('click')
	await flushPromises()
}

describe('CertificateForm', () => {
	beforeEach(() => {
		insertSubmit.mockReset()
		setValueSubmit.mockReset()
		toastError.mockReset()
		docResource.current = reactive({
			doc: null as any,
			setValue: { submit: setValueSubmit, loading: false },
		})
		Object.defineProperty(window, 'innerWidth', {
			value: 1024,
			writable: true,
			configurable: true,
		})
	})

	it('refuses users who cannot manage certificates', async () => {
		const wrapper = await mountAt({ name: 'NewCertificate' }, student)
		expect(wrapper.find('[data-testid="certificate-fields"]').exists()).toBe(false)
		expect(wrapper.html()).toContain('not permitted')
	})

	it('issues a generated certificate with an empty number left to the server', async () => {
		const wrapper = await mountAt({ name: 'NewCertificate' }, moderator)
		expect(wrapper.html()).toContain('Issue Certificate')
		await setInput(wrapper, 'User', 'stud@example.com')
		await setInput(wrapper, 'LMS Course', 'go-101')
		await save(wrapper)

		expect(toastError).not.toHaveBeenCalled()
		expect(insertSubmit).toHaveBeenCalledTimes(1)
		const doc = insertOptions.current.makeParams().doc
		expect(doc).toMatchObject({
			doctype: 'LMS Certificate',
			source: 'Generated',
			member: 'stud@example.com',
			course: 'go-101',
			certificate_number: null,
			certificate_file: null,
			published: 1,
		})
		expect(doc.issue_date).toBe(dayjs().format('YYYY-MM-DD'))
	})

	it('needs a PDF for an uploaded certificate and keeps the manual number', async () => {
		const wrapper = await mountAt({ name: 'NewCertificate' }, moderator)
		await wrapper.find('[data-tab="Uploaded"]').trigger('click')
		expect(wrapper.find('[data-testid="certificate-upload"]').exists()).toBe(true)
		await setInput(wrapper, 'User', 'stud@example.com')
		await setByLabel(wrapper, 'Certificate number', 'K3/2026/001')
		await setByLabel(wrapper, 'Certificate title', 'Basic Safety')
		await save(wrapper)
		expect(insertSubmit).not.toHaveBeenCalled()
		expect(toastError).toHaveBeenCalledWith('Upload the certificate PDF.')
	})

	it('asks for a course, batch or title', async () => {
		const wrapper = await mountAt({ name: 'NewCertificate' }, moderator)
		await setInput(wrapper, 'User', 'stud@example.com')
		await save(wrapper)
		expect(insertSubmit).not.toHaveBeenCalled()
		expect(toastError).toHaveBeenCalledWith(
			'Choose a course or batch, or enter a certificate title.'
		)
	})

	it('edits an existing certificate through setValue', async () => {
		docResource.current.doc = {
			name: 'abc123',
			source: 'Uploaded',
			member: 'stud@example.com',
			certificate_number: 'K3/2026/001',
			certificate_title: 'Basic Safety',
			certificate_file: '/files/k3.pdf',
			issue_date: '2026-01-05',
			published: 1,
		}
		const wrapper = await mountAt(
			{ name: 'CertificateForm', params: { certificateName: 'abc123' } },
			moderator
		)
		expect(wrapper.html()).toContain('Edit Certificate')
		expect(wrapper.html()).toContain('k3.pdf')
		await setByLabel(wrapper, 'Grade', 'A')
		await save(wrapper)
		expect(insertSubmit).not.toHaveBeenCalled()
		expect(setValueSubmit).toHaveBeenCalledTimes(1)
		expect(setValueSubmit.mock.calls[0][0]).toMatchObject({
			source: 'Uploaded',
			certificate_number: 'K3/2026/001',
			certificate_file: '/files/k3.pdf',
			template: null,
			grade: 'A',
		})
	})

	it('switches between General and Setting Kustom Desain tabs at full width', async () => {
		const wrapper = await mountAt({ name: 'NewCertificate' }, moderator)
		expect(wrapper.find('[data-testid="certificate-form-tabs"]').exists()).toBe(true)
		await wrapper.find('[data-tab="design"]').trigger('click')
		expect(wrapper.find('[data-testid="certificate-design-editor"]').isVisible()).toBe(true)
	})
})
