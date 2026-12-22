import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ProgramThumbnail from '@/components/Programs/ProgramThumbnail.vue'

describe('ProgramThumbnail', () => {
	it('uses lp-topo-navy.jpg when enforceCourseOrder is truthy', () => {
		const wrapper = mount(ProgramThumbnail, {
			props: { enforceCourseOrder: 1 },
		})
		const img = wrapper.find('img')
		expect(img.exists()).toBe(true)
		expect(img.attributes('src')).toContain('lp-topo-navy.jpg')
	})

	it('uses lp-topo-paper.jpg when enforceCourseOrder is falsy', () => {
		const wrapper = mount(ProgramThumbnail, {
			props: { enforceCourseOrder: 0 },
		})
		const img = wrapper.find('img')
		expect(img.exists()).toBe(true)
		expect(img.attributes('src')).toContain('lp-topo-paper.jpg')
	})
})
