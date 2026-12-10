<template>
	<SettingsList
		v-if="!selectedOrder"
		:title="__(label)"
		:columns="columns"
		:rows="orders"
		:loading="loading"
		v-model:search="search"
		searchable
		:filtered="statusFilter !== 'all'"
		:show-new="false"
		empty-name="QRIS Orders"
		empty-icon="lucide-receipt"
		row-key="order_id"
		@row-click="(row: QRISOrder) => openOrder(row)"
	>
		<template #header-bottom>
			<Select
				v-model="statusFilter"
				class="w-44"
				:aria-label="__('Filter by order status')"
				:options="statusOptions"
			/>
		</template>
	</SettingsList>

	<SettingsLayout
		v-else
		:title="selectedOrder.order_id"
		show-back
		@back="closeOrder"
	>
		<template #title-badge>
			<Badge variant="subtle" :theme="statusTheme(selectedOrder.status)">
				{{ statusLabel(selectedOrder.status) }}
			</Badge>
		</template>

		<template #header-actions>
			<template v-if="selectedOrder.status === 'pending'">
				<Button
					variant="outline"
					theme="red"
					:label="__('Reject')"
					:loading="verifying === 'reject'"
					:disabled="Boolean(verifying)"
					@click="verify(selectedOrder.order_id, 'reject')"
				/>
				<Button
					variant="solid"
					:label="__('Mark as Paid')"
					:loading="verifying === 'approve'"
					:disabled="Boolean(verifying)"
					@click="verify(selectedOrder.order_id, 'approve')"
				/>
			</template>
		</template>

		<div class="space-y-4">
			<div class="grid grid-cols-2 gap-4">
				<FormControl
					:model-value="selectedOrder.course_title || selectedOrder.course"
					type="text"
					:label="__('Course')"
					disabled
				/>
				<FormControl
					:model-value="formatIDR(selectedOrder.amount)"
					type="text"
					:label="__('Total Amount')"
					disabled
				/>
				<FormControl
					:model-value="formatIDR(selectedOrder.base_amount)"
					type="text"
					:label="__('Base Price')"
					disabled
				/>
				<FormControl
					:model-value="`+ ${selectedOrder.unique_code}`"
					type="text"
					:label="__('Unique Code')"
					disabled
				/>
			</div>

			<div class="h-px border-t border-outline-elevation-2" />

			<div class="flex items-center justify-between gap-8">
				<div class="flex min-w-0 flex-col">
					<div class="text-p-base-medium text-ink-gray-7">
						{{ __('Participant') }}
					</div>
					<div class="text-p-sm text-ink-gray-5">
						{{ selectedOrder.member }}
					</div>
				</div>
				<div class="text-p-base text-ink-gray-8 text-end">
					{{ selectedOrder.member_name || selectedOrder.member }}
				</div>
			</div>

			<div class="flex items-center justify-between gap-8">
				<div class="flex min-w-0 flex-col">
					<div class="text-p-base-medium text-ink-gray-7">
						{{ __('Payment Method') }}
					</div>
					<div class="text-p-sm text-ink-gray-5">
						{{ __('Selected by the participant at checkout.') }}
					</div>
				</div>
				<div class="text-p-base text-ink-gray-8 text-end">
					{{ selectedOrder.payment_method_name || __('Not selected') }}
				</div>
			</div>

			<div class="flex items-center justify-between gap-8">
				<div class="flex min-w-0 flex-col">
					<div class="text-p-base-medium text-ink-gray-7">
						{{ selectedOrder.paid_at ? __('Paid At') : __('Expires At') }}
					</div>
					<div class="text-p-sm text-ink-gray-5">
						{{ __('Created') }}: {{ formatDate(selectedOrder.created_at) }}
					</div>
				</div>
				<div class="text-p-base text-ink-gray-8 text-end">
					{{ formatDate(selectedOrder.paid_at || selectedOrder.expires_at) || '-' }}
				</div>
			</div>

			<div class="h-px border-t border-outline-elevation-2" />

			<div class="flex items-center justify-between gap-8">
				<div class="flex min-w-0 flex-col">
					<div class="text-p-base-medium text-ink-gray-7">
						{{ __('Payment Proof') }}
					</div>
					<div class="text-p-sm text-ink-gray-5">
						{{
							selectedOrder.proof_url
								? __('Uploaded by participant')
								: __('No proof uploaded yet')
						}}
					</div>
				</div>
				<a
					v-if="selectedOrder.proof_url"
					:href="safeUrl(selectedOrder.proof_url)"
					target="_blank"
					rel="noopener"
					class="text-p-base text-ink-gray-8 underline hover:text-ink-gray-9"
				>
					{{ __('View file') }}
				</a>
			</div>

			<div
				v-if="selectedOrder.proof_url && !isPDF(selectedOrder.proof_url)"
				class="overflow-hidden rounded-6 border border-outline-elevation-2 bg-surface-gray-1 p-3"
			>
				<img
					:src="safeUrl(selectedOrder.proof_url)"
					:alt="selectedOrder.order_id"
					class="mx-auto max-h-72 rounded object-contain bg-white"
				/>
			</div>

			<div class="h-px border-t border-outline-elevation-2" />

			<FormControl
				v-model="adminNote"
				type="textarea"
				:rows="2"
				:label="__('Admin Note')"
				:placeholder="__('Optional note for verification or rejection')"
				:disabled="selectedOrder.status !== 'pending'"
			/>
		</div>
	</SettingsLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Badge, Button, FormControl, Select, call, toast } from 'frappe-ui'
import SettingsLayout from '@/components/Layouts/settings/desktop/SettingsLayout.vue'
import SettingsList from '@/components/Layouts/settings/desktop/SettingsList.vue'
import { safeUrl } from '@/utils/safeUrl'
import type { BadgeTheme, SettingsListColumn } from '@/types'

interface QRISOrder {
	id: number
	order_id: string
	member: string
	member_name: string
	course: string
	course_title: string
	payment_method_id: number | null
	payment_method_name: string
	base_amount: number
	unique_code: number
	amount: number
	currency: string
	status: 'pending' | 'paid' | 'rejected' | 'expired'
	proof_url: string
	proof_uploaded_at: string | null
	verified_by: string
	verified_at: string | null
	admin_note: string
	merchant_reference: string
	paid_at: string | null
	expires_at: string | null
	created_at: string
}

defineProps<{ label: string }>()

const record = defineModel<string | null>('record', { default: null })

const orders = ref<QRISOrder[]>([])
const loading = ref(false)
const verifying = ref<'approve' | 'reject' | null>(null)
const statusFilter = ref('all')
const search = ref('')
const adminNote = ref('')

const statusOptions = [
	{ label: __('All Orders'), value: 'all' },
	{ label: __('Pending'), value: 'pending' },
	{ label: __('Paid'), value: 'paid' },
	{ label: __('Rejected'), value: 'rejected' },
]

const selectedOrder = computed(() => {
	if (!record.value) return null
	return orders.value.find((o) => o.order_id === record.value) || null
})

const formatIDR = (val: number) =>
	'Rp ' + Number(val || 0).toLocaleString('id-ID')

const formatDate = (iso: string | null | undefined) => {
	if (!iso) return ''
	return new Date(iso).toLocaleString('id-ID', {
		dateStyle: 'medium',
		timeStyle: 'short',
	})
}

const isPDF = (url: string) => url.toLowerCase().split('?')[0].endsWith('.pdf')

const statusLabel = (st: string): string => {
	if (st === 'paid') return __('Paid')
	if (st === 'rejected') return __('Rejected')
	if (st === 'expired') return __('Expired')
	return __('Pending')
}

const statusTheme = (st: string): BadgeTheme => {
	if (st === 'paid') return 'green'
	if (st === 'rejected') return 'red'
	if (st === 'expired') return 'gray'
	return 'amber'
}

const columns: SettingsListColumn[] = [
	{
		key: 'order_id',
		get label() {
			return __('Order')
		},
		type: 'stacked',
		primary: (row) => row.course_title || row.course,
		secondary: (row) =>
			`${row.order_id} · ${row.member_name || row.member}`,
	},
	{
		key: 'amount',
		get label() {
			return __('Amount')
		},
		type: 'text',
		width: '9rem',
		value: (row) => formatIDR(row.amount),
	},
	{
		key: 'status',
		get label() {
			return __('Status')
		},
		type: 'badge',
		width: '7rem',
		badges: (row) => [
			{ label: statusLabel(row.status), theme: statusTheme(row.status) },
		],
	},
]

const loadOrders = async () => {
	loading.value = true
	try {
		orders.value =
			(await call('lms.lms.qris.admin_list_orders', {
				status: statusFilter.value,
				q: search.value,
			})) || []
	} catch (err: any) {
		toast.error(err?.messages?.[0] || err?.message || __('Failed to load orders'))
	} finally {
		loading.value = false
	}
}

const openOrder = (o: QRISOrder) => {
	adminNote.value = o.admin_note || ''
	record.value = o.order_id
}

const closeOrder = () => {
	record.value = null
}

const verify = async (orderId: string, action: 'approve' | 'reject') => {
	verifying.value = action
	try {
		await call('lms.lms.qris.admin_verify_order', {
			order_id: orderId,
			action,
			admin_note:
				adminNote.value.trim() ||
				(action === 'approve' ? 'Diverifikasi admin' : 'Bukti tidak valid'),
		})
		await loadOrders()
		toast.success(
			action === 'approve'
				? __('Payment confirmed & learner enrolled')
				: __('Order rejected')
		)
	} catch (err: any) {
		toast.error(err?.messages?.[0] || err?.message || __('Failed to verify order'))
	} finally {
		verifying.value = null
	}
}

let searchTimer: ReturnType<typeof setTimeout> | null = null
watch(statusFilter, loadOrders)
watch(search, () => {
	if (searchTimer) clearTimeout(searchTimer)
	searchTimer = setTimeout(loadOrders, 250)
})

onMounted(loadOrders)
</script>
