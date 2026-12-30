//go:build !darwin && !linux

package resourceadmission

import "os"

// No live sampler on this platform. Keep portable fixture support rooted.
type markerDir struct {
	*os.File
	root *os.Root
}

func (d *markerDir) Close() error { _ = d.root.Close(); return d.File.Close() }
func openMarkerDir(path string) (*markerDir, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &markerDir{f, root}, nil
}
func regularMarker(d *markerDir, name string) bool {
	fi, err := d.root.Lstat(name)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == 0
}
