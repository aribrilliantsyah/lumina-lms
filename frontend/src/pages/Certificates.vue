<template>
	<ListPage
		:breadcrumbs="breadcrumbs"
		:title="__('{0} Certificates').format(totalCertificates.data || 0)"
		layout="list"
		:columns="columns"
		:rows="certificates.data || []"
		:list-options="listOptions"
		:total-count="totalCertificates.data ?? 0"
		:loading="certificates.list.loading"
		:has-next-page="certificates.hasNextPage"
		v-model:page-length="pageLength"
		empty-name="Certificates"
		empty-icon="lucide-award"
		@load-more="certificates.next()"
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
				v-if="!readOnlyMode"
				variant="solid"
				data-testid="certificate-create"
				@click="openForm('new')"
			>
				<template #prefix>
					<span class="lucide-plus size-4" />
				</template>
				{{ __('Issue Certificate') }}
			</Button>
		</template>

		<template #filters>
			<FormControl
				type="text"
				v-model="search"
				:placeholder="__('Search name or number')"
				:aria-label="__('Search')"
			>
				<template #prefix>
					<span class="lucide-search size-4 text-ink-gray-5" />
				</template>
			</FormControl>
			<Select
				v-model="sourceFilter"
				:options="sourceOptions"
				:placeholder="__('Source')"
			/>
		</template>

		<template #cell="{ column, value, row }">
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

		<template #selection-actions="{ unselectAll, selections }">
			<Button
				variant="ghost"
				:label="__('Delete')"
				@click="deleteCertificates(selections, unselectAll)"
			>
				<template #icon>
					<span class="lucide-trash-2 size-4" aria-hidden="true" />
				</template>
			</Button>
		</template>
	</ListPage>

	<router-view @saved="onSaved" />
</template>
<script setup>
import {
	Badge,
	Button,
	createListResource,
	createResource,
	FormControl,
	toast,
	usePageMeta,
} from 'frappe-ui'
import ListPage from '@/components/Layouts/pages/ListPage.vue'
import HeaderButton from '@/components/HeaderButton.vue'
import Select from '@/components/Controls/Select.vue'
import { computed, inject, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { sessionStore } from '@/stores/session'
import { openFormRoute } from '@/composables/useFormRoute'

const user = inject('$user')
const dayjs = inject('$dayjs')
const router = useRouter()
const { brand } = sessionStore()
const readOnlyMode = window.read_only_mode
const search = ref('')
const sourceFilter = ref('')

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
	search.value = router.currentRoute.value.query.q || ''
	sourceFilter.value = router.currentRoute.value.query.source || ''
})

const openForm = (certificateName) => {
	openFormRoute(
		router,
		certificateName === 'new'
			? { name: 'NewCertificate' }
			: { name: 'CertificateForm', params: { certificateName } }
	)
}

const filters = computed(() => {
	const f = {}
	if (sourceFilter.value && sourceFilter.value.trim())
		f.source = sourceFilter.value
	return f
})

// One search box over the three things people look a certificate up by.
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

const reload = () => {
	certificates.update({ filters: filters.value, orFilters: orFilters.value })
	certificates.reload()
	totalCertificates.reload()
}

watch([search, sourceFilter], () => {
	router.replace({
		query: { q: search.value || undefined, source: sourceFilter.value || undefined },
	})
	reload()
})

const onSaved = () => reload()

const pageLength = computed({
	get: () => certificates.pageLength,
	set: (value) => {
		certificates.update({ pageLength: value, start: 0 })
		certificates.reload()
	},
})

const listOptions = computed(() => ({
	showTooltip: false,
	selectable: !readOnlyMode,
	onRowClick: (row) => {
		if (readOnlyMode) return
		openForm(row.name)
	},
}))

const columns = computed(() => [
	{
		label: __('Number'),
		key: 'certificate_number',
		width: 1,
		icon: 'lucide-hash',
	},
	{ label: __('Member'), key: 'member_name', width: 1.2, icon: 'lucide-user' },
	{ label: __('Course / Program'), key: 'title', width: 1.6, icon: 'lucide-book-open' },
	{ label: __('Source'), key: 'source', width: 0.8, icon: 'lucide-file' },
	{ label: __('Issued'), key: 'issue_date', width: 0.8, icon: 'lucide-calendar' },
	{ label: __('Public'), key: 'published', width: 0.5, icon: 'lucide-globe' },
])

const sourceOptions = computed(() => [
	{ label: ' ', value: ' ' },
	{ label: __('Generated'), value: 'Generated' },
	{ label: __('Uploaded PDF'), value: 'Uploaded' },
])

const deleteCertificates = async (selections, unselectAll) => {
	try {
		for (const name of Array.from(selections)) {
			await certificates.delete.submit(name)
		}
		toast.success(__('Certificates deleted'))
	} catch (err) {
		toast.error(err?.messages?.[0] || __('Unable to delete certificate'))
	}
	unselectAll()
	reload()
}

const breadcrumbs = computed(() => [
	{ label: __('Certificates'), route: { name: 'Certificates' } },
])

usePageMeta(() => ({
	title: __('Certificates'),
	icon: brand.favicon,
}))
</script>
