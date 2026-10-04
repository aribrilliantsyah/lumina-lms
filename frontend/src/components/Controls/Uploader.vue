<template>
	<div class="space-y-1.5">
		<InputLabel
			v-if="label"
			:id="labelId"
			:for-id="inputId"
			:label="label ? __(label) : undefined"
			:required="required"
		/>
		<FileUploader
			:fileTypes="[fileType]"
			:private="false"
			:validateFile="(file: File) => validateFile(file, false, type)"
			@success="(file: { file_url: string }) => saveFile(file)"
			@failure="onUploadFailure"
		>
			<template v-slot="{ uploading, progress, openFileSelector }">
				<div class="flex flex-wrap items-center gap-3">
					<div
						:class="[
							'relative shrink-0 border border-outline-gray-2 bg-surface-gray-2 grid place-items-center overflow-hidden',
							previewBoxClasses,
						]"
					>
						<template v-if="modelValue">
							<img
								v-if="type === 'image'"
								:src="safeUrl(modelValue)"
								:alt="label ? __(label) : __('Uploaded image preview')"
								class="size-full object-cover"
							/>
							<video v-else controls class="size-full object-cover">
								<source :src="safeUrl(modelValue)" />
								{{ __('Your browser does not support the video tag.') }}
							</video>
						</template>
						<component
							v-else
							:is="type === 'image' ? Image : Video"
							class="size-5 text-ink-gray-5"
						/>
					</div>
					<div class="flex min-w-[7rem] flex-col items-start gap-2">
						<Button
							:id="inputId"
							@click="openFileSelector"
							:loading="uploading"
						>
							<template #prefix>
								<span class="lucide-upload size-4" aria-hidden="true" />
							</template>
							{{
								uploading
									? `${__('Uploading')} ${progress}%`
									: modelValue
									? __('Replace')
									: __('Upload')
							}}
						</Button>
						<Button
							v-if="modelValue && !uploading"
							variant="ghost"
							theme="red"
							@click="removeImage()"
						>
							<template #prefix>
								<span class="lucide-trash-2 size-4" aria-hidden="true" />
							</template>
							{{ __('Remove') }}
						</Button>
					</div>
				</div>
			</template>
		</FileUploader>
		<InputDescription
			v-if="showDescription"
			:id="descriptionId"
			:description="description ? __(description) : undefined"
		/>
		<InputError v-if="hasError" :id="errorMessageId" :lines="errorLines" />
	</div>
</template>

<script setup lang="ts">
import { validateFile } from '@/utils'
import { Button, FileUploader, UploadError, toast } from 'frappe-ui'
import {
	InputDescription,
	InputError,
	InputLabel,
	useInputLabeling,
} from 'frappe-ui/experimental'
import { Image, Video } from '@lucide/vue'
import { computed } from 'vue'
import { safeUrl } from '@/utils/safeUrl'

const emit = defineEmits<{
	(e: 'update:modelValue', value: string): void
}>()

const props = withDefaults(
	defineProps<{
		modelValue: string | null
		label?: string
		type?: 'image' | 'video'
		required?: boolean
		shape?: 'square' | 'circle'
		description?: string
		error?: string
	}>(),
	{
		type: 'image',
		required: true,
		shape: 'square',
	}
)

const {
	inputId,
	labelId,
	descriptionId,
	errorMessageId,
	hasError,
	errorLines,
	showDescription,
} = useInputLabeling(props)

const fileType = computed<string>(() =>
	props.type === 'image' ? 'image/*' : 'video/*'
)

const previewBoxClasses = computed<string>(() => {
	if (props.shape === 'circle') return 'size-24 rounded-full'
	// 176px wide leaves room for the stacked buttons inside a half-width form
	// column; the row wraps below that instead of pushing buttons off-screen.
	return 'w-44 aspect-[750/422] rounded-6'
})

const saveFile = (file: { file_url: string }) => {
	emit('update:modelValue', file.file_url)
}

const removeImage = () => {
	emit('update:modelValue', '')
}

const uploadErrorMessage = (error: unknown): string => {
	if (typeof error === 'string') return error
	if (error instanceof UploadError) return error.messages[0] || error.message
	return __('Error Uploading File')
}

const onUploadFailure = (error: unknown) => {
	toast.error(uploadErrorMessage(error))
}
</script>
