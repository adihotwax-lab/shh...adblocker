package dashboard

import (
	"net/http/httptest"
	"strings"
	"testing"

	"shh/internal/app"
)

func TestGuardAndAPI(t *testing.T) {
	a, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(a, "1.2.3", "dir", func() []Adapter { return nil })
	call := func(method, path, host, header, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		if header != "" {
			r.Header.Set("X-Shh", header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const block = `{"domain":"foo.example","action":"block"}`
	for _, c := range []struct {
		method, path, host, header, body string
		want                             int
	}{
		{"GET", "/", Addr, "", "", 200},
		{"GET", "/api/status", Addr, "", "", 200},
		{"GET", "/api/status", "evil.example:7447", "", "", 403},
		{"POST", "/api/rule", Addr, "", block, 403},
		{"POST", "/api/rule", Addr, "1", `{"domain":"junk"}`, 400},
		{"POST", "/api/rule", Addr, "1", block, 200},
	} {
		if w := call(c.method, c.path, c.host, c.header, c.body); w.Code != c.want {
			t.Errorf("%s %s host=%s header=%q: %d, want %d", c.method, c.path, c.host, c.header, w.Code, c.want)
		}
	}
	addon := func() string {
		return call("POST", "/api/addon", Addr, "1", `{"browser":"Google Chrome"}`).Body.String()
	}
	if got := addon(); !strings.Contains(got, `"active":true`) || !strings.Contains(got, `"version":"1.2.3"`) {
		t.Errorf("add-on got %s", got)
	}
	a.SetEnabled(false, 0)
	if got := addon(); !strings.Contains(got, `"active":false`) || len(a.Status().Browsers) != 1 {
		t.Errorf("add-on got %s while blocking is off", got)
	}
	a.SetEnabled(true, 0)
	if b, _ := a.Blocks("foo.example"); !b {
		t.Error("rule from the API is not applied")
	}
}
