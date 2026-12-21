export type CertificateTextElementKey =
	| 'organizationName'
	| 'titleText'
	| 'certificateNumber'
	| 'recipientLabel'
	| 'recipientName'
	| 'institution'
	| 'bodyText'
	| 'eventName'
	| 'dateLabel'
	| 'issueDate'
	| 'footerText'
	| 'signerName'
	| 'signerTitle'

export type CertificateFontFamily = 'sans' | 'serif' | 'mono'
export type CertificateFontWeight = 'normal' | 'bold'
export type CertificateFontStyle = 'normal' | 'italic'
export type CertificateSignatureLayout = 'default' | 'left_center' | 'left_right'
export type CertificateDesignType = 'template' | 'background'
export type CertificateIssueDateSource = 'event_end' | 'today' | 'fixed'
export type CertificatePaperSizeKey =
	| 'a4_landscape'
	| 'letter_landscape'
	| 'legal_landscape'
	| 'f4_landscape'
	| 'a4_portrait'

export interface CertificateTextStyle {
	visible: boolean
	fontFamily: CertificateFontFamily
	fontWeight: CertificateFontWeight
	fontStyle: CertificateFontStyle
	underline: boolean
	fontSize: number
	offsetY: number
	color: string | null
	outlineColor: string
	outlineWidth: number
}

export type CertificateTextStylesMap = Record<
	CertificateTextElementKey,
	CertificateTextStyle
>

export interface CertificateLogoItem {
	id: string
	url: string
	position: string
	scale: number
	offsetX: number
	offsetY: number
}

export interface CertificateSignatureItem {
	id: string
	signerName: string
	signerTitle: string
	signatureUrl: string
	signatureScale: number
}

export interface CertificateDesignState {
	isEnabled: boolean
	designType: CertificateDesignType
	paperSize: CertificatePaperSizeKey
	templateKey: string
	templateColor: string
	backgroundPath: string
	backgroundScale: number
	backgroundOffsetX: number
	backgroundOffsetY: number
	showContentPanel: boolean
	contentPanelOpacity: number
	numberFormat: string
	issueDateSource: CertificateIssueDateSource
	fixedIssueDate: string
	showQrCode: boolean
	qrPosition: string
	qrScale: number
	qrOffsetX: number
	qrOffsetY: number
	showInstitution: boolean
	organizationName: string
	titleText: string
	bodyText: string
	footerText: string
	textStyles: CertificateTextStylesMap
	logos: CertificateLogoItem[]
	signatures: CertificateSignatureItem[]
	signatureLayout: CertificateSignatureLayout
}

export const CERTIFICATE_TEMPLATES = [
	{
		key: 'classic',
		label: 'Classic Center',
		description: 'Formal symmetrical composition.',
	},
	{
		key: 'ribbon',
		label: 'Ribbon Column',
		description: 'Vertical ribbon accent.',
	},
	{
		key: 'frame',
		label: 'Museum Frame',
		description: 'Crisp inner paper frame.',
	},
	{
		key: 'split',
		label: 'Split Panel',
		description: 'Identity panel on the left side.',
	},
	{
		key: 'editorial',
		label: 'Editorial Mark',
		description: 'Asymmetric publication-style header.',
	},
	{
		key: 'bold',
		label: 'Bold Diagonal',
		description: 'Modern diagonal accent.',
	},
] as const

export const CERTIFICATE_PALETTES = [
	{
		key: 'blue',
		label: 'Blue',
		accent: '#1554cf',
		soft: '#eef5ff',
		wash: '#d9e8ff',
		ink: '#0b1f3f',
	},
	{
		key: 'gold',
		label: 'Gold',
		accent: '#b7791f',
		soft: '#fff7ed',
		wash: '#fdecc8',
		ink: '#3f2a08',
	},
	{
		key: 'green',
		label: 'Green',
		accent: '#047857',
		soft: '#ecfdf5',
		wash: '#c8f6df',
		ink: '#063b2d',
	},
	{
		key: 'navy',
		label: 'Navy',
		accent: '#0f172a',
		soft: '#eff6ff',
		wash: '#cbd5e1',
		ink: '#020617',
	},
	{
		key: 'maroon',
		label: 'Maroon',
		accent: '#9f1239',
		soft: '#fff1f2',
		wash: '#fecdd3',
		ink: '#4c0519',
	},
	{
		key: 'mono',
		label: 'Mono',
		accent: '#27272a',
		soft: '#f4f4f5',
		wash: '#d4d4d8',
		ink: '#18181b',
	},
] as const

export const CERTIFICATE_PAPER_SIZES: Array<{
	key: CertificatePaperSizeKey
	label: string
	widthPt: number
	heightPt: number
}> = [
	{
		key: 'a4_landscape',
		label: 'A4 landscape',
		widthPt: 842,
		heightPt: 595,
	},
	{
		key: 'letter_landscape',
		label: 'Letter landscape',
		widthPt: 792,
		heightPt: 612,
	},
	{
		key: 'legal_landscape',
		label: 'Legal landscape',
		widthPt: 1008,
		heightPt: 612,
	},
	{
		key: 'f4_landscape',
		label: 'F4/Folio landscape',
		widthPt: 936,
		heightPt: 595,
	},
	{
		key: 'a4_portrait',
		label: 'A4 portrait',
		widthPt: 595,
		heightPt: 842,
	},
]

export const CERTIFICATE_FONT_OPTIONS: Array<{
	key: CertificateFontFamily
	label: string
	shortLabel: string
	cssFamily: string
}> = [
	{
		key: 'sans',
		label: 'Sans Serif (Helvetica)',
		shortLabel: 'Sans',
		cssFamily:
			"'Helvetica Neue', Helvetica, Arial, 'Plus Jakarta Sans', sans-serif",
	},
	{
		key: 'serif',
		label: 'Classic Serif (Times)',
		shortLabel: 'Serif',
		cssFamily: "'Times New Roman', Times, Georgia, serif",
	},
	{
		key: 'mono',
		label: 'Monospace (Courier)',
		shortLabel: 'Mono',
		cssFamily: "'Courier New', Courier, monospace",
	},
]

export const CERTIFICATE_TEXT_ELEMENT_META: Array<{
	key: CertificateTextElementKey
	label: string
	hint: string
}> = [
	{
		key: 'organizationName',
		label: 'Organization Name',
		hint: 'Organizer header name',
	},
	{
		key: 'titleText',
		label: 'Certificate Title',
		hint: 'Main certificate heading',
	},
	{
		key: 'certificateNumber',
		label: 'Certificate Number',
		hint: 'Unique certificate number code',
	},
	{
		key: 'recipientLabel',
		label: '"Awarded to" Label',
		hint: 'Introductory text before recipient name',
	},
	{
		key: 'recipientName',
		label: 'Participant Name',
		hint: 'Full name of the certificate recipient',
	},
	{
		key: 'institution',
		label: 'Participant Institution',
		hint: 'Participant organization or company',
	},
	{
		key: 'bodyText',
		label: 'Body Text',
		hint: 'Certificate description paragraph',
	},
	{
		key: 'eventName',
		label: 'Event / Program Name',
		hint: 'Course, batch, or program title',
	},
	{
		key: 'dateLabel',
		label: 'Certificate Date Label',
		hint: '"Certificate Date" label text',
	},
	{
		key: 'issueDate',
		label: 'Issue Date',
		hint: 'Date printed on the certificate',
	},
	{
		key: 'footerText',
		label: 'Footer Note',
		hint: 'Note text in the bottom-left corner',
	},
	{
		key: 'signerName',
		label: 'Signer Name',
		hint: 'Name on the signature block',
	},
	{
		key: 'signerTitle',
		label: 'Signer Title',
		hint: 'Title or role on the signature block',
	},
]

export function defaultCertificateTextStyles(): CertificateTextStylesMap {
	return {
		organizationName: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 14,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		titleText: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 24,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		certificateNumber: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 15,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		recipientLabel: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 16,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		recipientName: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 36,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		institution: {
			visible: false,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 18,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		bodyText: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 13,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		eventName: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 18,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		dateLabel: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 11,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		issueDate: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 12,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		footerText: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 10,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		signerName: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'bold',
			fontStyle: 'normal',
			underline: false,
			fontSize: 12,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
		signerTitle: {
			visible: true,
			fontFamily: 'sans',
			fontWeight: 'normal',
			fontStyle: 'normal',
			underline: false,
			fontSize: 13,
			offsetY: 0,
			color: null,
			outlineColor: '#ffffff',
			outlineWidth: 0,
		},
	}
}

const HEX_COLOR_RE = /^#[0-9a-f]{6}$/i

const LEGACY_TEMPLATE_MAP: Record<string, string> = {
	formal_blue: 'classic',
	modern_gold: 'ribbon',
	clean_green: 'frame',
	executive_navy: 'split',
	soft_maroon: 'editorial',
	mono_luxe: 'bold',
}

const LEGACY_COLOR_MAP: Record<string, string> = {
	formal_blue: 'blue',
	modern_gold: 'gold',
	clean_green: 'green',
	executive_navy: 'navy',
	soft_maroon: 'maroon',
	mono_luxe: 'mono',
}

const LEGACY_PAPER_MAP: Record<string, CertificatePaperSizeKey> = {
	'A4 landscape': 'a4_landscape',
	'A4 portrait': 'a4_portrait',
	'Letter landscape': 'letter_landscape',
	'Legal landscape': 'legal_landscape',
	'F4 landscape': 'f4_landscape',
}

function clamp(v: unknown, min: number, max: number, fallback: number): number {
	const n = Number(v)
	if (!Number.isFinite(n)) return fallback
	return Math.min(max, Math.max(min, n))
}

export function mergeCertificateTextStyles(
	rawStyles?: unknown,
	showInstitutionFallback?: boolean
): CertificateTextStylesMap {
	const defaults = defaultCertificateTextStyles()
	const src =
		rawStyles && typeof rawStyles === 'object' && !Array.isArray(rawStyles)
			? (rawStyles as Record<string, unknown>)
			: {}
	const out = {} as CertificateTextStylesMap
	for (const meta of CERTIFICATE_TEXT_ELEMENT_META) {
		const key = meta.key
		const def = defaults[key]
		const item =
			src[key] && typeof src[key] === 'object' && !Array.isArray(src[key])
				? (src[key] as Record<string, unknown>)
				: {}
		let visible = typeof item.visible === 'boolean' ? item.visible : def.visible
		if (
			key === 'institution' &&
			typeof item.visible !== 'boolean' &&
			showInstitutionFallback !== undefined
		) {
			visible = Boolean(showInstitutionFallback)
		}
		out[key] = {
			visible,
			fontFamily:
				item.fontFamily === 'sans' ||
				item.fontFamily === 'serif' ||
				item.fontFamily === 'mono'
					? item.fontFamily
					: def.fontFamily,
			fontWeight:
				item.fontWeight === 'bold' || item.fontWeight === 'normal'
					? item.fontWeight
					: def.fontWeight,
			fontStyle:
				item.fontStyle === 'italic' || item.fontStyle === 'normal'
					? item.fontStyle
					: def.fontStyle,
			underline:
				typeof item.underline === 'boolean' ? item.underline : def.underline,
			fontSize: clamp(item.fontSize, 8, 72, def.fontSize),
			offsetY: Math.round(clamp(item.offsetY, -120, 120, def.offsetY)),
			color:
				typeof item.color === 'string' && HEX_COLOR_RE.test(item.color)
					? item.color.toLowerCase()
					: null,
			outlineColor:
				typeof item.outlineColor === 'string' &&
				HEX_COLOR_RE.test(item.outlineColor)
					? item.outlineColor.toLowerCase()
					: def.outlineColor,
			outlineWidth: clamp(item.outlineWidth, 0, 6, def.outlineWidth),
		}
	}
	return out
}

export function createDefaultCertificateDesign(): CertificateDesignState {
	return {
		isEnabled: true,
		designType: 'template',
		paperSize: 'a4_landscape',
		templateKey: 'classic',
		templateColor: 'blue',
		backgroundPath: '',
		backgroundScale: 1,
		backgroundOffsetX: 0,
		backgroundOffsetY: 0,
		showContentPanel: true,
		contentPanelOpacity: 0.75,
		numberFormat: 'CERT/{YEAR}/{EVENT}/{SEQ}',
		issueDateSource: 'event_end',
		fixedIssueDate: '',
		showQrCode: true,
		qrPosition: 'free',
		qrScale: 1,
		qrOffsetX: 86,
		qrOffsetY: 84,
		showInstitution: false,
		organizationName: '',
		titleText: 'Certificate of Participation',
		bodyText:
			'Awarded to the participant for active participation in this program.',
		footerText: 'Thank you for being part of this program.',
		textStyles: defaultCertificateTextStyles(),
		logos: [],
		signatures: [
			{
				id: 'primary',
				signerName: '',
				signerTitle: '',
				signatureUrl: '',
				signatureScale: 1,
			},
		],
		signatureLayout: 'default',
	}
}

export function parseCertificateDesignJson(
	raw?: string | null
): CertificateDesignState {
	const def = createDefaultCertificateDesign()
	if (!raw || !raw.trim()) return def

	let base: Record<string, unknown> = {}
	try {
		const parsed = JSON.parse(raw)
		if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
			base = parsed as Record<string, unknown>
		}
	} catch {
		return def
	}

	const rawTpl = String(base.templateKey || base.layout || 'classic')
	const templateKey = LEGACY_TEMPLATE_MAP[rawTpl] || rawTpl
	const validTpl = CERTIFICATE_TEMPLATES.some((t) => t.key === templateKey)
		? templateKey
		: 'classic'

	let templateColor = String(
		base.templateColor || LEGACY_COLOR_MAP[rawTpl] || ''
	)
	if (!templateColor && typeof base.accent === 'string') {
		const match = CERTIFICATE_PALETTES.find(
			(p) => p.accent.toLowerCase() === String(base.accent).toLowerCase()
		)
		templateColor = match ? match.key : 'blue'
	}
	if (!CERTIFICATE_PALETTES.some((p) => p.key === templateColor)) {
		templateColor = 'blue'
	}

	const rawPaper = String(base.paperSize || base.paper || 'a4_landscape')
	const mappedPaper =
		LEGACY_PAPER_MAP[rawPaper] || (rawPaper as CertificatePaperSizeKey)
	const paperSize = CERTIFICATE_PAPER_SIZES.some((p) => p.key === mappedPaper)
		? mappedPaper
		: 'a4_landscape'

	const backgroundPath = String(base.backgroundPath || base.background || '')
	const designType: CertificateDesignType =
		base.designType === 'background' ||
		(!base.designType && Boolean(backgroundPath))
			? 'background'
			: 'template'

	const showInstitution = Boolean(base.showInstitution)
	const textStyles = mergeCertificateTextStyles(base.textStyles, showInstitution)

	let logos: CertificateLogoItem[] = []
	if (Array.isArray(base.logos)) {
		logos = base.logos.slice(0, 12).map((item, idx) => {
			const rec = (item || {}) as Record<string, unknown>
			return {
				id: String(rec.id || `logo-${idx + 1}`),
				url: String(rec.url || rec.path || ''),
				position: String(rec.position || 'free'),
				scale: clamp(rec.scale, 0.3, 2.5, 1),
				offsetX: Math.round(clamp(rec.offsetX, 0, 100, Math.max(12, 86 - (idx % 4) * 14))),
				offsetY: Math.round(clamp(rec.offsetY, 0, 100, 12)),
			}
		})
	} else if (base.logo) {
		logos = [
			{
				id: 'primary',
				url: String(base.logo),
				position: 'free',
				scale: 1,
				offsetX: 86,
				offsetY: 12,
			},
		]
	}

	let signatures: CertificateSignatureItem[] = def.signatures
	if (Array.isArray(base.signatures)) {
		signatures = base.signatures.slice(0, 3).map((item, idx) => {
			const rec = (item || {}) as Record<string, unknown>
			return {
				id: String(rec.id || `sig-${idx + 1}`),
				signerName: String(rec.signerName ?? rec.name ?? ''),
				signerTitle: String(rec.signerTitle ?? rec.title ?? ''),
				signatureUrl: String(
					rec.signatureUrl ?? rec.signaturePath ?? rec.image ?? ''
				),
				signatureScale: clamp(rec.signatureScale, 0.5, 2, 1),
			}
		})
	} else if (base.signature || base.signer || base.signerTitle) {
		signatures = [
			{
				id: 'primary',
				signerName: String(base.signer || ''),
				signerTitle: String(base.signerTitle || ''),
				signatureUrl: String(base.signature || ''),
				signatureScale: 1,
			},
		]
	}

	return {
		isEnabled: base.isEnabled !== false,
		designType,
		paperSize,
		templateKey: validTpl,
		templateColor,
		backgroundPath,
		backgroundScale: clamp(base.backgroundScale, 0.5, 2, 1),
		backgroundOffsetX: Math.round(
			clamp(base.backgroundOffsetX, -50, 50, 0)
		),
		backgroundOffsetY: Math.round(
			clamp(base.backgroundOffsetY, -50, 50, 0)
		),
		showContentPanel: base.showContentPanel !== false,
		contentPanelOpacity: clamp(base.contentPanelOpacity, 0, 1, 0.75),
		numberFormat:
			typeof base.numberFormat === 'string' && base.numberFormat.trim()
				? base.numberFormat
				: def.numberFormat,
		issueDateSource:
			base.issueDateSource === 'today' || base.issueDateSource === 'fixed'
				? base.issueDateSource
				: 'event_end',
		fixedIssueDate: base.fixedIssueDate
			? String(base.fixedIssueDate).slice(0, 10)
			: '',
		showQrCode: base.showQrCode !== false,
		qrPosition: String(base.qrPosition || 'free'),
		qrScale: clamp(base.qrScale, 0.5, 2, 1),
		qrOffsetX: Math.round(clamp(base.qrOffsetX, 0, 100, 86)),
		qrOffsetY: Math.round(clamp(base.qrOffsetY, 0, 100, 84)),
		showInstitution: Boolean(textStyles.institution.visible),
		organizationName: String(
			base.organizationName ?? base.organization ?? ''
		),
		titleText: String(base.titleText ?? base.title ?? def.titleText),
		bodyText: String(base.bodyText ?? base.body ?? def.bodyText),
		footerText: String(base.footerText ?? base.footer ?? def.footerText),
		textStyles,
		logos,
		signatures,
		signatureLayout:
			base.signatureLayout === 'left_center' ||
			base.signatureLayout === 'left_right'
				? base.signatureLayout
				: 'default',
	}
}

export function serializeCertificateDesign(
	design: CertificateDesignState
): string {
	return JSON.stringify(design)
}

export function previewCertificateNumber(
	format: string,
	eventTitle: string,
	date = new Date()
): string {
	const fmt = (format || 'CERT/{YEAR}/{EVENT}/{SEQ}').trim()
	const pad = (v: number) => String(v).padStart(2, '0')
	let eventAbbr = 'EVENT'
	const rawTitle = (eventTitle || '').trim()
	if (rawTitle) {
		const rawWords = rawTitle
			.replace(/[/\\_:\-]+/g, ' ')
			.split(/\s+/)
			.map((w) => w.replace(/[^a-zA-Z0-9]/g, ''))
			.filter(Boolean)
		if (rawWords.length === 1) {
			const camel = rawWords[0].match(/[A-Z][a-z0-9]*/g)
			eventAbbr =
				camel && camel.length > 1
					? camel.map((p) => p[0].toUpperCase()).join('')
					: rawWords[0].toUpperCase().slice(0, 6)
		} else if (rawWords.length > 1) {
			const stopWords = new Set([
				'dan',
				'and',
				'atau',
				'or',
				'of',
				'in',
				'on',
				'at',
				'to',
				'for',
				'with',
				'the',
				'di',
				'ke',
				'dari',
				'pada',
				'untuk',
				'dengan',
			])
			const filtered = rawWords.filter((w) => !stopWords.has(w.toLowerCase()))
			const words = filtered.length >= 2 ? filtered : rawWords
			eventAbbr = words
				.map((w) => (w.length <= 3 ? w.toUpperCase() : w[0].toUpperCase()))
				.join('')
				.slice(0, 8)
		}
	}
	return fmt
		.replaceAll('{YEAR}', String(date.getFullYear()))
		.replaceAll('{MONTH}', pad(date.getMonth() + 1))
		.replaceAll('{DAY}', pad(date.getDate()))
		.replaceAll('{EVENT}', eventAbbr || 'EVENT')
		.replaceAll('{SEQ}', '0001')
		.replaceAll('{REG}', 'LMS-0001')
		.replaceAll('{TICKET}', 'CERT-0001')
}
