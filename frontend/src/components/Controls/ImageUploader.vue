<template>
	<div class="flex flex-wrap items-center justify-end gap-2">
		<input
			ref="inputRef"
			type="file"
			:accept="image_type"
			class="hidden"
			@change="onFileChange"
		/>
		<Button
			:data-testid="testid ? `${testid}-upload` : undefined"
			iconLeft="lucide-image-up"
			:loading="uploading"
			:disabled="disabled"
			:label="
				uploading
					? __('Uploading {0}%').format(progress)
					: image_url
					? __('Change')
					: __('Upload')
			"
			@click="inputRef?.click()"
		/>
		<Button
			v-if="image_url && !disabled"
			:data-testid="testid ? `${testid}-remove` : undefined"
			:label="__('Remove')"
			@click="emit('remove')"
		/>
	</div>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { Button, toast } from 'frappe-ui'
import { validateFile } from '@/utils'
import { compressImageIfNeeded } from '@/utils/compressImage'

const props = defineProps({
	is_private: { type: Boolean, required: true, default: undefined },
	image_url: { type: String, default: '' },
	image_type: { type: String, default: 'image/*' },
	testid: { type: String, default: undefined },
	disabled: { type: Boolean, default: false },
})

const emit = defineEmits<{
	upload: [url: string]
	remove: []
}>()

const inputRef = ref<HTMLInputElement | null>(null)
const uploading = ref(false)
const progress = ref(0)

const onFileChange = async (e: Event) => {
	const input = e.target as HTMLInputElement
	const raw = input.files?.[0]
	if (!raw) return
	const errMsg = validateFile(raw, true, 'image')
	if (errMsg) {
		toast.error(errMsg)
		input.value = ''
		return
	}
	uploading.value = true
	progress.value = 10
	try {
		const file = await compressImageIfNeeded(raw)
		progress.value = 40
		const fd = new FormData()
		fd.append('file', file)
		fd.append('is_private', props.is_private === false ? '0' : '1')
		const headers: Record<string, string> = {}
		if ((window as any).csrf_token) {
			headers['X-Frappe-CSRF-Token'] = (window as any).csrf_token
		}
		const resp = await fetch('/api/method/upload_file', {
			method: 'POST',
			body: fd,
			headers,
			credentials: 'same-origin',
		})
		const json = await resp.json()
		const fileUrl = json?.message?.file_url
		if (!resp.ok || !fileUrl) {
			throw new Error(json?.exception || __('Failed to upload image'))
		}
		progress.value = 100
		emit('upload', fileUrl)
	} catch (err: any) {
		toast.error(err?.message || __('Failed to upload image'))
	} finally {
		uploading.value = false
		progress.value = 0
		input.value = ''
	}
}
</script>
