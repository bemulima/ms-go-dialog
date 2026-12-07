package mentor

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/google/uuid"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type educationRoundTrip func(*http.Request) (*http.Response, error)

func (f educationRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMentorEducationOwnerClientExactBoundedWire(t *testing.T) {
	actor, mentor, source, membership := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	token := strings.Repeat("d", 40)
	valid := map[string]any{"schema": "mentor.dialog-access.v1", "kind": "ASSIGNMENT", "id": source, "actor_id": actor, "mentor_id": mentor, "student_id": actor, "revision": 3, "membership_id": membership, "history_from_revision": 3, "authors": []any{map[string]any{"user_id": actor, "membership_id": membership}}}
	raw, _ := json.Marshal(valid)
	for _, test := range []struct {
		name, body string
		status     int
		headers    func(http.Header)
		deny       bool
	}{
		{"valid", string(raw), 200, nil, false}, {"duplicate", strings.Replace(string(raw), `"revision":3`, `"revision":3,"revision":3`, 1), 200, nil, true}, {"wrong actor", strings.Replace(string(raw), actor.String(), uuid.New().String(), 1), 200, nil, true},
		{"null authors", strings.Replace(string(raw), `"authors":[{"membership_id":"`+membership.String()+`","user_id":"`+actor.String()+`"}]`, `"authors":null`, 1), 200, nil, true},
		{"fraction", strings.Replace(string(raw), `"revision":3`, `"revision":3.0`, 1), 200, nil, true}, {"large", strings.Repeat(" ", 8193), 200, nil, true},
		{"cache duplicate", string(raw), 200, func(h http.Header) { h.Add("Cache-Control", "no-store") }, true},
		{"private denial", "", 403, nil, true}, {"redirect", "", 302, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, err := New(Config{Origin: "https://mentor.invalid", Token: token})
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			c.http.Transport = educationRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://mentor.invalid"+AccessPath || r.Method != "POST" || r.Header.Get("X-Mentor-Dialog-Token") != token || r.Header.Get("Authorization") != "" {
					t.Fatal("wrong purpose transport")
				}
				var request map[string]json.RawMessage
				if json.NewDecoder(r.Body).Decode(&request) != nil || len(request) != 5 || string(request["author_ids"]) == "null" {
					t.Fatal("wrong request")
				}
				h := http.Header{"Content-Type": []string{"application/json"}, "Cache-Control": []string{"no-store"}}
				if test.headers != nil {
					test.headers(h)
				}
				return &http.Response{StatusCode: test.status, Header: h, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			proof, err := c.ReadAccess(context.Background(), domain.MentorAssignment, source, actor, []uuid.UUID{actor})
			if test.deny && err == nil {
				t.Fatalf("invalid owner accepted: %+v", proof)
			}
			if !test.deny && (err != nil || proof.Authors[actor] != membership) {
				t.Fatalf("valid owner=%+v %v", proof, err)
			}
			if calls != 1 {
				t.Fatal("retry/fallback")
			}
			if test.status == 403 && !errors.Is(err, domain.ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
	for _, origin := range []string{"http://mentor.invalid", "https://mentor.invalid/path", "https://user@mentor.invalid", "https://mentor.invalid?x=1"} {
		if _, err := New(Config{Origin: origin, Token: token}); err == nil {
			t.Fatal("unsafe origin", origin)
		}
	}
}

type accessResponseBody struct {
	read  func([]byte) (int, error)
	close func() error
}

func (b accessResponseBody) Read(p []byte) (int, error) { return b.read(p) }
func (b accessResponseBody) Close() error               { return b.close() }

func clientWithResponse(t *testing.T, status int, body io.ReadCloser) *Client {
	t.Helper()
	c, err := New(Config{Origin: "https://mentor.invalid", Token: strings.Repeat("d", 40)})
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = educationRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header: http.Header{
				"Content-Type":  []string{"application/json"},
				"Cache-Control": []string{"no-store"},
			},
			Body: body,
		}, nil
	})
	return c
}

func TestReadAccessCloseFailurePreservesOwnerDecision(t *testing.T) {
	source, actor := uuid.New(), uuid.New()
	valid, err := json.Marshal(map[string]any{
		"schema": "mentor.dialog-access.v1", "kind": domain.MentorCohort,
		"id": source, "actor_id": actor, "mentor_id": uuid.New(), "student_id": "",
		"revision": 1, "membership_id": uuid.New(), "history_from_revision": 1, "authors": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	closeFailed := errors.New("test body close failed")
	for _, tc := range []struct {
		name     string
		status   int
		data     string
		closeErr error
		want     error
	}{
		{"valid proof", http.StatusOK, string(valid), nil, nil},
		{"valid proof but close failed", http.StatusOK, string(valid), closeFailed, domain.ErrDependencyUnavailable},
		{"invalid proof", http.StatusOK, "{}", closeFailed, domain.ErrDependencyUnavailable},
		{"forbidden", http.StatusForbidden, "", closeFailed, domain.ErrForbidden},
		{"not found", http.StatusNotFound, "", closeFailed, domain.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			body := accessResponseBody{read: strings.NewReader(tc.data).Read, close: func() error {
				calls.Add(1)
				return tc.closeErr
			}}
			proof, err := clientWithResponse(t, tc.status, body).ReadAccess(context.Background(), domain.MentorCohort, source, actor, nil)
			if !errors.Is(err, tc.want) || calls.Load() != 1 {
				t.Fatalf("read error = %v, proof = %+v, close calls = %d", err, proof, calls.Load())
			}
			if tc.want != nil && !reflect.ValueOf(proof).IsZero() {
				t.Fatal("owner proof escaped a failed request")
			}
			if tc.want == nil && (proof.SourceID != source || proof.ActorID != actor) {
				t.Fatal("successful owner proof missing")
			}
		})
	}
}

func TestReadAccessCancellationUnblocksReadAndClosesOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closed := make(chan struct{})
	var calls atomic.Int32
	interrupted := false
	body := accessResponseBody{
		read: func([]byte) (int, error) {
			cancel()
			select {
			case <-closed:
				interrupted = true
			case <-time.After(3 * time.Second):
			}
			return 0, io.ErrClosedPipe
		},
		close: func() error {
			if calls.Add(1) == 1 {
				close(closed)
			}
			return nil
		},
	}
	_, err := clientWithResponse(t, http.StatusOK, body).ReadAccess(ctx, domain.MentorCohort, uuid.New(), uuid.New(), nil)
	if !errors.Is(err, domain.ErrDependencyUnavailable) || !interrupted || calls.Load() != 1 {
		t.Fatalf("read error = %v, interrupted = %t, close calls = %d", err, interrupted, calls.Load())
	}
}
