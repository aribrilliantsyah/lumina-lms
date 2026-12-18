<template>
	<main class="mx-auto w-full max-w-[1600px] px-4 pb-12 pt-6 sm:px-8" data-testid="certificate-editor-page">
		<header class="mb-6 flex flex-wrap items-center justify-between gap-4 border-b border-outline-gray-2 pb-5">
			<div><Button @click="close">{{ __('Back to certificates') }}</Button><h1 class="mt-3 text-2xl font-semibold">{{ formTitle }}</h1></div>
			<div v-if="canManage" class="flex items-center gap-2"><Button v-if="!isNew && savedNumber" @click="openVerify">{{ __('Verify page') }}</Button><Button v-if="!isNew" @click="downloadPDF">{{ __('PDF') }}</Button><HeaderButton data-testid="certificate-save" :label="__('Save')" variant="solid" :loading="saving" @click="save" /></div>
		</header>
		<div v-if="!canManage" class="p-4 text-base text-ink-gray-6">{{ __('You are not permitted to manage certificates.') }}</div>
		<div v-else class="w-full space-y-5" data-testid="certificate-fields">
			<div class="flex flex-wrap items-center justify-between gap-3">
				<TabButtons
					v-model="activeTab"
					data-testid="certificate-form-tabs"
					:options="editorTabs"
					class="!w-fit"
				/>
				<span
					v-if="cert.source === 'Generated' && cert.design_json"
					class="inline-flex items-center rounded-full bg-blue-50 px-2.5 py-1 text-xs font-semibold text-blue-700"
				>
					{{ __('Desain kustom aktif') }}
				</span>
			</div>

			<section
				v-show="activeTab === 'general'"
				class="w-full space-y-5 rounded-xl border border-outline-gray-2 bg-surface-base p-5 sm:p-6"
			>
				<h2 class="text-lg font-semibold">{{ __('Certificate details') }}</h2>
				<div class="space-y-1.5">
					<InputLabel :label="__('Certificate source')" />
					<TabButtons
						v-model="cert.source"
						data-testid="certificate-source"
						:options="sourceTabs"
						class="!w-fit"
					/>
					<p class="text-p-sm text-ink-gray-5">
						{{
							cert.source === 'Uploaded'
								? __(
										'Upload a finished PDF, e.g. a signed certificate or one from an offline training.'
								  )
								: __(
										'The PDF is generated from a certificate template when it is downloaded.'
								  )
						}}
					</p>
				</div>

				<div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
					<Link
						v-model="cert.member"
						doctype="User"
						:label="__('Member')"
						:required="true"
						:filters="{ enabled: 1 }"
						data-testid="certificate-member"
					/>
					<FormControl
						v-model="cert.certificate_number"
						:label="__('Certificate number')"
						:placeholder="__('Generated automatically')"
						:description="
							__('Leave empty to generate one, e.g. CERT-2026-00001.')
						"
						data-testid="certificate-number"
						class="[&_input]:font-mono"
					/>
					<Link
						v-model="cert.course"
						doctype="LMS Course"
						:label="__('Course')"
					/>
					<Link
						v-model="cert.batch_name"
						doctype="LMS Batch"
						:label="__('Batch')"
					/>
					<FormControl
						v-if="!cert.course && !cert.batch_name"
						v-model="cert.certificate_title"
						class="sm:col-span-2"
						:label="__('Certificate title')"
						:placeholder="__('e.g. Basic Occupational Safety')"
						:description="
							__('Used when the certificate is not tied to a course or batch.')
						"
					/>
					<FormControl
						type="date"
						:format="dateFormat"
						v-model="cert.issue_date"
						:label="__('Issue date')"
						:required="true"
					/>
					<FormControl
						type="date"
						:format="dateFormat"
						v-model="cert.expiry_date"
						:label="__('Expiry date')"
						:description="__('Optional.')"
					/>
					<Link
						v-model="cert.evaluator"
						doctype="Course Evaluator"
						:label="__('Evaluator')"
					/>
					<FormControl
						v-model="cert.grade"
						:label="__('Grade')"
						:placeholder="__('e.g. A, 92, Distinction')"
					/>
					<FormControl
						v-model="cert.institution"
						class="sm:col-span-2"
						:label="__('Institution')"
						:placeholder="__('Opsional, nama instansi atau perusahaan peserta')"
					/>
				</div>

				<div v-if="cert.source === 'Generated' && !cert.design_json" class="grid grid-cols-1 gap-4 sm:grid-cols-2">
					<Link
						v-model="cert.certificate_template"
						doctype="LMS Certificate Template"
						:label="__('Settingan Sertifikat')"
						:description="
							__('Pilih settingan sertifikat yang dibuat di menu Certificates (opsional).')
						"
					/>
					<Link
						v-model="cert.template"
						doctype="Print Format"
						:label="__('Template (Print Format)')"
						:filters="{ doc_type: 'LMS Certificate' }"
						:description="
							defaultDesignJson
								? __(
										'Biarkan kosong untuk memakai Settingan / Default LMS.'
									)
								: __('Leave empty to use the standard certificate template.')
						"
					/>
				</div>

				<div v-else class="space-y-1.5" data-testid="certificate-upload">
					<InputLabel :label="__('Certificate PDF')" :required="true" />
					<div
						v-if="cert.certificate_file"
						class="flex items-center gap-3 rounded-5 border border-outline-gray-2 px-3 py-2"
					>
						<span class="lucide-file-text size-5 shrink-0 text-ink-gray-6" />
						<a
							:href="cert.certificate_file"
							target="_blank"
							rel="noopener"
							class="min-w-0 flex-1 truncate text-ink-gray-8 hover:underline"
						>
							{{ fileName(cert.certificate_file) }}
						</a>
						<Button
							variant="ghost"
							theme="red"
							size="sm"
							@click="cert.certificate_file = ''"
						>
							{{ __('Remove') }}
						</Button>
					</div>
					<FileUploader
						v-else
						:fileTypes="['.pdf']"
						:private="false"
						:validateFile="(file) => validateFile(file, true, 'pdf')"
						@success="(file) => (cert.certificate_file = file.file_url)"
					>
						<template v-slot="{ uploading, progress, openFileSelector }">
							<Button @click="openFileSelector" :loading="uploading">
								<template #prefix>
									<span class="lucide-upload size-4" />
								</template>
								{{
									uploading
										? `${__('Uploading')} ${progress}%`
										: __('Upload PDF')
								}}
							</Button>
						</template>
					</FileUploader>
				</div>

				<FormControl
					type="textarea"
					v-model="cert.remarks"
					:label="__('Remarks')"
					:rows="2"
				/>

				<BooleanSwitch
					size="sm"
					v-model="cert.published"
					:label="__('Published')"
					:description="
						__(
							'Shows the certificate on Certified Members and lets anyone verify its number at /verify.'
						)
					"
				/>
			</section>

			<div v-show="activeTab === 'design'" class="w-full">
				<CertificateDesignEditor
					v-if="cert.source === 'Generated'"
					v-model="cert.design_json"
					:course-title="cert.certificate_title || cert.course || cert.batch_name"
					:issue-date="cert.issue_date"
					:certificate-number="cert.certificate_number"
					:institution-name="cert.institution"
					:default-design-json="defaultDesignJson"
				/>
				<div
					v-else
					class="w-full rounded-xl border border-outline-gray-2 bg-surface-base p-6 text-sm text-ink-gray-6"
				>
					{{ __('Uploaded PDFs use the original file; select Generate to use the design editor.') }}
				</div>
			</div>
		</div>
	</main>
</template>
<script setup>
import {
	Button,
	createDocumentResource,
	createResource,
	FileUploader,
	FormControl,
	TabButtons,
	toast,
} from 'frappe-ui'
import { InputLabel } from 'frappe-ui/experimental'
import { computed, inject, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import BooleanSwitch from '@/components/Controls/BooleanSwitch.vue'
import CertificateDesignEditor from '@/components/CertificateDesignEditor.vue'
import HeaderButton from '@/components/HeaderButton.vue'
import Link from '@/components/Controls/Link.vue'
import { useSettings } from '@/stores/settings'
import { resourceErrorMessage, submitResource } from '@/utils/resource'
import { getDateFormat } from '@/utils/format'
import { validateFile } from '@/utils'

const props = defineProps({
	certificateName: { type: String, default: 'new' },
})
const emit = defineEmits(['saved'])

const user = inject('$user')
const dayjs = inject('$dayjs')
const dateFormat = getDateFormat()
const router = useRouter()
const close = () =>
	router.push({ name: 'Certificates', query: { tab: 'issued' } })
const { settings } = useSettings()
const defaultDesignJson = computed(
	() => settings?.data?.default_certificate_design || ''
)

const isNew = computed(() => props.certificateName === 'new')
const formTitle = computed(() =>
	isNew.value ? __('Issue Certificate') : __('Edit Certificate')
)

// A UX gate only; DocPerms and the server hooks decide.
const canManage = computed(() => {
	if (window.read_only_mode) return false
	return Boolean(
		user.data?.is_moderator ||
			user.data?.is_instructor ||
			user.data?.is_evaluator
	)
})

const activeTab = ref('general')
const editorTabs = computed(() => [
	{ label: __('General'), value: 'general' },
	{ label: __('Setting Kustom Desain'), value: 'design' },
])

const sourceTabs = computed(() => [
	{ label: __('Generate'), value: 'Generated' },
	{ label: __('Upload PDF'), value: 'Uploaded' },
])

const blank = () => ({
	source: 'Generated',
	member: '',
	certificate_number: '',
	certificate_title: '',
	course: '',
	batch_name: '',
	issue_date: dayjs().format('YYYY-MM-DD'),
	expiry_date: null,
	evaluator: '',
	grade: '',
	institution: '',
	certificate_template: '',
	template: '',
	certificate_file: '',
	design_json: '',
	remarks: '',
	published: true,
})

const cert = reactive(blank())
const savedNumber = ref('')

const doc = createDocumentResource({
	doctype: 'LMS Certificate',
	name: isNew.value ? undefined : props.certificateName,
	auto: !isNew.value,
	onError(err) {
		toast.error(resourceErrorMessage(err, __('Unable to load certificate')))
	},
})

watch(
	() => doc?.doc,
	(d) => {
		if (!d) return
		for (const key of Object.keys(blank())) {
			if (key === 'published') cert.published = Boolean(d.published)
			else cert[key] = d[key] ?? (key === 'expiry_date' ? null : '')
		}
		cert.source = d.source || 'Generated'
		savedNumber.value = d.certificate_number || ''
	},
	{ immediate: true }
)

// Empty strings would fail Link validation server-side; send null instead.
const payload = () => {
	const out = { ...cert, published: cert.published ? 1 : 0 }
	for (const key of [
		'course',
		'batch_name',
		'evaluator',
		'certificate_template',
		'template',
		'expiry_date',
		'certificate_file',
		'certificate_number',
	]) {
		if (!out[key]) out[key] = null
	}
	if (out.design_json) out.template = null
	if (out.source === 'Uploaded') out.template = null
	else out.certificate_file = null
	if (out.course || out.batch_name) out.certificate_title = ''
	return out
}

const insert = createResource({
	url: 'frappe.client.insert',
	makeParams: () => ({ doc: { doctype: 'LMS Certificate', ...payload() } }),
})

const saving = computed(() =>
	Boolean(insert.loading || doc?.setValue?.loading)
)

const validate = () => {
	if (!cert.member) return __('Choose the member who receives the certificate.')
	if (!cert.issue_date) return __('Issue date is required.')
	if (!cert.course && !cert.batch_name && !cert.certificate_title.trim())
		return __('Choose a course or batch, or enter a certificate title.')
	if (cert.source === 'Uploaded' && !cert.certificate_file)
		return __('Upload the certificate PDF.')
	if (
		cert.expiry_date &&
		dayjs(cert.expiry_date).isBefore(dayjs(cert.issue_date), 'day')
	)
		return __('Expiry date must be after the issue date.')
	return null
}

const onDone = (message) => {
	toast.success(message)
	emit('saved')
	void router.push({ name: 'Certificates', query: { tab: 'issued' } })
}

const onFail = (err) =>
	toast.error(resourceErrorMessage(err, __('Unable to save certificate')))

const save = () => {
	if (!canManage.value) return
	const problem = validate()
	if (problem) {
		toast.error(problem)
		return
	}
	if (isNew.value) {
		submitResource(insert, undefined, {
			onSuccess: (d) =>
				onDone(
					__('Certificate {0} issued').format(d?.certificate_number || '')
				),
			onError: onFail,
		})
		return
	}
	if (!doc?.doc) return
	submitResource(doc.setValue, payload(), {
		onSuccess: () => onDone(__('Certificate updated')),
		onError: onFail,
	})
}

const fileName = (url) => decodeURIComponent((url || '').split('/').pop())

const downloadPDF = () => {
	window.open(
		`/api/method/frappe.utils.print_format.download_pdf?doctype=LMS+Certificate&name=${encodeURIComponent(
			props.certificateName
		)}&format=${encodeURIComponent(doc?.doc?.template || '')}`,
		'_blank'
	)
}

const openVerify = () => {
	window.open(
		`/verify?number=${encodeURIComponent(savedNumber.value)}`,
		'_blank'
	)
}
</script>
