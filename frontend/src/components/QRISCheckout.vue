<template>
	<div class="mx-auto max-w-4xl px-5 pb-12">
		<div v-if="loading" class="py-12 text-center text-sm text-ink-gray-6">
			{{ __('Memuat detail pembayaran...') }}
		</div>

		<div
			v-else-if="order?.status === 'paid' || enrolled"
			class="rounded-xl border border-outline-green-2 bg-surface-green-1 p-6 text-center space-y-4"
		>
			<div class="text-lg font-semibold text-ink-green-4">
				{{ __('Pembayaran Lunas & Terkonfirmasi') }}
			</div>
			<p class="text-sm text-ink-gray-7">
				{{ __('Anda sudah terdaftar di') }}
				<strong>{{ itemTitle || targetId }}</strong>.
			</p>
			<Button variant="solid" @click="goToItem">
				{{ itemType === 'batch' ? __('Buka Batch') : __('Mulai Belajar') }}
			</Button>
		</div>

		<div
			v-else-if="order"
			class="grid grid-cols-1 lg:grid-cols-12 gap-6"
		>
			<!-- Left: Payment methods & QRIS -->
			<div class="lg:col-span-7 space-y-5">
				<div class="rounded-xl border border-outline-gray-2 bg-surface-white p-5 space-y-4">
					<div class="flex items-center justify-between">
						<h2 class="text-base font-semibold text-ink-gray-9">
							{{ __('Pilih Metode Pembayaran') }}
						</h2>
						<span class="text-xs text-ink-gray-5">{{ order.order_id }}</span>
					</div>

					<div class="flex flex-wrap gap-2">
						<button
							v-for="m in methods"
							:key="m.id"
							type="button"
							@click="selectedMethodId = m.id"
							class="px-3 py-2 rounded-lg border text-sm font-medium transition-colors"
							:class="
								selectedMethodId === m.id
									? 'border-ink-gray-9 bg-surface-gray-2 text-ink-gray-9'
									: 'border-outline-gray-2 text-ink-gray-6 hover:bg-surface-gray-1'
							"
						>
							{{ m.name }}
						</button>
					</div>

					<div
						v-if="selectedMethod"
						class="rounded-lg bg-surface-gray-1 p-4 space-y-4 border border-outline-gray-2"
					>
						<div class="flex items-center justify-between">
							<div>
								<div class="text-sm font-semibold text-ink-gray-9">
									{{ selectedMethod.name }}
								</div>
								<div v-if="selectedMethod.provider" class="text-xs text-ink-gray-5">
									{{ selectedMethod.provider }}
								</div>
							</div>
							<span class="text-xs uppercase px-2 py-0.5 rounded bg-surface-gray-2 text-ink-gray-7">
								{{ selectedMethod.type }}
							</span>
						</div>

						<div v-if="selectedMethod.qr_image_url" class="flex flex-col items-center py-2">
							<img
								:src="selectedMethod.qr_image_url"
								:alt="selectedMethod.name"
								class="max-w-[260px] w-full rounded-lg border border-outline-gray-2 bg-white p-2"
							/>
							<p class="mt-2 text-xs text-ink-gray-6 text-center">
								{{ __('Scan kode QRIS di atas dan masukkan nominal tepat hingga 3 digit terakhir.') }}
							</p>
						</div>

						<div
							v-if="selectedMethod.account_number"
							class="rounded-lg bg-surface-white p-3 border border-outline-gray-2 space-y-1"
						>
							<div class="text-xs text-ink-gray-5">{{ __('Nomor Rekening / Tujuan') }}</div>
							<div class="flex items-center justify-between gap-2">
								<span class="font-mono text-base font-semibold text-ink-gray-9">
									{{ selectedMethod.account_number }}
								</span>
								<Button size="sm" variant="outline" @click="copyText(selectedMethod.account_number)">
									{{ __('Salin') }}
								</Button>
							</div>
							<div v-if="selectedMethod.account_name" class="text-xs text-ink-gray-7">
								a.n. {{ selectedMethod.account_name }}
							</div>
						</div>

						<div
							v-if="selectedMethod.instructions"
							class="text-xs text-ink-gray-7 whitespace-pre-line leading-5"
						>
							{{ selectedMethod.instructions }}
						</div>
					</div>
				</div>

				<!-- Proof Upload -->
				<div class="rounded-xl border border-outline-gray-2 bg-surface-white p-5 space-y-4">
					<h3 class="text-base font-semibold text-ink-gray-9">
						{{ __('Unggah Bukti Pembayaran') }}
					</h3>

					<div
						v-if="order.proof_url"
						class="rounded-lg border border-outline-amber-2 bg-surface-amber-1 p-3 text-sm text-ink-amber-4 flex items-center justify-between gap-3"
					>
						<span>
							{{ __('Bukti pembayaran sudah diunggah. Menunggu verifikasi admin.') }}
						</span>
						<a
							:href="order.proof_url"
							target="_blank"
							rel="noopener"
							class="underline font-medium shrink-0"
						>
							{{ __('Lihat bukti') }}
						</a>
					</div>

					<div
						v-if="order.status === 'rejected'"
						class="rounded-lg border border-outline-red-2 bg-surface-red-1 p-3 text-sm text-ink-red-4"
					>
						{{ __('Pembayaran sebelumnya ditolak:') }} {{ order.admin_note || __('Silakan unggah ulang bukti yang valid.') }}
					</div>

					<div class="space-y-3">
						<input
							ref="fileInput"
							type="file"
							accept="image/jpeg,image/png,image/webp,application/pdf"
							@change="onFileSelected"
							class="block w-full text-sm text-ink-gray-7 file:mr-4 file:py-2 file:px-4 file:rounded-lg file:border-0 file:text-sm file:font-medium file:bg-surface-gray-2 file:text-ink-gray-9 hover:file:bg-surface-gray-3"
						/>
						<p class="text-xs text-ink-gray-5">
							{{ __('Format: JPG, PNG, WebP, atau PDF (maksimal 5 MB).') }}
						</p>
						<Button
							variant="solid"
							:loading="uploading"
							:disabled="!selectedFile"
							@click="uploadAndSubmit"
						>
							{{ __('Kirim Bukti Pembayaran') }}
						</Button>
					</div>
				</div>
			</div>

			<!-- Right: Amount Summary -->
			<div class="lg:col-span-5">
				<div class="rounded-xl border border-outline-gray-2 bg-surface-gray-1 p-5 space-y-4 sticky top-6">
					<div>
						<div class="text-xs uppercase text-ink-gray-5">
							{{ itemType === 'batch' ? __('Pembayaran Batch') : __('Pembayaran Kelas') }}
						</div>
						<div class="text-base font-semibold text-ink-gray-9 mt-1">
							{{ itemTitle || targetId }}
						</div>
					</div>

					<div class="space-y-2 border-t border-outline-gray-2 pt-3 text-sm">
						<div class="flex justify-between text-ink-gray-7">
							<span>{{ itemType === 'batch' ? __('Harga Batch') : __('Harga Kelas') }}</span>
							<span class="tabular-nums">{{ formatIDR(order.base_amount) }}</span>
						</div>
						<div class="flex justify-between text-ink-gray-7">
							<span>{{ __('Kode Unik') }}</span>
							<span class="tabular-nums font-medium">+ {{ order.unique_code }}</span>
						</div>
					</div>

					<div class="border-t border-outline-gray-2 pt-3 space-y-2">
						<div class="text-xs uppercase text-ink-gray-5">{{ __('Total Transfer (Tepat)') }}</div>
						<div class="flex items-center justify-between gap-2">
							<span class="text-2xl font-bold text-ink-gray-9 tabular-nums">
								{{ formatIDR(order.amount) }}
							</span>
							<Button size="sm" variant="outline" @click="copyText(String(order.amount))">
								{{ __('Salin') }}
							</Button>
						</div>
						<p class="text-xs text-ink-amber-4 bg-surface-amber-1 p-2 rounded">
							{{ __('Transfer tepat hingga 3 digit terakhir agar pembayaran terverifikasi otomatis.') }}
						</p>
					</div>

					<div v-if="order.expires_at" class="text-xs text-ink-gray-6 border-t border-outline-gray-2 pt-3">
						{{ __('Batas waktu pembayaran:') }}
						<span class="font-medium text-ink-gray-9">{{ formatDate(order.expires_at) }}</span>
					</div>
				</div>
			</div>
		</div>
	</div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { Button, call, toast } from 'frappe-ui'
import { getLmsRoute } from '@/utils/basePath'
import { compressImageIfNeeded } from '@/utils/compressImage'

const props = defineProps({
	itemType: { type: String, default: 'course' },
	itemId: { type: String, default: '' },
	course: { type: String, default: '' },
	coupon: { type: String, default: '' },
})

const targetId = computed(() => props.itemId || props.course)

const loading = ref(true)
const uploading = ref(false)
const enrolled = ref(false)
const itemTitle = ref('')
const order = ref(null)
const methods = ref([])
const selectedMethodId = ref(null)
const selectedFile = ref(null)
const fileInput = ref(null)
let pollTimer = null

const selectedMethod = computed(() =>
	methods.value.find((m) => m.id === selectedMethodId.value) || methods.value[0] || null
)

const formatIDR = (val) =>
	'Rp ' + Number(val || 0).toLocaleString('id-ID')

const formatDate = (iso) => {
	if (!iso) return ''
	return new Date(iso).toLocaleString('id-ID', {
		dateStyle: 'medium',
		timeStyle: 'short',
	})
}

const copyText = async (txt) => {
	try {
		await navigator.clipboard.writeText(txt)
		toast.success(__('Disalin ke clipboard'))
	} catch {
		toast.error(__('Gagal menyalin'))
	}
}

const goToItem = () => {
	const path = props.itemType === 'batch'
		? `batches/${targetId.value}`
		: `courses/${targetId.value}`
	window.location.href = getLmsRoute(path)
}

const loadCheckout = async () => {
	loading.value = true
	try {
		const res = await call('lms.lms.qris.get_checkout', {
			item_type: props.itemType,
			item_id: targetId.value,
			coupon_code: props.coupon || '',
		})
		if (res.enrolled) {
			enrolled.value = true
			return
		}
		itemTitle.value = res.item_title || res.batch_title || res.course_title || targetId.value
		order.value = res.order
		methods.value = res.payment_methods || []
		if (methods.value.length > 0) {
			selectedMethodId.value = res.order?.payment_method_id || methods.value[0].id
		}
		startPolling()
	} catch (err) {
		toast.error(err?.messages?.[0] || err?.message || __('Gagal memuat checkout'))
	} finally {
		loading.value = false
	}
}

const pollStatus = async () => {
	if (!order.value?.order_id) return
	try {
		const res = await call('lms.lms.qris.get_order_status', {
			order_id: order.value.order_id,
		})
		if (res?.order) order.value = res.order
		if (res?.enrolled || res?.order?.status === 'paid') {
			enrolled.value = true
			stopPolling()
		}
	} catch {
		// ignore transient poll errors
	}
}

const startPolling = () => {
	stopPolling()
	pollTimer = setInterval(pollStatus, 10000)
}

const stopPolling = () => {
	if (pollTimer) {
		clearInterval(pollTimer)
		pollTimer = null
	}
}

const onFileSelected = (e) => {
	const f = e.target.files?.[0]
	if (!f) {
		selectedFile.value = null
		return
	}
	if (f.size > 5 * 1024 * 1024) {
		toast.error(__('Ukuran file maksimal 5 MB'))
		e.target.value = ''
		selectedFile.value = null
		return
	}
	selectedFile.value = f
}

const uploadAndSubmit = async () => {
	if (!selectedFile.value || !order.value) return
	uploading.value = true
	try {
		const fileToUpload = await compressImageIfNeeded(selectedFile.value)
		if (fileToUpload.size > 5 * 1024 * 1024) {
			throw new Error(__('Ukuran file maksimal 5 MB setelah kompresi'))
		}
		const fd = new FormData()
		fd.append('file', fileToUpload)
		if (selectedMethod.value?.id) {
			fd.append('payment_method_id', String(selectedMethod.value.id))
		}
		const headers = {}
		if (window.csrf_token) {
			headers['X-Frappe-CSRF-Token'] = window.csrf_token
		}
		const uploadResp = await fetch(
			`/api/lms/qris/orders/${encodeURIComponent(order.value.order_id)}/proof`,
			{
				method: 'POST',
				body: fd,
				headers,
				credentials: 'same-origin',
			}
		)
		const uploadJson = await uploadResp.json()
		const updated = uploadJson?.message
		if (!uploadResp.ok || !updated) {
			throw new Error(uploadJson?.exception || __('Gagal mengunggah bukti pembayaran'))
		}
		order.value = updated
		selectedFile.value = null
		if (fileInput.value) fileInput.value.value = ''
		toast.success(__('Bukti pembayaran berhasil dikirim. Menunggu verifikasi admin.'))
	} catch (err) {
		toast.error(err?.messages?.[0] || err?.message || __('Gagal mengirim bukti'))
	} finally {
		uploading.value = false
	}
}

onMounted(loadCheckout)
onUnmounted(stopPolling)
</script>
