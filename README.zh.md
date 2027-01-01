<!-- TEMPLATE (ZH) BEGIN: BADGES -->

[![GitHub Workflow Status (branch)](https://img.shields.io/github/actions/workflow/status/yylego/kratos-fast-timeout/release.yml?branch=main&label=BUILD)](https://github.com/yylego/kratos-fast-timeout/actions/workflows/release.yml?query=branch%3Amain)
[![GoDoc](https://pkg.go.dev/badge/github.com/yylego/kratos-fast-timeout)](https://pkg.go.dev/github.com/yylego/kratos-fast-timeout)
[![Coverage Status](https://img.shields.io/coveralls/github/yylego/kratos-fast-timeout/main.svg)](https://coveralls.io/github/yylego/kratos-fast-timeout?branch=main)
[![Supported Go Versions](https://img.shields.io/badge/Go-1.26%2B-lightgrey.svg)](https://go.dev/)
[![GitHub Release](https://img.shields.io/github/release/yylego/kratos-fast-timeout.svg)](https://github.com/yylego/kratos-fast-timeout/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/yylego/kratos-fast-timeout)](https://goreportcard.com/report/github.com/yylego/kratos-fast-timeout)

<!-- TEMPLATE (ZH) CLOSE: BADGES -->

# kratos-fast-timeout

给选定的路由缩短超时的 Kratos 中间件：多数接口早点超时返回，少数慢接口保留服务整体的长超时。

---

<!-- TEMPLATE (ZH) BEGIN: LANGUAGE NAVIGATION -->

## 英文文档

[ENGLISH README](README.md)

<!-- TEMPLATE (ZH) CLOSE: LANGUAGE NAVIGATION -->

## 核心特性

- ⏱️ **快速超时**: 选定的路由用短超时，其余保持服务整体的超时
- 🎯 **路由范围**: 列出要排除的慢接口，或者反过来只列出要缩短的接口
- 🪵 **超时日志**: 到了快速超时，记一条 Warn，写明接口、时限和实际耗时
- 🔍 **缘由可查**: `context.Cause(ctx)` 能分清是快速超时，还是服务整体的超时

## 安装

```bash
go get github.com/yylego/kratos-fast-timeout
```

## 设计思路

context 的超时只能缩短、不能延长，所以「给几个慢接口放宽超时」要反过来配：

1. 服务整体的超时配成慢接口需要的长时间。**不设置时 Kratos 默认只有 1 秒**，这时 3 秒的快速超时不起作用，慢接口也只有 1 秒。
2. 用 `NewExclude` 把慢接口排除掉，其余接口都用这个中间件缩短成快速超时。

路由范围借用 [kratos-auth](https://github.com/yylego/kratos-auth) 里的类型，这里不需要配置任何鉴权。

## 使用方法

```go
import (
    "log/slog"
    "time"

    "github.com/go-kratos/kratos/v3/transport/http"
    "github.com/yylego/kratos-auth/authkratos"
    "github.com/yylego/kratos-fast-timeout/fastkratostimeout"

    pb "demo-project/api/v1" // proto 生成的代码
)

func newHTTPServer(logger *slog.Logger) *http.Server {
    // 除了导出报表这个慢接口，其余接口都是 3 秒超时
    routeScope := authkratos.NewExclude(pb.OperationDemoExportReport)
    cfg := fastkratostimeout.NewConfig(routeScope, 3*time.Second)

    return http.NewServer(
        http.Timeout(5*time.Minute), // 服务整体超时，按最慢的接口配
        http.Middleware(fastkratostimeout.NewMiddleware(cfg, logger)),
    )
}
```

- gRPC 服务把同一个中间件传给 `grpc.Middleware`，`grpc.Timeout` 也要设置。
- 接口名用生成代码里的常量。手写错的名字匹配不到任何接口，也不会报错，慢接口就被掐断。
- 全部接口都要缩短时，写 `authkratos.NewExclude()`，不传接口名。
- 超时只管排在它后面的部分。鉴权的耗时也想算进去，就把它放在鉴权中间件前面。
- 超时不到 1 毫秒时，`NewMiddleware` 在启动时就 panic，因为多半是漏写单位：`NewConfig(routeScope, 3)` 的意思是 3 纳秒。没有传路由范围时同样 panic。

### 多档超时

叠着用两个，最短的那个生效：

```go
http.Middleware(
    fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewExclude(pb.OperationDemoExportReport), 10*time.Second), logger),
    fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewInclude(pb.OperationDemoLogin), 3*time.Second), logger),
)
```

## 到时以后的行为

**业务代码要自己停下来。** 超时只是取消 context，所以查数据库、发网络请求时要把 `ctx` 传进去。不理会它的代码会一直跑完，客户端也跟着等。

**记一条 Warn 日志**，业务代码返回成功时也记，因为超时的错误被吞掉以后，看着就像成功但没有数据：

```json
{
  "level": "WARN",
  "msg": "fast-kratos-timeout: fast timeout reached",
  "operation": "/api.v1.Demo/ListPages",
  "fast-timeout": 3000000000,
  "elapsed": 3000412000,
  "failed": true
}
```

JSON 格式里的时长以纳秒为单位，文本格式里显示成 `3s`。实际耗时远超时限，说明业务代码没有理会 context。服务整体的超时先到、客户端断开，都不会出现这条日志。

**响应和错误原样返回。** 业务代码直接返回 `context.DeadlineExceeded` 时，HTTP 客户端收到 500，gRPC 客户端收到 `DeadlineExceeded`。想让 HTTP 客户端收到 504，就在业务代码里返回 Kratos 的 `errors.GatewayTimeout(reason, message)`。

## 适用边界

- **直接挂的路由不会缩短。** 用 `srv.HandleFunc`、`srv.HandlePrefix` 挂的路由不经过 Kratos 中间件。服务整体的超时对它们有效，所以整体调长以后，这些路由也跟着变长。
- **gRPC 流式接口不会缩短。** Kratos 没有把新的 context 交给流，传给 `grpc.StreamMiddleware` 也不起作用。
- **HTTP 流式接口整个算一次。** 持续推送的接口到了快速超时会被掐断，要把它列进慢接口。
- **读取 HTTP 请求的时间不算在内。** 生成的代码先读完整个请求，再进中间件，所以上传得慢时，由服务整体的超时来管。

---

<!-- TEMPLATE (ZH) BEGIN: STANDARD PROJECT FOOTER -->
<!-- VERSION 2025-11-25 03:52:28.131064 +0000 UTC -->

## 📄 许可证类型

MIT 许可证 - 详见 [LICENSE](LICENSE)。

---

## 💬 联系与反馈

非常欢迎贡献代码！报告 BUG、建议功能、贡献代码：

- 🐛 **问题报告？** 在 GitHub 上提交问题并附上重现步骤
- 💡 **新颖思路？** 创建 issue 讨论
- 📖 **文档疑惑？** 报告问题，帮助我们完善文档
- 🚀 **需要功能？** 分享使用场景，帮助理解需求
- ⚡ **性能瓶颈？** 报告慢操作，协助解决性能问题
- 🔧 **配置困扰？** 询问复杂设置的相关问题
- 📢 **关注进展？** 关注仓库以获取新版本和功能
- 🌟 **成功案例？** 分享这个包如何改善工作流程
- 💬 **反馈意见？** 欢迎提出建议和意见

---

## 🔧 代码贡献

新代码贡献，请遵循此流程：

1. **Fork**：在 GitHub 上 Fork 仓库（使用网页界面）
2. **克隆**：克隆 Fork 的项目（`git clone https://github.com/yourname/repo-name.git`）
3. **导航**：进入克隆的项目（`cd repo-name`）
4. **分支**：创建功能分支（`git checkout -b feature/xxx`）
5. **编码**：实现您的更改，并给主要用法写测试
6. **测试**：（Golang 项目）确保测试通过（`go test ./...`）并遵循 Go 代码风格约定
7. **文档**：面向用户的更改需要更新文档
8. **暂存**：暂存更改（`git add .`）
9. **提交**：提交更改（`git commit -m "Add feature xxx"`）
10. **推送**：推送到分支（`git push origin feature/xxx`）
11. **PR**：在 GitHub 上打开 Merge Request（在 GitHub 网页上）并提供详细描述

请确保测试通过并包含相关的文档更新。

---

## 🌟 项目支持

非常欢迎通过提交 Merge Request 和报告问题来贡献此项目。

**项目支持：**

- ⭐ **给予星标**如果项目对您有帮助
- 🤝 **分享项目**给团队成员和（golang）编程朋友
- 📝 **撰写博客**关于开发工具和工作流程 - 我们提供写作支持
- 🌟 **加入生态** - 致力于支持开源和（golang）开发场景

**祝你用这个包编程愉快！** 🎉🎉🎉

<!-- TEMPLATE (ZH) CLOSE: STANDARD PROJECT FOOTER -->
