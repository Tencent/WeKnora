package handler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/personalplan"
)

type oauthView struct {
	personalplan.Descriptor
	personalplan.State
	Available bool `json:"available"`
}

func privateResponse(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
}

// ModelOAuthProviders returns the web user's provider catalog. No registration
// or token exchange is initiated just by opening the editor.
func (h *ModelHandler) ModelOAuthProviders(c *gin.Context) {
	privateResponse(c)
	views := []oauthView{}
	if personalplan.Origin() != "" {
		for _, provider := range personalplan.Default.Providers() {
			d := provider.Descriptor()
			acc, err := personalplan.Default.Account(c.Request.Context(), d.ID)
			if errors.Is(err, personalplan.ErrUnavailable) {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			state := personalplan.State{Result: "storage"}
			if err == nil {
				state = acc.State()
			}
			views = append(views, oauthView{Descriptor: d, State: state, Available: true})
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

// ModelOAuth dispatches to a registered provider without accepting arbitrary
// endpoint URLs, model credentials, owner IDs or callback destinations.
func (h *ModelHandler) ModelOAuth(c *gin.Context) {
	manageModelOAuth(c, personalplan.Default, c.Param("provider"))
}

func manageModelOAuth(c *gin.Context, registry *personalplan.Registry, id string) {
	privateResponse(c)
	provider := registry.Lookup(id)
	if provider == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	origin := personalplan.Origin()
	respond := func(s personalplan.State) {
		view := oauthView{Descriptor: provider.Descriptor(), State: s, Available: origin != ""}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
	}
	if origin == "" {
		respond(personalplan.State{})
		return
	}
	if c.Request.Method == http.MethodPost &&
		(c.GetHeader("Origin") != origin || c.ContentType() != "application/json") {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	acc, err := registry.Account(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, personalplan.ErrUnavailable) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		respond(personalplan.State{Result: "storage"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var req struct {
		Action     string `json:"action"`
		Model      string `json:"model"`
		NewAccount bool   `json:"new_account"`
		Callback   string `json:"callback"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	cookie, path := "wk_model_oauth_"+id, "/api/v1/model-oauth/providers/"+id
	cmd := personalplan.Command{Action: req.Action, Model: req.Model}
	switch req.Action {
	case "finish":
		params, err := url.ParseQuery(req.Callback)
		browser, _ := c.Cookie(cookie)
		if err != nil || browser == "" || len(params["iss"]) > 1 || len(params["state"]) != 1 {
			state := acc.State()
			state.Result = "invalid"
			respond(state)
			return
		}
		cmd.Callback = params
		cmd.Browser = browser
	case "connect":
		var b [32]byte
		rand.Read(b[:])
		cmd.Browser = base64.RawURLEncoding.EncodeToString(b[:])
		cmd.NewAccount = req.NewAccount
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(cookie, cmd.Browser, 600, path, "", false, true)
	case "test", "save", "logout", "pause", "models":
	default:
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 110*time.Second)
	defer cancel()
	result := acc.Manage(ctx, cmd)
	if result.Redirect != "" {
		u, err := url.Parse(result.Redirect)
		if cmd.Action != "connect" || err != nil || u.User != nil ||
			u.Scheme+"://"+u.Host != provider.Descriptor().AuthorizationOrigin {
			c.AbortWithStatus(http.StatusBadGateway)
			return
		}
	}
	respond(result)
}
