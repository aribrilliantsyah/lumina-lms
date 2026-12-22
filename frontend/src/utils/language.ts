import { ref } from 'vue'
import { call } from 'frappe-ui'
import dayjs from '@/utils/dayjs'

export type Language = 'id' | 'en'

export const SUPPORTED_LANGUAGES: readonly {
	code: Language
	label: string
	nativeLabel: string
}[] = [
	{ code: 'id', label: 'Indonesian', nativeLabel: 'Bahasa Indonesia' },
	{ code: 'en', label: 'English', nativeLabel: 'English' },
]

const STORAGE_KEY = 'lms_lang'

export function normalizeLanguage(value: unknown): Language | null {
	if (typeof value !== 'string') return null
	const lower = value.trim().toLowerCase()
	if (lower === 'id' || lower.startsWith('id-') || lower.startsWith('id_')) {
		return 'id'
	}
	if (lower === 'en' || lower.startsWith('en-') || lower.startsWith('en_')) {
		return 'en'
	}
	return null
}

function readStoredLanguage(): Language | null {
	try {
		if (typeof localStorage !== 'undefined') {
			return normalizeLanguage(localStorage.getItem(STORAGE_KEY))
		}
	} catch {
		// Private browsing or disabled storage
	}
	return null
}

function writeStoredLanguage(lang: Language): void {
	try {
		if (typeof localStorage !== 'undefined') {
			localStorage.setItem(STORAGE_KEY, lang)
		}
	} catch {
		// Ignore storage errors
	}
}

function detectInitialLanguage(): Language {
	const stored = readStoredLanguage()
	if (stored) return stored
	if (typeof document !== 'undefined') {
		const docLang = normalizeLanguage(document.documentElement.lang)
		if (docLang) return docLang
	}
	return 'id'
}

export const currentLanguage = ref<Language>(detectInitialLanguage())
export const translatedMessages = ref<Record<string, string>>(
	(typeof window !== 'undefined' &&
		(window as unknown as { translatedMessages?: Record<string, string> })
			.translatedMessages) ||
		{}
)

function applyLocaleSideEffects(lang: Language): void {
	if (typeof document !== 'undefined') {
		document.documentElement.lang = lang
	}
	if (typeof window !== 'undefined') {
		;(window as unknown as { lang?: string }).lang = lang
	}
	dayjs.locale(lang)
}

export async function fetchTranslations(
	lang: Language = currentLanguage.value
): Promise<void> {
	if (lang === 'en') {
		translatedMessages.value = {}
		if (typeof window !== 'undefined') {
			;(
				window as unknown as { translatedMessages?: Record<string, string> }
			).translatedMessages = {}
		}
		return
	}
	try {
		const data = (await Promise.resolve(
			call('lms.lms.api.get_translations', { lang })
		)) as Record<string, string> | undefined
		if (currentLanguage.value === lang && data && typeof data === 'object') {
			translatedMessages.value = data
			if (typeof window !== 'undefined') {
				;(
					window as unknown as { translatedMessages?: Record<string, string> }
				).translatedMessages = data
			}
		}
	} catch {
		// Keep existing messages if the request fails
	}
}

export async function setLanguage(lang: Language): Promise<void> {
	currentLanguage.value = lang
	writeStoredLanguage(lang)
	applyLocaleSideEffects(lang)

	if (lang === 'en') {
		translatedMessages.value = {}
		if (typeof window !== 'undefined') {
			;(
				window as unknown as { translatedMessages?: Record<string, string> }
			).translatedMessages = {}
		}
	}

	try {
		const res = (await Promise.resolve(
			call('lms.lms.api.set_user_language', { language: lang })
		)) as
			| { language?: string; translations?: Record<string, string> }
			| undefined
		if (
			currentLanguage.value === lang &&
			res?.translations &&
			typeof res.translations === 'object'
		) {
			translatedMessages.value = res.translations
			if (typeof window !== 'undefined') {
				;(
					window as unknown as { translatedMessages?: Record<string, string> }
				).translatedMessages = res.translations
			}
		} else if (lang === 'id') {
			await fetchTranslations('id')
		}
	} catch {
		if (lang === 'id') {
			await fetchTranslations('id')
		}
	}
}

export function initLanguage(): void {
	applyLocaleSideEffects(currentLanguage.value)
	if (currentLanguage.value === 'en') {
		translatedMessages.value = {}
		if (typeof window !== 'undefined') {
			;(
				window as unknown as { translatedMessages?: Record<string, string> }
			).translatedMessages = {}
		}
		return
	}
	const docLang =
		typeof document !== 'undefined'
			? normalizeLanguage(document.documentElement.lang)
			: null
	const existing =
		typeof window !== 'undefined' &&
		(window as unknown as { translatedMessages?: Record<string, string> })
			.translatedMessages
	if (
		docLang === currentLanguage.value &&
		existing &&
		Object.keys(existing).length > 0
	) {
		translatedMessages.value = existing
		return
	}
	void fetchTranslations(currentLanguage.value)
}
