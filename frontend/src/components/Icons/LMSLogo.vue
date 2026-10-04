<template>
	<!-- Lumina mark: an L whose stem rises into a cat's ear, with a disc of
	     light in its corner. Sources live in branding/ (lumina-app-icon.svg). -->
	<svg
		width="80"
		height="80"
		viewBox="0 0 256 256"
		fill="none"
		xmlns="http://www.w3.org/2000/svg"
		role="img"
		aria-label="Lumina"
	>
		<rect width="256" height="256" rx="56" class="lumina-tile" />
		<g transform="translate(17.92 16.4) scale(0.86)">
			<path d="M50 36 L102 88 L102 164 L206 164 L206 216 L50 216 Z" class="lumina-mark" />
			<circle cx="162" cy="104" r="26" class="lumina-light" />
		</g>
	</svg>
</template>

<style scoped>
/* token-exempt-start: the brand mark keeps its colours in every theme */
.lumina-tile {
	fill: #4338ca;
}
.lumina-mark {
	fill: #ffffff;
}
.lumina-light {
	fill: #fbbf24;
}
/* token-exempt-end */
</style>
