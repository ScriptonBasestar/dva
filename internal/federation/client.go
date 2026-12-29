// Package federation joins equivalent CI executions through an authenticated
// verification coordinator. It rejects results that lack trusted evidence.
package federation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

type Client struct {
	Repository  string
	Environment string
	Policy      string
	Target      string

	store    *S3Store
	endpoint string
	token    string
	private  ed25519.PrivateKey
	trusted  []ed25519.PublicKey
	http     *http.Client
}

// Lease describes one observation of the shared verification. Only the owner
// may execute the verification and publish a result. A terminal observation
// includes the verified signed evidence payload.
type Lease struct {
	Owner      bool
	State      string
	Generation int64
	Payload    []byte

	client *Client
	key    string
	actor  string
}

type coordinateRequest struct {
	Action     string `json:"action"`
	Key        string `json:"key,omitempty"`
	Actor      string `json:"actor"`
	Generation int64  `json:"generation,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	Receipt    string `json:"receipt,omitempty"`
	Job        *Job   `json:"job,omitempty"`
	Executor   string `json:"executor,omitempty"`
}

type coordinateResponse struct {
	State      string `json:"state"`
	Owner      bool   `json:"owner"`
	Generation int64  `json:"generation"`
	Receipt    string `json:"receipt"`
	Key        string `json:"key,omitempty"`
	Job        *Job   `json:"job,omitempty"`
}

// Job names a verification in the client policy's repository. Remote workers
// resolve the candidate and profile locally before recomputing its key.
type Job struct {
	Head       string `json:"head"`
	Base       string `json:"base,omitempty"`
	Profile    string `json:"profile"`
	Subproject string `json:"subproject,omitempty"`
	Executor   string `json:"executor"`
}

var jobName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func (j Job) valid() bool {
	return (validHex(j.Head, 40) || validHex(j.Head, 64)) &&
		(j.Base == "" || validHex(j.Base, len(j.Head))) &&
		jobName.MatchString(j.Profile) &&
		(j.Subproject == "" || jobName.MatchString(j.Subproject)) &&
		jobName.MatchString(j.Executor)
}

func validHex(value string, size int) bool {
	if len(value) != size {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func terminal(state string) bool { return state == "pass" || state == "fail" }

func (c *Client) call(ctx context.Context, input coordinateRequest) (coordinateResponse, error) {
	var response coordinateResponse
	if c.IsStore() {
		return response, errors.New("S3 receipt storage does not support coordinator operations")
	}
	if !validHex(input.Actor, 32) || !validHex(input.Key, 64) {
		return response, errors.New("invalid federation verification key or actor")
	}
	data, err := json.Marshal(input)
	if err != nil {
		return response, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(data))
	if err != nil {
		return response, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	result, err := c.http.Do(request)
	if err != nil {
		return response, fmt.Errorf("federation coordinator request: %w", err)
	}

	if result.StatusCode != http.StatusOK {
		return response, errors.Join(fmt.Errorf("federation coordinator returned HTTP %d", result.StatusCode), result.Body.Close())
	}
	const maxResponse = 512 << 10
	data, err = io.ReadAll(io.LimitReader(result.Body, maxResponse+1))
	err = errors.Join(err, result.Body.Close())
	if err != nil {
		return response, err
	}
	if len(data) > maxResponse || decodeStrict(data, &response) != nil {
		return response, errors.New("invalid federation coordinator response")
	}
	if err := validateResponse(response); err != nil {
		return response, err
	}
	if input.Action != "next" && (response.Key != "" || response.Job != nil) {
		return response, errors.New("unexpected federation job metadata")
	}
	return response, nil
}

func validateResponse(response coordinateResponse) error {
	switch response.State {
	case "pending":
		if !response.Owner && response.Generation >= 0 && response.Receipt == "" {
			return nil
		}
	case "running", "reconciling":
		if response.Generation > 0 && response.Receipt == "" {
			return nil
		}
	case "pass", "fail":
		if !response.Owner && response.Generation > 0 && response.Receipt != "" {
			return nil
		}
	}
	return errors.New("invalid federation coordinator state")
}

// Claim atomically requests ownership of the verification, or joins the
// execution already in progress. The receiver must execute only when Owner
// is true. Coordinator failures are returned to the caller to defer execution.
func (c *Client) Claim(ctx context.Context, key string) (*Lease, error) {
	return c.query(ctx, key, "claim")
}

// Observe checks the state without acquiring execution ownership.
func (c *Client) Observe(ctx context.Context, key string) (*Lease, error) {
	return c.query(ctx, key, "observe")
}

func newActor() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]), nil
}

// Enqueue records a directed job without claiming execution ownership. A
// successful submission means the coordinator accepted the request or returned
// an existing shared verification, not that the verification succeeded.
func (c *Client) Enqueue(ctx context.Context, key string, generation int64, job Job) error {
	if generation < 0 || !job.valid() {
		return errors.New("invalid federation remote job")
	}
	actor, err := newActor()
	if err != nil {
		return err
	}
	response, err := c.call(ctx, coordinateRequest{Action: "enqueue", Key: key, Actor: actor, Generation: generation, Job: &job})
	if err != nil {
		return err
	}
	if response.Owner {
		return errors.New("unexpected federation enqueue ownership")
	}
	if terminal(response.State) {
		_, err = c.verify(response.Receipt, key, response.State, response.Generation)
	}
	return err
}

// Next returns a pending directed job matching the local candidate and profile
// without acquiring ownership. The executor rederives the verification key
// locally before claiming. An empty key and nil job means no matching job.
func (c *Client) Next(ctx context.Context, key string, filter Job) (string, *Job, int64, error) {
	if !filter.valid() {
		return "", nil, 0, errors.New("invalid federation job filter")
	}
	actor, err := newActor()
	if err != nil {
		return "", nil, 0, err
	}
	response, err := c.call(ctx, coordinateRequest{Action: "next", Key: key, Actor: actor, Executor: filter.Executor, Job: &filter})
	if err != nil {
		return "", nil, 0, err
	}
	if response.State != "pending" || response.Owner {
		return "", nil, 0, errors.New("invalid federation next response state")
	}
	if response.Key == "" && response.Job == nil && response.Generation == 0 {
		return "", nil, 0, nil
	}
	if response.Key != key || response.Job == nil || *response.Job != filter || response.Generation <= 0 {
		return "", nil, 0, errors.New("invalid federation next response job")
	}
	return response.Key, response.Job, response.Generation, nil
}

func (c *Client) query(ctx context.Context, key, action string) (*Lease, error) {
	actor, err := newActor()
	if err != nil {
		return nil, err
	}
	response, err := c.call(ctx, coordinateRequest{Action: action, Key: key, Actor: actor})
	if err != nil {
		return nil, err
	}
	lease := &Lease{
		Owner: response.Owner, State: response.State, Generation: response.Generation,
		client: c, key: key, actor: actor,
	}
	if lease.Owner && (action != "claim" || lease.State != "running") {
		return nil, errors.New("unexpected federation execution ownership")
	}
	if terminal(response.State) {
		lease.Payload, err = c.verify(response.Receipt, key, response.State, response.Generation)
		if err != nil {
			return nil, err
		}
	}
	return lease, nil
}

// KeepAlive sends heartbeats until ctx ends or its returned stop function is
// called. Stop waits for the heartbeat goroutine and returns any coordinator
// failure. It is safe to call repeatedly. The execution remains owned on
// heartbeat failure until the coordinator confirms a terminal result or stop.
func (l *Lease) KeepAlive(ctx context.Context) func() error {
	return l.keepAlive(ctx, 10*time.Second)
}

func (l *Lease) keepAlive(ctx context.Context, interval time.Duration) func() error {
	if !l.Owner || l.State != "running" {
		return func() error { return errors.New("federation heartbeat requires execution ownership") }
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var heartbeatErr error
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				err := l.heartbeat(ctx)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					heartbeatErr = err
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() error {
		once.Do(cancel)
		<-done
		return heartbeatErr
	}
}

func (l *Lease) heartbeat(ctx context.Context) error {
	response, err := l.client.call(ctx, coordinateRequest{Action: "heartbeat", Key: l.key, Actor: l.actor, Generation: l.Generation})
	if err != nil {
		return err
	}
	if !response.Owner || response.State != "running" || response.Generation != l.Generation {
		return errors.New("coordinator did not confirm federation execution ownership")
	}
	return nil
}

// ReleaseUnstarted relinquishes the execution slot when the caller can prove
// that no verification step or process started. The caller must stop its
// heartbeat first and must never execute any workload after calling release.
func (l *Lease) ReleaseUnstarted(ctx context.Context) error {
	if !l.Owner || l.State != "running" {
		return errors.New("federation release requires execution ownership")
	}
	// A lost response cannot prove the release failed. Invalidate the local
	// execution right before sending the request and fail closed on ambiguity.
	l.Owner = false
	response, err := l.client.call(ctx, coordinateRequest{Action: "release_unstarted", Key: l.key, Actor: l.actor, Generation: l.Generation})
	if err != nil {
		return err
	}
	if response.Owner || response.State != "pending" || response.Generation != l.Generation+1 {
		return errors.New("coordinator did not confirm federation release")
	}
	l.State, l.Generation = response.State, response.Generation
	return nil
}

// Publication prepares a signed, replayable finish request. The caller can
// persist these bytes before attempting delivery, so a response lost during
// publication can be retried with the same actor, generation and receipt.
func (l *Lease) Publication(outcome string, payload []byte) ([]byte, error) {
	if !l.Owner || l.State != "running" {
		return nil, errors.New("federation result publication requires execution ownership")
	}
	receipt, err := l.client.sign(l.key, l.actor, outcome, l.Generation, payload)
	if err != nil {
		return nil, err
	}
	return json.Marshal(coordinateRequest{
		Action: "finish", Key: l.key, Actor: l.actor, Generation: l.Generation,
		Outcome: outcome, Receipt: receipt,
	})
}

// Publish verifies a stored signed finish request before sending it. The caller
// supplies the expected key and generation from its local execution record.
// Success means the coordinator confirmed that exact signed terminal result.
func (c *Client) Publish(ctx context.Context, key string, generation int64, data []byte) error {
	var input coordinateRequest
	if len(data) == 0 || len(data) > 512<<10 || decodeStrict(data, &input) != nil || input.Action != "finish" || input.Key != key || input.Generation != generation || !validHex(key, 64) || generation <= 0 || !validHex(input.Actor, 32) || !terminal(input.Outcome) || input.Job != nil || input.Executor != "" {
		return errors.New("invalid stored federation publication")
	}
	canonical, err := json.Marshal(input)
	if err != nil || !bytes.Equal(canonical, data) {
		return errors.New("stored federation publication was modified")
	}
	body, err := c.verifyReceipt(input.Receipt, key, input.Outcome, generation)
	if err != nil {
		return err
	}
	if body.Actor != input.Actor {
		return errors.New("stored federation publication actor does not match signed receipt")
	}
	response, err := c.call(ctx, input)
	if err != nil {
		return err
	}
	if response.State != input.Outcome || response.Generation != generation || response.Receipt != input.Receipt {
		return errors.New("coordinator did not confirm the submitted federation result")
	}
	return nil
}

// Finish prepares and submits a signed terminal outcome. Repeating a Finish
// with the same payload and outcome produces the same signed request.
func (l *Lease) Finish(ctx context.Context, outcome string, payload []byte) error {
	data, err := l.Publication(outcome, payload)
	if err != nil {
		return err
	}
	return l.client.Publish(ctx, l.key, l.Generation, data)
}
