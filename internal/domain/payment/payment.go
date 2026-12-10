// Package payment — Payment gateways, coupons, billing, email accounts, contact-us, integrations (P6).
package payment

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerCoupon(p)
	registerBilling(p)
	registerEmailAccount(p)
	registerCommunication(p)
	registerIntegrations(p)
	registerPayments(p)
	registerQRIS(p)
	registerJobs(p)
	return nil
}

// Mount registers the gateway callback route and QRIS proof endpoints.
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {
	e.GET(callbackPath, paymentCallback(p))
	mountQRIS(p, e, f)
}
