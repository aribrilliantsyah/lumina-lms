<template>
	<div
		class="relative h-32 w-full overflow-hidden border-b"
		:class="isSequential ? 'bg-[#16243D]' : 'bg-[#E8EDF5]'"
	>
		<img
			:src="thumbnailSrc"
			alt=""
			aria-hidden="true"
			class="size-full object-cover object-right"
			loading="lazy"
		/>
		<div
			aria-hidden="true"
			class="pointer-events-none absolute inset-0 bg-gradient-to-r to-transparent"
			:class="
				isSequential
					? 'from-[#16243D]/70 via-[#16243D]/30'
					: 'from-[#E8EDF5]/75 via-[#E8EDF5]/35'
			"
		/>
	</div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import topoNavy from '@/assets/lp-topo-navy.jpg'
import topoPaper from '@/assets/lp-topo-paper.jpg'

const props = defineProps<{
	enforceCourseOrder?: boolean | number | null
}>()

const isSequential = computed(() => Boolean(props.enforceCourseOrder))
const thumbnailSrc = computed(() => (isSequential.value ? topoNavy : topoPaper))
</script>
