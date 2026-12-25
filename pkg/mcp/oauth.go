package mcp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	picoauth "github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
)

// OAuthLoginOptions controls the interactive part of MCP authentication.
type OAuthLoginOptions struct {
	NoBrowser bool
	Output    io.Writer
	// OpenBrowser is optional; nil uses the system browser.
	OpenBrowser func(string) error
	Callback    <-chan string
	// BrowserClient selects the return experience for an asynchronous UI login.
	BrowserClient string
	// Home overrides the PicoClaw home directory used for token storage.
	// When empty, config.GetHome() is used.
	Home string
	// BeforeSave runs under the store lock immediately before persisting the
	// received OAuth token. Returning a non-nil error aborts persistence.
	BeforeSave       func(context.Context) error
	restrictLoopback bool
	completion       chan bool
	browserServer    *http.Server
	serverName       string
}

// ValidateOAuthConfig checks public MCP OAuth settings before saving.
func ValidateOAuthConfig(cfg config.MCPServerConfig) error { return validateOAuthConfig(cfg) }

func validateOAuthConfig(cfg config.MCPServerConfig) error {
	transport := config.EffectiveMCPTransportType(cfg)
	if transport != "http" && transport != "sse" {
		return errors.New("MCP OAuth requires an HTTP/SSE server")
	}
	if err := validateOAuthURL(cfg.URL); err != nil {
		return err
	}
	for key := range cfg.Headers {
		if strings.EqualFold(key, "Authorization") {
			return errors.New("MCP OAuth cannot be combined with an Authorization header")
		}
	}
	if cfg.OAuth == nil {
		return errors.New("MCP OAuth is not configured")
	}
	if cfg.OAuth.CallbackPort < 0 || cfg.OAuth.CallbackPort > 65535 {
		return errors.New("OAuth callback_port must be between 0 and 65535")
	}
	if cfg.OAuth.Issuer != "" {
		if err := validateOAuthEndpointURL(cfg.OAuth.Issuer, isLoopbackURL(cfg.URL)); err != nil {
			return err
		}
	}
	return nil
}

// LoginOAuth performs an explicit browser login. Background MCP connections use
// only saved credentials and never launch a browser or wait for user input.
//
// The caller's context bounds the interactive flow; when it carries no
// deadline, a five-minute default keeps a forgotten login from blocking
// forever. Picoclaw mcp login passes its --timeout through the context.
func LoginOAuth(ctx context.Context, name string, cfg config.MCPServerConfig, opts OAuthLoginOptions) (loginErr error) {
	if err := validateOAuthConfig(cfg); err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.OAuth.CallbackPort)))
	if err != nil {
		return fmt.Errorf("listen for MCP OAuth callback: %w", err)
	}
	defer listener.Close()
	opts.serverName = name
	if opts.BrowserClient == "picobot" || opts.BrowserClient == "web" {
		opts.completion = make(chan bool, 1)
		opts.browserServer = &http.Server{ReadHeaderTimeout: 5 * time.Second}
		defer func() {
			opts.completion <- loginErr == nil
			shutdown, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			if opts.browserServer.Shutdown(shutdown) != nil {
				_ = opts.browserServer.Close()
			}
		}()
	}
	redirect := "http://" + listener.Addr().String() + "/callback"
	store := newOAuthStoreInHome(opts.Home, name, cfg)
	var resource string
	// The SDK can issue a concurrent authorization challenge while cancelling
	// an RPC. Only one exchange may own this listener and PKCE state.
	var started, authorized atomic.Bool
	loginCtx := ctx
	allowLoopback := isLoopbackURL(cfg.URL)
	opts.restrictLoopback = !allowLoopback
	oauthTransport := newOAuthHTTPTransport(allowLoopback, "", "")
	defer oauthTransport.closeIdleConnections()
	handlerConfig := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:         redirect,
		RequestRefreshToken: true,
		Client: &http.Client{
			Timeout:       30 * time.Second,
			Transport:     oauthTransport,
			CheckRedirect: rejectOAuthRedirect,
		},
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			if loginCtx.Err() != nil || !started.CompareAndSwap(false, true) {
				return nil, errors.New("MCP OAuth login already started or cancelled")
			}
			if err := validateOAuthEndpointURL(args.URL, allowLoopback); err != nil {
				return nil, err
			}
			parsed, parseErr := url.Parse(args.URL)
			if parseErr != nil {
				return nil, errors.New("invalid authorization URL")
			}
			resource = parsed.Query().Get("resource")
			callbackCtx, stop := context.WithCancel(ctx)
			defer stop()
			release := context.AfterFunc(loginCtx, stop)
			defer release()
			return fetchBrowserCode(callbackCtx, listener, args.URL, opts)
		},
		NewTokenSource: func(_ context.Context, oauthCfg *oauth2.Config, token *oauth2.Token) (oauth2.TokenSource, error) {
			if token.AccessToken == "" {
				return nil, errors.New("authorization server returned an empty access token")
			}
			defer store.lock()()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if opts.BeforeSave != nil {
				if err := opts.BeforeSave(ctx); err != nil {
					return nil, err
				}
			}
			if saveErr := store.save(
				&oauthSession{Config: oauthCfg, Token: token, Resource: resource},
			); saveErr != nil {
				return nil, saveErr
			}
			authorized.Store(true)
			return oauth2.StaticTokenSource(token), nil
		},
	}
	if cfg.OAuth.ClientID != "" {
		handlerConfig.PreregisteredClient = &oauthex.ClientCredentials{
			ClientID: cfg.OAuth.ClientID,
			Issuer:   cfg.OAuth.Issuer,
		}
	} else {
		handlerConfig.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName: "PicoClaw", RedirectURIs: []string{redirect}, TokenEndpointAuthMethod: "none",
				GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			},
		}
	}
	if len(cfg.OAuth.Scopes) > 0 {
		handlerConfig.ScopeFilter = func(_ []string) []string { return append([]string(nil), cfg.OAuth.Scopes...) }
	}
	handler, err := auth.NewAuthorizationCodeHandler(handlerConfig)
	if err != nil {
		return err
	}
	conn, err := connectServerWithOAuth(ctx, name, cfg, handler)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// SDK/provider errors can contain token endpoint bodies. Keep them out of logs.
		return errors.New("MCP OAuth login failed; check client registration, server metadata and consent")
	}
	defer conn.Session.Close()
	if !authorized.Load() {
		return errors.New("MCP server did not request OAuth authorization")
	}
	return nil
}

func fetchBrowserCode(
	ctx context.Context,
	listener net.Listener,
	authURL string,
	opts OAuthLoginOptions,
) (*auth.AuthorizationResult, error) {
	if err := validateOAuthEndpointURL(authURL, !opts.restrictLoopback); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		return nil, fmt.Errorf("invalid OAuth authorization URL: %w", err)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		return nil, errors.New("OAuth authorization state is missing")
	}
	type result struct {
		auth *auth.AuthorizationResult
		err  error
	}
	results := make(chan result, 1)
	var accepted atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != http.MethodGet || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid OAuth callback", http.StatusBadRequest)
			return
		}
		res := result{}
		if q.Get("error") != "" {
			res.err = errors.New("OAuth authorization was denied")
		} else if q.Get("code") == "" {
			http.Error(w, "Missing authorization code", http.StatusBadRequest)
			return
		} else {
			res.auth = &auth.AuthorizationResult{Code: q.Get("code"), State: state, Iss: q.Get("iss")}
		}
		if !accepted.CompareAndSwap(false, true) {
			http.Error(w, "Callback already used", http.StatusConflict)
			return
		}
		state := "received"
		if res.err != nil {
			state = "denied"
		}
		if opts.completion != nil {
			results <- res
			if ok := <-opts.completion; ok {
				state = "success"
			} else if res.err == nil {
				state = "failed"
			}
		}
		renderOAuthPage(w, r, opts.serverName, opts.BrowserClient, state)
		if opts.completion == nil {
			_ = http.NewResponseController(w).Flush()
			results <- res
		}
	})
	server := opts.browserServer
	if server == nil {
		server = &http.Server{ReadHeaderTimeout: 5 * time.Second}
		defer server.Close()
	}
	server.Handler = mux
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	output := opts.Output
	if output == nil {
		output = io.Discard
	}
	fmt.Fprintf(output, "Open this URL to authorize MCP access:\n%s\n", authURL)
	if !opts.NoBrowser {
		open := opts.OpenBrowser
		if open == nil {
			open = picoauth.OpenBrowser
		}
		if err := open(authURL); err != nil {
			fmt.Fprintln(output, "Could not open the browser automatically; open the URL above manually.")
		}
	}
	_, wantPort, _ := net.SplitHostPort(listener.Addr().String())
	manualCallback := opts.Callback
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-serveErr:
			return nil, fmt.Errorf("OAuth callback server: %w", err)
		case raw, ok := <-manualCallback:
			if !ok {
				manualCallback = nil
				continue
			}
			res, valid := parseManualOAuthCallback(raw, wantPort, state)
			if !valid {
				continue
			}
			if !accepted.CompareAndSwap(false, true) {
				continue
			}
			return res, nil
		case res := <-results:
			return res.auth, res.err
		}
	}
}

func parseManualOAuthCallback(raw, wantPort, state string) (*auth.AuthorizationResult, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Scheme != "http" || u.Path != "/callback" || u.Fragment != "" {
		return nil, false
	}
	host := u.Hostname()
	if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
		return nil, false
	}
	if u.Port() != wantPort {
		return nil, false
	}
	q := u.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 || q.Get("code") == "" || q.Get("error") != "" {
		return nil, false
	}
	return &auth.AuthorizationResult{Code: q.Get("code"), State: state, Iss: q.Get("iss")}, true
}
