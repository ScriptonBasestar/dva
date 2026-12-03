package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/cirun/ociexec"
	"github.com/ScriptonBasestar/dva/internal/config"
)

var measureOCIReuseIdentity = ociexec.MeasureReuseIdentity

func ociReuseFor(ctx context.Context, root string, step config.CIStep) (reusePlan, error) {
	identity, err := measureOCIReuseIdentity(ctx, root, *step.OCI)
	if err != nil {
		return reusePlan{}, err
	}
	engine, err := os.Executable()
	if err != nil {
		return reusePlan{}, err
	}
	engine, err = filepath.EvalSymlinks(engine)
	if err != nil {
		return reusePlan{}, err
	}
	engineHash, err := hashPath(engine)
	if err != nil {
		return reusePlan{}, err
	}
	body, err := json.Marshal(struct {
		Config                config.CIOCI
		Identity              ociexec.ReuseIdentity
		Name, Engine, Timeout string
	}{*step.OCI, identity, step.Name, engineHash, step.Timeout})
	if err != nil {
		return reusePlan{}, err
	}
	sum := sha256.Sum256(body)
	key := hex.EncodeToString(sum[:])
	common, err := gitCommonDirectory(ctx, root)
	if err != nil {
		return reusePlan{}, fmt.Errorf("OCI reuse repository: %w", err)
	}
	return reusePlan{key: key, cache: filepath.Join(common, "dva-ci-cache", "v3", "oci", key+".json"),
		stepName: step.Name, oci: &identity}, nil
}
