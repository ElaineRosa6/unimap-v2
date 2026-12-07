package engine

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestTruncateAssetBodyIsUTF8SafeAndBounded(t *testing.T) {
	body := " \n" + strings.Repeat("域", AssetBodyLimit) + "\n"
	got, truncated := truncateAssetBody(body)

	assert.LessOrEqual(t, len(got), AssetBodyLimit)
	assert.True(t, utf8.ValidString(got))
	assert.NotContains(t, got, "\n")
	assert.True(t, strings.HasPrefix(got, "域"))
	assert.True(t, truncated, "超过上限的正文必须把截断这件事说出来")
}

func TestTruncateAssetBodyKeepsShortBodyUnchanged(t *testing.T) {
	got, truncated := truncateAssetBody(" \n<html>ok</html>\t ")
	assert.Equal(t, "<html>ok</html>", got)
	assert.False(t, truncated, "没截断就不能打截断标记")
}

func TestTruncateAssetBannerIsUTF8SafeAndBounded(t *testing.T) {
	banner := " HTTP/1.1 200 OK\r\n" + strings.Repeat("头", AssetBannerLimit) + "\r\n"
	got, truncated := truncateAssetBanner(banner)

	assert.LessOrEqual(t, len(got), AssetBannerLimit)
	assert.True(t, utf8.ValidString(got))
	assert.True(t, strings.HasPrefix(got, "HTTP/1.1 200 OK\r\n"))
	assert.Contains(t, got, "\r\n", "只去掉首尾空白，中间协议原文要保留")
	assert.True(t, truncated)
}

func TestTruncateAssetBannerKeepsShortBannerUnchanged(t *testing.T) {
	got, truncated := truncateAssetBanner(" SSH-2.0-OpenSSH_9.8\r\n")
	assert.Equal(t, "SSH-2.0-OpenSSH_9.8", got)
	assert.False(t, truncated)
}
