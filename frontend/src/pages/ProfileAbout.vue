<template>
	<div class="mt-7 mb-8">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('About') }}
		</h2>
		<div
			v-if="profile.data.bio"
			v-safe-html:bio="decodeEntities(profile.data.bio)"
			class="ProseMirror prose prose-table:table-fixed prose-td:p-2 prose-th:p-2 prose-td:border prose-th:border prose-td:border-outline-gray-2 prose-th:border-outline-gray-2 prose-td:relative prose-th:relative prose-th:bg-surface-gray-2 prose-sm max-w-none !whitespace-normal"
		></div>
		<div
			v-else
			class="flex items-center justify-between gap-4 rounded-6 border border-outline-gray-2 bg-surface-gray-1 px-4 py-3"
		>
			<span class="text-ink-gray-6 text-sm italic">
				{{ __('No introduction') }}
			</span>
			<Button
				v-if="isSessionUser && !readOnlyMode"
				variant="outline"
				size="sm"
				@click="editProfile()"
			>
				<template #prefix>
					<span class="lucide-edit size-3.5 text-ink-gray-7" />
				</template>
				{{ __('Add Bio') }}
			</Button>
		</div>
	</div>

	<div v-if="statCards.length" class="mt-7 mb-8">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('Learning Activity') }}
		</h2>
		<div class="grid grid-cols-2 md:grid-cols-4 gap-3">
			<div
				v-for="stat in statCards"
				:key="stat.key"
				class="flex items-center gap-3 rounded-6 border border-outline-gray-2 bg-surface-base p-3.5"
			>
				<div
					class="flex size-9 shrink-0 items-center justify-center rounded-5 bg-surface-gray-2 text-ink-gray-7"
				>
					<span :class="[stat.icon, 'size-4']" />
				</div>
				<div class="min-w-0">
					<div class="text-xl-semibold text-ink-gray-9 leading-tight">
						{{ stat.value }}
					</div>
					<div class="text-xs text-ink-gray-6 truncate">
						{{ stat.label }}
					</div>
				</div>
			</div>
		</div>
	</div>

	<div v-if="hasDetails" class="mt-7 mb-8">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('Profile Details') }}
		</h2>
		<div
			class="grid grid-cols-1 sm:grid-cols-2 gap-4 rounded-6 border border-outline-gray-2 bg-surface-base p-4"
		>
			<div v-if="profile.data.username" class="flex items-start gap-2.5">
				<span class="lucide-at-sign size-4 text-ink-gray-5 mt-0.5 shrink-0" />
				<div class="min-w-0">
					<div class="text-xs text-ink-gray-6">{{ __('Username') }}</div>
					<div class="text-sm font-medium text-ink-gray-9 truncate">
						@{{ profile.data.username }}
					</div>
				</div>
			</div>
			<div v-if="profile.data.creation" class="flex items-start gap-2.5">
				<span class="lucide-calendar size-4 text-ink-gray-5 mt-0.5 shrink-0" />
				<div class="min-w-0">
					<div class="text-xs text-ink-gray-6">{{ __('Member since') }}</div>
					<div class="text-sm font-medium text-ink-gray-9">
						{{ dayjs(profile.data.creation).format('DD MMM YYYY') }}
					</div>
				</div>
			</div>
			<div v-if="profile.data.language" class="flex items-start gap-2.5">
				<span class="lucide-globe size-4 text-ink-gray-5 mt-0.5 shrink-0" />
				<div class="min-w-0">
					<div class="text-xs text-ink-gray-6">{{ __('Language') }}</div>
					<div class="text-sm font-medium text-ink-gray-9">
						{{ profile.data.language }}
					</div>
				</div>
			</div>
			<div v-if="profile.data.open_to" class="flex items-start gap-2.5">
				<span class="lucide-briefcase size-4 text-ink-gray-5 mt-0.5 shrink-0" />
				<div class="min-w-0">
					<div class="text-xs text-ink-gray-6">{{ __('Open to') }}</div>
					<div class="text-sm font-medium text-ink-gray-9">
						{{
							profile.data.open_to === 'Work'
								? __('Open to Work')
								: __('Hiring')
						}}
					</div>
				</div>
			</div>
			<div
				v-if="visibleRoles.length"
				class="flex items-start gap-2.5 sm:col-span-2"
			>
				<span class="lucide-shield size-4 text-ink-gray-5 mt-0.5 shrink-0" />
				<div class="min-w-0">
					<div class="text-xs text-ink-gray-6 mb-1.5">{{ __('Roles') }}</div>
					<div class="flex flex-wrap gap-1.5">
						<Badge
							v-for="role in visibleRoles"
							:key="role"
							variant="subtle"
							theme="gray"
						>
							{{ __(role) }}
						</Badge>
					</div>
				</div>
			</div>
		</div>
	</div>

	<div v-if="profile.data.taught_courses?.length" class="mt-7 mb-8">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('Courses Taught') }}
		</h2>
		<div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
			<router-link
				v-for="course in profile.data.taught_courses"
				:key="course.name"
				:to="{ name: 'CourseDetail', params: { courseName: course.name } }"
				class="group flex flex-col rounded-6 border border-outline-gray-2 bg-surface-base overflow-hidden hover:bg-surface-gray-1 transition-colors"
			>
				<img
					v-if="course.image"
					:src="safeUrl(course.image)"
					:alt="course.title"
					class="h-28 w-full object-cover bg-surface-gray-2"
				/>
				<div
					v-else
					class="flex h-28 w-full items-center justify-center bg-surface-gray-2 text-ink-gray-5"
				>
					<span class="lucide-book-open size-6" />
				</div>
				<div class="p-3.5 flex-1 flex flex-col">
					<div
						class="text-sm font-semibold text-ink-gray-9 group-hover:text-ink-gray-8 line-clamp-2"
					>
						{{ course.title || course.name }}
					</div>
					<div
						v-if="course.short_introduction"
						class="mt-1 text-xs text-ink-gray-6 line-clamp-2"
					>
						{{ course.short_introduction }}
					</div>
				</div>
			</router-link>
		</div>
	</div>

	<div v-if="profile.data.enrolled_courses?.length" class="mt-7 mb-8">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('Enrolled Courses') }}
		</h2>
		<div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
			<router-link
				v-for="course in profile.data.enrolled_courses"
				:key="course.name"
				:to="{ name: 'CourseDetail', params: { courseName: course.name } }"
				class="group flex flex-col rounded-6 border border-outline-gray-2 bg-surface-base p-3.5 hover:bg-surface-gray-1 transition-colors"
			>
				<div class="text-sm font-semibold text-ink-gray-9 line-clamp-2 mb-3">
					{{ course.title || course.name }}
				</div>
				<div class="mt-auto">
					<div class="flex items-center justify-between text-xs text-ink-gray-6 mb-1.5">
						<span>
							{{
								Math.round(course.progress || 0) >= 100
									? __('Completed')
									: __('In Progress')
							}}
						</span>
						<span class="font-medium text-ink-gray-8">
							{{ Math.round(course.progress || 0) }}%
						</span>
					</div>
					<div class="h-1.5 w-full rounded-full bg-surface-gray-2 overflow-hidden">
						<div
							class="h-full rounded-full bg-surface-gray-7 transition-all"
							:style="{ width: `${Math.min(100, Math.round(course.progress || 0))}%` }"
						/>
					</div>
				</div>
			</router-link>
		</div>
	</div>

	<div class="mt-7 mb-10" v-if="badges.data?.length">
		<h2 class="mb-3 text-lg-semibold text-ink-gray-9">
			{{ __('Achievements') }}
		</h2>
		<div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4">
			<div v-for="badge in badges.data" :key="badge.badge">
				<HoverCard :leave-delay="10">
					<template #trigger>
						<div class="relative">
							<img
								:src="safeUrl(badge.badge_image)"
								:alt="badge.badge"
								class="h-[80px]"
							/>
							<div
								v-if="badge.count > 1"
								class="flex items-end bg-surface-gray-2 p-2 text-xs-semibold rounded-full absolute end-0 bottom-0"
							>
								<span>
									<span class="lucide-x size-3" />
								</span>
								{{ badge.count }}
							</div>
						</div>
					</template>
					<template #default>
						<div class="w-[250px] text-base">
							<div class="bg-surface-gray-2 rounded-t-5 py-5">
								<img
									:src="safeUrl(badge.badge_image)"
									:alt="badge.badge"
									class="h-[200px] mx-auto"
								/>
							</div>
							<div class="p-5">
								<div class="text-3xl-semibold mb-2">
									{{ badge.badge }}
								</div>
								<div class="leading-5 mb-4">
									{{ badge.badge_description }}
								</div>
								<div class="flex flex-col">
									<span class="text-xs-medium text-ink-gray-7 mb-1">
										{{ __('Issued on') }}:
									</span>
									{{ dayjs(badge.issued_on).format('DD MMM YYYY') }}
								</div>
								<div
									v-if="user.data?.name == profile.data?.name"
									class="flex flex-col mt-4"
								>
									<span class="text-xs-medium text-ink-gray-7 mb-1">
										{{ __('Share on') }}:
									</span>
									<div class="flex items-center gap-x-2">
										<Button
											variant="outline"
											size="sm"
											@click="shareOnSocial(badge, 'LinkedIn')"
										>
											<template #prefix>
												<LinkedinIcon class="h-3 w-3 text-ink-gray-7" />
											</template>
											<span class="text-xs">
												{{ __('LinkedIn') }}
											</span>
										</Button>
										<Button
											variant="outline"
											size="sm"
											@click="shareOnSocial(badge, 'Twitter')"
										>
											<template #prefix>
												<Twitter class="h-3 w-3 text-ink-gray-7" />
											</template>
											<span class="text-xs">
												{{ __('Twitter') }}
											</span>
										</Button>
									</div>
								</div>
							</div>
						</div>
					</template>
				</HoverCard>
			</div>
		</div>
	</div>
</template>
<script setup>
import { computed, inject } from 'vue'
import { useRouter } from 'vue-router'
import { createResource, HoverCard, Button, Badge } from 'frappe-ui'
import { LinkedinIcon, Twitter } from '@/utils/brandIcons'
import { sessionStore } from '@/stores/session'
import { decodeEntities } from '@/utils'
import { getLmsRoute } from '@/utils/basePath'
import { safeUrl } from '@/utils/safeUrl'
import { openExternal } from '@/utils/openExternal'
import { openFormRoute } from '@/composables/useFormRoute'

const dayjs = inject('$dayjs')
const user = inject('$user')
const router = useRouter()
const { branding } = sessionStore()
const readOnlyMode = window.read_only_mode

const props = defineProps({
	profile: {
		type: Object,
		required: true,
	},
})

const isSessionUser = computed(
	() => Boolean(user.data?.name && user.data?.name === props.profile.data?.name)
)

const visibleRoles = computed(() =>
	(props.profile.data?.roles ?? []).filter(
		(role) => role && role !== 'All' && role !== 'Guest'
	)
)

const hasDetails = computed(() => {
	const d = props.profile.data
	if (!d) return false
	return Boolean(
		d.username ||
			d.creation ||
			d.language ||
			d.open_to ||
			visibleRoles.value.length
	)
})

const statCards = computed(() => {
	const stats = props.profile.data?.stats
	if (!stats) return []
	return [
		{
			key: 'courses_enrolled',
			label: __('Courses Enrolled'),
			value: stats.courses_enrolled ?? 0,
			icon: 'lucide-book-open',
		},
		{
			key: 'courses_completed',
			label: __('Courses Completed'),
			value: stats.courses_completed ?? 0,
			icon: 'lucide-check-circle',
		},
		{
			key: 'batches_enrolled',
			label: __('Batches'),
			value: stats.batches_enrolled ?? 0,
			icon: 'lucide-users',
		},
		{
			key: 'certificates',
			label: __('Certificates'),
			value: stats.certificates ?? 0,
			icon: 'lucide-award',
		},
	]
})

const editProfile = () => {
	openFormRoute(router, {
		name: 'ProfileEditForm',
		params: { username: props.profile.data?.username },
	})
}

const badges = createResource({
	url: 'lms.lms.api.get_badges',
	params: {
		member: props.profile.data.name,
	},
	auto: true,
	transform(data) {
		let finalBadges = []
		let groupedBadges = Object.groupBy(data ?? [], ({ badge }) => badge)
		for (let badge in groupedBadges) {
			let badgeData = groupedBadges[badge][0]
			badgeData.count = groupedBadges[badge].length
			finalBadges.push(badgeData)
		}
		return finalBadges
	},
})

const shareOnSocial = (badge, medium) => {
	let shareUrl
	const url = encodeURIComponent(
		`${window.location.origin}${getLmsRoute(
			`user/${props.profile.data?.username}`
		)}`
	)
	const summary = __(
		'I am happy to announce that I earned the {0} badge on {1} at {2}'
	).format(
		badge.badge,
		dayjs(badge.issued_on).format('DD MMM YYYY'),
		branding.data?.app_name
	)

	if (medium == 'LinkedIn')
		shareUrl = `https://www.linkedin.com/shareArticle?mini=true&url=${url}&text=${summary}`
	else if (medium == 'Twitter')
		shareUrl = `https://twitter.com/intent/tweet?text=${summary}&url=${url}`

	openExternal(shareUrl)
}
</script>
