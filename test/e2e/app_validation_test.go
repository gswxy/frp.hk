package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHTTPAppDomainValidation(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")
	addr, stop := httpHello(t)
	defer stop()
	deviceID := env.enrollClient("web")
	created := env.createApp(deviceID, "site", "http", addr, map[string]any{"domains": []string{"Blog.Example.Test."}})
	id := appID(created["app"].(map[string]any))
	env.waitAppAccessible(id, 10*time.Second)
	path := "/api/apps/" + id

	checkSite := func(host string) float64 {
		t.Helper()
		overview := env.mustAPI("GET", "/api/overview", nil, 200)
		device := overview["devices"].([]any)[0].(map[string]any)
		apps := overview["apps"].([]any)
		if device["online"] != true || len(apps) != 1 {
			t.Fatalf("unexpected overview: %v", overview)
		}
		domains := apps[0].(map[string]any)["domains"].([]any)
		if len(domains) != 1 || domains[0] != host {
			t.Fatalf("domains = %v, want [%s]", domains, host)
		}
		req, err := http.NewRequest("GET", "http://"+env.httpVhost+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := env.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "hello from "+host) {
			t.Fatalf("request for %s: %s, %q, %v", host, resp.Status, body, err)
		}
		return device["config_version"].(float64)
	}

	version := checkSite("blog.example.test")
	for _, bad := range []string{"localhost", "bad domain", "invalid.example.test.."} {
		domains := []string{"other.example.test", bad}
		for endpoint, payload := range map[string]map[string]any{
			"/api/apps": {"device_id": deviceID, "name": "other", "kind": "http", "local_addr": addr, "domains": domains},
			path:        {"domains": domains},
		} {
			out := env.mustAPI("POST", endpoint, payload, 400)
			if out["error"].(map[string]any)["code"] != "config.invalid" {
				t.Fatalf("unexpected error for %s %q: %v", endpoint, bad, out)
			}
		}
	}
	if got := checkSite("blog.example.test"); got != version {
		t.Fatalf("rejected domain edits changed config version from %v to %v", version, got)
	}
	env.mustAPI("POST", path, map[string]any{"domains": []string{"App.Localhost."}}, 200)
	if got := checkSite("app.localhost"); got != version+1 {
		t.Fatalf("valid edit produced config version %v, want %v", got, version+1)
	}
	for _, v := range []int{20, 0} {
		env.mustAPI("POST", path, map[string]any{"health": v > 0, "max_mbps": v}, 200)
		view := env.mustAPI("GET", "/api/overview", nil, 200)["apps"].([]any)[0].(map[string]any)
		if view["health"] != (v > 0) || view["max_mbps"] != float64(v) {
			t.Fatal("application settings did not round trip")
		}
	}
}
