package federation

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
)

const maxPayload = 128 << 10
const maxReceipt = 256 << 10
const receiptDomain = "dva-federation-receipt/v1\x00"

// Explicit wire fields signed with an Ed25519 key trusted by the receiver.
// The domain and version allow independent implementations to agree without
// trusting an unsigned receipt body or one from another protocol.
type receiptBody struct {
	Version    int    `json:"version"`
	Key        string `json:"key"`
	Generation int64  `json:"generation"`
	Outcome    string `json:"outcome"`
	Actor      string `json:"actor"`
	Payload    []byte `json:"payload"`
}

type receiptEnvelope struct {
	Body      json.RawMessage `json:"body"`
	Signature []byte          `json:"signature"`
}

func (c *Client) sign(key, actor, outcome string, generation int64, payload []byte) (string, error) {
	if !validHex(key, 64) || !validHex(actor, 32) || generation <= 0 || !terminal(outcome) || len(payload) == 0 || len(payload) > maxPayload {
		return "", errors.New("invalid federation result evidence")
	}
	body, err := json.Marshal(receiptBody{Version: 1, Key: key, Generation: generation, Outcome: outcome, Actor: actor, Payload: payload})
	if err != nil {
		return "", err
	}
	envelope, err := json.Marshal(receiptEnvelope{
		Body: body, Signature: ed25519.Sign(c.private, append([]byte(receiptDomain), body...)),
	})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(envelope)
	if len(encoded) > maxReceipt {
		return "", errors.New("federation result receipt exceeds size limit")
	}
	return encoded, nil
}

func (c *Client) verify(encoded, key, outcome string, generation int64) ([]byte, error) {
	body, err := c.verifyReceipt(encoded, key, outcome, generation)
	return body.Payload, err
}

func (c *Client) verifyReceipt(encoded, key, outcome string, generation int64) (receiptBody, error) {
	if len(encoded) == 0 || len(encoded) > maxReceipt {
		return receiptBody{}, errors.New("missing or oversized federation result receipt")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return receiptBody{}, errors.New("invalid federation receipt encoding")
	}
	var envelope receiptEnvelope
	if err := decodeStrict(data, &envelope); err != nil || len(envelope.Signature) != ed25519.SignatureSize {
		return receiptBody{}, errors.New("invalid federation receipt envelope")
	}
	message := append([]byte(receiptDomain), envelope.Body...)
	verified := false
	for _, key := range c.trusted {
		if ed25519.Verify(key, message, envelope.Signature) {
			verified = true
			break
		}
	}
	if !verified {
		return receiptBody{}, errors.New("federation result receipt has no trusted signature")
	}
	var body receiptBody
	if err := decodeStrict(envelope.Body, &body); err != nil || body.Version != 1 || body.Key != key || body.Outcome != outcome || body.Generation != generation || !validHex(body.Actor, 32) || len(body.Payload) == 0 || len(body.Payload) > maxPayload {
		return receiptBody{}, errors.New("federation result receipt does not match the requested verification")
	}
	return body, nil
}
