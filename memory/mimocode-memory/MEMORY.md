# Project memory
_Durable project-level knowledge. Persists across all sessions in this project. Edit only content under italic instructions._

## Project context
_What is this project? What's its goal? High-level identity._

- **unimap-v2**: Go 后端项目，包含 Web 服务（web/）、认证模块（internal/auth）、ICP 查询（internal/icp）、PD 工具扫描（internal/pdtools）、代理管理（internal/proxy）等模块。
- 仓库地址：https://github.com/ElaineRosa6/unimap-v2.git
- 用户使用中文交流，已配置 gh 认证。

## Rules
_Hard constraints from user that every session must respect._

- 安全修复已完成全部 30 个 FINDING（auth 测试已适配 context 迁移）
- 服务端口：**8449**（用户指定）

## Architecture decisions
_Major design choices with rationale. The "why" matters more than the "what" for future sessions._

- **Go module 路径**：`github.com/ElaineRosa6/unimap-v2`（旧名 `github.com/unimap-icp-hunter/project` 已废弃）
- **服务端口**：**8449**（用户指定）
- **HMAC 密钥管理**：require `UNIMAP_HMAC_SECRET_FILE` 环境变量；未设置时生成随机密钥并警告重启后失效；拒绝硬编码回退
- **pdtools 输入验证策略**：Go exec.CommandContext 使用参数数组（非 shell 字符串），不构成经典命令注入，但需防止标志注入（用户输入以 `-` 开头时注入额外 CLI 标志）和路径遍历
- **认证中间件**：使用 gorilla/mux `api.Use(apiAuth.RequireAPIKey(""))` 对整个 /api/v2 子路由器应用；auth 信息通过 context 传递（非 HTTP headers）
- **proxy 凭证安全**：GetProxyInfo 使用 `url.Parse → u.User = nil` 剥离 URL 中的 userinfo
- **密钥轮换**：RotateKey 生成新 ID + 新密钥，保留旧密钥描述/权限/过期时间，旧密钥标记 revoked
- **简化适配器架构**：AI Agent 直接生成引擎原生查询，移除 UQL 翻译层；适配器只负责执行搜索和标准化结果
- **配置文件拆分**：config.go（1260行）拆分为 config.go（668行）+ defaults.go + validation.go + env.go，按职责分离
- **执行方式**：Subagent-Driven Development，每个任务使用独立子代理（compose:subagent skill）

## Discovered durable knowledge
_Cross-task facts that survive across sessions. Promoted from session checkpoints' §7 when proven durable._

- unimap-v2 使用 Go 语言，项目结构包含 internal/（业务逻辑）和 web/（HTTP 服务层）
- Go module 路径：`github.com/ElaineRosa6/unimap-v2`
- **入口文件**：`cmd/unimap-web/main.go`，使用 `config.NewManager` 加载 YAML → `web.NewServer(port, cfg, cfgManager)` → `srv.Start()`，默认端口 **8449**，支持 `-config` 和 `-port` 参数
- **启动方式**：`go build -o unimap-web.exe ./cmd/unimap-web` → `./unimap-web.exe -config configs/config.clean.yaml`
- **Config 拆分**：config.go（668行）+ defaults.go + validation.go + env.go，按职责分离
- **适配器架构**：`adapter.EngineAdapter` 接口只保留 Name/Search/Normalize/GetQuota/IsWebOnly，AI Agent 直接生成引擎原生查询
- **UnifiedService 查询流程**：验证→资源限制→并发锁→缓存(SHA256 key)→并行搜索→结果合并→缓存存储→钩子触发
- **插件系统**：enginePluginAdapter 支持动态注册引擎/处理器/导出器
- **Screenshot 模块已弃用**：保留配置结构向后兼容，添加 `// Deprecated` 注释
- **go.mod 依赖兼容性**：Go 工具链会自动下载升级的 toolchain（go1.25.11）
- Windows 环境下 PowerShell 的 `find ... | xargs sed -i` 不可用，需用 `Get-ChildItem | ForEach-Object { (Get-Content) -replace } | Set-Content`
