import { FileUploadHandler } from 'frappe-ui'
import type { UploadOptions } from 'frappe-ui'
import { compressImageIfNeeded } from '@/utils/compressImage'

const INSTALLED = Symbol.for('lumina.imageCompressionInstalled')

/**
 * Wraps frappe-ui's FileUploadHandler.prototype.upload once so every
 * <FileUploader> upload compresses raster images in the browser before sending.
 */
export function installImageCompression(): void {
	const proto = FileUploadHandler.prototype as FileUploadHandler & {
		[INSTALLED]?: boolean
	}
	if (proto[INSTALLED]) return
	proto[INSTALLED] = true

	const origUpload = proto.upload
	proto.upload = async function (
		this: FileUploadHandler,
		file: File | null,
		options: UploadOptions
	) {
		if (!file) {
			return origUpload.call(this, file, options)
		}
		this.trigger('start')
		const fileToUpload = await compressImageIfNeeded(file)
		return origUpload.call(this, fileToUpload, options)
	}
}
