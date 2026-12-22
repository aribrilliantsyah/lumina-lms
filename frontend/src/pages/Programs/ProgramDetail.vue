<template>
	<PageHeader :breadcrumbs="breadcrumbs" :loading="loadingProgram" />
	<PageBody>
		<template #name>
			<span v-if="program.data" class="flex flex-wrap items-center gap-2">
				<span>{{ program.data.name }}</span>

				<Badge
					v-if="program.data.is_enrolled"
					:theme="(program.data.progress || 0) < 100 ? 'amber' : 'green'"
				>
					{{ Math.ceil(program.data.progress || 0) }}% {{ __('completed') }}
				</Badge>

				<Tooltip
					v-if="program.data.enforce_course_order"
					side="right"
					:text="
						__(
							'Courses must be completed in order. You can only start the next course after completing the previous one.'
						)
					"
				>
					<span class="lucide-info size-3.5 cursor-pointer text-ink-gray-6" />
				</Tooltip>
			</span>
		</template>

		<SkeletonLoader v-if="loadingProgram" variant="course-page" />

		<EmptyStateLayout
			v-else-if="loadError"
			name="Program"
			:title="__('Program unavailable')"
			:description="loadError"
			icon="lucide-route"
		>
			<Button variant="outline" :route="{ name: 'Programs' }">
				{{ __('Back to Programs') }}
			</Button>
		</EmptyStateLayout>

		<div v-else-if="program.data" class="px-5 pb-10">
			<div
				v-if="!program.data.is_enrolled && !readOnlyMode"
				data-testid="program-enroll-banner"
				class="mb-6 flex flex-col gap-4 rounded-5 border border-outline-gray-2 bg-surface-blue-2 p-4 text-ink-blue-5 sm:flex-row sm:items-center sm:justify-between"
			>
				<div class="space-y-1 text-base leading-5">
					<div class="font-semibold">
						{{
							__('This program consists of {0} courses').format(
								program.data.courses?.length || 0
							)
						}}
					</div>
					<div class="text-sm opacity-90">
						<span v-if="program.data.enforce_course_order">
							{{
								__(
									'Courses in this learning path must be completed in order. Enroll to track your progress.'
								)
							}}
						</span>
						<span v-else>
							{{
								__(
									'You can take the courses in this learning path in any order. Enroll to track your progress.'
								)
							}}
						</span>
					</div>
				</div>
				<Button
					data-testid="program-detail-enroll"
					variant="solid"
					class="shrink-0"
					:loading="enrollment.loading"
					@click="enrollInProgram()"
				>
					{{ user?.data ? __('Enroll Now') : __('Log in to Enroll') }}
				</Button>
			</div>

			<EmptyStateLayout
				v-if="!program.data.courses?.length"
				name="Courses"
				:title="__('No courses added yet')"
				:description="__('Courses added to this learning path will appear here.')"
				icon="lucide-book-open"
			/>

			<div
				v-else
				class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5 mb-5"
			>
				<div
					v-for="course in program.data.courses"
					:key="course.name"
					class="relative group"
					:class="
						(course.eligible && program.data.enforce_course_order) ||
						!program.data.enforce_course_order
							? 'cursor-pointer'
							: 'cursor-default'
					"
				>
					<CourseCard
						:course="course"
						@click="openCourse(course, program.data.enforce_course_order)"
					/>
					<div
						v-if="!course.eligible && program.data.enforce_course_order"
						class="absolute inset-0 flex flex-col items-center justify-center space-y-2 text-ink-base rounded-5 invisible group-hover:visible [@media(hover:none)]:group-active:visible"
						:style="{
							background:
								'radial-gradient(circle, darkgray 0%, lightgray 100%)',
						}"
					>
						<span class="lucide-lock-keyhole size-5" />
						<span class="font-medium text-center leading-5 px-10">
							{{
								__('Please complete the previous course to unlock this one.')
							}}
						</span>
					</div>
				</div>
			</div>
		</div>
	</PageBody>
</template>
<script setup lang="ts">
import { computed, inject, onMounted, watch } from 'vue'
import PageHeader from '@/components/Layouts/pages/PageHeader.vue'
import PageBody from '@/components/Layouts/pages/PageBody.vue'
import EmptyStateLayout from '@/components/Layouts/EmptyStateLayout.vue'
import SkeletonLoader from '@/components/SkeletonLoader.vue'
import {
	Badge,
	Button,
	createResource,
	toast,
	Tooltip,
	usePageMeta,
} from 'frappe-ui'
import type { FrappeResourceError } from 'frappe-ui'
import { sessionStore } from '@/stores/session'
import { useSettings } from '@/stores/settings'
import { useRoute, useRouter } from 'vue-router'
import CourseCard from '@/components/CourseCard.vue'
import type { SessionUser } from '@/types'

const { brand } = sessionStore()
const { programs } = useSettings()
const route = useRoute()
const router = useRouter()
const user = inject<SessionUser>('$user')
const readOnlyMode = (window as Window & { read_only_mode?: boolean })
	.read_only_mode

const props = defineProps<{
	programName: string
}>()

const program = createResource({
	url: 'lms.lms.utils.get_program_details',
	makeParams() {
		return {
			program_name: props.programName,
		}
	},
	auto: false,
})

const enrollment = createResource({
	url: 'lms.lms.utils.enroll_in_program',
	makeParams() {
		return {
			program: props.programName,
		}
	},
})

onMounted(() => {
	program.fetch()
})

watch(
	() => props.programName,
	() => {
		program.fetch()
	}
)

const loadingProgram = computed(() => program.loading && !program.data)

const loadError = computed(() => {
	if (program.error) {
		return (
			program.error.messages?.[0] ||
			__('You are not authorized to view the details of this program.')
		)
	}
	if (!program.loading && !program.data) {
		return __('This program could not be found.')
	}
	return ''
})

const enrollInProgram = () => {
	if (!user?.data) {
		window.location.href = `/login?redirect-to=${encodeURIComponent(route.fullPath)}`
		return
	}
	enrollment.submit(
		{},
		{
			onSuccess() {
				toast.success(__('Successfully enrolled in program'))
				program.reload()
				programs.reload()
			},
			onError(err: FrappeResourceError) {
				toast.error(
					__('Failed to enroll in program: {0}').format(
						err.messages?.[0] ?? ''
					)
				)
			},
		}
	)
}

const openCourse = (course: any, enforceCourseOrder: boolean) => {
	if (!course.eligible && enforceCourseOrder) return
	router.push({
		name: 'CourseDetail',
		params: { courseName: course.name },
	})
}

const breadcrumbs = computed(() => {
	return [
		{ label: __('Programs'), route: { name: 'Programs' } },
		{
			label: props.programName,
			route: {
				name: 'ProgramDetail',
				params: { programName: props.programName },
			},
		},
	]
})

usePageMeta(() => {
	return {
		title: props.programName,
		icon: brand.favicon,
	}
})
</script>
