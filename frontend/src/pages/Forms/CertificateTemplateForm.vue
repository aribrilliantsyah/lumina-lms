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
							'Configure design, number format, signatures, logos, and verification QR. This template can be selected in a Course or Batch without selecting a participant.'
						)
					}}
				</p>
			</div>
			<div v-if="canManage" class="flex items-center gap-2">
				<HeaderButton
					data-testid="certificate-template-save"
					:label="__('Save Template')"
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
							:label="__('Template Name / Certificate Title')"
							:required="true"
							maxlength="200"
							placeholder="Example: Digital Marketing Training Certificate"
							data-testid="certificate-template-title"
						/>
						<p class="mt-1.5 text-xs text-ink-gray-5">
							{{
								__(
									'Used to select this template in Course or Batch settings.'
								)
							}}
						</p>
					</div>
					<div class="flex items-center md:pt-5">
						<BooleanSwitch
							size="sm"
							v-model="tpl.is_default"
							:label="__('Set as LMS Default')"
							:description="
								__(
									'Automatically used if a course or batch has not selected a custom certificate template.'
								)
							"
						/>
					</div>
					<div class="md:col-span-3">
						<FormControl
							v-model="tpl.description"
							:label="__('Internal notes (optional)')"
							maxlength="2000"
							placeholder="Short description for admins..."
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
					<Button @click="close">{{ __('Back') }}</Button>
					<HeaderButton
						:label="__('Save Template')"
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
		? __('Create Certificate Template')
		: __('Edit Certificate Template')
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
		toast.error(__('Certificate template name is required.'))
		return
	}
	if (isNew.value) {
		submitResource(insert, undefined, {
			onSuccess: () => {
				toast.success(__('Certificate template created.'))
				close()
			},
			onError: (err: unknown) =>
				toast.error(
					resourceErrorMessage(err, __('Failed to save certificate template.'))
				),
		})
		return
	}
	if (!doc?.doc) return
	submitResource(doc.setValue, payload(), {
		onSuccess: () => {
			toast.success(__('Certificate template updated.'))
			close()
		},
		onError: (err: unknown) =>
			toast.error(
				resourceErrorMessage(err, __('Failed to update certificate template.'))
			),
	})
}

usePageMeta(() => ({
	title: formTitle.value,
	icon: brand.favicon,
}))
</script>
