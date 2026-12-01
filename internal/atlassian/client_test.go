package atlassian

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
)

func newTest(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL + "/ctx")
	c, err := New(Options{BaseURL: u, Token: "secret-token", Loopback: true})
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

func code(err error) apperr.Code {
	var e *apperr.Error
	errors.As(err, &e)
	if e == nil {
		return ""
	}
	return e.Code
}

var read = Request{Method: "GET", Path: "/rest/x", Read: true}

func TestAddressRules(t *testing.T) {
	for _, a := range []string{"169.254.169.254:80", "[fe80::1%25en0]:443", "[fe80::1]:443", "[::ffff:169.254.169.254]:80", "0.0.0.0:80", "[::]:80",
		"224.0.0.1:80", "100.100.100.200:80", "168.63.129.16:80", "192.0.0.192:80", "[fd00:ec2::254]:80", "name:80", ""} {
		if checkAddress(a, false) == nil {
			t.Errorf("%s was allowed", a)
		}
	}
	for _, a := range []string{"10.0.0.5:443", "192.168.1.2:443", "[fd12::1]:443", "127.0.0.1:80"} {
		if err := checkAddress(a, false); err != nil {
			t.Errorf("%s was blocked", a)
		}
	}
	if checkAddress("10.0.0.5:443", true) == nil || checkAddress("127.0.0.1:80", true) != nil {
		t.Error("loopback mode is wrong")
	}
}

func TestRedirectsNeverReceiveTheToken(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	defer other.Close()
	for _, r := range []Request{read, {Method: "POST", Path: "/rest/x"}} {
		c, _ := newTest(t, func(w http.ResponseWriter, q *http.Request) {
			http.Redirect(w, q, other.URL, http.StatusTemporaryRedirect)
		})
		_, err := c.Do(context.Background(), r, nil)
		want := apperr.AuthRequired
		if !r.Read {
			want = apperr.OutcomeUnknown
		}
		if code(err) != want || leaked {
			t.Errorf("%s: err=%v leaked=%t", r.Method, err, leaked)
		}
	}
}

func TestProxySettingsAreIgnored(t *testing.T) {
	c, _ := newTest(t, func(http.ResponseWriter, *http.Request) {})
	if c.http.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("a proxy could receive the token")
	}
}

func TestRetries(t *testing.T) {
	for name, tc := range map[string]struct {
		req    Request
		status int
		header string
		calls  int
		code   apperr.Code
	}{
		"read 503":            {read, 503, "", 3, apperr.Upstream},
		"read 429":            {read, 429, "2", 3, apperr.RateLimited},
		"read 429 long wait":  {read, 429, "60", 1, apperr.RateLimited},
		"read 500":            {read, 500, "", 1, apperr.Upstream},
		"read 400":            {read, 400, "", 1, apperr.ValidationFailed},
		"POST read 503":       {Request{Method: "POST", Path: "/rest/x", Read: true}, 503, "", 3, apperr.Upstream},
		"write 429":           {Request{Method: "POST", Path: "/rest/x"}, 429, "1", 1, apperr.RateLimited},
		"write 503":           {Request{Method: "PUT", Path: "/rest/x"}, 503, "", 1, apperr.OutcomeUnknown},
		"delete 504":          {Request{Method: "DELETE", Path: "/rest/x"}, 504, "", 1, apperr.OutcomeUnknown},
		"write 408":           {Request{Method: "POST", Path: "/rest/x"}, 408, "", 1, apperr.OutcomeUnknown},
		"write 409":           {Request{Method: "PUT", Path: "/rest/x"}, 409, "", 1, apperr.Conflict},
		"write 404 is hidden": {Request{Method: "PUT", Path: "/rest/x"}, 404, "", 1, apperr.NotFound},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c, waits := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if tc.header != "" {
					w.Header().Set("Retry-After", tc.header)
				}
				w.WriteHeader(tc.status)
			})
			_, err := c.Do(context.Background(), tc.req, nil)
			if calls != tc.calls || code(err) != tc.code || len(*waits) != tc.calls-1 {
				t.Fatalf("calls=%d code=%s waits=%v", calls, code(err), *waits)
			}
			if tc.header == "2" && (*waits)[0] != 2*time.Second {
				t.Fatalf("ignored Retry-After: %v", *waits)
			}
		})
	}
}

func TestRetryAfterDates(t *testing.T) {
	c, _ := newTest(t, nil)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	for v, want := range map[string]time.Duration{now.Add(3 * time.Second).Format(http.TimeFormat): 3 * time.Second,
		now.Add(-time.Hour).Format(http.TimeFormat): 0, "junk": 0, "-5": 0, "": 0, "999999999": 24 * time.Hour} {
		if got := c.retryAfter(http.Header{"Retry-After": {v}}); got != want {
			t.Errorf("%q: got %v, want %v", v, got, want)
		}
	}
}

func TestUnexpectedResponses(t *testing.T) {
	for name, tc := range map[string]struct {
		ctype, body string
		code        apperr.Code
	}{
		"login page": {"text/html", "<html>secret-token</html>", apperr.AuthRequired},
		"bad JSON":   {"application/json", "{", apperr.Upstream},
		"extra JSON": {"application/json", "{} {}", apperr.Upstream},
		"too large":  {"application/json", `"` + strings.Repeat("x", maxResponse) + `"`, apperr.ResultTooLarge},
	} {
		for _, isRead := range []bool{true, false} {
			c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.ctype)
				io.WriteString(w, tc.body)
			})
			var out any
			_, err := c.Do(context.Background(), Request{Method: "POST", Path: "/rest/x", Read: isRead}, &out)
			want := tc.code
			if !isRead {
				want = apperr.OutcomeUnknown
			}
			if code(err) != want || strings.Contains(err.Error(), "secret") {
				t.Errorf("%s read=%t: %v", name, isRead, err)
			}
		}
	}
}

func TestErrorsLeaveOutSecretsAndURLs(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:1")
	c, _ := New(Options{BaseURL: u, Token: "secret-token", Loopback: true})
	c.sleep = func(context.Context, time.Duration) error { return nil }
	r := read
	r.Query = url.Values{"jql": {"private"}}
	_, err := c.Do(context.Background(), r, nil)
	if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCancelledWrites(t *testing.T) {
	started := make(chan struct{})
	c, _ := newTest(t, func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	if _, err := c.Do(ctx, Request{Method: "POST", Path: "/rest/x", Body: 1}, nil); code(err) != apperr.OutcomeUnknown {
		t.Fatalf("cancelled after sending: %v", err)
	}
	if _, err := c.Do(ctx, Request{Method: "POST", Path: "/rest/x"}, nil); code(err) != apperr.Upstream {
		t.Fatalf("cancelled before sending: %v", err)
	}
}

func TestWebSudoIsReported(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"message":"WebSudo required"}`)
	})
	if _, err := c.Do(context.Background(), read, nil); code(err) != apperr.WebSudoRequired {
		t.Fatal(err)
	}
}

func TestTLSCertificatesAreChecked(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request was sent") }))
	srv.Config.ErrorLog = nil
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c, _ := New(Options{BaseURL: u, Token: "x", Loopback: true})
	c.sleep = func(context.Context, time.Duration) error { return nil }
	if _, err := c.Do(context.Background(), read, nil); err == nil {
		t.Fatal("an untrusted certificate was accepted")
	}
}

func TestCustomCertificates(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good"), filepath.Join(dir, "bad")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if os.WriteFile(good, ca, 0o600) != nil || os.WriteFile(bad, []byte("x"), 0o600) != nil {
		t.Fatal("couldn't write the test files")
	}
	u, _ := url.Parse(srv.URL)
	c, err := New(Options{BaseURL: u, Token: "x", CAFile: good, Loopback: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), read, nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{bad, filepath.Join(dir, "missing")} {
		if _, err := New(Options{BaseURL: u, CAFile: f}); err == nil {
			t.Errorf("accepted %s", filepath.Base(f))
		}
	}
}

func TestInvalidTemplatesAreRejected(t *testing.T) {
	c, _ := newTest(t, func(http.ResponseWriter, *http.Request) { t.Error("request was sent") })
	for _, r := range []Request{{Path: "/other"}, {Path: "/rest/{}"}, {Path: "/rest/x", Args: []string{"a"}}, {Path: "https://x.example/rest/"}} {
		if _, err := c.Do(context.Background(), r, nil); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestErrorDetailIsShortAndClean(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "bad id\t")
		w.WriteHeader(400)
		io.WriteString(w, `{"message":"m","errorMessages":["a\nb"],"errors":{"z":"2","y":"1"}}`)
	})
	_, err := c.Do(context.Background(), read, nil)
	var e *apperr.Error
	if !errors.As(err, &e) || e.UntrustedDetail != "a b; m; 1; 2" || e.UpstreamRequestID != "" {
		t.Fatalf("unexpected error: %+v", e)
	}
}

func FuzzPathValues(f *testing.F) {
	for _, s := range []string{"ABC-1", "..", ".", "a/b", "%2e%2e", "a?b", "a#b", "\\", "é", "", "a\x00", "~user", "{}"} {
		f.Add(s)
	}
	base, _ := url.Parse("https://h.example/ctx")
	c := &Client{base: *base}
	f.Fuzz(func(t *testing.T, s string) {
		raw, err := c.buildURL(Request{Path: "/rest/a/{}/b", Args: []string{s}})
		if err != nil {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host != "h.example" || u.RawQuery != "" || u.Fragment != "" ||
			u.Path != "/ctx/rest/a/"+s+"/b" || u.JoinPath().Path != u.Path {
			t.Fatalf("%q changed the URL: %s", s, raw)
		}
	})
}

func FuzzClean(f *testing.F) {
	f.Add("a\u202eb\nc\x00", 3)
	f.Fuzz(func(t *testing.T, s string, n int) {
		if n < 0 || n > 1000 {
			return
		}
		out := Clean(s, n)
		if len([]rune(out)) > n+1 {
			t.Fatal("too long")
		}
		for _, r := range out {
			if unicode.IsControl(r) || r >= 0x202a && r <= 0x202e {
				t.Fatalf("kept %U", r)
			}
		}
	})
}
