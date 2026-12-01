// Package atlassian is the only code that sends requests to Atlassian.
package atlassian

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
)

const (
	maxResponse   = 4 << 20
	maxAttempts   = 3
	maxRetryDelay = 5 * time.Second
	maxDetail     = 300
	maxConcurrent = 8
)

// Options configures a client for one Atlassian instance.
type Options struct {
	BaseURL  *url.URL
	Token    string
	CAFile   string
	Loopback bool // only allow connections to loopback addresses
}

// Request describes a call to a fixed endpoint. Each {} in Path is replaced
// with one checked value from Args.
type Request struct {
	Method string
	Path   string
	Args   []string
	Query  url.Values
	Body   any
	// Read marks a request that has no side effects and is safe to retry.
	// It's separate from Method because some searches use POST.
	Read bool
}

// Client sends authenticated requests to one origin.
type Client struct {
	base  url.URL
	token string
	http  *http.Client
	slots chan struct{}
	sleep func(context.Context, time.Duration) error
	now   func() time.Time
}

// New returns a client that doesn't use proxies or follow redirects.
func New(o Options) (*Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, errors.New("ATLAS_CA_FILE can't be read")
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("ATLAS_CA_FILE has no valid certificates")
		}
		tlsConfig.RootCAs = pool
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		// This runs after DNS lookup for each address, so a later DNS change
		// can't get around the check.
		Control: func(_, address string, _ syscall.RawConn) error {
			return checkAddress(address, o.Loopback)
		},
	}
	return &Client{
		base: *o.BaseURL, token: o.Token,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy: nil, DialContext: dialer.DialContext, TLSClientConfig: tlsConfig,
				TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second,
				MaxResponseHeaderBytes: 64 << 10, MaxIdleConnsPerHost: maxConcurrent,
				IdleConnTimeout: 60 * time.Second, ForceAttemptHTTP2: true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots: make(chan struct{}, maxConcurrent),
		sleep: func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		},
		now: time.Now,
	}, nil
}

// blocked lists cloud metadata services outside the link-local ranges.
var blocked = []netip.Addr{
	netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("168.63.129.16"),
	netip.MustParseAddr("192.0.0.192"), netip.MustParseAddr("fd00:ec2::254"),
}

// checkAddress allows private networks, where Data Center often runs. It
// blocks link-local, metadata, multicast and unspecified addresses.
func checkAddress(address string, loopbackOnly bool) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return errors.New("blocked address")
	}
	ip := ap.Addr().Unmap().WithZone("")
	if loopbackOnly && !ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return errors.New("blocked address")
	}
	for _, b := range blocked {
		if ip == b {
			return errors.New("blocked address")
		}
	}
	return nil
}

// segment is intentionally strict, so a proxy that decodes paths differently
// still sees the same path.
var segment = regexp.MustCompile(`^[A-Za-z0-9_~@:.-]{1,255}$`)

func (c *Client) buildURL(r Request) (string, error) {
	if !strings.HasPrefix(r.Path, "/rest/") || strings.Count(r.Path, "{}") != len(r.Args) {
		return "", errors.New("invalid endpoint template")
	}
	path := r.Path
	for _, a := range r.Args {
		if !segment.MatchString(a) || strings.Trim(a, ".") == "" {
			return "", apperr.New(apperr.ValidationFailed, "An ID or key has invalid characters.", "Use the exact ID or key from Atlassian.")
		}
		path = strings.Replace(path, "{}", a, 1)
	}
	u := c.base
	u.Path, u.RawPath, u.RawQuery = u.Path+path, "", r.Query.Encode()
	return u.String(), nil
}

// Do sends a request and decodes its JSON response into out, which can be
// nil. It returns Atlassian's request ID, if there is one. Reads may be
// retried. Writes are sent only once. If it's unclear whether a write
// happened, the error code is OUTCOME_UNKNOWN.
func (c *Client) Do(ctx context.Context, r Request, out any) (string, error) {
	target, err := c.buildURL(r)
	if err != nil {
		return "", err
	}
	var body []byte
	if r.Body != nil {
		if body, err = json.Marshal(r.Body); err != nil {
			return "", fmt.Errorf("encode request: %w", err)
		}
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return "", notSent()
	}
	for attempt := 1; ; attempt++ {
		id, delay, err := c.once(ctx, r, target, body, out)
		if err == nil || !r.Read || attempt == maxAttempts || delay < 0 || delay > maxRetryDelay {
			return id, err
		}
		if delay == 0 {
			delay = time.Duration(200<<attempt)*time.Millisecond + rand.N(200*time.Millisecond)
		}
		if c.sleep(ctx, delay) != nil {
			return id, err
		}
	}
}

// once makes one attempt. A negative delay means the request can't be
// retried, and zero means the default delay should be used.
func (c *Client) once(ctx context.Context, r Request, target string, body []byte, out any) (string, time.Duration, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, target, reader)
	if err != nil {
		return "", -1, errors.New("build request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "atlas-mcp-dc")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ctx.Err() != nil {
		return "", -1, notSent()
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// Don't return the original error, because it includes the URL.
		if !r.Read {
			return "", -1, unknown(0, "")
		}
		if ctx.Err() != nil {
			return "", -1, unreachable()
		}
		return "", 0, unreachable()
	}
	defer resp.Body.Close()
	id := requestID(resp.Header)
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	tooLarge := len(data) > maxResponse

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		delay, err := c.statusError(r, resp, data, id)
		return id, delay, err
	}
	fail := func(e *apperr.Error) (string, time.Duration, error) {
		if !r.Read {
			e = unknown(resp.StatusCode, id)
		}
		return id, -1, e
	}
	if readErr != nil {
		if r.Read && ctx.Err() == nil {
			return id, 0, unreachable()
		}
		return fail(unreachable())
	}
	if tooLarge {
		return fail(apperr.New(apperr.ResultTooLarge, "Atlassian's response is too large.", "Request fewer items or fields."))
	}
	if out == nil {
		return id, -1, nil
	}
	if !isJSON(resp.Header) {
		return fail(&apperr.Error{Code: apperr.AuthRequired, Message: "Atlassian didn't return JSON. This may be a login page.",
			Suggestion: "Ask the operator to check the base URL, token and single sign-on settings.", UpstreamStatus: resp.StatusCode, UpstreamRequestID: id})
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if dec.Decode(out) != nil {
		return fail(&apperr.Error{Code: apperr.Upstream, Message: "Atlassian returned JSON in an unexpected format.", UpstreamStatus: resp.StatusCode, UpstreamRequestID: id})
	}
	if _, err := dec.Token(); err != io.EOF {
		return fail(&apperr.Error{Code: apperr.Upstream, Message: "Atlassian returned extra content after its JSON.", UpstreamStatus: resp.StatusCode, UpstreamRequestID: id})
	}
	return id, -1, nil
}

func (c *Client) statusError(r Request, resp *http.Response, body []byte, id string) (time.Duration, error) {
	status := resp.StatusCode
	e := &apperr.Error{UpstreamStatus: status, UpstreamRequestID: id}
	set := func(code apperr.Code, msg, suggestion string) {
		e.Code, e.Message, e.Suggestion = code, msg, suggestion
	}
	webSudo := bytes.Contains(bytes.ToLower(body), []byte("websudo"))
	switch {
	case (status == 401 || status == 403) && webSudo:
		set(apperr.WebSudoRequired, "Atlassian requires a secure administrator session (WebSudo).",
			"This server can't start one. An administrator must make this change in Atlassian. Don't turn off WebSudo.")
	case status == 401:
		set(apperr.AuthRequired, "Atlassian didn't accept the credential, or the account needs more access.", "Ask the operator to check the token and account permissions.")
	case status == 403:
		set(apperr.PermissionDenied, "Atlassian denied access.", "Ask an administrator to check the account's permissions.")
	case status == 404:
		return -1, apperr.Hidden()
	case status == 400 || status == 422:
		set(apperr.ValidationFailed, "Atlassian rejected the request.", "Correct the input and try again.")
		e.UntrustedDetail = detail(resp.Header, body)
	case status == 409 || status == 412:
		set(apperr.Conflict, "The item changed or conflicts with another change.", "Read it again before deciding what to change.")
	case status == 429:
		set(apperr.RateLimited, "Atlassian's rate limit was reached. The request wasn't processed.", "Wait before trying again.")
		e.RetrySafe = r.Read
		delay := c.retryAfter(resp.Header)
		e.RetryAfterSeconds = int((delay + time.Second - 1) / time.Second)
		return delay, e
	case !r.Read && (status < 400 || status == 408 || status >= 500):
		return -1, unknown(status, id)
	case status < 400:
		set(apperr.AuthRequired, "Atlassian returned a redirect, which was not followed. This may be a login page.",
			"Ask the operator to check the base URL, token and single sign-on settings.")
	case status >= 500 || status == 408:
		set(apperr.Upstream, "Atlassian had a temporary problem.", "Try again later.")
		e.RetrySafe = true
		if status == 502 || status == 503 || status == 504 {
			return c.retryAfter(resp.Header), e
		}
	default:
		set(apperr.Upstream, "Atlassian couldn't complete the request.", "Ask the operator to check that this API is supported.")
	}
	return -1, e
}

// retryAfter reads Retry-After as seconds or a date. It returns zero if the
// header is missing or invalid.
func (c *Client) retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(min(n, 86400)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(t.Sub(c.now()), 0), 24*time.Hour)
	}
	return 0
}

func notSent() *apperr.Error {
	return &apperr.Error{Code: apperr.Upstream, Message: "The call was cancelled before the request was sent.", RetrySafe: true}
}

func unreachable() *apperr.Error {
	return &apperr.Error{Code: apperr.Upstream, Message: "Couldn't connect to Atlassian, or the connection was lost.",
		Suggestion: "Ask the operator to check the connection, certificates and base URL.", RetrySafe: true}
}

func unknown(status int, id string) *apperr.Error {
	return &apperr.Error{Code: apperr.OutcomeUnknown, Message: "The change may or may not have been made.",
		Suggestion: "Don't try again yet. First, read the item to check whether it changed.", UpstreamStatus: status, UpstreamRequestID: id}
}

func isJSON(h http.Header) bool {
	t, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err == nil && (t == "application/json" || strings.HasSuffix(t, "+json"))
}

// detail returns short error messages from Atlassian. Their text is untrusted.
func detail(h http.Header, body []byte) string {
	if !isJSON(h) {
		return ""
	}
	var e struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
		Message       string            `json:"message"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	parts := e.ErrorMessages
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	for _, k := range slices.Sorted(maps.Keys(e.Errors)) {
		parts = append(parts, e.Errors[k])
	}
	return Clean(strings.Join(parts, "; "), maxDetail)
}

// Clean removes control and text-direction characters, then limits the
// length. It makes text safer to display, but doesn't make it trustworthy.
func Clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < ' ' || r >= 0x7f && r < 0xa0 || r == 0x2028 || r == 0x2029:
			return ' '
		case r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2060 && r <= 0x2069 || r == 0xfeff || r == 0x061c:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func requestID(h http.Header) string {
	for _, k := range []string{"X-Request-Id", "X-Arequestid"} {
		if v := h.Get(k); idPattern.MatchString(v) {
			return v
		}
	}
	return ""
}

// Account returns the ID of the account that owns the credential. Anonymous
// or unclear responses are errors.
func Account(ctx context.Context, c *Client, server string) (string, error) {
	var id string
	if server == "confluence" {
		// The 10.2 spec doesn't list userKey or username in this response.
		// If both are missing, startup fails.
		var u struct{ UserKey, Username, Type string }
		if _, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/rest/api/user/current", Read: true}, &u); err != nil {
			return "", err
		}
		if id = u.UserKey; id == "" {
			id = u.Username
		}
		if u.Type == "anonymous" {
			id = ""
		}
	} else {
		var u struct{ Key string }
		if _, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/rest/api/2/myself", Read: true}, &u); err != nil {
			return "", err
		}
		id = u.Key
	}
	if id == "" {
		return "", errors.New("Atlassian didn't identify the account")
	}
	return id, nil
}

// HasPermission reports whether the account has any of the Jira permission
// keys. Set either issueID or projectID for a project permission, or neither
// for a global one. Missing information is an error, not a denial.
func HasPermission(ctx context.Context, c *Client, keys []string, issueID, projectID string) (bool, error) {
	q := url.Values{}
	if issueID != "" {
		q.Set("issueId", issueID)
	} else if projectID != "" {
		q.Set("projectId", projectID)
	}
	var r struct {
		Permissions map[string]struct {
			HavePermission *bool `json:"havePermission"`
		} `json:"permissions"`
	}
	if _, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/rest/api/2/mypermissions", Query: q, Read: true}, &r); err != nil {
		return false, err
	}
	missing := false
	for _, k := range keys {
		switch p := r.Permissions[k].HavePermission; {
		case p == nil:
			missing = true
		case *p:
			return true, nil
		}
	}
	if missing || len(keys) == 0 {
		return false, errors.New("the response is missing a permission")
	}
	return false, nil
}
