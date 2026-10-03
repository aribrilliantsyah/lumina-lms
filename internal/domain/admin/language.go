package admin

import (
	"context"

	"lms/internal/platform"
)

// languages are the Language records Frappe ships for the locales the LMS
// has catalogues for (code → name), plus English.
var languages = map[string]string{
	"en": "English", "ar": "العربية", "bg": "Bǎlgarski", "bs": "Bosanski", "cs": "Čeština", "da": "Dansk",
	"de": "Deutsch", "eo": "Esperanto", "es": "Español", "fa": "فارسی", "fr": "Français", "hi": "हिंदी",
	"hr": "Hrvatski", "hu": "Magyar", "id": "Indonesia", "it": "Italiano", "km": "ភាសាខ្មែរ", "ko": "한국의",
	"mn": "Монгол", "my": "မြန်မာ", "nb": "Norsk Bokmål", "nl": "Nederlands", "pl": "Polski", "pt-BR": "Português Brasileiro",
	"pt": "Português", "ro": "Român", "ru": "Русский", "sk": "Slovenčina (Slovak)", "sl": "Slovenščina (Slovene)",
	"sr-CS": "Srpski", "sr": "српски", "sv": "Svenska", "ta": "தமிழ்", "th": "ไทย", "tr": "Türk", "uk": "українська",
	"uz": "O'zbek", "vi": "Việt", "zh": "简体中文", "zh-TW": "繁體中文",
}

// seedLanguages inserts the shipped Language records (idempotent), so the
// Language link in Preferences has something to pick.
func seedLanguages(ctx context.Context, p *platform.Platform) error {
	if p.Pool == nil {
		return nil
	}
	for code, name := range languages {
		if _, err := p.Pool.Exec(ctx, `INSERT INTO language(name, owner, creation, modified, modified_by, docstatus, idx,
			enabled, language_code, language_name) VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, 0, 1, $1, $2)
			ON CONFLICT (name) DO NOTHING`, code, name); err != nil {
			return err
		}
	}
	return nil
}
