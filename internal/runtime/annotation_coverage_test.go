package runtime_test

import (
	"path/filepath"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	skillrt "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// 每个注册到技能表的技能都必须有行为注解，注解表里的条目也必须是真技能。
//
// 为什么值得一条测试：漏登记注解不会报错，只会让客户端拿不到"只读"提示，
// 于是只读工具也被要求人工审批——或者更糟，主动扫描工具被当成只读放行。
// 两个方向都查：漏登记 + 改名后留下的幽灵条目。
func TestEveryRegisteredSkillHasAnnotation(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}

	// 尽量把可选通道都打开：注册表覆盖得越全，这条测试越有意义。
	cfg.Engines.Fofa.Enabled = true
	cfg.ICP.Enabled = true
	cfg.ICP.BaseURL = "http://127.0.0.1:9"
	cfg.Fengniao.Enabled = true
	cfg.Fengniao.APIKey = "test-key"
	cfg.GitHub.Enabled = true
	cfg.Browser.Enabled = true
	cfg.Browser.ProfileDir = filepath.Join(dir, "profile")
	cfg.Persistence.Enabled = true
	cfg.Persistence.Directory = filepath.Join(dir, "data")
	cfg.Recon.Enabled = true
	cfg.Web.Auth.APIKeyStore = filepath.Join(dir, "api_keys.json")
	cfg.Web.Auth.CredentialStore = filepath.Join(dir, "credentials.enc")
	cfg.Web.Auth.CredentialKeyFile = filepath.Join(dir, "credentials.key")

	assembly, err := skillrt.Assemble(cfg)
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	names := assembly.SkillRegistry.List()
	if len(names) == 0 {
		t.Fatal("no skill registered: the coverage test would pass vacuously")
	}

	for _, name := range names {
		if _, ok := skill.AnnotationsFor(name); !ok {
			t.Errorf("skill %q is registered without a ToolAnnotation (add it to internal/skill/annotations.go)", name)
		}
	}
	// 反向：注解表里不该有幽灵条目（工具改名/删除后留下的声明）。
	// 通道受限的技能另行列出——它们没配通道时确实不注册，注解却应该保留：
	// 那是"配了就该有"的声明，不是"永远注册"的承诺。
	channelGated := map[string]string{
		"expand_entity":      "needs recon.enabled plus one channel (ICP or engine)",
		"fetch_company_page": "needs a usable browser profile (browser.enabled + profile_dir)",
	}
	registeredSet := make(map[string]struct{}, len(names))
	for _, name := range names {
		registeredSet[name] = struct{}{}
	}
	for _, name := range skill.AnnotatedSkillNames() {
		if _, ok := registeredSet[name]; ok {
			continue
		}
		if reason, ok := channelGated[name]; ok {
			t.Logf("%s is not registered in this configuration (%s); annotation kept on purpose", name, reason)
			continue
		}
		t.Errorf("annotation table lists %q but no skill with that name is registered (stale entry after a rename?)", name)
	}
}
