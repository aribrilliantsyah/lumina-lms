import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent } from 'vue'
import { mount } from '@vue/test-utils'

const callMock = vi.fn()

vi.mock('frappe-ui', async () => {
	const actual = await vi.importActual<typeof import('frappe-ui')>('frappe-ui')
	return {
		...actual,
		call: (...args: unknown[]) => callMock(...args),
	}
})

import translationPlugin from '@/translation'
import {
	currentLanguage,
	initLanguage,
	setLanguage,
	translatedMessages,
} from '@/utils/language'

describe('bilingual ID/EN support', () => {
	beforeEach(() => {
		localStorage.clear()
		document.documentElement.lang = ''
		callMock.mockReset()
		translatedMessages.value = {}
		delete (window as unknown as { translatedMessages?: unknown })
			.translatedMessages
	})

	it('defaults to Indonesian (id) when no preference is stored', () => {
		currentLanguage.value = 'id'
		callMock.mockResolvedValue({ Courses: 'Kursus' })
		initLanguage()
		expect(currentLanguage.value).toBe('id')
		expect(document.documentElement.lang).toBe('id')
	})

	it('switches between ID and EN reactively and persists preference', async () => {
		const Comp = defineComponent({
			template: '<span>{{ __("Courses") }}</span>',
		})
		const app = createApp(Comp)
		app.use(translationPlugin)
		const wrapper = mount(Comp, {
			global: {
				config: {
					globalProperties: app.config.globalProperties,
				},
			},
		})

		callMock.mockResolvedValueOnce({ language: 'en', translations: {} })
		await setLanguage('en')
		expect(currentLanguage.value).toBe('en')
		expect(localStorage.getItem('lms_lang')).toBe('en')
		expect(document.documentElement.lang).toBe('en')
		expect(wrapper.text()).toBe('Courses')

		callMock.mockResolvedValueOnce({
			language: 'id',
			translations: { Courses: 'Kursus' },
		})
		await setLanguage('id')
		expect(currentLanguage.value).toBe('id')
		expect(localStorage.getItem('lms_lang')).toBe('id')
		expect(document.documentElement.lang).toBe('id')
		expect(wrapper.text()).toBe('Kursus')
	})
})
