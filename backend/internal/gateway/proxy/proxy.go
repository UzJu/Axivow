// Package proxy implements the transparent reverse proxy.
package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type targetKey struct{}
type routeKey struct{}
type credentialKey struct{}

var (
	errBlockedResponse = errors.New("response blocked by policy")
	// errNotInspectable marks a response that response policy requires the
	// gateway to inspect but cannot (compressed or oversized); it fails closed
	// instead of replaying unchecked model output.
	errNotInspectable = errors.New("response not inspectable")
)

type injectedCredential struct {
	header string
	value  string
}

// NewTransport builds the upstream transport. DisableCompression keeps the
// upstream Content-Encoding untouched so bodies can be inspected later.
func NewTransport(t config.Timeouts, l config.Limits) *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   t.UpstreamDial.Std(),
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   t.UpstreamTLSHandshake.Std(),
		ResponseHeaderTimeout: t.UpstreamResponseHeader.Std(),
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   64,
		MaxConnsPerHost:       128,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
	}
}

// Matcher resolves a request to a route.
type Matcher interface {
	Match(host, path string) (routing.Route, bool)
}

// Handler routes and forwards requests. Unknown routes return 404; unknown
// providers return 502. No implicit forwarding is performed.
func Handler(router Matcher, resolve func(string) (*url.URL, bool), tr http.RoundTripper) http.Handler {
	return HandlerWithOptions(router, resolve, tr, Options{})
}

// HandlerWithOptions is Handler with response interception.
func HandlerWithOptions(router Matcher, resolve func(string) (*url.URL, bool), tr http.RoundTripper, opts Options) http.Handler {
	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			// With response policy active, an encoded or oversized body cannot be
			// inspected, so replaying it would silently skip DLP. Fail closed
			// before any response byte reaches the client.
			if opts.ResponsePolicy && resp.Header.Get("Content-Encoding") != "" {
				return errNotInspectable
			}
			if route, ok := resp.Request.Context().Value(routeKey{}).(routing.Route); ok && route.StreamingProfile == "strict" && opts.Strict != nil {
				max := opts.StrictMax
				if max <= 0 {
					max = 8 << 20
				}
				raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
				if err != nil {
					return err
				}
				if int64(len(raw)) > max {
					if opts.ResponsePolicy {
						return errNotInspectable
					}
					return errors.New("strict response exceeds buffer limit")
				}
				out, blocked, err := opts.Strict(raw)
				if err != nil {
					return err
				}
				if blocked {
					return errBlockedResponse
				}
				resp.Body = io.NopCloser(bytes.NewReader(out))
				resp.ContentLength = int64(len(out))
				resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
				return nil
			}
			if opts.InspectJSON != nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") &&
				resp.Header.Get("Content-Encoding") == "" {
				max := opts.StrictMax
				if max <= 0 {
					max = 8 << 20
				}
				raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
				if err != nil {
					return err
				}
				if int64(len(raw)) > max {
					if opts.ResponsePolicy {
						return errNotInspectable
					}
					resp.Body = struct {
						io.Reader
						io.Closer
					}{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
					return nil
				}
				out, blocked, err := opts.InspectJSON(resp.Request.Context(), raw)
				if rec, ok := trace.RecorderFromContext(resp.Request.Context()); ok && err == nil {
					rec.SetResponseContent(out)
				}
				if err != nil {
					return err
				}
				if blocked {
					return errBlockedResponse
				}
				resp.Body = io.NopCloser(bytes.NewReader(out))
				resp.ContentLength = int64(len(out))
				resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
			}
			route, _ := resp.Request.Context().Value(routeKey{}).(routing.Route)
			if opts.SSEWrap != nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") &&
				resp.Header.Get("Content-Encoding") == "" {
				// Rewriting changes the body length; a copied Content-Length
				// would abort the stream ("wrote more than declared").
				resp.Header.Del("Content-Length")
				resp.ContentLength = -1
				if body := opts.SSEWrap(resp.Request.Context(), route, resp.Body); body != nil {
					resp.Body = body
				}
			}
			return nil
		},
		Rewrite: func(pr *httputil.ProxyRequest) {
			target, _ := pr.In.Context().Value(targetKey{}).(*url.URL)
			pr.SetURL(target)
			pr.Out.Host = target.Host
			// Let the transport negotiate and transparently decompress; explicit
			// client Accept-Encoding leaves responses gzip-encoded, which the
			// inspection paths deliberately skip.
			pr.Out.Header.Del("Accept-Encoding")
			if cr, ok := pr.In.Context().Value(credentialKey{}).(injectedCredential); ok {
				pr.Out.Header.Del("Authorization")
				pr.Out.Header.Del("x-api-key")
				pr.Out.Header.Del("api-key")
				if strings.EqualFold(cr.header, "authorization") {
					pr.Out.Header.Set("Authorization", "Bearer "+cr.value)
				} else {
					pr.Out.Header.Set(cr.header, cr.value)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, errBlockedResponse) {
				writeError(w, http.StatusForbidden, "blocked_by_policy")
				return
			}
			if errors.Is(err, errNotInspectable) {
				writeError(w, http.StatusBadGateway, "response_not_inspectable")
				return
			}
			status := http.StatusBadGateway
			if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
				status = http.StatusGatewayTimeout
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"message":"upstream_error","code":"%s"}}`, http.StatusText(status))
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// routing.Middleware resolves the route before auth so per-route auth
		// modes apply; reuse it instead of matching a second time. The fallback
		// keeps the handler usable on its own (tests, direct embedding).
		route, ok := routing.FromContext(r.Context())
		if !ok {
			route, ok = router.Match(r.Host, r.URL.Path)
			if !ok {
				writeError(w, http.StatusNotFound, "no_route")
				return
			}
		}
		target, ok := resolve(route.Provider)
		if !ok {
			writeError(w, http.StatusBadGateway, "unknown_provider")
			return
		}
		ctx := context.WithValue(r.Context(), routeKey{}, route)
		ctx = context.WithValue(ctx, targetKey{}, target)
		if opts.Credential != nil && route.EffectiveAuthMode() != routing.AuthModePassthrough {
			header, value, err := opts.Credential(r.Context(), route.Provider)
			if err != nil {
				writeError(w, http.StatusBadGateway, "credential_unavailable")
				return
			}
			if value != "" {
				if header == "" {
					header = "Authorization"
				}
				ctx = context.WithValue(ctx, credentialKey{}, injectedCredential{header: header, value: value})
			}
		}
		r = r.WithContext(ctx)
		upstreamStart := time.Now()
		rp.ServeHTTP(w, r)
		if rec, ok := trace.RecorderFromContext(r.Context()); ok {
			rec.AddSpan("upstream", time.Since(upstreamStart), "ok")
		}
	})
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":{"message":%q,"code":%q}}`, code, code)
}
