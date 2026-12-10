/**
 * Compresses image files in the browser using an offscreen Canvas (max 1600px,
 * WebP at 0.80 quality with JPEG fallback). Non-image files (e.g. PDF, video)
 * and SVGs are returned unchanged.
 */
export async function compressImageIfNeeded(
	file: File,
	maxDim = 1600
): Promise<File> {
	if (!file.type.startsWith('image/') || file.type === 'image/svg+xml' || file.type === 'image/gif') {
		return file
	}
	const imgUrl = URL.createObjectURL(file)
	try {
		const img = await new Promise<HTMLImageElement>((resolve, reject) => {
			const el = new Image()
			el.onload = () => resolve(el)
			el.onerror = reject
			el.src = imgUrl
		})
		let { width, height } = img
		if (width > maxDim || height > maxDim) {
			if (width >= height) {
				height = Math.round((height * maxDim) / width)
				width = maxDim
			} else {
				width = Math.round((width * maxDim) / height)
				height = maxDim
			}
		}
		const canvas = document.createElement('canvas')
		canvas.width = width
		canvas.height = height
		const ctx = canvas.getContext('2d')
		if (!ctx) return file
		ctx.drawImage(img, 0, 0, width, height)

		const toBlob = (mime: string, quality: number) =>
			new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, mime, quality))

		let blob = await toBlob('image/webp', 0.8)
		let ext = '.webp'
		if (!blob || blob.type !== 'image/webp') {
			blob = await toBlob('image/jpeg', 0.82)
			ext = '.jpg'
		}
		if (!blob || blob.size >= file.size) return file
		const base = file.name.replace(/\.[^.]+$/, '') || 'image'
		return new File([blob], base + ext, { type: blob.type })
	} catch {
		return file
	} finally {
		URL.revokeObjectURL(imgUrl)
	}
}
