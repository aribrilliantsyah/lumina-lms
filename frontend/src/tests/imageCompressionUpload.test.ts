import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

const { compressSpy, uploadSpy, toastError } = vi.hoisted(() => ({
	compressSpy: vi.fn(async (file: File) => {
		if (!file.type.startsWith('image/')) return file
		return new File(['compressed'], file.name.replace(/\.[^.]+$/, '.webp'), {
			type: 'image/webp',
		})
	}),
	uploadSpy: vi.fn(async (file: File, _options?: Record<string, unknown>) => ({
		file_url: `/files/${file.name}`,
		file_name: file.name,
		file_size: file.size,
	})),
	toastError: vi.fn(),
}))

vi.mock('@/utils/compressImage', () => ({
	compressImageIfNeeded: compressSpy,
}))

vi.mock('frappe-ui', async () => {
	class MockFileUploadHandler {
		listeners: Record<string, Function[]> = {}
		on(event: string, fn: Function) {
			this.listeners[event] = this.listeners[event] || []
			this.listeners[event].push(fn)
		}
		trigger(event: string, data?: unknown) {
			for (const fn of this.listeners[event] || []) fn(data)
		}
		upload(file: File | null, options: Record<string, unknown>) {
			return uploadSpy(file as File, options as any)
		}
	}
	return {
		FileUploadHandler: MockFileUploadHandler,
		useFileUpload: () => ({ upload: uploadSpy }),
		FileUploader: {
			name: 'FileUploader',
			props: ['private', 'fileTypes', 'validateFile'],
			emits: ['success', 'failure'],
			template:
				'<div><slot :progress="0" :uploading="false" :openFileSelector="() => {}" /></div>',
		},
		Button: { template: '<button><slot /></button>' },
		toast: { success: vi.fn(), error: toastError },
	}
})

vi.mock('frappe-ui/editor', () => {
	const passthrough = (name: string) =>
		defineComponent({
			name,
			props: ['modelValue', 'extensions', 'editable', 'placeholder', 'uploadFunction', 'format'],
			setup(_props, { slots }) {
				return () => h('div', slots.default?.())
			},
		})
	return {
		Editor: passthrough('Editor'),
		EditorContent: passthrough('EditorContent'),
		EditorFixedMenu: passthrough('EditorFixedMenu'),
		RichTextKit: { configure: () => ({}) },
		AlignCenter: {},
		AlignLeft: {},
		AlignRight: {},
		Blockquote: {},
		Bold: {},
		BulletList: {},
		FontColor: {},
		HeadingGroup: {},
		HorizontalRule: {},
		InlineCode: {},
		InsertIframe: {},
		InsertImage: {},
		InsertLink: {},
		InsertTable: {},
		InsertVideo: {},
		Italic: {},
		OrderedList: {},
		Redo: {},
		Separator: {},
		Strike: {},
		Undo: {},
	}
})

vi.mock('@/utils', () => ({ validateFile: () => undefined }))

describe('frontend image compression coverage', () => {
	beforeEach(() => {
		compressSpy.mockClear()
		uploadSpy.mockClear()
		toastError.mockClear()
	})

	it('installImageCompression wraps FileUploadHandler.prototype.upload once and compresses images', async () => {
		const { FileUploadHandler } = await import('frappe-ui')
		const { installImageCompression } = await import(
			'@/utils/installImageCompression'
		)

		installImageCompression()
		installImageCompression()

		const handler = new FileUploadHandler()
		const events: string[] = []
		handler.on('start', () => events.push('start'))

		const raw = new File(['raw-png-data'], 'course-cover.png', {
			type: 'image/png',
		})
		await handler.upload(raw, { private: false })

		expect(events).toEqual(['start'])
		expect(compressSpy).toHaveBeenCalledTimes(1)
		expect(compressSpy).toHaveBeenCalledWith(raw)
		expect(uploadSpy).toHaveBeenCalledTimes(1)
		const uploadedFile = uploadSpy.mock.calls[0][0] as File
		expect(uploadedFile.name).toBe('course-cover.webp')
		expect(uploadedFile.type).toBe('image/webp')
	})

	it('RichTextEditor compresses pasted/uploaded images before useFileUpload.upload', async () => {
		const RichTextEditor = (await import('@/components/RichTextEditor.vue'))
			.default
		const w = mount(RichTextEditor, { props: { content: '' } })
		const editor = w.findComponent({ name: 'Editor' })
		const uploadFn = editor.props('uploadFunction') as (
			file: File
		) => Promise<unknown>

		const raw = new File(['img'], 'lesson-diagram.jpg', { type: 'image/jpeg' })
		await uploadFn(raw)

		expect(compressSpy).toHaveBeenCalledWith(raw)
		expect(uploadSpy).toHaveBeenCalledTimes(1)
		const uploadedFile = uploadSpy.mock.calls[0][0] as File
		expect(uploadedFile.name).toBe('lesson-diagram.webp')
	})

	it('ImageUploader renders FileUploader with forwarded privacy and failure toast', async () => {
		const ImageUploader = (
			await import('@/components/Controls/ImageUploader.vue')
		).default
		const w = mount(ImageUploader, {
			props: { is_private: false },
			global: { mocks: { __: (s: string) => s } },
		})
		const uploader = w.findComponent({ name: 'FileUploader' })
		expect(uploader.props('private')).toBe(false)

		uploader.vm.$emit('failure', { messages: ['Upload rejected'] })
		expect(toastError).toHaveBeenCalledWith('Upload rejected')
	})
})
