package ha_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dowhaus/gofig/internal/hasync/ha"
)

func TestCallService(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotBody = nil
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	c, err := ha.NewClient(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	if err := c.CallService(context.Background(), "input_text", "set_value", map[string]any{"entity_id": "input_text.x", "value": "1"}); err != nil {
		t.Fatalf("CallService() = %v", err)
	}
	if gotPath != "/api/services/input_text/set_value" || gotAuth != "Bearer tok" || gotBody["entity_id"] != "input_text.x" {
		t.Fatalf("path=%q auth=%q body=%v", gotPath, gotAuth, gotBody)
	}

	// nil data sends an empty JSON object.
	if err := c.CallService(context.Background(), "automation", "reload", nil); err != nil {
		t.Fatalf("CallService(nil) = %v", err)
	}
	if gotPath != "/api/services/automation/reload" || len(gotBody) != 0 {
		t.Fatalf("path=%q body=%v", gotPath, gotBody)
	}
}
