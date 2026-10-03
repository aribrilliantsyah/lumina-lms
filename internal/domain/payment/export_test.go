package payment

// SetUnsplashURL points the Unsplash client at url and returns a restore func (tests only).
func SetUnsplashURL(url string) func() {
	old := unsplashBaseURL
	unsplashBaseURL = url
	return func() { unsplashBaseURL = old }
}

// SetGatewayURLs points the Razorpay and Stripe clients at stub servers (tests only).
func SetGatewayURLs(razorpay, stripe string) func() {
	oldR, oldS := razorpayAPI, stripeAPI
	razorpayAPI, stripeAPI = razorpay, stripe
	return func() { razorpayAPI, stripeAPI = oldR, oldS }
}

// Test hooks into unexported helpers.
var (
	UpdateCouponRedemption = updateCouponRedemption
	CompleteEnrollment     = completeEnrollment
	UpdatePaymentRecord    = updatePaymentRecord
	CallbackPath           = callbackPath
	SendPaymentReminders   = sendPaymentReminders
	FlushOutbox            = flushOutbox
)
