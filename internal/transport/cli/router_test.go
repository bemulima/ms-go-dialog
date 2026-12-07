package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAuthorizedSendContract(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != "/api/dialog/v1/message/create" {
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Authorization") != "Bearer scoped-test" || r.Header.Get("X-User-ID") != "" || r.Header.Get("X-Internal-Token") != "" {
			t.Error("caller identity was altered")
		}
		if r.Header.Get("Idempotency-Key") != "" {
			t.Error("unexpected idempotency header")
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil || strings.TrimSpace(string(raw)) != `{"dialog_id":"e4d7c76b-37e7-4379-bb2a-a1f249287805","idempotency_key":"6c5461b5-649c-4dbd-9fa3-1b3dacc57017","body":"hello"}` {
			t.Errorf("unexpected request body: %s", raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"6c5461b5-649c-4dbd-9fa3-1b3dacc57017","dialog_id":"e4d7c76b-37e7-4379-bb2a-a1f249287805"}`)
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "target.json")
	binding, err := json.Marshal(TargetBinding{GatewayURL: server.URL, Mode: "disposable", Namespace: "contract"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, binding, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVCLI_GATEWAY_URL", server.URL)
	t.Setenv("DEVCLI_TARGET_FILE", file)
	t.Setenv("DEVCLI_MODE", "disposable")
	t.Setenv("DEVCLI_NAMESPACE", "contract")
	t.Setenv("DEVCLI_ACCESS_TOKEN", "scoped-test")
	var out, diag bytes.Buffer
	args := []string{"dialog", "send", "--input=-"}
	if code := Run(context.Background(), args, strings.NewReader(`{"dialog_id":"e4d7c76b-37e7-4379-bb2a-a1f249287805","idempotency_key":"6c5461b5-649c-4dbd-9fa3-1b3dacc57017","body":"hello"}`), &out, &diag); code != 0 || hits.Load() != 1 || !json.Valid(out.Bytes()) {
		t.Fatalf("exit=%d hits=%d diagnostic=%s", code, hits.Load(), diag.String())
	}
	if strings.Contains(out.String()+diag.String(), "scoped-test") || strings.Contains(out.String(), "hidden-content") {
		t.Error("confidential data reached CLI output")
	}
	t.Setenv("DEVCLI_NAMESPACE", "unrelated")
	out.Reset()
	diag.Reset()
	if code := Run(context.Background(), args, strings.NewReader(`{"dialog_id":"e4d7c76b-37e7-4379-bb2a-a1f249287805","idempotency_key":"6c5461b5-649c-4dbd-9fa3-1b3dacc57017","body":"hello"}`), &out, &diag); code == 0 || hits.Load() != 1 {
		t.Fatal("unbound mutation reached owner")
	}
}
