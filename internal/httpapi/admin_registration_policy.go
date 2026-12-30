package httpapi

import (
	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (a *KaraokeAccounts) registrationPolicy(c *gin.Context) {
	policy, err := a.service.RegistrationPolicy(c.Request.Context())
	if err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, policy)
}

func (a *KaraokeAccounts) setRegistrationPolicy(c *gin.Context) {
	// Omitting the flag must not be interpreted as disabling mandatory enrollment.
	var body struct {
		Require2FA *bool  `json:"require_2fa"`
		Revision   *int64 `json:"revision"`
	}
	if !smallStrictJSON(c, &body) || body.Require2FA == nil || body.Revision == nil || *body.Revision < 0 {
		invalid(c, "body", "payload")
		return
	}
	policy, err := a.service.SetRegistrationPolicy(c.Request.Context(), store.RegistrationPolicy{
		Require2FA: *body.Require2FA, Revision: *body.Revision,
	}, a.info(c), session(c).Hash)
	if err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, policy)
}
