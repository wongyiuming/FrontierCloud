package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
)

const restrictiveCSP = "default-src 'none'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

const htmlNonceKey = "frontiercloud_html_nonce"

// Keep the direct Go surface (including storage) protected without Nginx.
func browserSecurity(resolver *network.Resolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Content-Security-Policy", restrictiveCSP)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "same-origin")
		permissions := "camera=(), microphone=(), geolocation=()"
		if c.Request.URL.Path == "/karaoke/" {
			permissions = "camera=(), microphone=(self), geolocation=()"
		}
		c.Header("Permissions-Policy", permissions)
		if resolver.SecureAdmin(c.Request) {
			c.Header("Strict-Transport-Security", "max-age=31536000")
		}
		c.Next()
	}
}

// Only trusted template source is marked, BEFORE inserting escaped user data.
// Never automatically bless script tags in the final rendered response.
func nonceTemplate(content, nonce string) string {
	return strings.NewReplacer("<script>", `<script nonce="`+nonce+`">`, "<script ", `<script nonce="`+nonce+`" `).Replace(content)
}

func htmlNonce(c *gin.Context) (string, error) {
	if nonce := c.GetString(htmlNonceKey); nonce != "" {
		return nonce, nil
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	nonce := base64.RawStdEncoding.EncodeToString(random[:])
	c.Set(htmlNonceKey, nonce)
	return nonce, nil
}

func serveTrustedHTML(c *gin.Context, content string, documentation bool) {
	nonce, err := htmlNonce(c)
	if err != nil {
		internalError(c, err)
		return
	}
	serveHTML(c, nonceTemplate(content, nonce), documentation)
}

func serveHTML(c *gin.Context, content string, documentation bool) {
	serveHTMLStatus(c, content, documentation, http.StatusOK)
}

func serveHTMLStatus(c *gin.Context, content string, documentation bool, status int) {
	nonce, err := htmlNonce(c)
	if err != nil {
		internalError(c, err)
		return
	}
	// CSS attributes and JS-driven sizing are required by the player. Do not
	// extend this compatibility exception to scripts, event handlers or eval.
	styles := "style-src 'self' 'unsafe-inline'"
	if c.GetBool("portal_shell") {
		styles = "style-src 'self' 'nonce-" + nonce + "'"
	}
	if documentation {
		styles += " https://cdn.jsdelivr.net"
	}
	policy := "default-src 'self'; script-src 'self' 'nonce-" + nonce + "'; script-src-attr 'none'; " + styles +
		"; connect-src 'self' https:; media-src 'self' blob: https:; img-src 'self' data: blob: https:; font-src 'self' data:; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'self'"
	if c.GetBool("portal_shell") {
		// Only the five portal routes can transition to WASM in place.
		policy = strings.Replace(policy, "; script-src-attr", " 'wasm-unsafe-eval'; script-src-attr", 1)
	}
	c.Header("Content-Security-Policy", policy)
	noStore(c)
	// Nonces are already present in trusted source before user substitution.
	// Do not replace a predictable placeholder in the final rendered content.
	c.Data(status, "text/html; charset=utf-8", []byte(content))
}
