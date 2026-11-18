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
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type targetKey struct{}
type routeKey struct{}
type credentialKey struct{}

// inboundRequest keeps the client-facing host/path, which the outbound URL in
// ModifyResponse no longer preserves once Rewrite applies a provider BaseURL
// path. Protocol checks on responses must use these values.
type inboundRequest struct {
	host string
	path string
}

type inboundRequestKey struct{}

var (
	errBlockedResponse = errors.New("response blocked by policy")
	// errNotInspectable marks a response that response policy requires the
	// gateway to inspect but cannot (compressed or oversized); it fails closed
	// instead of replaying unchecked model output.
	errNotInspectable = errors.New("response not inspectable")
	// errStrictCapacity marks a strict response rejected because the strict
	// buffering concurrency limit is saturated. It fails closed with 503 before
	// any response byte is written.
	errStrictCapacity = errors.New("strict capacity exceeded")
)

// defaultJSONMax matches the config default for maxResponseBufferBytes.
const defaultJSONMax = 4 << 20

// defaultUpstreamIdle matches the config default for timeouts.upstreamIdle.
const defaultUpstreamIdle = 120 * time.Second

type injectedCredential struct {
	header string
	value  string
}

// NewTransport builds the upstream transport. DisableCompression keeps the
// upstream Content-Encoding untouched so bodies can be inspected later.
func NewTransport(t config.Timeouts, l config.Limits) *http.Transport {
	idle := t.UpstreamIdle.Std()
	if idle <= 0 {
		idle = defaultUpstreamIdle
	}
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   t.UpstreamDial.Std(),
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   t.UpstreamTLSHandshake.Std(),
		ResponseHeaderTimeout: t.UpstreamResponseHeader.Std(),
		IdleConnTimeout:       idle,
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
				// Bound concurrent strict buffering. Acquisition and release
				// happen before any response byte is written; a full channel
				// fails closed instead of queueing unbounded memory.
				if opts.StrictSem != nil {
					select {
					case opts.StrictSem <- struct{}{}:
						defer func() { <-opts.StrictSem }()
					default:
						return errStrictCapacity
					}
				}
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
				// Non-streaming JSON uses maxResponseBufferBytes, independent of
				// the larger strict-route buffer.
				max := opts.JSONMax
				if max <= 0 {
					max = defaultJSONMax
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
			// Record coverage gaps for responses the Gateway had to forward
			// without inspection. Markers never change the body or status: the
			// response is still delivered, but its trace states that the active
			// response rules were not applied to it.
			if rec, ok := trace.RecorderFromContext(resp.Request.Context()); ok {
				inbound, _ := resp.Request.Context().Value(inboundRequestKey{}).(inboundRequest)
				contentType := resp.Header.Get("Content-Type")
				encoded := resp.Header.Get("Content-Encoding") != ""
				isJSON := strings.HasPrefix(contentType, "application/json")
				isSSE := strings.HasPrefix(contentType, "text/event-stream")
				// Responses events carry no choices/delta envelope, so the inline
				// stream inspector leaves them untouched. Mark the stream as
				// uninspected regardless of whether SSE wrapping is configured;
				// this is a protocol-level gap, like streamed tool arguments.
				if !encoded && isSSE && (protocol.Responses{}).Match(inbound.host, inbound.path) {
					rec.MarkResponsesStreamGap()
				}
				// Other non-JSON, non-SSE bodies cannot be parsed by the JSON
				// inspector and are forwarded unchanged. Only report a gap when
				// response rules were actually active at request time. HEAD and
				// 204/304 responses carry no inspectable body, so marking them
				// would pollute coverage data without protecting anything.
				if !encoded && !isJSON && !isSSE && rec.ResponseRulesActive() &&
					resp.Request.Method != http.MethodHead &&
					resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
					rec.MarkResponseContentTypeGap()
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
			if errors.Is(err, errStrictCapacity) {
				writeError(w, http.StatusServiceUnavailable, "strict_capacity_exceeded")
				return
			}
			// A request body cut off by http.MaxBytesReader (limits.
			// maxRequestBodyBytes) must fail as 413, never as an upstream error
			// or an unchecked pass-through.
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "body_too_large")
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
		ctx = context.WithValue(ctx, inboundRequestKey{}, inboundRequest{host: r.Host, path: r.URL.Path})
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
