// Package snapshot 把一次工具调用的原始结果落成不可变快照：
//
//	<dir>/snapshots/<tool>-<UTC时间戳>-<随机后缀>/raw.json
//	<dir>/snapshots/<tool>-<UTC时间戳>-<随机后缀>/manifest.json
//
// 为什么服务端要做这件事：调用方（模型或人）从协议信封里手工抠 JSON 再写盘，
// 中间那次序列化就再也证明不了"落盘的就是技能返回的原样"。raw.json 写的是
// 技能返回值的逐字节 JSON，manifest.json 记它的 sha256，两者一起才可复核。
package snapshot

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// manifestVersion 变更时说明 manifest 结构改了，读旧快照的人据此判断字段可不可信。
const manifestVersion = "1"

// Manifest 是 manifest.json 的内容。
type Manifest struct {
	Tool         string          `json:"tool"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	RawFile      string          `json:"raw_file"`
	RawSHA256    string          `json:"raw_sha256"`
	RawBytes     int             `json:"raw_bytes"`
	Version      string          `json:"manifest_version"`
	ManifestPath string          `json:"-"`
}

// Record 是一次落盘的结果，供调用方回填到响应里。
//
// 路径一律给绝对路径：相对路径在不同工作目录下会指向不同文件，
// 而快照的意义恰恰是"以后还能找到同一份字节"。
type Record struct {
	Directory    string `json:"directory"`
	RawPath      string `json:"raw_path"`
	ManifestPath string `json:"manifest_path"`
	RawSHA256    string `json:"raw_sha256"`
	RawBytes     int    `json:"raw_bytes"`
}

// Write 把 result 编码后的 JSON 写进 dir 下的新目录。
//
// dir 为空时返回错误：没有落盘位置就该显式失败，而不是悄悄写到临时目录里，
// 让人以为证据还在。tool 为空同理——没有工具名的快照无法复核是谁的结果。
func Write(dir, tool string, args map[string]any, result any) (*Record, error) {
	if dir == "" {
		return nil, fmt.Errorf("snapshot: persistence directory is empty")
	}
	if tool == "" {
		return nil, fmt.Errorf("snapshot: tool name is empty")
	}

	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("snapshot: encode result: %w", err)
	}
	digest := sha256.Sum256(raw)

	created := time.Now().UTC()
	sub := fmt.Sprintf("%s-%s-%s", sanitize(tool), created.Format("20060102T150405Z"), randomSuffix(4))
	dirAbs, err := filepath.Abs(filepath.Join(dir, "snapshots", sub))
	if err != nil {
		return nil, fmt.Errorf("snapshot: resolve path: %w", err)
	}
	if err = os.MkdirAll(dirAbs, 0o700); err != nil {
		return nil, fmt.Errorf("snapshot: create %s: %w", dirAbs, err)
	}

	rawPath := filepath.Join(dirAbs, "raw.json")
	if err = os.WriteFile(rawPath, raw, 0o600); err != nil {
		return nil, fmt.Errorf("snapshot: write raw: %w", err)
	}

	manifest := Manifest{
		Tool:      tool,
		CreatedAt: created,
		RawFile:   "raw.json",
		RawSHA256: hex.EncodeToString(digest[:]),
		RawBytes:  len(raw),
		Version:   manifestVersion,
	}
	if len(args) > 0 {
		if encoded, marshalErr := json.Marshal(args); marshalErr == nil {
			manifest.Arguments = encoded
		}
	}
	manifestPath := filepath.Join(dirAbs, "manifest.json")
	manifest.ManifestPath = manifestPath
	encodedManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("snapshot: encode manifest: %w", err)
	}
	if err = os.WriteFile(manifestPath, append(encodedManifest, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("snapshot: write manifest: %w", err)
	}

	return &Record{
		Directory:    dirAbs,
		RawPath:      rawPath,
		ManifestPath: manifestPath,
		RawSHA256:    manifest.RawSHA256,
		RawBytes:     len(raw),
	}, nil
}

// sanitize 只保留文件系统上安全的字符，其余替换成 '-'。
// 工具名来自注册表（已知集合），但快照包不该依赖这一点。
func sanitize(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			out = append(out, r)
		default:
			out = append(out, '-')
		}
	}
	if len(out) == 0 {
		return "tool"
	}
	return string(out)
}

func randomSuffix(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// 随机源不可用时退化成时间纳秒，宁可目录名不唯一也不阻塞取证。
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
