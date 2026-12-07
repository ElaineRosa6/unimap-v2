package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseArtifactsDeclareProductionInvariants(t *testing.T) {
	root := ".."
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(data)
	}
	dockerfile := read("Dockerfile")
	for _, required := range []string{"golang:1.26.11-alpine", "USER unimap:unimap", "EXPOSE 8449", "HEALTHCHECK", "unimap-cli"} {
		if !strings.Contains(dockerfile, required) {
			t.Errorf("Dockerfile is missing %q", required)
		}
	}
	compose := read("docker-compose.yml")
	for _, required := range []string{"8449:8449", "read_only: true", "/app/data", "/tmp:rw,noexec,nosuid"} {
		if !strings.Contains(compose, required) {
			t.Errorf("docker-compose.yml is missing %q", required)
		}
	}
	verification := read(filepath.Join("scripts", "verify-docker.ps1"))
	for _, required := range []string{"Wait-Healthy", "id -u", "--read-only", "engine_credentials.enc", "docker restart", "docker volume rm"} {
		if !strings.Contains(verification, required) {
			t.Errorf("Docker verifier is missing %q", required)
		}
	}
	linuxVerification := read(filepath.Join("scripts", "verify-docker.sh"))
	for _, required := range []string{"wait_healthy", "id -u", "--read-only", "engine_credentials.enc", "docker restart", "docker volume rm"} {
		if !strings.Contains(linuxVerification, required) {
			t.Errorf("Docker shell verifier is missing %q", required)
		}
	}
	license := read("LICENSE")
	if !strings.Contains(license, "Apache License") || !strings.Contains(license, "Version 2.0") {
		t.Fatal("LICENSE is not Apache-2.0 text")
	}
}
