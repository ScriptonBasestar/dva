package federation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("unexpected coordinator request")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &Client{endpoint: server.URL, token: "test-token", private: private, trusted: []ed25519.PublicKey{public}, http: server.Client()}
}

func inputFrom(t *testing.T, r *http.Request) coordinateRequest {
	t.Helper()
	var input coordinateRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		t.Error(err)
	}
	return input
}

func TestClaimJoinAndComplete(t *testing.T) {
	ctx := t.Context()
	key := strings.Repeat("a", 64)
	var mu sync.Mutex
	var leader string
	var receipt string
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		input := inputFrom(t, r)
		mu.Lock()
		defer mu.Unlock()
		response := coordinateResponse{State: "running", Generation: 1}
		if input.Key != key || !validHex(input.Actor, 32) {
			t.Error("invalid verification request identity")
		}
		switch input.Action {
		case "claim":
			if leader == "" {
				leader = input.Actor
			}
			response.Owner = leader == input.Actor
		case "observe":
		case "finish":
			if input.Actor != leader || input.Generation != 1 || input.Outcome != "pass" {
				t.Error("finish did not prove execution ownership")
			}
			receipt = input.Receipt
		default:
			t.Errorf("unexpected action %q", input.Action)
		}
		if receipt != "" {
			response.State, response.Owner, response.Receipt = "pass", false, receipt
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	})
	owner, err := client.Claim(ctx, key)
	if err != nil || !owner.Owner {
		t.Fatalf("claim = %+v, %v", owner, err)
	}
	joined, err := client.Claim(ctx, key)
	if err != nil || joined.Owner || joined.State != "running" {
		t.Fatalf("join = %+v, %v", joined, err)
	}
	if err := joined.Finish(ctx, "pass", []byte("evidence")); err == nil {
		t.Fatal("joiner could publish a result")
	}
	payload := []byte(`{"status":"succeeded","scope":"full"}`)
	if err := owner.Finish(ctx, "pass", payload); err != nil {
		t.Fatal(err)
	}
	if err := owner.Finish(ctx, "pass", payload); err != nil {
		t.Fatal("idempotent result publication failed", err)
	}
	observed, err := client.Observe(ctx, key)
	if err != nil || observed.Owner || observed.State != "pass" || !bytes.Equal(observed.Payload, payload) {
		t.Fatalf("observe = %+v, %v", observed, err)
	}
}

func TestReceiptRejectsUntrustedOrMismatchedEvidence(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{private: private, trusted: []ed25519.PublicKey{public}}
	key, actor := strings.Repeat("a", 64), strings.Repeat("b", 32)
	payload := bytes.Repeat([]byte{'x'}, maxPayload)
	receipt, err := client.sign(key, actor, "fail", 2, payload)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := client.verify(receipt, key, "fail", 2)
	if err != nil || !bytes.Equal(verified, payload) {
		t.Fatal("maximum-size payload did not round-trip", err)
	}
	for _, test := range []struct {
		name, key, outcome string
		generation         int64
	}{
		{"different key", strings.Repeat("c", 64), "fail", 2},
		{"different outcome", key, "pass", 2},
		{"different generation", key, "fail", 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := client.verify(receipt, test.key, test.outcome, test.generation); err == nil {
				t.Fatal("accepted mismatched receipt")
			}
		})
	}
	untrusted, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	client.trusted = []ed25519.PublicKey{untrusted}
	if _, err := client.verify(receipt, key, "fail", 2); err == nil {
		t.Fatal("accepted receipt signed by untrusted key")
	}
}

func TestRejectInvalidCoordinatorResponse(t *testing.T) {
	for _, response := range []string{
		`{"state":"pass","owner":false,"generation":1,"receipt":"unsigned"}`,
		`{"state":"running","owner":true,"generation":0}`,
		`{"state":"pending","owner":true,"generation":0}`,
		`{"state":"pass","owner":false,"generation":1,"receipt":""}`,
		`{"state":"running","owner":true,"generation":1,"other":true}`,
		`{"state":"running","owner":true,"generation":1} {}`,
	} {
		t.Run(response, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(response))
			})
			if _, err := client.Claim(t.Context(), strings.Repeat("a", 64)); err == nil {
				t.Fatal("invalid coordinator response accepted")
			}
		})
	}
}

func TestHeartbeatStopsAndReportsLossOfOwnership(t *testing.T) {
	seen := make(chan struct{})
	var once sync.Once
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		input := inputFrom(t, r)
		if input.Action == "heartbeat" {
			if input.Generation != 1 {
				t.Error("heartbeat generation changed")
			}
			once.Do(func() { close(seen) })
			_ = json.NewEncoder(w).Encode(coordinateResponse{State: "reconciling", Generation: 1})
			return
		}
		_ = json.NewEncoder(w).Encode(coordinateResponse{State: "running", Generation: 1, Owner: true})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := client.Claim(ctx, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	stop := lease.keepAlive(ctx, time.Millisecond)
	select {
	case <-seen:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_ = stop()
	_ = stop() // Repeated stop must not block.
	if err := lease.heartbeat(ctx); err == nil {
		t.Fatal("heartbeat accepted rejected ownership")
	}
}

func TestRemoteEnqueueAndNext(t *testing.T) {
	key := strings.Repeat("c", 64)
	job := Job{Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), Profile: "full", Subproject: "api", Executor: "linux-01"}
	var mu sync.Mutex
	var queue *Job
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		input := inputFrom(t, r)
		mu.Lock()
		defer mu.Unlock()
		response := coordinateResponse{State: "pending"}
		switch input.Action {
		case "enqueue":
			if input.Generation != 2 || input.Key != key || input.Job == nil || *input.Job != job {
				t.Error("directed verification request lost identity")
			}
			queue = input.Job
		case "next":
			if input.Key != key || input.Executor != job.Executor || input.Job == nil || *input.Job != job {
				t.Error("worker lookup did not identify its candidate and executor")
			}
			if queue != nil {
				response.Key, response.Job, response.Generation = key, queue, 2
			}
		default:
			t.Error("unexpected remote action")
		}
		_ = json.NewEncoder(w).Encode(response)
	})
	gotKey, gotJob, generation, err := client.Next(t.Context(), key, job)
	if err != nil || gotKey != "" || gotJob != nil || generation != 0 {
		t.Fatalf("empty queue = %s, %+v, %d, %v", gotKey, gotJob, generation, err)
	}
	if err := client.Enqueue(t.Context(), key, 2, job); err != nil {
		t.Fatal(err)
	}
	gotKey, gotJob, generation, err = client.Next(t.Context(), key, job)
	if err != nil || gotKey != key || gotJob == nil || *gotJob != job || generation != 2 {
		t.Fatalf("queued job = %s, %+v, %d, %v", gotKey, gotJob, generation, err)
	}
}

func TestRemoteNextRejectsDifferentKeyForSameJob(t *testing.T) {
	job := Job{Head: strings.Repeat("a", 40), Profile: "full", Executor: "worker"}
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(coordinateResponse{State: "pending", Key: strings.Repeat("b", 64), Generation: 1, Job: &job})
	})
	if _, _, _, err := client.Next(t.Context(), strings.Repeat("c", 64), job); err == nil {
		t.Fatal("accepted another environment's job")
	}
}

func TestRemoteNextRejectsUnsafeJob(t *testing.T) {
	for _, test := range []struct {
		name       string
		profile    string
		head       string
		worker     string
		generation int64
	}{
		{"flag injection", "--help", strings.Repeat("a", 40), "worker", 1},
		{"not full SHA", "full", "HEAD", "worker", 1},
		{"wrong executor", "full", strings.Repeat("a", 40), "other", 1},
		{"wrong candidate", "full", strings.Repeat("b", 40), "worker", 1},
		{"missing generation", "full", strings.Repeat("a", 40), "worker", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(coordinateResponse{
					State: "pending", Key: strings.Repeat("c", 64), Generation: test.generation,
					Job: &Job{Head: test.head, Profile: test.profile, Executor: test.worker},
				})
			})
			if _, _, _, err := client.Next(t.Context(), strings.Repeat("c", 64), Job{Head: strings.Repeat("a", 40), Profile: "full", Executor: "worker"}); err == nil {
				t.Fatal("unsafe remote job accepted")
			}
		})
	}
}

func TestPublicationReplaysExactEvidence(t *testing.T) {
	key := strings.Repeat("c", 64)
	var mu sync.Mutex
	var finish [][]byte
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var input coordinateRequest
		if err := decodeStrict(data, &input); err != nil {
			t.Error(err)
			return
		}
		if input.Action == "claim" {
			_ = json.NewEncoder(w).Encode(coordinateResponse{State: "running", Generation: 1, Owner: true})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		finish = append(finish, data)
		if len(finish) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(coordinateResponse{State: input.Outcome, Generation: input.Generation, Receipt: input.Receipt})
	})
	lease, err := client.Claim(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	publication, err := lease.Publication("pass", []byte("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Publish(t.Context(), key, 1, publication); err == nil {
		t.Fatal("unconfirmed publication reported success")
	}
	// Replaying the persisted bytes sends the exact signed finish request.
	if err := client.Publish(t.Context(), key, 1, publication); err != nil {
		t.Fatal(err)
	}
	// An altered actor is unsafe even when the signed receipt is unchanged.
	var tampered coordinateRequest
	if err := decodeStrict(publication, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.Actor = strings.Repeat("d", 32)
	tamperedData, err := json.Marshal(tampered)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		key        string
		generation int64
		data       []byte
	}{
		{key, 1, tamperedData},
		{key, 2, publication},
		{strings.Repeat("a", 64), 1, publication},
	} {
		if err := client.Publish(t.Context(), test.key, test.generation, test.data); err == nil {
			t.Fatal("altered publication accepted")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(finish) != 2 || !bytes.Equal(finish[0], publication) || !bytes.Equal(finish[1], publication) {
		t.Fatal("publication replay changed the request or sent invalid evidence")
	}
}

func TestReleaseUnstartedInvalidatesLocalOwnership(t *testing.T) {
	key := strings.Repeat("c", 64)
	for _, releaseGeneration := range []int64{2, 3} {
		client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			input := inputFrom(t, r)
			if input.Action == "release_unstarted" {
				if input.Generation != 1 || input.Key != key {
					t.Error("release lost claimed execution identity")
				}
				_ = json.NewEncoder(w).Encode(coordinateResponse{State: "pending", Generation: releaseGeneration})
				return
			}
			_ = json.NewEncoder(w).Encode(coordinateResponse{State: "running", Generation: 1, Owner: true})
		})
		lease, err := client.Claim(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		err = lease.ReleaseUnstarted(t.Context())
		if (err == nil) != (releaseGeneration == 2) || lease.Owner {
			t.Fatalf("release = %+v, %v", lease, err)
		}
		if _, err := lease.Publication("pass", []byte("evidence")); err == nil {
			t.Fatal("release left a usable execution right")
		}
	}
}
