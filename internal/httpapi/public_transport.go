package httpapi

import (
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"net/http"
)

func securePublicTransport(request *http.Request, resolver *network.Resolver) bool {
	// This context is installed by the Master only after authenticating the
	// selected peer and its HTTPS browser transport. Headers alone cannot
	// establish it, and it does not authorize Admin requests.
	if _, verified := network.AuthenticatedIngressFromContext(request.Context()); verified {
		return true
	}
	return resolver.SecureAdmin(request)
}
