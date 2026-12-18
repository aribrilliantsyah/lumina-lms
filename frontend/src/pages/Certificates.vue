<template>
	<ListPage
		:breadcrumbs="breadcrumbs"
		:title="pageTitle"
		layout="list"
		:columns="activeColumns"
		:rows="activeRows"
		:list-options="activeListOptions"
		:total-count="activeTotalCount"
		:loading="activeLoading"
		:has-next-page="activeHasNextPage"
		v-model:page-length="activePageLength"
		:empty-name="
			activeTab === 'templates' ? 'Settingan Sertifikat' : 'Certificates'
		"
		empty-icon="lucide-award"
		@load-more="loadMore"
	>
		<template #actions>
			<HeaderButton
				:route="{ name: 'CertifiedParticipants' }"
				:label="__('Certified Members')"
				icon="lucide-graduation-cap"
			/>
			<a href="/verify" target="_blank" rel="noopener">
				<Button>
					<template #prefix>
						<span class="lucide-shield-check size-4" />
					</template>
					{{ __('Verify') }}
				</Button>
			</a>
			<Button
				v-if="!readOnlyMode && activeTab === 'templates'"
				variant="solid"
				data-testid="certificate-template-create"
				@click="openTemplateForm('new')"
			>
				<template #prefix>
					<span class="lucide-plus size-4" />
				</template>
				{{ __('Buat Settingan Sertifikat') }}
			</Button>
			<Button
				v-else-if="!readOnlyMode"
				variant="solid"
				data-testid="certificate-create"
				@click="openCertificateForm('new')"
			>
				<template #prefix>
					<span class="lucide-plus size-4" />
				</template>
				{{ __('Issue Certificate') }}
			</Button>
		</template>

		<template #filters>
			<TabButtons
				v-model="activeTab"
				data-testid="certificates-mode-tabs"
				:options="modeTabs"
				class="!w-fit"
			/>
			<FormControl
				type="text"
				v-model="search"
				:placeholder="
					activeTab === 'templates'
						? __('Cari nama settingan sertifikat')
						: __('Search name or number')
				"
				:aria-label="__('Search')"
			>
				<template #prefix>
					<span class="lucide-search size-4 text-ink-gray-5" />
				</template>
			</FormControl>
			<Select
				v-if="activeTab === 'issued'"
				v-model="sourceFilter"
				:options="sourceOptions"
				:placeholder="__('Source')"
			/>
		</template>

		<template #cell="{ column, value, row }">
			<!-- Template tab cells -->
			<template v-if="activeTab === 'templates'">
				<span
					v-if="column.key == 'title'"
					class="font-medium text-ink-gray-9"
				>
					{{ value }}
				</span>
				<Badge
					v-else-if="column.key == 'is_default'"
					:theme="row.is_default ? 'green' : 'gray'"
					:label="row.is_default ? __('Default LMS') : __('Opsional')"
				/>
				<span
					v-else-if="column.key == 'template_summary'"
					class="text-sm text-ink-gray-6"
				>
					{{ value }}
				</span>
				<span
					v-else-if="column.key == 'number_format'"
					class="font-mono text-xs text-ink-gray-6"
				>
					{{ value }}
				</span>
				<span
					v-else-if="column.key == 'modified'"
					class="text-sm tabular-nums text-ink-gray-6"
				>
					{{ value }}
				</span>
				<span v-else>{{ value }}</span>
			</template>

			<!-- Issued certificates tab cells -->
			<template v-else>
				<span
					v-if="column.key == 'certificate_number'"
					class="font-mono text-sm text-ink-gray-8"
				>
					{{ value || '—' }}
				</span>
				<span v-else-if="column.key == 'title'" class="truncate">
					{{ value }}
				</span>
				<Badge
					v-else-if="column.key == 'source'"
					:theme="value == 'Uploaded' ? 'blue' : 'gray'"
					:label="value == 'Uploaded' ? __('Uploaded PDF') : __('Generated')"
				/>
				<span
					v-else-if="column.key == 'issue_date'"
					class="text-sm tabular-nums text-ink-gray-6"
				>
					{{ value }}
				</span>
				<span v-else-if="column.key == 'published'" class="text-sm">
					<span
						v-if="row.published"
						class="lucide-check size-4 text-ink-green-5"
						:aria-label="__('Published')"
					/>
					<span v-else class="text-ink-gray-4">—</span>
				</span>
				<span v-else>{{ value }}</span>
			</template>
		</template>

		<template #selection-actions="{ unselectAll, selections }">
			<Button
				variant="ghost"
				:label="__('Delete')"
				@click="deleteSelected(selections, unselectAll)"
			>
				<template #icon>
					<span class="lucide-trash-2 size-4" aria-hidden="true" />
				</template>
			</Button>
		</template>
	</ListPage>
</template>

<script setup>
import {
	Badge,
	Button,
	createListResource,
	createResource,
	FormControl,
	TabButtons,
	toast,
	usePageMeta,
} from 'frappe-ui'
import ListPage from '@/components/Layouts/pages/ListPage.vue'
import HeaderButton from '@/components/HeaderButton.vue'
import Select from '@/components/Controls/Select.vue'
import { computed, inject, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { sessionStore } from '@/stores/session'
import { parseCertificateDesignJson } from '@/utils/certificateDesign'

const user = inject('$user')
const dayjs = inject('$dayjs')
const router = useRouter()
const { brand } = sessionStore()
const readOnlyMode = window.read_only_mode

const activeTab = ref('templates')
const search = ref('')
const sourceFilter = ref('')

const modeTabs = computed(() => [
	{ label: __('Settingan Sertifikat'), value: 'templates' },
	{ label: __('Sertifikat Terbit'), value: 'issued' },
])

const canManage = () =>
	Boolean(
		user.data?.is_moderator ||
			user.data?.is_instructor ||
			user.data?.is_evaluator
	)

onMounted(() => {
	if (!canManage()) {
		router.push({ name: 'CertifiedParticipants' })
		return
	}
	const q = router.currentRoute.value.query
	activeTab.value = q.tab === 'issued' ? 'issued' : 'templates'
	search.value = q.q || ''
	sourceFilter.value = q.source || ''
})

const openTemplateForm = (templateName) => {
	void router.push(
		templateName === 'new'
			? { name: 'NewCertificateTemplate' }
			: { name: 'CertificateTemplateForm', params: { templateName } }
	)
}

const openCertificateForm = (certificateName) => {
	void router.push(
		certificateName === 'new'
			? { name: 'NewCertificate' }
			: { name: 'CertificateForm', params: { certificateName } }
	)
}

const templateOrFilters = computed(() => {
	const q = (search.value || '').trim()
	if (!q) return {}
	return { title: ['like', `%${q}%`] }
})

const templates = createListResource({
	doctype: 'LMS Certificate Template',
	fields: ['name', 'title', 'is_default', 'design_json', 'modified'],
	orderBy: 'is_default desc, modified desc',
	cache: ['lms_certificate_templates'],
	pageLength: 24,
	auto: true,
	transform(data) {
		return data.map((row) => {
			const parsed = parseCertificateDesignJson(row.design_json)
			return {
				...row,
				template_summary:
					parsed.designType === 'background'
						? `Custom Background · ${parsed.paperSize}`
						: `${parsed.templateKey} (${parsed.templateColor}) · ${parsed.paperSize}`,
				number_format: parsed.numberFormat || 'CERT/{YEAR}/{EVENT}/{SEQ}',
				modified: row.modified
					? dayjs(row.modified).format('DD MMM YYYY')
					: '',
			}
		})
	},
})

const totalTemplates = createResource({
	url: 'frappe.client.get_count',
	makeParams: () => ({
		doctype: 'LMS Certificate Template',
		or_filters: templateOrFilters.value,
	}),
	auto: true,
})

const filters = computed(() => {
	const f = {}
	if (sourceFilter.value && sourceFilter.value.trim())
		f.source = sourceFilter.value
	return f
})

const orFilters = computed(() => {
	const q = (search.value || '').trim()
	if (!q) return {}
	return {
		member_name: ['like', `%${q}%`],
		certificate_number: ['like', `%${q}%`],
		member: ['like', `%${q}%`],
	}
})

const certificates = createListResource({
	doctype: 'LMS Certificate',
	fields: [
		'name',
		'certificate_number',
		'member',
		'member_name',
		'course_title',
		'batch_title',
		'certificate_title',
		'source',
		'issue_date',
		'published',
	],
	orderBy: 'creation desc',
	cache: ['lms_certificates_admin'],
	pageLength: 24,
	auto: true,
	transform(data) {
		return data.map((row) => ({
			...row,
			title:
				row.course_title || row.batch_title || row.certificate_title || '—',
			issue_date: row.issue_date
				? dayjs(row.issue_date).format('DD MMM YYYY')
				: '',
		}))
	},
})

const totalCertificates = createResource({
	url: 'frappe.client.get_count',
	makeParams: () => ({
		doctype: 'LMS Certificate',
		filters: filters.value,
		or_filters: orFilters.value,
	}),
	auto: true,
})

const reloadTemplates = () => {
	templates.update({ orFilters: templateOrFilters.value })
	templates.reload()
	totalTemplates.reload()
}

const reloadIssued = () => {
	certificates.update({ filters: filters.value, orFilters: orFilters.value })
	certificates.reload()
	totalCertificates.reload()
}

watch([activeTab, search, sourceFilter], () => {
	router.replace({
		query: {
			tab: activeTab.value === 'issued' ? 'issued' : undefined,
			q: search.value || undefined,
			source:
				activeTab.value === 'issued' ? sourceFilter.value || undefined : undefined,
		},
	})
	if (activeTab.value === 'templates') reloadTemplates()
	else reloadIssued()
})

const pageTitle = computed(() =>
	activeTab.value === 'templates'
		? __('{0} Settingan Sertifikat').format(totalTemplates.data || 0)
		: __('{0} Certificates').format(totalCertificates.data || 0)
)

const activeRows = computed(() =>
	activeTab.value === 'templates'
		? templates.data || []
		: certificates.data || []
)
const activeTotalCount = computed(() =>
	activeTab.value === 'templates'
		? totalTemplates.data ?? 0
		: totalCertificates.data ?? 0
)
const activeLoading = computed(() =>
	activeTab.value === 'templates'
		? templates.list.loading
		: certificates.list.loading
)
const activeHasNextPage = computed(() =>
	activeTab.value === 'templates'
		? templates.hasNextPage
		: certificates.hasNextPage
)

const activePageLength = computed({
	get: () =>
		activeTab.value === 'templates'
			? templates.pageLength
			: certificates.pageLength,
	set: (value) => {
		if (activeTab.value === 'templates') {
			templates.update({ pageLength: value, start: 0 })
			templates.reload()
		} else {
			certificates.update({ pageLength: value, start: 0 })
			certificates.reload()
		}
	},
})

const loadMore = () => {
	if (activeTab.value === 'templates') templates.next()
	else certificates.next()
}

const activeListOptions = computed(() => ({
	showTooltip: false,
	selectable: !readOnlyMode,
	onRowClick: (row) => {
		if (readOnlyMode) return
		if (activeTab.value === 'templates') openTemplateForm(row.name)
		else openCertificateForm(row.name)
	},
}))

const templateColumns = computed(() => [
	{ label: __('Nama Settingan'), key: 'title', width: 1.6, icon: 'lucide-award' },
	{
		label: __('Desain & Kertas'),
		key: 'template_summary',
		width: 1.5,
		icon: 'lucide-palette',
	},
	{
		label: __('Format Nomor'),
		key: 'number_format',
		width: 1.2,
		icon: 'lucide-hash',
	},
	{ label: __('Status'), key: 'is_default', width: 0.7, icon: 'lucide-star' },
	{
		label: __('Diperbarui'),
		key: 'modified',
		width: 0.8,
		icon: 'lucide-calendar',
	},
])

const issuedColumns = computed(() => [
	{
		label: __('Number'),
		key: 'certificate_number',
		width: 1,
		icon: 'lucide-hash',
	},
	{ label: __('Member'), key: 'member_name', width: 1.2, icon: 'lucide-user' },
	{
		label: __('Course / Program'),
		key: 'title',
		width: 1.6,
		icon: 'lucide-book-open',
	},
	{ label: __('Source'), key: 'source', width: 0.8, icon: 'lucide-file' },
	{
		label: __('Issued'),
		key: 'issue_date',
		width: 0.8,
		icon: 'lucide-calendar',
	},
	{ label: __('Public'), key: 'published', width: 0.5, icon: 'lucide-globe' },
])

const activeColumns = computed(() =>
	activeTab.value === 'templates' ? templateColumns.value : issuedColumns.value
)

const sourceOptions = computed(() => [
	{ label: ' ', value: ' ' },
	{ label: __('Generated'), value: 'Generated' },
	{ label: __('Uploaded PDF'), value: 'Uploaded' },
])

const deleteSelected = async (selections, unselectAll) => {
	const resource = activeTab.value === 'templates' ? templates : certificates
	try {
		for (const name of Array.from(selections)) {
			await resource.delete.submit(name)
		}
		toast.success(
			activeTab.value === 'templates'
				? __('Settingan sertifikat dihapus')
				: __('Certificates deleted')
		)
	} catch (err) {
		toast.error(err?.messages?.[0] || __('Unable to delete'))
	}
	unselectAll()
	if (activeTab.value === 'templates') reloadTemplates()
	else reloadIssued()
}

const breadcrumbs = computed(() => [
	{ label: __('Certificates'), route: { name: 'Certificates' } },
])

usePageMeta(() => ({
	title: __('Certificates'),
	icon: brand.favicon,
}))
</script>
