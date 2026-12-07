package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// hmacSecretEnv 是持久 HMAC secret 的环境变量名。
// 它同时被 CLI（签 key）与服务端（验 key）读取：两边指向同一个文件，签发的 key
// 才验得过。
const hmacSecretEnv = "UNIMAP_HMAC_SECRET_FILE"

// CheckHMACSecretPrecondition 在服务端启动前检查"key 与 secret 是否配对"。
//
// 背景（2026-10-22 实测）：secret 未配置时，每个进程各自随机生成一份，于是
// CLI 签出来的 key 服务端永远验不过——服务端只回 401，不会说"你的 secret 每次
// 都不一样"。这种状态不是"能跑就行"：store 里躺着的 key 全成了死配置。
// 因此：**store 里已有 key 但没有持久 secret → 拒绝启动**，把原因写在启动错误里。
//
// store 不存在或为空时不拦：那是首次启动，还没有任何 key 会失效。
func CheckHMACSecretPrecondition(storePath string) error {
	if secretFile := strings.TrimSpace(os.Getenv(hmacSecretEnv)); secretFile != "" {
		if err := loadAndStoreHMACSecret(secretFile); err != nil {
			return fmt.Errorf("%s invalid: %w", hmacSecretEnv, err)
		}
		return nil
	}
	if _, err := getHMACSecret(); err != nil {
		return err
	}
	if strings.TrimSpace(storePath) == "" {
		return nil
	}

	data, err := os.ReadFile(storePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read api key store %s: %w", storePath, err)
	}
	var keys []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		// store 坏了不是本检查的职责：让 APIKeyManager 用它自己的报错去拦。
		return nil
	}
	if len(keys) == 0 {
		return nil
	}

	return fmt.Errorf(
		"%s is not set but %s already holds %d api key(s): every key would be re-signed "+
			"with a fresh random secret and rejected with 401 after this start. "+
			"set %s to a persistent file (e.g. %s) before starting the server",
		hmacSecretEnv, storePath, len(keys), hmacSecretEnv, "data/hmac_secret",
	)
}
