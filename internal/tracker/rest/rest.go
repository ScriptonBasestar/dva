// Package rest is the HTTP client the REST tracker adapters share. It keeps the credential on
// one origin, never sends a write a second time, bounds every answer and types every failure.
//
// docs/76-issue-tracker-adapters.md owns the contract.
package rest

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const (
	maxResponseBytes = 8 << 20
	// maxRemoteBytes is what is passed on of an error body. It is far more than the 512 bytes
	// tracker.Client shows, so that it redacts whole secrets before it cuts.
	maxRemoteBytes = 8 << 10
	maxRedirects   = 5
)

// Options configure a Client.
type Options struct {
	// BaseURL is the API root. Every request stays under it.
	BaseURL      string
	InsecureHTTP bool
	// CAFile adds certificates to the ones the system trusts.
	CAFile string
	// Header is sent with every request. It holds the credential.
	Header http.Header
	// Secrets are the spellings of the credential, removed from text the tracker returns.
	Secrets []string
}

// Client calls one tracker API.
type Client struct {
	base    *url.URL
	http    *http.Client
	header  http.Header
	secrets []string
}

// Response is what an adapter reads besides the decoded body. Status is 0 without an answer.
type Response struct {
	Status int
	Header http.Header
}

// New returns a client. It contacts nothing.
func New(options Options) (*Client, error) {
	base, err := url.Parse(strings.TrimRight(options.BaseURL, "/"))
	if err != nil || base.Hostname() == "" || base.User != nil || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, tracker.Errorf(tracker.KindInvalid, "base_url must be an absolute https URL without credentials")
	}
	if base.Scheme == "http" && !options.InsecureHTTP && !loopback(base.Hostname()) {
		return nil, tracker.Errorf(tracker.KindInvalid, "base_url uses plain http outside loopback without insecure_http: true")
	}
	// The default transport carries HTTPS_PROXY and NO_PROXY.
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = standard.Clone()
	}
	if options.CAFile != "" {
		pool, err := certPool(options.CAFile)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &Client{
		base:    base,
		http:    &http.Client{Transport: transport, CheckRedirect: checkRedirect},
		header:  options.Header.Clone(),
		secrets: options.Secrets,
	}, nil
}

func certPool(file string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(file)
	if err != nil {
		return nil, tracker.Errorf(tracker.KindInvalid, "ca_file cannot be read")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, tracker.Errorf(tracker.KindInvalid, "ca_file holds no PEM certificate")
	}
	return pool, nil
}

// checkRedirect follows only a read, and only on the same origin. via[0] is what DVA sent: the
// standard library turns a redirected POST into a GET, which must not pass as a read.
func checkRedirect(next *http.Request, via []*http.Request) error {
	first := via[0]
	if first.Method != http.MethodGet || len(via) > maxRedirects || next.URL.User != nil || !sameOrigin(next.URL, first.URL) {
		return http.ErrUseLastResponse
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "http":
		return "80"
	default:
		return "443"
	}
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// resolve turns a path below the base, or a URL the tracker sent, into the URL to request.
func (c *Client) resolve(target string) (string, error) {
	if strings.HasPrefix(target, "/") {
		target = c.base.String() + target
	}
	u, err := url.Parse(target)
	if err != nil || !c.under(u) {
		return "", tracker.Errorf(tracker.KindProtocol, "a URL of the tracker leaves base_url")
	}
	return u.String(), nil
}

// under says that u is on the origin of the base and below its path.
func (c *Client) under(u *url.URL) bool {
	if u.User != nil || !sameOrigin(u, c.base) ||
		!strings.HasPrefix(u.EscapedPath(), strings.TrimRight(c.base.EscapedPath(), "/")+"/") {
		return false
	}
	// The decoded path: a server may decode %2E%2E before it routes.
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// Do sends one request. target is a path below the base that starts with /, or a URL from
// NextLink. body is sent as JSON, and a 2xx answer is decoded into out unless out is nil.
//
// A write is sent once: no Idempotency-Key header is set, which would let the transport send
// it again.
func (c *Client) Do(ctx context.Context, method, target string, body, out any) (Response, error) {
	address, err := c.resolve(target)
	if err != nil {
		return Response{}, err
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return Response{}, tracker.Errorf(tracker.KindInvalid, "the request could not be encoded")
		}
		payload = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return Response{}, tracker.Errorf(tracker.KindInvalid, "the request could not be built")
	}
	maps.Copy(request.Header, c.header.Clone())
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	answer, err := c.http.Do(request)
	if err != nil {
		return Response{}, c.unreachable(ctx, err)
	}
	defer func() { _ = answer.Body.Close() }()
	response := Response{Status: answer.StatusCode, Header: answer.Header}
	data, readErr := io.ReadAll(io.LimitReader(answer.Body, maxResponseBytes+1))
	switch {
	case answer.StatusCode >= http.StatusMultipleChoices:
		return response, c.refused(method, response, data)
	case readErr != nil:
		return response, c.unreachable(ctx, readErr)
	case len(data) > maxResponseBytes:
		return response, tracker.Errorf(tracker.KindProtocol, "the answer is larger than 8 MiB")
	case out != nil && json.Unmarshal(data, out) != nil:
		return response, tracker.Errorf(tracker.KindProtocol, "the answer is not the expected JSON")
	}
	return response, nil
}

// unreachable leaves the end of ctx as it is: tracker.Client words a timeout and a cancelled
// run.
func (c *Client) unreachable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &tracker.Error{Kind: tracker.KindUnavailable, Message: "the tracker could not be reached", Response: c.remote([]byte(err.Error()))}
}

// refused types an answer that is not a success. unavailable and protocol tell the engine that
// a write may have happened, so a clear refusal must be neither.
func (c *Client) refused(method string, response Response, data []byte) *tracker.Error {
	status := response.Status
	kind, why := tracker.KindInvalid, ""
	switch {
	case status < http.StatusBadRequest:
		why = ", a redirect that is not followed: check base_url"
		// 303 answers a write that was carried out.
		if method != http.MethodGet && status == http.StatusSeeOther {
			kind = tracker.KindProtocol
		}
	case status == http.StatusTooManyRequests || status == http.StatusForbidden && rateLimited(response.Header, data):
		kind = tracker.KindRateLimited
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		kind = tracker.KindAuth
	case status == http.StatusNotFound || status == http.StatusGone:
		kind = tracker.KindNotFound
	case status == http.StatusRequestTimeout || status >= http.StatusInternalServerError:
		kind = tracker.KindUnavailable
	}
	failure := tracker.Errorf(kind, "the tracker answered HTTP %d%s", status, why)
	failure.Response = c.remote(data)
	return failure
}

// rateLimited tells a 403 for too many requests from a 403 for missing rights.
func rateLimited(header http.Header, data []byte) bool {
	return header.Get("Retry-After") != "" || header.Get("X-RateLimit-Remaining") == "0" ||
		header.Get("RateLimit-Remaining") == "0" || bytes.Contains(bytes.ToLower(data), []byte("rate limit"))
}

// remote prepares text from the tracker for Error.Response: one line, without the credential.
// tracker.Client redacts the other secrets and shows at most 512 bytes of it.
func (c *Client) remote(data []byte) string {
	text := string(data)
	for _, secret := range c.secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	return strings.ToValidUTF8(text[:min(len(text), maxRemoteBytes)], "")
}
