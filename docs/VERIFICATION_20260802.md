# UniMap V2 闭环验证记录（2026-08-02）

## 范围与行为变化

- 基线：`feat/auth-persistence-integration` 合并前，API、Skill、CLI 与工作流存在重复执行路径，Docker 发布验收、异步任务、路由预览、OpenAPI 和许可证尚未闭环。
- 修改后：API、Skill、CLI 统一进入 `V2QueryService -> Executor -> Processor/Verifier/Annotator`；查询缓存与持久化只在 facade 执行一次；异步任务具备容量、取消、超时和事件；Docker 以非 root、只读根文件系统运行并在重启后保留加密凭据和结果。
- 删除字段/分支：删除旧 `internal/router.QueryRouter/QueryExecutor` 生产分支和全局旧管理令牌中间件；`/health`、`/openapi.yaml` 公开，API/Skill/MCP 使用有 scope 的 API Key。

## 基线门禁

合并前执行：

```powershell
go test -race ./...
go vet ./...
go build ./cmd/...
git diff --check
```

字面结果：四条命令均 `EXIT_STATUS=0`，随后将功能分支 fast-forward 合入本地 `main`；未推送远端。

## 修改后门禁

输入命令与字面状态：

```text
go test -race ./...                         -> EXIT_STATUS=0
go vet ./...                                -> EXIT_STATUS=0
go build ./cmd/...                          -> EXIT_STATUS=0
go build -trimpath -o D:\tmp\unimap-v2-closure\unimap-web.exe ./cmd/unimap-web
                                              EXIT_STATUS=0
go build -trimpath -o D:\tmp\unimap-v2-closure\unimap-cli.exe ./cmd/unimap-cli
                                              EXIT_STATUS=0
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o D:\tmp\unimap-v2-closure\unimap-web-linux-amd64 ./cmd/unimap-web
                                              EXIT_STATUS=0
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o D:\tmp\unimap-v2-closure\unimap-cli-linux-amd64 ./cmd/unimap-cli
                                              EXIT_STATUS=0
git diff --check                            -> EXIT_STATUS=0
```

门禁日志与逐项状态位于 `D:\tmp\unimap-v2-closure\*.log` 和 `gate-status.txt`。第一次竞态门禁发现异步任务接受快照与后台状态写入并发，修复为持锁复制、启动 goroutine 前返回快照后，全量竞态门禁通过。

产物烟测：

```text
D:\tmp\unimap-v2-closure\unimap-web.exe -h
WEB_HELP_EXIT=0

D:\tmp\unimap-v2-closure\unimap-cli.exe engines -c configs/config.docker.yaml
ENGINE       ENABLED    API_KEY
fofa         true       true
hunter       false      false
zoomeye      false      false
quake        false      false
shodan       false      false
CLI_SMOKE_EXIT=0
```

## Docker 验收

命令：

```powershell
wsl -d Ubuntu -- bash -lc "docker info >/dev/null 2>&1 && cd /mnt/d/Project/Go_project/unimap-v2 && sh scripts/verify-docker.sh"
```

字面结果（`EXIT_STATUS=0`）：

```json
{"image":"unimap-v2:closure-1785611944","container":"unimap-v2-closure-1785611944","uid":"100","health":"healthy","read_only_rootfs":true,"credential_sha256":"a0b98222c8bc6654980c8c0020ffb7b13c1af6189ffaf0e204245c164cae27b7","persistence":"credential and result snapshots survived restart"}
```

脚本退出时已清理临时容器、镜像和卷。

## 真实引擎验收

Hunter 使用私有配置与本地代理执行高命中集成测试，未记录凭据或资产明细：

```text
go test -tags=integration -run '^TestRealEngineAPIIntegrations/hunter$' -count=1 -v ./tests
verified engine=hunter total=136579538 assets=1 quota_balance=499
EXIT_STATUS=0
```

FOFA 非空结果和其余引擎边界见 [`REAL_ENGINE_VERIFICATION_20260801.md`](REAL_ENGINE_VERIFICATION_20260801.md)。

## 可复核四件套

| 角色 | 路径 | SHA-256 / 验证方式 |
|---|---|---|
| 修改后产物 | `D:\tmp\unimap-v2-closure\unimap-web.exe` | `8D1C490B380833E0F6B161EF1F770571CB41015F641BDD4AE5D7A6E4A30F9C7C`；`-h` 退出 0 |
| 补丁 | `D:\tmp\unimap-v2-closure\unimap-v2-closure.patch` | `git apply --reverse --check` |
| 验证记录 | `docs/VERIFICATION_20260802.md` | 本文件；重新读取并核对命令、输入、输出与状态 |
| 回滚入口 | `scripts/rollback-closure.ps1` | 默认仅校验；传入 `-Apply` 执行逆向补丁 |

附加发布产物：`unimap-cli.exe`、`unimap-web-linux-amd64`、`unimap-cli-linux-amd64`；SHA-256 分别为 `2D49CE78F6242F33F19DFD2318AF68BDC0B7E4EE7A52ABB2630603FA23010DA4`、`31C93BC0CDD8CBFB1CE1EFAEA2F1CFD5558B391A004D28DCE91D887BB7B709C4`、`BE73AD4040BD916E7F23DA7096F16A9A19402DE7F12982B1382A4BFE1ABB5E61`。
