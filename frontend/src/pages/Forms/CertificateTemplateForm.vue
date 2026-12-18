<template>
	<main
		class="mx-auto w-full max-w-[1600px] px-4 pb-16 pt-6 sm:px-8"
		data-testid="certificate-template-page"
	>
		<header
			class="mb-6 flex flex-wrap items-center justify-between gap-4 border-b border-outline-gray-2 pb-5"
		>
			<div>
				<Button @click="close">{{ __('Back to certificates') }}</Button>
				<h1 class="mt-3 text-2xl font-semibold text-ink-gray-9">
					{{ formTitle }}
				</h1>
				<p class="mt-1 text-sm text-ink-gray-5">
					{{
						__(
							'Atur desain, format nomor, tanda tangan, logo, dan QR verifikasi. Settingan ini bisa dipilih di Pelatihan (Course) maupun Batch tanpa perlu memilih member.'
						)
					}}
				</p>
			</div>
			<div v-if="canManage" class="flex items-center gap-2">
				<HeaderButton
					data-testid="certificate-template-save"
					:label="__('Simpan Settingan')"
					variant="solid"
					:loading="saving"
					@click="save"
				/>
			</div>
		</header>

		<div v-if="!canManage" class="p-4 text-base text-ink-gray-6">
			{{ __('You are not permitted to manage certificates.') }}
		</div>

		<div v-else class="space-y-6" data-testid="certificate-template-fields">
			<section
				class="w-full rounded-2xl border border-outline-gray-2 bg-surface-base p-5 sm:p-6"
			>
				<div class="grid gap-4 md:grid-cols-3">
					<div class="md:col-span-2">
						<FormControl
							v-model="tpl.title"
							:label="__('Nama Settingan / Judul Sertifikat')"
							:required="true"
							maxlength="200"
							placeholder="Contoh: Sertifikat Pelatihan Digital Marketing"
							data-testid="certificate-template-title"
						/>
						<p class="mt-1.5 text-xs text-ink-gray-5">
							{{
								__(
									'Dipakai untuk memilih settingan ini di pengaturan Pelatihan (Course) atau Batch.'
								)
							}}
						</p>
					</div>
					<div class="flex items-center md:pt-5">
						<BooleanSwitch
							size="sm"
							v-model="tpl.is_default"
							:label="__('Jadikan Default LMS')"
							:description="
								__(
									'Dipakai otomatis jika pelatihan/batch belum memilih settingan sertifikat khusus.'
								)
							"
						/>
					</div>
					<div class="md:col-span-3">
						<FormControl
							v-model="tpl.description"
							:label="__('Catatan internal (opsional)')"
							maxlength="2000"
							placeholder="Keterangan singkat untuk admin..."
						/>
					</div>
				</div>
			</section>

			<CertificateDesignEditor
				v-model="tpl.design_json"
				:always-open="true"
				:show-enable-toggle="true"
				:course-title="tpl.title"
			/>

			<div
				class="sticky bottom-4 z-20 rounded-2xl border border-outline-gray-2 bg-white/95 p-3 shadow-lg backdrop-blur"
			>
				<div class="flex flex-wrap items-center justify-between gap-3">
					<Button @click="close">{{ __('Kembali') }}</Button>
					<HeaderButton
						:label="__('Simpan Settingan')"
						variant="solid"
						:loading="saving"
						@click="save"
					/>
				</div>
			</div>
		</div>
	</main>
</template>

<script setup lang="ts">
import { computed, inject, reactive, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
	Button,
	createDocumentResource,
	createResource,
	FormControl,
	toast,
	usePageMeta,
} from 'frappe-ui'
import BooleanSwitch from '@/components/Controls/BooleanSwitch.vue'
import CertificateDesignEditor from '@/components/CertificateDesignEditor.vue'
import HeaderButton from '@/components/HeaderButton.vue'
import { sessionStore } from '@/stores/session'
import {
	createDefaultCertificateDesign,
	serializeCertificateDesign,
} from '@/utils/certificateDesign'
import { resourceErrorMessage, submitResource } from '@/utils/resource'

const props = defineProps({
	templateName: { type: String, default: 'new' },
})

const user = inject<any>('$user')
const router = useRouter()
const { brand } = sessionStore()

const isNew = computed(() => props.templateName === 'new')
const formTitle = computed(() =>
	isNew.value
		? __('Buat Settingan Sertifikat')
		: __('Edit Settingan Sertifikat')
)

const canManage = computed(() => {
	if (window.read_only_mode) return false
	return Boolean(
		user.data?.is_moderator ||
			user.data?.is_instructor ||
			user.data?.is_evaluator
	)
})

const tpl = reactive({
	title: '',
	is_default: false,
	description: '',
	design_json: serializeCertificateDesign(createDefaultCertificateDesign()),
})

const doc = createDocumentResource({
	doctype: 'LMS Certificate Template',
	name: isNew.value ? undefined : props.templateName,
	auto: !isNew.value,
	onError(err: unknown) {
		toast.error(
			resourceErrorMessage(err, __('Unable to load certificate template'))
		)
	},
})

watch(
	() => doc?.doc,
	(d: any) => {
		if (!d) return
		tpl.title = d.title || ''
		tpl.is_default = Boolean(d.is_default)
		tpl.description = d.description || ''
		tpl.design_json =
			d.design_json ||
			serializeCertificateDesign(createDefaultCertificateDesign())
	},
	{ immediate: true }
)

const payload = () => ({
	title: tpl.title.trim(),
	is_default: tpl.is_default ? 1 : 0,
	description: tpl.description || '',
	design_json: tpl.design_json,
})

const insert = createResource({
	url: 'frappe.client.insert',
	makeParams: () => ({
		doc: { doctype: 'LMS Certificate Template', ...payload() },
	}),
})

const saving = computed(() =>
	Boolean(insert.loading || doc?.setValue?.loading)
)

const close = () => void router.push({ name: 'Certificates' })

const save = () => {
	if (!canManage.value || saving.value) return
	if (!tpl.title.trim()) {
		toast.error(__('Nama settingan sertifikat wajib diisi.'))
		return
	}
	if (isNew.value) {
		submitResource(insert, undefined, {
			onSuccess: () => {
				toast.success(__('Settingan sertifikat berhasil dibuat.'))
				close()
			},
			onError: (err: unknown) =>
				toast.error(
					resourceErrorMessage(err, __('Gagal menyimpan settingan sertifikat.'))
				),
		})
		return
	}
	if (!doc?.doc) return
	submitResource(doc.setValue, payload(), {
		onSuccess: () => {
			toast.success(__('Settingan sertifikat berhasil diperbarui.'))
			close()
		},
		onError: (err: unknown) =>
			toast.error(
				resourceErrorMessage(err, __('Gagal memperbarui settingan sertifikat.'))
			),
	})
}

usePageMeta(() => ({
	title: formTitle.value,
	icon: brand.favicon,
}))
</script>
