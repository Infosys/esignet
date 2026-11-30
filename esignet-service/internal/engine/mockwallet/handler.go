/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"

	applog "github.com/mosip/esignet/internal/log"
)

// requestIDPattern bounds what is accepted as a request / response code in the URL (uuid-like).
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Handler serves the mock wallet page and its JSON API:
//
//	GET  /mock-wallet/{id}          HTML page a phone opens by scanning the QR code
//	GET  /mock-wallet/{id}/status   JSON status of the request
//	POST /mock-wallet/{id}/{event}  apply an Event (open|share|reject|verify|expire)
//	GET|POST /openid4vp/user-code   stand-in for the real user-code exchange the Code Page calls
//
// POST answers JSON when the request prefers it (Accept: application/json), otherwise it
// redirects back to the page so plain HTML forms work without JavaScript. The user-code
// endpoint answers CORS pre-flights itself (the Code Page runs on the oidc-ui origin).
type Handler struct {
	store *Store
	cfg   Config
	now   func() time.Time
}

// NewHandler creates the HTTP handler on top of the engine's runtime store.
func NewHandler(rs providers.RuntimeStoreProvider, cfg Config) *Handler {
	return &Handler{store: NewStore(rs), cfg: cfg, now: time.Now}
}

// RegisterRoutes mounts the mock wallet endpoints on mux. They are deliberately left outside
// the engine's security middleware: a phone browser opens them directly.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+RoutePrefix+"/{id}", h.page)
	mux.HandleFunc("GET "+RoutePrefix+"/{id}/status", h.status)
	mux.HandleFunc("POST "+RoutePrefix+"/{id}/{event}", h.event)
	mux.HandleFunc("GET "+UserCodeAPIPath, h.userCode)
	mux.HandleFunc("POST "+UserCodeAPIPath, h.userCode)
	mux.HandleFunc("OPTIONS "+UserCodeAPIPath, h.userCodePreflight)
}

type statusResponse struct {
	ID            string `json:"id"`
	Status        Status `json:"status"`
	ExpiresAt     int64  `json:"expiresAt"`
	Manual        bool   `json:"manual"`
	FailureReason string `json:"failureReason,omitempty"`
	// ResponseCode is exposed so scripted tests can drive the Code Page / user-code endpoint.
	ResponseCode string `json:"responseCode,omitempty"`
	// CodePageURL is where the wallet would send the phone once the code may be shown.
	CodePageURL string `json:"codePageUrl,omitempty"`
}

type userCodeResponse struct {
	UserCode  string `json:"userCode"`
	ExpiresAt int64  `json:"expiresAt"`
	Status    Status `json:"status"`
	ClientID  string `json:"clientId,omitempty"`
	// ClientName is the relying party the login is for ("finish logging in to <name>").
	ClientName string `json:"clientName,omitempty"`
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	req, ok := h.load(w, r)
	if !ok {
		return
	}
	h.writeJSON(w, http.StatusOK, h.toStatusResponse(req))
}

func (h *Handler) event(w http.ResponseWriter, r *http.Request) {
	req, ok := h.load(w, r)
	if !ok {
		return
	}
	event := Event(strings.ToLower(r.PathValue("event")))
	if err := req.Apply(event, h.now(), h.cfg); err != nil {
		if errors.Is(err, ErrInvalidTransition) {
			h.fail(w, r, http.StatusConflict, "event "+string(event)+" is not allowed while "+string(req.Status))
			return
		}
		h.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if err := h.store.Save(r.Context(), req); err != nil {
		applog.GetLogger().Error(r.Context(), "mock wallet: save request", applog.Error(err))
		h.fail(w, r, http.StatusInternalServerError, "could not save request")
		return
	}
	applog.GetLogger().Info(r.Context(), "mock wallet event applied",
		applog.String("requestId", req.ID), applog.String("event", string(event)),
		applog.String("status", string(req.Status)))

	if wantsJSON(r) {
		h.writeJSON(w, http.StatusOK, h.toStatusResponse(req))
		return
	}
	http.Redirect(w, r, h.cfg.walletURI(req.ID), http.StatusSeeOther)
}

// userCode is the stand-in for the real `/openid4vp/user-code` exchange: the Code Page sends
// the response code it found on its URL and gets the one-time code back.
func (h *Handler) userCode(w http.ResponseWriter, r *http.Request) {
	h.cors(w, r)
	responseCode := strings.TrimSpace(r.URL.Query().Get(ResponseCodeParam))
	if responseCode == "" && r.Method == http.MethodPost {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			responseCode = strings.TrimSpace(body[ResponseCodeParam])
			if responseCode == "" {
				responseCode = strings.TrimSpace(body["responseCode"])
			}
		}
	}
	if !requestIDPattern.MatchString(responseCode) {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "response_code is required"})
		return
	}
	req, err := h.store.GetByResponseCode(r.Context(), responseCode)
	if err != nil {
		applog.GetLogger().Error(r.Context(), "mock wallet: resolve response code", applog.Error(err))
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	if req == nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "invalid_response_code", "message": "Link invalid, expired or already used"})
		return
	}
	expired := h.now().UnixMilli() >= req.ExpiresAt
	switch {
	case req.Status.IsTerminal() || expired:
		h.writeJSON(w, http.StatusGone, map[string]string{"error": "response_code_expired", "message": "Link invalid, expired or already used"})
		return
	case !req.CodeShown():
		h.writeJSON(w, http.StatusConflict, map[string]string{"error": "request_not_ready", "message": "The wallet has not responded yet"})
		return
	}
	h.writeJSON(w, http.StatusOK, userCodeResponse{
		UserCode:   req.UserCode,
		ExpiresAt:  req.ExpiresAt,
		Status:     req.Status,
		ClientID:   h.cfg.ClientID,
		ClientName: req.ClientName,
	})
}

func (h *Handler) userCodePreflight(w http.ResponseWriter, r *http.Request) {
	h.cors(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// cors lets the oidc-ui origin (a different port in development) call the user-code endpoint.
// Reflecting the Origin is acceptable here because the mock only runs in local setups.
func (h *Handler) cors(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, X-XSRF-TOKEN")
	w.Header().Set("Vary", "Origin")
}

type pageData struct {
	WalletName    string
	ID            string
	Status        Status
	Terminal      bool
	ExpiresIn     string
	FailureReason string
	CanOpen       bool
	CanShare      bool
	CanReject     bool
	ShowCode      bool
	UserCode      string
	CodePageURL   string
	ActionBase    string
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	req, ok := h.load(w, r)
	if !ok {
		return
	}
	remaining := time.UnixMilli(req.ExpiresAt).Sub(h.now()).Round(time.Second)
	expired := !req.Status.IsTerminal() && remaining <= 0
	status := req.Status
	if expired {
		status = StatusExpired
	}
	data := pageData{
		WalletName:    h.cfg.WalletName,
		ID:            req.ID,
		Status:        status,
		Terminal:      status.IsTerminal(),
		ExpiresIn:     remaining.String(),
		FailureReason: req.FailureReason,
		CanOpen:       status == StatusPending,
		CanShare:      status == StatusPending || status == StatusStarted,
		CanReject:     !status.IsTerminal() && status != StatusVerified,
		ShowCode:      !expired && req.CodeShown(),
		UserCode:      formatUserCode(req.UserCode),
		CodePageURL:   h.cfg.codePageURL(req.ResponseCode),
		ActionBase:    h.cfg.walletURI(req.ID),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := pageTemplate.Execute(w, data); err != nil {
		applog.GetLogger().Error(r.Context(), "mock wallet: render page", applog.Error(err))
	}
}

// formatUserCode splits the code in two halves ("ABC 123") the way the UI draws its divider.
func formatUserCode(code string) string {
	if len(code) < 4 {
		return code
	}
	half := len(code) / 2
	return code[:half] + " " + code[half:]
}

// load reads the request named in the URL, writing the error response itself on failure.
func (h *Handler) load(w http.ResponseWriter, r *http.Request) (*Request, bool) {
	id := r.PathValue("id")
	if !requestIDPattern.MatchString(id) {
		h.fail(w, r, http.StatusBadRequest, "invalid request id")
		return nil, false
	}
	req, err := h.store.Get(r.Context(), id)
	if err != nil {
		applog.GetLogger().Error(r.Context(), "mock wallet: load request", applog.Error(err))
		h.fail(w, r, http.StatusInternalServerError, "could not load request")
		return nil, false
	}
	if req == nil {
		h.fail(w, r, http.StatusNotFound, "unknown or expired request")
		return nil, false
	}
	return req, true
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, code int, message string) {
	if wantsJSON(r) || r.Method != http.MethodGet {
		h.writeJSON(w, code, map[string]string{"error": message})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, message, code)
}

func (h *Handler) writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (h *Handler) toStatusResponse(req *Request) statusResponse {
	resp := statusResponse{
		ID:            req.ID,
		Status:        req.Status,
		ExpiresAt:     req.ExpiresAt,
		Manual:        req.Manual,
		FailureReason: req.FailureReason,
	}
	if req.CodeShown() {
		resp.ResponseCode = req.ResponseCode
		resp.CodePageURL = h.cfg.codePageURL(req.ResponseCode)
	}
	return resp
}

var pageTemplate = template.Must(template.New("mock-wallet").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if not .Terminal}}<meta http-equiv="refresh" content="3">{{end}}
<title>{{.WalletName}}</title>
<style>
  body { font-family: system-ui, sans-serif; margin: 0; padding: 1.5rem; background: #f6f6f8; color: #1f2933; }
  main { max-width: 26rem; margin: 0 auto; background: #fff; border-radius: 1rem; padding: 1.5rem; box-shadow: 0 2px 12px rgba(0,0,0,.08); }
  h1 { font-size: 1.25rem; margin: 0 0 .25rem; }
  .muted { color: #6b7280; font-size: .85rem; }
  .status { display: inline-block; margin: 1rem 0; padding: .35rem .8rem; border-radius: 999px; font-weight: 600; background: #eef2ff; color: #3730a3; }
  .status.COMPLETED, .status.VERIFIED { background: #ecfdf5; color: #047857; }
  .status.FAILED, .status.EXPIRED { background: #fef2f2; color: #b91c1c; }
  form { display: inline-block; margin: .25rem .25rem .25rem 0; }
  button, a.button { font: inherit; display: inline-block; padding: .6rem 1rem; border-radius: .6rem; border: 1px solid #d1d5db; background: #fff; cursor: pointer; color: inherit; text-decoration: none; }
  button.primary, a.button.primary { background: #eb6f2d; border-color: #eb6f2d; color: #fff; }
  button.danger { color: #b91c1c; border-color: #fca5a5; }
  .reason { color: #b91c1c; }
  .code { font-size: 2rem; letter-spacing: .3rem; font-weight: 700; margin: .5rem 0; }
  .warn { color: #b91c1c; font-weight: 600; font-size: .85rem; }
  code { font-size: .75rem; word-break: break-all; }
</style>
</head>
<body>
<main>
  <h1>{{.WalletName}}</h1>
  <p class="muted">Mock OpenID4VP wallet for local testing. Nothing here is a real credential presentation.</p>
  <div class="status {{.Status}}">{{.Status}}</div>
  {{if .FailureReason}}<p class="reason">{{.FailureReason}}</p>{{end}}
  {{if .ShowCode}}
    <p>Enter this code on the login page you started on:</p>
    <div class="code">{{.UserCode}}</div>
    <p class="warn">Never share this code with anyone.</p>
    <p><a class="button primary" href="{{.CodePageURL}}">Open the code page</a></p>
    <p class="muted">That is where a real wallet would send you after sharing your credential.</p>
  {{end}}
  {{if .Terminal}}
    {{if eq .Status "COMPLETED"}}<p>Login complete. You can close this page.</p>
    {{else}}<p>This request is over. Go back on the login page and start the wallet login again to get a new QR code.</p>{{end}}
  {{else}}
    <p class="muted">Expires in {{.ExpiresIn}}. The login page polls this request and updates itself.</p>
    {{if .CanOpen}}<form method="post" action="{{.ActionBase}}/open"><button type="submit">Open request</button></form>{{end}}
    {{if .CanShare}}<form method="post" action="{{.ActionBase}}/share"><button type="submit" class="primary">Share credential</button></form>{{end}}
    {{if .CanReject}}<form method="post" action="{{.ActionBase}}/reject"><button type="submit" class="danger">Reject</button></form>{{end}}
    {{if eq .Status "RECEIVED"}}<p class="muted">Credential received, the verifier is checking it&hellip;</p>{{end}}
    {{if eq .Status "VERIFIED"}}<p class="muted">Credential verified. The login page is now asking for the code above.</p>{{end}}
  {{end}}
  <p class="muted">Request <code>{{.ID}}</code></p>
</main>
</body>
</html>
`))
