package federation

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// S3Store uses the operator's AWS CLI v2 credential chain. The policy loader
// must also check that the executable resolves outside the checkout.
type S3Store struct {
	AWSCLI   string `json:"aws_cli"`
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
}

var bucketName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])$`)

func (s S3Store) Validate() error {
	if !filepath.IsAbs(s.AWSCLI) || filepath.Clean(s.AWSCLI) != s.AWSCLI {
		return errors.New("S3 receipts require an absolute AWS CLI path")
	}
	info, err := os.Stat(s.AWSCLI)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New("S3 receipts require an executable AWS CLI")
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(s.Endpoint, "#") ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return errors.New("S3 receipts require an HTTPS endpoint without credentials or a path")
	}
	if len(s.Bucket) < 3 || len(s.Bucket) > 63 || !bucketName.MatchString(s.Bucket) ||
		strings.Contains(s.Bucket, "..") || net.ParseIP(s.Bucket) != nil {
		return errors.New("invalid S3 receipt bucket")
	}
	return nil
}

// Keep the signed envelope in memory and reject excess output, even when
// the CLI exits successfully. A truncated envelope must never be accepted.
type receiptOutput struct{ buffer bytes.Buffer }

func (b *receiptOutput) Write(p []byte) (int, error) {
	if len(p) > maxReceipt-b.buffer.Len() {
		return 0, errors.New("oversized S3 receipt output")
	}
	return b.buffer.Write(p)
}

func (s S3Store) Get(ctx context.Context, key string) (string, error) {
	return s.transfer(ctx, key, "")
}

func (s S3Store) Put(ctx context.Context, key, encoded string) error {
	if len(encoded) == 0 || len(encoded) > maxReceipt {
		return errors.New("empty or oversized S3 receipt")
	}
	_, err := s.transfer(ctx, key, encoded)
	return err
}

func (s S3Store) transfer(ctx context.Context, key, encoded string) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if !validHex(key, 64) {
		return "", errors.New("invalid S3 receipt key")
	}
	object := "s3://" + s.Bucket + "/dva/receipts/v1/" + key
	src, dst := object, "-"
	if encoded != "" {
		src, dst = dst, src
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.AWSCLI, "s3", "cp", src, dst,
		"--endpoint-url", s.Endpoint, "--only-show-errors", "--no-cli-pager", "--no-cli-auto-prompt")
	cmd.Dir = filepath.Dir(s.AWSCLI)
	cmd.WaitDelay = 250 * time.Millisecond
	if encoded != "" {
		cmd.Stdin = strings.NewReader(encoded)
	}
	var output receiptOutput
	cmd.Stdout = &output
	// CLI diagnostics can contain private storage configuration. Never forward them.
	if err := cmd.Run(); err != nil {
		return "", errors.New("S3 receipt transfer failed")
	}
	if encoded == "" && output.buffer.Len() == 0 {
		return "", errors.New("empty S3 receipt")
	}
	return output.buffer.String(), nil
}
