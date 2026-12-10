<template>
	<SettingsList
		v-if="!record"
		:title="__(label)"
		:columns="columns"
		:rows="filteredRows"
		:loading="loading"
		v-model:search="search"
		searchable
		empty-name="Payment Methods"
		empty-icon="lucide-qr-code"
		row-key="id"
		@new="openNew"
		@row-click="(row: QRISMethod) => openEdit(row)"
	/>

	<SettingsLayout
		v-else
		v-model:enabled="form.is_active"
		:title="formTitle"
		show-back
		:enabled-label="__('Active')"
		:unsaved="isDirty"
		:save-label="__('Save')"
		:saving="saving"
		:can-save="isDirty && Boolean(form.name.trim())"
		@back="closeForm"
		@save="saveMethod"
	>
		<div class="space-y-4">
			<div class="flex items-center justify-between gap-8">
				<div class="flex flex-col">
					<div class="text-p-base-medium text-ink-gray-7">
						{{ __('Method Type') }}
					</div>
					<div class="text-p-sm text-ink-gray-5">
						{{ __('Choose whether learners pay via QRIS, bank transfer, or e-wallet.') }}
					</div>
				</div>
				<Select
					v-model="form.type"
					class="w-48"
					:options="typeOptions"
				/>
			</div>

			<div class="h-px border-t border-outline-elevation-2" />

			<div class="grid grid-cols-2 gap-4">
				<FormControl
					v-model="form.name"
					type="text"
					:label="__('Method Name')"
					placeholder="QRIS Daksara"
					required
					autocomplete="off"
				/>
				<FormControl
					v-model="form.provider"
					type="text"
					:label="__('Provider / Bank')"
					placeholder="QRIS / BCA / Mandiri"
					autocomplete="off"
				/>
				<FormControl
					v-model="form.account_number"
					type="text"
					:label="__('Account Number / ID')"
					placeholder="1234567890"
					autocomplete="off"
				/>
				<FormControl
					v-model="form.account_name"
					type="text"
					:label="__('Account Holder Name')"
					placeholder="LPK Daksara"
					autocomplete="off"
				/>
				<FormControl
					v-model="form.sort_order"
					type="number"
					:label="__('Sort Order')"
					placeholder="0"
				/>
			</div>

			<FormControl
				v-model="form.instructions"
				type="textarea"
				:rows="3"
				:label="__('Instructions')"
				:placeholder="__('Scan QRIS or transfer exact amount including the 3-digit unique code.')"
			/>

			<div class="h-px border-t border-outline-elevation-2" />

			<ImageUploadField
				:is_private="false"
				:label="__('QRIS Image')"
				:description="
					form.qr_image_url
						? fileName(form.qr_image_url)
						: __('No file attached')
				"
				:image_url="form.qr_image_url"
				icon="lucide-qr-code"
				@upload="(url: string) => (form.qr_image_url = url)"
				@remove="form.qr_image_url = ''"
			/>
		</div>
	</SettingsLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { FormControl, Select, call, toast } from 'frappe-ui'
import ImageUploadField from '@/components/Controls/ImageUploadField.vue'
import SettingsLayout from '@/components/Layouts/settings/desktop/SettingsLayout.vue'
import SettingsList from '@/components/Layouts/settings/desktop/SettingsList.vue'
// @ts-expect-error utils/dialogs.js is still plain JS, so it has no declarations
import { createDialog } from '@/utils/dialogs'
import type { BadgeTheme, SettingsListColumn } from '@/types'

interface QRISMethod {
	id: number
	type: 'qris' | 'bank' | 'ewallet'
	name: string
	provider: string
	account_number: string
	account_name: string
	instructions: string
	qr_image_url: string
	logo_url: string
	is_active: boolean
	sort_order: number
}

const NEW_METHOD = 'new'

defineProps<{ label: string }>()

const record = defineModel<string | null>('record', { default: null })

const methods = ref<QRISMethod[]>([])
const loading = ref(false)
const saving = ref(false)
const search = ref('')
const snapshot = ref('')

const form = reactive<QRISMethod>({
	id: 0,
	type: 'qris',
	name: '',
	provider: '',
	account_number: '',
	account_name: '',
	instructions: '',
	qr_image_url: '',
	logo_url: '',
	is_active: true,
	sort_order: 0,
})

const isNew = computed(() => record.value === NEW_METHOD || form.id === 0)
const isDirty = computed(() => JSON.stringify(form) !== snapshot.value)
const formTitle = computed(() =>
	isNew.value ? __('New Payment Method') : form.name || __('Payment Method')
)

const typeOptions = [
	{ label: 'QRIS', value: 'qris' },
	{ label: 'Transfer Bank', value: 'bank' },
	{ label: 'E-Wallet', value: 'ewallet' },
]

const typeLabel = (t: string): string => {
	if (t === 'bank') return 'Transfer Bank'
	if (t === 'ewallet') return 'E-Wallet'
	return 'QRIS'
}

const typeTheme = (t: string): BadgeTheme => {
	if (t === 'bank') return 'gray'
	if (t === 'ewallet') return 'violet'
	return 'blue'
}

const fileName = (url: string): string => {
	const parts = url.split('/')
	return parts[parts.length - 1] || url
}

const filteredRows = computed(() => {
	const q = search.value.trim().toLowerCase()
	if (!q) return methods.value
	return methods.value.filter(
		(m) =>
			m.name.toLowerCase().includes(q) ||
			m.provider.toLowerCase().includes(q) ||
			m.account_number.toLowerCase().includes(q) ||
			m.type.toLowerCase().includes(q)
	)
})

const confirmDeletion = (row: QRISMethod) => {
	createDialog({
		title: __('Delete {0}?').format(row.name),
		message: __(
			'This stops {0} being offered at course checkout.'
		).format(row.name),
		size: 'sm',
		actions: [
			{
				label: __('Delete'),
				theme: 'red',
				variant: 'solid',
				onClick({ close }: { close: () => void }) {
					removeMethod(row).then(close)
				},
			},
		],
	})
}

const columns: SettingsListColumn[] = [
	{
		key: 'name',
		get label() {
			return __('Method')
		},
		type: 'stacked',
		primary: (row) => row.name,
		secondary: (row) =>
			[typeLabel(row.type), row.provider, row.account_number]
				.filter(Boolean)
				.join(' · '),
	},
	{
		key: 'type',
		get label() {
			return __('Type')
		},
		type: 'badge',
		width: '8rem',
		badges: (row) => [{ label: typeLabel(row.type), theme: typeTheme(row.type) }],
	},
	{
		key: 'is_active',
		get label() {
			return __('Active')
		},
		type: 'switch',
		width: '5rem',
		checked: (row) => Boolean(row.is_active),
		ariaLabel: (row) => row.name,
		onChange: (row, value) => toggleActive(row as QRISMethod, value),
	},
	{
		key: 'actions',
		type: 'actions',
		ariaLabel: (row) => __('Actions for {0}').format(row.name),
		options: (row) => [
			{
				label: __('Delete'),
				icon: 'lucide-trash-2',
				theme: 'red' as const,
				onClick: () => confirmDeletion(row as QRISMethod),
			},
		],
	},
]

const resetForm = (src?: QRISMethod) => {
	if (src) {
		Object.assign(form, { ...src })
	} else {
		Object.assign(form, {
			id: 0,
			type: 'qris',
			name: '',
			provider: '',
			account_number: '',
			account_name: '',
			instructions: '',
			qr_image_url: '',
			logo_url: '',
			is_active: true,
			sort_order: 0,
		})
	}
	snapshot.value = JSON.stringify(form)
}

const syncRecordFromURL = () => {
	if (!record.value) return
	if (record.value === NEW_METHOD) {
		resetForm()
		return
	}
	const found = methods.value.find((m) => String(m.id) === record.value)
	if (found) resetForm(found)
}

const loadMethods = async () => {
	loading.value = true
	try {
		methods.value = (await call('lms.lms.qris.admin_list_methods')) || []
		syncRecordFromURL()
	} catch (err: any) {
		toast.error(err?.messages?.[0] || err?.message || __('Failed to load methods'))
	} finally {
		loading.value = false
	}
}

const openNew = () => {
	resetForm()
	record.value = NEW_METHOD
}

const openEdit = (m: QRISMethod) => {
	resetForm(m)
	record.value = String(m.id)
}

const closeForm = () => {
	record.value = null
}

const saveMethod = async () => {
	if (!form.name.trim()) return
	saving.value = true
	try {
		await call('lms.lms.qris.admin_save_method', {
			...form,
			sort_order: Number(form.sort_order) || 0,
			is_active: form.is_active ? 1 : 0,
		})
		await loadMethods()
		record.value = null
		toast.success(__('Payment method saved successfully'))
	} catch (err: any) {
		toast.error(err?.messages?.[0] || err?.message || __('Error saving payment method'))
	} finally {
		saving.value = false
	}
}

const toggleActive = async (m: QRISMethod, active: boolean) => {
	const prev = m.is_active
	m.is_active = active
	try {
		await call('lms.lms.qris.admin_save_method', {
			...m,
			is_active: active ? 1 : 0,
		})
		toast.success(active ? __('Method enabled') : __('Method disabled'))
	} catch (err: any) {
		m.is_active = prev
		toast.error(err?.messages?.[0] || err?.message || __('Failed to update status'))
	}
}

const removeMethod = async (m: QRISMethod) => {
	if (!m.id) return
	try {
		await call('lms.lms.qris.admin_delete_method', { id: m.id })
		if (record.value === String(m.id)) {
			record.value = null
		}
		await loadMethods()
		toast.success(__('Payment method deleted successfully'))
	} catch (err: any) {
		toast.error(err?.messages?.[0] || err?.message || __('Error deleting payment method'))
	}
}

watch(record, syncRecordFromURL)
onMounted(loadMethods)
</script>
