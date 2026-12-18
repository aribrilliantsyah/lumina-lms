<template>
	<main
		class="mx-auto w-full max-w-[1600px] px-4 pb-16 pt-6 sm:px-8"
		data-testid="certificate-settings-page"
	>
		<header
			class="mb-6 flex flex-wrap items-center justify-between gap-4 border-b border-outline-gray-2 pb-5"
		>
			<div>
				<Button @click="back">{{ __('Kembali ke Sertifikat') }}</Button>
				<h1 class="mt-3 text-2xl font-semibold text-ink-gray-9">
					{{ __('Pengaturan E-Sertifikat') }}
				</h1>
				<p class="mt-1 text-sm text-ink-gray-5">
					{{
						__(
							'Atur desain default, format nomor, tanda tangan, logo, dan QR verifikasi E-Sertifikat di seluruh LMS.'
						)
					}}
				</p>
			</div>
			<div v-if="canManageSettings" class="flex flex-wrap items-center gap-2">
				<Button @click="resetToDefaults">{{ __('Reset Default') }}</Button>
				<HeaderButton
					data-testid="certificate-settings-save"
					:label="__('Simpan E-Sertifikat')"
					variant="solid"
					:loading="saving"
					@click="save"
				/>
			</div>
		</header>

		<div
			v-if="!canManageSettings"
			class="rounded-2xl border border-outline-gray-2 bg-surface-base p-6 text-sm text-ink-gray-6"
		>
			{{
				__(
					'Hanya Moderator atau System Manager yang dapat mengubah Pengaturan Sertifikat Default LMS.'
				)
			}}
		</div>

		<div v-else class="space-y-6">
			<div
				class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
			>
				<div class="grid gap-4 md:grid-cols-2">
					<div>
						<label
							class="mb-1.5 block text-xs font-semibold text-ink-gray-7"
							for="certificatePreviewProgramTitle"
						>
							{{ __('Contoh nama program / kursus (untuk preview)') }}
						</label>
						<input
							id="certificatePreviewProgramTitle"
							v-model="previewCourseTitle"
							type="text"
							maxlength="200"
							class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
							placeholder="Contoh: Pelatihan Digital Marketing 2026"
						/>
						<p class="mt-1.5 text-xs text-ink-gray-5">
							{{
								__(
									'Hanya untuk melihat hasil token {EVENT} pada preview. Sertifikat asli akan memakai nama kursus, batch, atau judul sertifikat.'
								)
							}}
						</p>
					</div>
					<div>
						<label
							class="mb-1.5 block text-xs font-semibold text-ink-gray-7"
							for="certificatePreviewDate"
						>
							{{ __('Contoh tanggal terbit (untuk preview)') }}
						</label>
						<input
							id="certificatePreviewDate"
							v-model="previewIssueDate"
							type="date"
							class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
						/>
					</div>
				</div>
			</div>

			<CertificateDesignEditor
				v-model="designJson"
				:always-open="true"
				:show-enable-toggle="true"
				:course-title="previewCourseTitle"
				:issue-date="previewIssueDate"
			/>

			<div
				class="sticky bottom-4 z-20 rounded-2xl border border-outline-gray-2 bg-white/95 p-3 shadow-lg backdrop-blur"
			>
				<div class="flex flex-wrap items-center justify-between gap-3">
					<Button @click="back">{{ __('Kembali') }}</Button>
					<div class="flex items-center gap-2">
						<Button @click="resetToDefaults">{{ __('Reset Default') }}</Button>
						<HeaderButton
							:label="__('Simpan E-Sertifikat')"
							variant="solid"
							:loading="saving"
							@click="save"
						/>
					</div>
				</div>
			</div>
		</div>
	</main>
</template>

<script setup lang="ts">
import { computed, inject, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Button, createResource, toast, usePageMeta } from 'frappe-ui'
import CertificateDesignEditor from '@/components/CertificateDesignEditor.vue'
import HeaderButton from '@/components/HeaderButton.vue'
import { useSettings } from '@/stores/settings'
import { sessionStore } from '@/stores/session'
import {
	createDefaultCertificateDesign,
	serializeCertificateDesign,
} from '@/utils/certificateDesign'
import { resourceErrorMessage, submitResource } from '@/utils/resource'

const user = inject<any>('$user')
const dayjs = inject<any>('$dayjs')
const router = useRouter()
const { brand } = sessionStore()
const { settings } = useSettings()

const canManageSettings = computed(() => {
	if (window.read_only_mode) return false
	return Boolean(user.data?.is_moderator || user.data?.is_system_manager)
})

const designJson = ref(serializeCertificateDesign(createDefaultCertificateDesign()))
const previewCourseTitle = ref('Pelatihan Digital Marketing 2026')
const previewIssueDate = ref(dayjs().format('YYYY-MM-DD'))

const loadSettings = createResource({
	url: 'frappe.client.get_single_value',
	makeParams: () => ({
		doctype: 'LMS Settings',
		field: 'default_certificate_design',
	}),
})

const saveSettings = createResource({
	url: 'frappe.client.set_value',
	makeParams: () => ({
		doctype: 'LMS Settings',
		name: 'LMS Settings',
		fieldname: {
			default_certificate_design: designJson.value,
		},
	}),
})

const saving = computed(() => Boolean(saveSettings.loading))

onMounted(async () => {
	if (settings.data?.default_certificate_design) {
		designJson.value = settings.data.default_certificate_design
		return
	}
	if (!canManageSettings.value) return
	try {
		const raw = await loadSettings.submit()
		if (typeof raw === 'string' && raw.trim()) {
			designJson.value = raw
		}
	} catch {
		// fall back to default state
	}
})

function resetToDefaults() {
	designJson.value = serializeCertificateDesign(createDefaultCertificateDesign())
	toast.success(__('Pengaturan dikembalikan ke standar awal (belum disimpan).'))
}

function save() {
	if (!canManageSettings.value || saving.value) return
	submitResource(saveSettings, undefined, {
		onSuccess: () => {
			if (settings.data) {
				settings.data.default_certificate_design = designJson.value
			}
			void settings.reload?.()
			toast.success(__('Pengaturan E-Sertifikat berhasil disimpan.'))
		},
		onError: (err: unknown) => {
			toast.error(
				resourceErrorMessage(err, __('Gagal menyimpan pengaturan E-Sertifikat.'))
			)
		},
	})
}

function back() {
	void router.push({ name: 'Certificates' })
}

usePageMeta(() => ({
	title: __('Pengaturan E-Sertifikat'),
	icon: brand.favicon,
}))
</script>
