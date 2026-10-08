// Paid courses are bought on dak.co.id when the server sets the
// dak_checkout_url boot key (LMS_DAK_CHECKOUT_URL), e.g. https://dak.co.id/kursus.
export function dakCheckoutUrl(courseName) {
	const b = window.dak_checkout_url
	return b
		? `${b.replace(/\/$/, '')}/${encodeURIComponent(courseName)}/beli`
		: null
}
