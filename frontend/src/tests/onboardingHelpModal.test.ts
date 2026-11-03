import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const { resource } = vi.hoisted(() => ({
	resource: () => ({
		data: null,
		loading: false,
		promise: Promise.resolve(),
		reload: vi.fn(),
		submit: vi.fn(),
	}),
}))

vi.mock('frappe-ui', () => ({
	createResource: resource,
	createListResource: resource,
	call: vi.fn(),
	Button: { template: `<button><slot /></button>` },
	Tooltip: { template: `<div><slot /></div>` },
	Sidebar: { template: `<nav><slot /></nav>` },
	SidebarCard: { template: `<div />` },
	SidebarCollapseToggle: { template: `<button />` },
	SidebarItem: { template: `<div />` },
	SidebarSection: { template: `<div><slot /></div>` },
}))

vi.mock('@framework/ui/components/Onboarding/GettingStartedBanner.vue', () => ({
	default: { template: `<div />` },
}))

vi.mock('@framework/ui/components/TrialBanner/index', () => ({
	TrialBanner: { template: `<div />` },
}))

vi.mock('@framework/ui/telemetry/index', () => ({
	useTelemetry: () => ({ capture: vi.fn() }),
}))

vi.mock('vue-router', () => ({
	useRouter: () => ({ push: vi.fn() }),
}))

vi.mock('@/stores/session', () => ({
	sessionStore: () => ({
		user: 'admin@example.com',
		branding: { data: { app_name: 'Lumina' } },
	}),
}))

vi.mock('@/utils', () => ({ getSidebarLinks: () => [] }))
vi.mock('@/utils/sidebarRows', () => ({ buildSidebarRows: () => [] }))
vi.mock('@/utils/openExternal', () => ({ openExternal: vi.fn() }))
vi.mock('@/composables/useSettingsHash', () => ({ pushSettingsHash: vi.fn() }))
vi.mock('@/composables/useFormRoute', () => ({ openFormRoute: vi.fn() }))

vi.mock('@/components/Icons/InviteIcon.vue', () => ({
	default: { template: `<div />` },
}))
vi.mock('@/components/Icons/LMSLogo.vue', () => ({
	default: { template: `<div />` },
}))
vi.mock('@/components/Sidebar/UserDropdown.vue', () => ({
	default: { template: `<div />` },
}))
vi.mock('@/components/Sidebar/SidebarLink.vue', () => ({
	default: { template: `<div />` },
}))
vi.mock('@/components/CommandPalette/CommandPalette.vue', () => ({
	default: { props: ['modelValue'], template: `<div />` },
}))

vi.stubGlobal('__', (message: string) => message)

import { usersStore } from '@/stores/user'
import {
	minimize,
	showHelpModal,
} from '@framework/ui/components/Onboarding/index'
import AppSidebar from '@/components/Sidebar/AppSidebar.vue'

let wrapper: VueWrapper | undefined

beforeEach(() => {
	setActivePinia(createPinia())
	localStorage.clear()
	document.cookie = 'user_id=admin@example.com'
	showHelpModal.value = false
	minimize.value = false
})

afterEach(() => {
	wrapper?.unmount()
	wrapper = undefined
})

async function build() {
	wrapper = mount(AppSidebar, {
		global: {
			provide: { $socket: { on: vi.fn(), off: vi.fn() } },
			mocks: { __: (s: string) => s },
			stubs: {
				'router-link': { template: `<a><slot /></a>` },
				HelpModal: {
					props: ['modelValue'],
					template: `<div data-testid="onboarding-help-modal"><slot /></div>`,
				},
				IntermediateStepModal: { template: `<div />` },
			},
		},
	})
	await wrapper.vm.$nextTick()
	return wrapper
}

describe('onboarding modal behavior', () => {
	it('onboardingHelpStartsMinimized', async () => {
		const user = usersStore()
		user.userResource.data = { is_system_manager: 1 }

		await build()
		// Modal should be visible and minimize should start true
		expect(wrapper?.find('[data-testid="onboarding-help-modal"]').exists()).toBe(true)
		expect(minimize.value).toBe(true)
		// Toggle minimize to false (maximized)
		minimize.value = false
		await wrapper?.vm.$nextTick()
		expect(localStorage.getItem('lms-onboarding-help-minimized')).toBe('false')

		// Remount: should remember minimized = false
		wrapper?.unmount()
		await build()
		expect(minimize.value).toBe(false)

		// Toggle back to true (minimized)
		minimize.value = true
		await wrapper?.vm.$nextTick()
		expect(localStorage.getItem('lms-onboarding-help-minimized')).toBe('true')

		// Remount: should remember minimized = true
		wrapper?.unmount()
		await build()
		expect(minimize.value).toBe(true)
	})
})
