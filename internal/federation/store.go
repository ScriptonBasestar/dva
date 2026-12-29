package federation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// LoadStore binds an S3 receipt policy to a checkout. A reader needs only the
// trusted public keys. A publisher must also trust its own signing key.
func LoadStore(path, root string) (*Client, error) {
	var p struct {
		Policy
		S3 *S3Store `json:"s3"`
		// Shadow the coordinator fields to reject even explicit null values.
		Endpoint  json.RawMessage `json:"endpoint"`
		TokenFile json.RawMessage `json:"token_file"`
	}
	top, origin, err := readPolicy(path, root, &p)
	if err != nil {
		return nil, err
	}
	if p.S3 == nil || p.Endpoint != nil || p.TokenFile != nil {
		return nil, errors.New("S3 receipt policy requires s3 and forbids coordinator fields")
	}
	if err := p.validateIdentity(origin); err != nil {
		return nil, err
	}
	if err := p.S3.Validate(); err != nil {
		return nil, err
	}
	cli, err := outsideCheckout(p.S3.AWSCLI, top)
	if err != nil {
		return nil, err
	}
	p.S3.AWSCLI = cli
	client, err := p.loadKeys(top, true)
	if err != nil {
		return nil, err
	}
	client.store = p.S3
	return client, nil
}

func (c *Client) IsStore() bool { return c.store != nil }

func (c *Client) CanPublish() bool { return c.IsStore() && c.private != nil }

// A coordinator receipt and a stored receipt must never authorize each other,
// even when the operator uses the same key pair and verification inputs.
func storeSigningKey(key string) string {
	digest := sha256.Sum256([]byte("dva-s3-receipt/v1\x00" + key))
	return hex.EncodeToString(digest[:])
}

// ReadStore returns only trusted successful evidence for the requested key.
func (c *Client) ReadStore(ctx context.Context, key string) ([]byte, error) {
	if !c.IsStore() || !validHex(key, 64) {
		return nil, errors.New("invalid S3 receipt client or verification key")
	}
	encoded, err := c.store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	return c.verify(encoded, storeSigningKey(key), "pass", 1)
}

// WriteStore publishes a successful verification without acquiring a lease.
func (c *Client) WriteStore(ctx context.Context, key string, payload []byte) error {
	if !c.CanPublish() || !validHex(key, 64) {
		return errors.New("S3 receipt publication requires a signer and valid verification key")
	}
	actor, err := newActor()
	if err != nil {
		return err
	}
	encoded, err := c.sign(storeSigningKey(key), actor, "pass", 1, payload)
	if err != nil {
		return err
	}
	return c.store.Put(ctx, key, encoded)
}
