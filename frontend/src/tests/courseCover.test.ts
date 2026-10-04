import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

vi.stubGlobal('__', (s: string) => s)

import CourseCover from '@/components/Courses/CourseCover.vue'

const mountCover = (props: Record<string, unknown>) =>
	mount(CourseCover, { props, global: { mocks: { __: (s: string) => s } } })

describe('CourseCover', () => {
	it('draws an icon in the course colour, with no gradient', () => {
		const w = mountCover({ color: 'Teal', label: 'Programming' })
		const root = w.find('.course-cover')
		expect(root.attributes('style')).toContain('--cover: var(--teal-500)')
		expect(root.attributes('style') || '').not.toContain('gradient')
		expect(w.find('.lucide-book-open-text').exists()).toBe(true)
		expect(w.findAll('.course-cover__ring')).toHaveLength(2)
		expect(w.text()).toContain('Programming')
	})

	it('falls back to blue for an unknown or empty colour', () => {
		for (const color of [null, '', 'Mauve']) {
			const w = mountCover({ color })
			expect(w.find('.course-cover').attributes('style')).toContain('var(--blue-500)')
			expect(w.text()).toBe('')
		}
	})

	it('takes another icon and a compact size', () => {
		const w = mountCover({ icon: 'lucide-users', compact: true })
		expect(w.find('.lucide-users').classes()).toContain('size-5')
	})
})
