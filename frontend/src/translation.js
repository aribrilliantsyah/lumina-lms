import { initLanguage, translatedMessages } from '@/utils/language'

export default function translationPlugin(app) {
	app.config.globalProperties.__ = translate
	window.__ = translate
	initLanguage()
}

function translate(message) {
	let messages = translatedMessages.value || window.translatedMessages || {}
	let translatedMessage = messages[message] || message

	const hasPlaceholders = /{\d+}/.test(message)
	if (!hasPlaceholders) {
		return translatedMessage
	}
	return {
		format: function (...args) {
			return translatedMessage.replace(
				/{(\d+)}/g,
				function (match, number) {
					return typeof args[number] != 'undefined'
						? args[number]
						: match
				}
			)
		},
	}
}
