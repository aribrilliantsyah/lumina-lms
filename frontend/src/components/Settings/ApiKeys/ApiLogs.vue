<template>
	<SettingsLayout :title="__(label)" :description="__(description)">
		<template #header-actions>
			<Button
				v-if="allowed"
				icon-left="lucide-refresh-cw"
				:label="__('Refresh')"
				:loading="logs.loading"
				@click="reload"
			/>
		</template>

		<p v-if="!allowed" class="px-1 text-p-base text-ink-gray-6">
			{{ __('You need the System Manager role to see API logs.') }}
		</p>

		<div v-else class="flex flex-col gap-3 px-1 pb-6">
			<!-- leak / abuse alerts, last 24 hours -->
			<div
				v-for="(a, i) in alerts.data || []"
				:key="i"
				class="flex items-start gap-2 rounded border px-3 py-2 text-sm"
				:class="
					a.level === 'danger'
						? 'border-outline-red-2 bg-surface-red-1 text-ink-red-4'
						: 'border-outline-amber-2 bg-surface-amber-1 text-ink-amber-4'
				"
			>
				<span
					class="mt-0.5 size-4 shrink-0"
					:class="a.level === 'danger' ? 'lucide-shield-alert' : 'lucide-triangle-alert'"
				/>
				<span class="min-w-0 flex-1">{{ a.message }}</span>
				<button
					v-if="a.key_id"
					type="button"
					class="shrink-0 text-xs underline"
					@click="filterKey(a.key_id)"
				>
					{{ __('Show calls') }}
				</button>
				<button
					v-else-if="a.ip"
					type="button"
					class="shrink-0 text-xs underline"
					@click="filterIp(a.ip)"
				>
					{{ __('Show calls') }}
				</button>
			</div>

			<div class="flex flex-wrap items-end gap-2">
				<FormControl
					v-model="filters.q"
					class="w-56"
					type="text"
					:placeholder="__('Path, key or IP')"
					@keyup.enter="reload"
				>
					<template #prefix><span class="lucide-search size-4 text-ink-gray-5" /></template>
				</FormControl>
				<FormControl
					v-model="filters.outcome"
					class="w-44"
					type="select"
					:options="outcomeOptions"
				/>
				<FormControl
					v-model="filters.key_id"
					class="w-48"
					type="select"
					:options="keyOptions"
				/>
				<Button
					v-if="filtered"
					variant="ghost"
					icon-left="lucide-x"
					:label="__('Clear')"
					@click="clear"
				/>
				<span class="ms-auto text-xs tabular-nums text-ink-gray-5">
					{{ __('{0} calls').format(logs.data?.total ?? 0) }}
				</span>
			</div>

			<div class="overflow-x-auto rounded border border-outline-gray-1">
				<table class="w-full min-w-[760px] text-sm">
					<thead class="bg-surface-gray-1 text-xs text-ink-gray-5">
						<tr>
							<th class="px-3 py-2 text-start font-normal">{{ __('Time') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Request') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Result') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Key') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('IP') }}</th>
							<th class="px-3 py-2 text-end font-normal">{{ __('ms') }}</th>
						</tr>
					</thead>
					<tbody>
						<tr v-if="!rows.length && !logs.loading">
							<td colspan="6" class="px-3 py-8 text-center text-sm text-ink-gray-5">
								{{ __('No API calls recorded.') }}
							</td>
						</tr>
						<template v-for="r in rows" :key="r.id">
							<tr
								class="cursor-pointer border-t border-outline-gray-1 hover:bg-surface-gray-1"
								@click="open = open === r.id ? null : r.id"
							>
								<td
									class="whitespace-nowrap px-3 py-1.5 font-mono text-xs text-ink-gray-6"
									:title="dayjs(r.at).format('YYYY-MM-DD HH:mm:ss')"
								>
									{{ dayjs(r.at).format('DD MMM HH:mm:ss') }}
								</td>
								<td class="max-w-[22rem] truncate px-3 py-1.5 font-mono text-xs">
									<span class="text-ink-gray-5">{{ r.method }}</span>
									{{ r.path }}
								</td>
								<td class="whitespace-nowrap px-3 py-1.5">
									<span class="me-1.5 font-mono text-xs tabular-nums text-ink-gray-6">{{
										r.status
									}}</span>
									<Badge
										size="sm"
										:theme="outcomeTheme(r.outcome)"
										:label="__(outcomeLabels[r.outcome] || r.outcome)"
									/>
								</td>
								<td class="whitespace-nowrap px-3 py-1.5 text-xs">
									<span v-if="r.key_name" class="text-ink-gray-8">{{ r.key_name }}</span>
									<span class="ms-1 font-mono text-ink-gray-5">{{ r.key_prefix }}</span>
								</td>
								<td class="whitespace-nowrap px-3 py-1.5 font-mono text-xs text-ink-gray-7">
									{{ r.ip }}
								</td>
								<td class="px-3 py-1.5 text-end font-mono text-xs tabular-nums text-ink-gray-6">
									{{ r.duration_ms }}
								</td>
							</tr>
							<tr v-if="open === r.id" class="bg-surface-gray-1">
								<td colspan="6" class="px-3 py-2 text-xs text-ink-gray-7">
									<div class="grid gap-1 sm:grid-cols-[8rem_1fr]">
										<span class="text-ink-gray-5">{{ __('Path') }}</span>
										<span class="break-all font-mono">{{ r.path }}</span>
										<span class="text-ink-gray-5">{{ __('User agent') }}</span>
										<span class="break-all font-mono">{{ r.user_agent || '—' }}</span>
										<template v-if="r.error">
											<span class="text-ink-gray-5">{{ __('Detail') }}</span>
											<span class="break-all">{{ r.error }}</span>
										</template>
									</div>
									<div class="mt-2 flex gap-3">
										<button v-if="r.ip" type="button" class="underline" @click="filterIp(r.ip)">
											{{ __('All calls from this IP') }}
										</button>
										<button
											v-if="r.key_id"
											type="button"
											class="underline"
											@click="filterKey(r.key_id)"
										>
											{{ __('All calls with this key') }}
										</button>
									</div>
								</td>
							</tr>
						</template>
					</tbody>
				</table>
			</div>
			<div class="flex items-center justify-between text-xs text-ink-gray-5">
				<span>{{ __('Logs are kept for 90 days. Full keys are never logged.') }}</span>
				<Button
					v-if="rows.length < (logs.data?.total ?? 0)"
					:label="__('Load more')"
					:loading="logs.loading"
					@click="more"
				/>
			</div>
		</div>
	</SettingsLayout>
</template>

<script setup lang="ts">
import { Badge, Button, FormControl, createResource } from 'frappe-ui'
import { computed, reactive, ref, watch } from 'vue'
import SettingsLayout from '@/components/Layouts/settings/desktop/SettingsLayout.vue'
import dayjs from '@/utils/dayjs'
import {
	canManageApiKeys,
	outcomeLabels,
	outcomeTheme,
	type ApiAlert,
	type ApiKeyRow,
	type ApiLogRow,
} from '@/components/Settings/ApiKeys/apiKeys'

withDefaults(defineProps<{ label: string; description?: string }>(), {
	description: 'Every incoming API call, accepted or refused. Alerts flag keys that look leaked or are being guessed.',
})

const allowed = canManageApiKeys()
const PAGE = 50

const filters = reactive({ q: '', outcome: '', key_id: '', ip: '' })
const rows = ref<ApiLogRow[]>([])
const open = ref<number | null>(null)

const logs = createResource<{ rows: ApiLogRow[]; total: number }>({
	url: 'lms.api_keys.logs',
	makeParams(extra: { start?: number } = {}) {
		return {
			q: filters.q || filters.ip,
			outcome: filters.outcome,
			key_id: filters.key_id ? Number(filters.key_id) : 0,
			limit: PAGE,
			start: extra.start ?? 0,
		}
	},
})

const alerts = createResource<ApiAlert[]>({ url: 'lms.api_keys.alerts', auto: allowed })
const keys = createResource<{ keys: ApiKeyRow[] }>({ url: 'lms.api_keys.list', auto: allowed })

const outcomeOptions = computed(() => [
	{ label: __('All results'), value: '' },
	{ label: __('Failed only'), value: 'failed' },
	...Object.entries(outcomeLabels).map(([value, label]) => ({ label: __(label), value })),
])

const keyOptions = computed(() => [
	{ label: __('All keys'), value: '' },
	...(keys.data?.keys || []).map((k) => ({
		label: `${k.key.name} (${k.key.prefix})`,
		value: String(k.key.id),
	})),
])

const filtered = computed(() => !!(filters.q || filters.outcome || filters.key_id || filters.ip))

async function reload() {
	open.value = null
	const data = await logs.submit({ start: 0 })
	rows.value = data?.rows || []
	alerts.reload()
}

async function more() {
	const data = await logs.submit({ start: rows.value.length })
	rows.value = [...rows.value, ...(data?.rows || [])]
}

function clear() {
	Object.assign(filters, { q: '', outcome: '', key_id: '', ip: '' })
}

function filterKey(id: number) {
	Object.assign(filters, { q: '', ip: '', outcome: '', key_id: String(id) })
}

function filterIp(ip: string) {
	Object.assign(filters, { q: ip, ip: '', outcome: '', key_id: '' })
}

watch(() => [filters.outcome, filters.key_id], reload)
let timer: ReturnType<typeof setTimeout> | undefined
watch(
	() => filters.q,
	() => {
		clearTimeout(timer)
		timer = setTimeout(reload, 300)
	}
)

if (allowed) reload()
</script>
