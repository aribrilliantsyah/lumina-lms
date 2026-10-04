<template>
	<SettingsLayout :title="__(label)" :description="__(description)">
		<template #header-actions>
			<Button
				v-if="!editing && allowed"
				variant="solid"
				icon-left="lucide-plus"
				:label="__('New key')"
				@click="startNew"
			/>
		</template>

		<p v-if="!allowed" class="px-1 text-p-base text-ink-gray-6">
			{{ __('You need the System Manager role to manage API keys.') }}
		</p>

		<!-- key form -->
		<div v-else-if="editing" class="flex flex-col gap-5 px-1 pb-6">
			<button
				type="button"
				class="flex w-fit items-center gap-1 text-sm text-ink-gray-6 hover:text-ink-gray-9"
				@click="editing = null"
			>
				<span class="lucide-arrow-left size-4" />
				{{ __('All keys') }}
			</button>
			<div class="grid gap-4 sm:grid-cols-2">
				<FormControl
					v-model="form.name"
					:label="__('Name')"
					:placeholder="__('e.g. HR system')"
					:description="__('Which platform uses this key.')"
				/>
				<FormControl
					v-model="form.rate_limit"
					type="number"
					:label="__('Rate limit (requests per minute)')"
					:description="__('Calls above this are refused with 429.')"
				/>
				<FormControl
					v-model="form.expires_at"
					type="date"
					:label="__('Expires on')"
					:description="__('Leave empty for no expiry. Shorter-lived keys leak less.')"
				/>
			</div>
			<div class="flex flex-col gap-2">
				<span class="text-xs text-ink-gray-5">{{ __('Permissions') }}</span>
				<label
					v-for="s in apiScopes"
					:key="s.value"
					class="flex items-start gap-2 rounded border border-outline-gray-1 px-3 py-2"
				>
					<input
						v-model="form.scopes"
						type="checkbox"
						:value="s.value"
						class="mt-0.5 rounded border-outline-gray-3"
					/>
					<span class="flex flex-col">
						<span class="text-sm text-ink-gray-8">
							{{ __(s.label) }}
							<code class="ms-1 text-xs text-ink-gray-5">{{ s.value }}</code>
						</span>
						<span class="text-xs text-ink-gray-5">{{ __(s.description) }}</span>
					</span>
				</label>
			</div>
			<FormControl
				v-model="form.allowed_ips"
				type="textarea"
				:rows="3"
				:label="__('Allowed IP addresses')"
				:placeholder="'203.0.113.10\n10.0.0.0/16'"
				:description="
					__(
						'One IP or CIDR range per line. Leave empty to allow any IP. Restricting the key means a leaked copy is useless elsewhere.'
					)
				"
			/>
			<p v-if="ipErrors.length" class="-mt-3 text-xs text-ink-red-4">
				{{ __('Not an IP or CIDR range: {0}').format(ipErrors.join(', ')) }}
			</p>
			<FormControl
				v-model="form.allowed_origins"
				type="textarea"
				:rows="2"
				:label="__('Allowed websites (browser calls)')"
				:placeholder="'https://www.example.com'"
				:description="
					__(
						'Only for calling the API straight from a web page. One origin per line, without a path. Such a key can only read courses, since every visitor can see it. Leave empty for server-to-server keys.'
					)
				"
			/>
			<p v-if="originErrors.length" class="-mt-3 text-xs text-ink-red-4">
				{{ __('Not a website origin: {0}').format(originErrors.join(', ')) }}
			</p>
			<p v-if="unsafeScopes.length" class="-mt-3 text-xs text-ink-red-4">
				{{
					__('A key used from websites can only read courses. Remove: {0}').format(
						unsafeScopes.join(', ')
					)
				}}
			</p>
			<div class="flex flex-wrap items-center gap-2">
				<Button
					variant="solid"
					:label="editing === 'new' ? __('Create key') : __('Save')"
					:loading="save.loading"
					:disabled="!canSave"
					@click="submit"
				/>
				<Button :label="__('Cancel')" @click="editing = null" />
			</div>
		</div>

		<!-- key list -->
		<div v-else class="flex flex-col gap-3 px-1 pb-6">
			<div
				v-if="!keys.data?.keys?.length && !keys.loading"
				class="flex flex-col items-center gap-2 rounded border border-dashed border-outline-gray-2 py-10 text-center"
			>
				<span class="lucide-key-round size-6 text-ink-gray-4" />
				<p class="text-sm text-ink-gray-7">{{ __('No API keys yet') }}</p>
				<p class="max-w-sm text-xs text-ink-gray-5">
					{{
						__(
							'Create a key for each platform that manages participants through the API. See the API reference for the endpoints.'
						)
					}}
				</p>
			</div>
			<div v-else class="overflow-x-auto rounded border border-outline-gray-1">
				<table class="w-full min-w-[640px] text-sm">
					<thead class="bg-surface-gray-1 text-xs text-ink-gray-5">
						<tr>
							<th class="px-3 py-2 text-start font-normal">{{ __('Name') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Key') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Status') }}</th>
							<th class="px-3 py-2 text-start font-normal">{{ __('Last used') }}</th>
							<th class="px-3 py-2 text-end font-normal">{{ __('24h calls') }}</th>
							<th class="px-3 py-2"></th>
						</tr>
					</thead>
					<tbody>
						<tr
							v-for="row in keys.data?.keys || []"
							:key="row.key.id"
							class="border-t border-outline-gray-1 align-top"
						>
							<td class="px-3 py-2">
								<div class="text-ink-gray-8">{{ row.key.name }}</div>
								<div class="text-xs text-ink-gray-5">
									{{ row.key.scopes.join(', ') }}
								</div>
								<div
									v-if="row.key.allowed_origins?.length"
									class="text-xs text-ink-gray-5"
								>
									{{ __('Web') }}: {{ row.key.allowed_origins.join(', ') }}
								</div>
							</td>
							<td class="px-3 py-2 font-mono text-xs text-ink-gray-7">
								{{ row.key.prefix }}_…
							</td>
							<td class="px-3 py-2">
								<Badge
									:theme="row.status === 'active' ? 'green' : row.status === 'expired' ? 'orange' : 'red'"
									:label="__(statusLabel[row.status])"
								/>
								<div
									v-if="row.key.revoked_reason"
									class="mt-1 max-w-[12rem] text-xs text-ink-gray-5"
								>
									{{ row.key.revoked_reason }}
								</div>
							</td>
							<td class="px-3 py-2 text-xs text-ink-gray-6">
								<template v-if="row.key.last_used_at">
									{{ dayjs(row.key.last_used_at).fromNow() }}
									<div class="font-mono">{{ row.key.last_used_ip }}</div>
								</template>
								<span v-else>{{ __('Never') }}</span>
							</td>
							<td class="px-3 py-2 text-end font-mono text-xs tabular-nums">
								{{ row.calls_24h }}
								<span v-if="row.failures_24h" class="text-ink-red-4">
									/ {{ row.failures_24h }} {{ __('failed') }}
								</span>
							</td>
							<td class="px-3 py-2 text-end">
								<Dropdown v-if="row.status !== 'revoked'" :options="actions(row)">
									<Button variant="ghost" icon="lucide-more-horizontal" />
								</Dropdown>
							</td>
						</tr>
					</tbody>
				</table>
			</div>
			<p class="text-xs text-ink-gray-5">
				{{ __('API reference:') }}
				<a class="underline" href="/api/v1/openapi.json" target="_blank">/api/v1/openapi.json</a>
				·
				<a class="underline" href="/docs/lumina-api" target="_blank">{{ __('Guide') }}</a>
			</p>
		</div>

		<!-- shown once -->
		<Dialog
			v-model:open="secretOpen"
			:title="__('Copy your new API key')"
			size="lg"
			:dismissible="false"
			:actions="[{ label: __('I have stored the key'), variant: 'solid', onClick: ({ close }: { close: () => void }) => { close(); closeSecret() } }]"
		>
			<template #default>
				<div class="flex flex-col gap-3">
					<p class="text-p-sm text-ink-gray-7">
						{{
							__(
								'This is the only time the key is shown. Lumina keeps only a fingerprint of it, so it cannot be recovered. Store it in the other platform\'s secret store, never in source code, chat or a URL.'
							)
						}}
					</p>
					<div class="flex items-center gap-2">
						<code
							class="min-w-0 flex-1 break-all rounded border border-outline-gray-2 bg-surface-gray-1 px-2 py-1.5 font-mono text-xs"
							>{{ secret }}</code
						>
						<Button
							:icon-left="copied ? 'lucide-check' : 'lucide-copy'"
							:label="copied ? __('Copied') : __('Copy')"
							@click="copySecret"
						/>
					</div>
					<p class="text-xs text-ink-gray-5">
						{{ __('Send it as') }}
						<code class="font-mono">Authorization: Bearer &lt;key&gt;</code>
					</p>
				</div>
			</template>
		</Dialog>
	</SettingsLayout>
</template>

<script setup lang="ts">
import { Badge, Button, Dialog, Dropdown, FormControl, createResource, toast } from 'frappe-ui'
import { computed, reactive, ref, watch } from 'vue'
import SettingsLayout from '@/components/Layouts/settings/desktop/SettingsLayout.vue'
// @ts-expect-error utils/dialogs.js is still plain JS, so it has no declarations
import { createDialog } from '@/utils/dialogs'
import dayjs from '@/utils/dayjs'
import {
	apiScopes,
	browserUnsafeScopes,
	canManageApiKeys,
	invalidIps,
	invalidOrigins,
	parseIpList,
	type ApiKeyRow,
	type ApiScope,
} from './apiKeys'

withDefaults(defineProps<{ label: string; description?: string }>(), {
	description: 'Keys other platforms use to manage participants through the API. Each key is shown once and stored only as a fingerprint.',
})

const allowed = canManageApiKeys()

const statusLabel = { active: 'Active', revoked: 'Revoked', expired: 'Expired' } as const

const keys = createResource<{ keys: ApiKeyRow[] }>({
	url: 'lms.api_keys.list',
	auto: allowed,
})

const editing = ref<'new' | number | null>(null)
const form = reactive({
	name: '',
	scopes: [] as ApiScope[],
	allowed_ips: '',
	allowed_origins: '',
	rate_limit: 60 as number | string,
	expires_at: '',
})

const ipErrors = computed(() => invalidIps(parseIpList(form.allowed_ips)))
const origins = computed(() => parseIpList(form.allowed_origins))
const originErrors = computed(() => invalidOrigins(origins.value))
const unsafeScopes = computed(() => browserUnsafeScopes(form.scopes, origins.value))
const canSave = computed(
	() =>
		form.name.trim() !== '' &&
		form.scopes.length > 0 &&
		ipErrors.value.length === 0 &&
		originErrors.value.length === 0 &&
		unsafeScopes.value.length === 0
)

function startNew() {
	Object.assign(form, {
		name: '',
		scopes: ['courses:read'],
		allowed_ips: '',
		allowed_origins: '',
		rate_limit: 60,
		expires_at: '',
	})
	editing.value = 'new'
}

function startEdit(row: ApiKeyRow) {
	Object.assign(form, {
		name: row.key.name,
		scopes: [...row.key.scopes],
		allowed_ips: row.key.allowed_ips.join('\n'),
		allowed_origins: (row.key.allowed_origins || []).join('\n'),
		rate_limit: row.key.rate_limit,
		expires_at: row.key.expires_at ? dayjs(row.key.expires_at).format('YYYY-MM-DD') : '',
	})
	editing.value = row.key.id
}

const secret = ref('')
const secretOpen = ref(false)
const copied = ref(false)

function showSecret(value: string) {
	secret.value = value
	copied.value = false
	secretOpen.value = true
}

function closeSecret() {
	secretOpen.value = false
}

// However the dialog closes, the secret leaves memory and the DOM with it.
watch(secretOpen, (open) => {
	if (!open) secret.value = ''
})

async function copySecret() {
	await navigator.clipboard.writeText(secret.value)
	copied.value = true
}

const save = createResource({
	url: 'lms.api_keys.create',
	makeParams() {
		return {
			...(editing.value !== 'new' ? { id: editing.value } : {}),
			name: form.name.trim(),
			scopes: form.scopes,
			allowed_ips: parseIpList(form.allowed_ips),
			allowed_origins: origins.value,
			rate_limit: Number(form.rate_limit) || 60,
			expires_at: form.expires_at || '',
		}
	},
})

function submit() {
	const isNew = editing.value === 'new'
	save.update({ url: isNew ? 'lms.api_keys.create' : 'lms.api_keys.update' })
	save.submit(undefined, {
		onSuccess(data: { secret?: string }) {
			editing.value = null
			keys.reload()
			if (data?.secret) showSecret(data.secret)
			else toast.success(__('Key updated'))
		},
		onError(err: { messages?: string[] }) {
			toast.error(err?.messages?.[0] ?? __('Could not save the key'))
		},
	})
}

const call = (url: string, params: Record<string, unknown>) =>
	createResource({ url }).submit(params)

function revoke(row: ApiKeyRow) {
	createDialog({
		title: __('Revoke {0}?').format(row.key.name),
		size: 'sm',
		message: __(
			'Every request with this key is refused from now on. This cannot be undone; create a new key if the platform still needs access.'
		),
		actions: [
			{
				label: __('Revoke key'),
				theme: 'red',
				variant: 'solid',
				async onClick({ close }: { close: () => void }) {
					try {
						await call('lms.api_keys.revoke', { id: row.key.id })
						toast.success(__('Key revoked'))
						keys.reload()
						close()
					} catch (e: any) {
						toast.error(e?.messages?.[0] ?? __('Could not revoke the key'))
					}
				},
			},
		],
	})
}

function rotate(row: ApiKeyRow) {
	createDialog({
		title: __('Rotate {0}?').format(row.key.name),
		size: 'sm',
		message: __(
			'A new key with the same permissions is created and the current one stops working immediately. Update the other platform right after.'
		),
		actions: [
			{
				label: __('Rotate key'),
				variant: 'solid',
				async onClick({ close }: { close: () => void }) {
					try {
						const data = await call('lms.api_keys.rotate', { id: row.key.id })
						keys.reload()
						close()
						showSecret(data.secret)
					} catch (e: any) {
						toast.error(e?.messages?.[0] ?? __('Could not rotate the key'))
					}
				},
			},
		],
	})
}

const actions = (row: ApiKeyRow) => [
	{ label: __('Edit'), icon: 'lucide-pencil', onClick: () => startEdit(row) },
	{ label: __('Rotate (new secret)'), icon: 'lucide-refresh-cw', onClick: () => rotate(row) },
	{ label: __('Revoke'), icon: 'lucide-ban', onClick: () => revoke(row) },
]
</script>
