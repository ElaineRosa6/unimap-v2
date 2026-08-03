# 审计修复：verifier 缓存键端口碰撞 2026-08-04

> 来源：全目录项目审查（报告：`D:\Project\Go_project\.audit-20260803\REPORT.md`）

## 问题（可复现）

`internal/verifier/cache.go` 的 `cacheKey(ip, port)` 使用 `ip + ":" + string(rune(port))`。
端口 55296–57343（UTF-16 代理区）对应的 rune 非法，Go 转 string 时全部折叠为 U+FFFD，
导致这 2048 个端口两两共用同一缓存键 → 跨端口缓存污染（A 端口的验证结果被 B 端口命中）。

复现证据：修复前 `Set(…,55296)` + `Set(…,55297)` 后 `Size()==1`。

## 修复

- `cacheKey` 改为 `ip + ":" + strconv.Itoa(port)`。
- 新增回归测试 `TestVerificationCache_DistinctPortsNoKeyCollision`（internal/verifier/cache_test.go）。
- 同文件顺手修正了既有 import 顺序的 gofmt 问题。

## 验证

- 旧代码：回归测试 FAIL（Size()==1）；新代码：PASS。
- unimap-v2 全量 36 包测试 0 失败。

## 相关核实结论（2026-07-23 审计 P0）

- verifier/port.go:212 InsecureSkipVerify：协议指纹识别的既定设计，保留。
- auth/middleware.go:14 "硬编码凭据"：context key 字符串常量，误报。
- skills/unimap-cyber-recon 路由不匹配：skills 目录已删除，发现失效。
- .env.example / *_test.go "密钥"：占位符与测试夹具，误报。

## 部署状态（2026-08-04 晚）

- 提交：3e59d26（main），含本记录与 MEMORY.md 索引行。
- 无运行实例可部署：腾讯云 132.232.231.41 无 unimap-v2 进程/容器/目录；
  RackNerd 23.95.165.223:10087 不可达（连接超时）；memory 无部署记录。
  修复将在下次构建/部署时生效。
- 部署前复测：`go test ./...` 全绿（0 失败）。
  备注：满并发跑全量时 TestQueryCache（internal/service）曾偶发失败一次，
  单跑连续 5 次通过、随后全量复跑全绿——既有的负载敏感问题（查询超时参数为毫秒级），
  与本次 cacheKey 修复无关。