package appversion

import (
	"runtime/debug"
	"testing"
)

func TestBuildInfoFallback(t *testing.T) {
	info := fromBuildInfo(&debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abc123"},
		{Key: "vcs.modified", Value: "true"},
		{Key: "vcs.time", Value: "commit time is not build time"},
	}})
	if info.GitCommit != "abc123" || !info.Modified || info.BuildTime != "unknown" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestExplicitBuildMetadataWins(t *testing.T) {
	previous := GitCommit
	GitCommit = "injected"
	t.Cleanup(func() { GitCommit = previous })
	info := fromBuildInfo(&debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "fallback"}}})
	if info.GitCommit != "injected" {
		t.Fatalf("explicit commit overwritten: %+v", info)
	}
}

func TestMissingBuildInfo(t *testing.T) {
	info := fromBuildInfo(nil)
	if info.Version != Version || info.GitCommit != GitCommit || info.Modified {
		t.Fatalf("unexpected defaults: %+v", info)
	}
}
