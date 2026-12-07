package protocol

import (
	"strings"
	"testing"
)

func TestBuildBrowserFetchScript(t *testing.T) {
	t.Run("defaults to same-origin credentials and strips restricted headers", func(t *testing.T) {
		script, err := BuildBrowserFetchScript(ReplayRequest{
			Method:      "get",
			URL:         "http://localhost:8000/api/me",
			QueryParams: map[string]string{"tab": "profile"},
			Headers: map[string]string{
				"Authorization":  "Bearer tok123",
				"sec-ch-ua":      `"Chromium"`,
				"Content-Length": "99",
			},
			Body:               `{"ignored":true}`,
			Mode:               "browser",
			IncludeCredentials: false,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(script, `"credentials":"same-origin"`) {
			t.Fatalf("expected same-origin credentials in script: %s", script)
		}
		if !strings.Contains(script, `"Authorization":"Bearer tok123"`) {
			t.Fatalf("expected Authorization header preserved: %s", script)
		}
		if strings.Contains(script, "sec-ch-ua") || strings.Contains(script, "Content-Length") {
			t.Fatalf("expected forbidden headers stripped: %s", script)
		}
		if strings.Contains(script, `"body":`) {
			t.Fatalf("expected GET body omitted: %s", script)
		}
		if !strings.Contains(script, "tab=profile") {
			t.Fatalf("expected query param in URL: %s", script)
		}
	})

	t.Run("sets credentials include and keeps body for POST when IncludeCredentials true", func(t *testing.T) {
		script, err := BuildBrowserFetchScript(ReplayRequest{
			Method:             "POST",
			URL:                "http://localhost:8000/api/order",
			Headers:            map[string]string{"Content-Type": "application/json"},
			Body:               `{"id":42}`,
			Mode:               "browser",
			IncludeCredentials: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(script, `"credentials":"include"`) {
			t.Fatalf("expected credentials include in script: %s", script)
		}
		if !strings.Contains(script, `"body":"{\"id\":42}"`) {
			t.Fatalf("expected POST body included: %s", script)
		}
	})
}
