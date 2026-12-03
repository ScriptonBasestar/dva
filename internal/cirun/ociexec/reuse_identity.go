package ociexec

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// ReuseIdentity is measured by the same snapshot and Docker primitives as Run.
type ReuseIdentity struct {
	DockerBinary, DockerSHA256, Endpoint, DaemonID, ImageID, InputSHA256 string
	DaemonVersion, KernelVersion, Architecture                           string
}

func MeasureReuseIdentity(ctx context.Context, root string, cfg config.CIOCI) (identity ReuseIdentity, retErr error) {
	dir, err := os.MkdirTemp("", "dva-oci-reuse-")
	if err != nil {
		return identity, err
	}
	defer func() { retErr = errors.Join(retErr, os.RemoveAll(dir)) }()
	snapshot := filepath.Join(dir, "input")
	if err := os.Mkdir(snapshot, 0o700); err != nil {
		return identity, err
	}
	docker, err := newDocker(ctx, filepath.Join(dir, "docker"))
	if err != nil {
		return identity, err
	}
	daemon, err := docker.info(ctx)
	if err != nil || daemon.ID != docker.daemonID || daemon.ServerVersion == "" || daemon.KernelVersion == "" || daemon.Architecture == "" {
		return identity, errors.New("OCI daemon runtime identity is unavailable")
	}
	data, err := docker.metadata(ctx, "image", "inspect", cfg.Image)
	if err != nil {
		return identity, err
	}
	var images []imageInfo
	if err := json.Unmarshal(data, &images); err != nil || len(images) != 1 ||
		!imageIDPattern.MatchString(images[0].ID) || !imageMatches(images[0], cfg.Image) ||
		len(images[0].Config.Volumes) != 0 {
		return identity, errors.New("OCI image identity is unavailable or unsupported")
	}
	input, err := snapshotInput(root, cfg.Source, snapshot)
	if err != nil {
		return identity, err
	}
	if err := docker.sameDaemon(ctx); err != nil {
		return identity, err
	}
	return ReuseIdentity{DockerBinary: docker.binary, DockerSHA256: docker.binarySHA, Endpoint: docker.endpoint,
		DaemonID: docker.daemonID, ImageID: images[0].ID, InputSHA256: input,
		DaemonVersion: daemon.ServerVersion, KernelVersion: daemon.KernelVersion, Architecture: daemon.Architecture}, nil
}

func (identity ReuseIdentity) Matches(report *Report) bool {
	return report != nil && identity.DockerBinary == report.DockerBinary &&
		identity.DockerSHA256 == report.DockerSHA256 && identity.Endpoint == report.Endpoint &&
		identity.DaemonID == report.DaemonID && identity.ImageID == report.ImageID &&
		identity.InputSHA256 == report.InputSHA256 && identity.DaemonVersion == report.DaemonVersion &&
		identity.KernelVersion == report.KernelVersion && identity.Architecture == report.Architecture
}
