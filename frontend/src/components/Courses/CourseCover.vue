<template>
	<!--
		Placeholder cover for a course without an image: a lucide icon on the left,
		two soft half-circles in the course colour on the right. Flat, no gradient.
		Colours are mixed into the surface, so it reads in light and dark themes.
	-->
	<div
		class="course-cover relative isolate size-full overflow-hidden bg-surface-elevation-1"
		:style="{ '--cover': `var(--${tone}-500)` }"
		role="img"
		:aria-label="label || __('Course cover')"
	>
		<span class="course-cover__ring course-cover__ring--outer" aria-hidden="true" />
		<span class="course-cover__ring course-cover__ring--inner" aria-hidden="true" />
		<span
			v-if="label"
			class="absolute start-3 top-3 max-w-[60%] truncate rounded-full border border-outline-gray-1 bg-surface-elevation-1 px-2 py-0.5 text-xs text-ink-gray-7"
		>
			{{ label }}
		</span>
		<span
			class="course-cover__badge absolute top-1/2 grid -translate-y-1/2 place-items-center rounded-full"
			:class="compact ? 'start-[14%] size-10' : 'start-[16%] size-16'"
			aria-hidden="true"
		>
			<span :class="[icon, compact ? 'size-5' : 'size-8']" class="course-cover__icon" />
		</span>
	</div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(
	defineProps<{
		/** card_gradient value: Red, Blue, Green, ... */
		color?: string | null
		/** lucide class, e.g. lucide-book-open-text */
		icon?: string
		/** small pill top-left, e.g. the category */
		label?: string | null
		/** smaller icon for small previews */
		compact?: boolean
	}>(),
	{ color: null, icon: 'lucide-book-open-text', label: null, compact: false }
)

const tones = [
	'red',
	'blue',
	'green',
	'amber',
	'cyan',
	'orange',
	'pink',
	'purple',
	'teal',
	'violet',
	'yellow',
	'gray',
]

const tone = computed(() => {
	const c = (props.color || '').toLowerCase()
	return tones.includes(c) ? c : 'blue'
})
</script>

<style scoped>
.course-cover__ring {
	position: absolute;
	border-radius: 9999px;
	aspect-ratio: 1;
	pointer-events: none;
}
.course-cover__ring--outer {
	height: 190%;
	inset-inline-start: 46%;
	top: 50%;
	transform: translateY(-50%);
	background: color-mix(in srgb, var(--cover) 9%, transparent);
}
.course-cover__ring--inner {
	height: 135%;
	inset-inline-start: 62%;
	top: 50%;
	transform: translateY(-50%);
	background: color-mix(in srgb, var(--cover) 16%, transparent);
}
.course-cover__badge {
	background: color-mix(in srgb, var(--cover) 12%, transparent);
	box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--cover) 35%, transparent);
}
.course-cover__icon {
	color: var(--cover);
}
</style>
