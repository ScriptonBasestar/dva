package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestInventoryReportsPresenceWithoutPaths(t *testing.T) {
	info := inspect(func(name string) (string, error) {
		if name == "git" || name == "podman" {
			return "/private/bin/" + name, nil
		}
		return "", os.ErrNotExist
	})
	data, err := json.Marshal(info)
	if err != nil || strings.Contains(string(data), "/private") ||
		info.OS == "" || info.Arch == "" || info.CPUs < 1 ||
		len(info.Commands) != 4 || !info.Commands["git"] || !info.Commands["podman"] ||
		info.Commands["docker"] || info.Commands["colima"] {
		t.Fatalf("inventory %s, error %v", data, err)
	}
}
