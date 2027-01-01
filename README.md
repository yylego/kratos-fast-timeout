<!-- TEMPLATE (EN) BEGIN: BADGES -->

[![GitHub Workflow Status (branch)](https://img.shields.io/github/actions/workflow/status/yylego/kratos-fast-timeout/release.yml?branch=main&label=BUILD)](https://github.com/yylego/kratos-fast-timeout/actions/workflows/release.yml?query=branch%3Amain)
[![GoDoc](https://pkg.go.dev/badge/github.com/yylego/kratos-fast-timeout)](https://pkg.go.dev/github.com/yylego/kratos-fast-timeout)
[![Coverage Status](https://img.shields.io/coveralls/github/yylego/kratos-fast-timeout/main.svg)](https://coveralls.io/github/yylego/kratos-fast-timeout?branch=main)
[![Supported Go Versions](https://img.shields.io/badge/Go-1.26%2B-lightgrey.svg)](https://go.dev/)
[![GitHub Release](https://img.shields.io/github/release/yylego/kratos-fast-timeout.svg)](https://github.com/yylego/kratos-fast-timeout/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/yylego/kratos-fast-timeout)](https://goreportcard.com/report/github.com/yylego/kratos-fast-timeout)

<!-- TEMPLATE (EN) CLOSE: BADGES -->

# kratos-fast-timeout

Kratos middleware that shortens the timeout on the chosen routes: most routes get cut off soon, while a few slow ones keep the long timeout of the service.

---

<!-- TEMPLATE (EN) BEGIN: LANGUAGE NAVIGATION -->

## CHINESE README

[中文说明](README.zh.md)

<!-- TEMPLATE (EN) CLOSE: LANGUAGE NAVIGATION -->

## Main Features

- ⏱️ **Fast Timeout**: One short timeout on the chosen routes, the service timeout on the rest
- 🎯 **Route Scope**: List the slow routes to leave out, otherwise list the routes to shorten
- 🪵 **Timeout Logs**: When the fast timeout is reached, a warning tells the operation, the timeout and the elapsed time
- 🔍 **Known Cause**: `context.Cause(ctx)` tells a fast timeout apart from the service timeout

## Installation

```bash
go get github.com/yylego/kratos-fast-timeout
```

## Design Intent

A context timeout can be shortened but not extended, so "give a few slow routes more time" is set up in reverse:

1. Set the service timeout to the long time the slow routes need. **When it is not set, Kratos uses 1 second**, and then a fast timeout of 3 seconds does nothing and the slow routes get 1 second too.
2. Use `NewExclude` to leave out the slow routes, and this middleware cuts each remaining route down to the fast timeout.

The route scope comes from [kratos-auth](https://github.com/yylego/kratos-auth), which needs no auth setup here.

## Usage

```go
import (
    "log/slog"
    "time"

    "github.com/go-kratos/kratos/v3/transport/http"
    "github.com/yylego/kratos-auth/authkratos"
    "github.com/yylego/kratos-fast-timeout/fastkratostimeout"

    pb "demo-project/api/v1" // the code generated from proto
)

func newHTTPServer(logger *slog.Logger) *http.Server {
    // Each route except the slow report export gets 3 seconds
    routeScope := authkratos.NewExclude(pb.OperationDemoExportReport)
    cfg := fastkratostimeout.NewConfig(routeScope, 3*time.Second)

    return http.NewServer(
        http.Timeout(5*time.Minute), // the service timeout, set to what the slowest route needs
        http.Middleware(fastkratostimeout.NewMiddleware(cfg, logger)),
    )
}
```

- With gRPC, pass the same middleware to `grpc.Middleware`, and set `grpc.Timeout` too.
- Take the operation from the generated constants. A misspelled name matches nothing and no mistake is reported, so the slow route gets cut off.
- To shorten each route, use `authkratos.NewExclude()` with no operations.
- The timeout covers what comes next in the chain. Put this middleware ahead of the auth one to count the auth time too.
- `NewMiddleware` panics at startup when the timeout is below 1ms, since that comes from a missing unit: `NewConfig(routeScope, 3)` means 3 nanoseconds. It also panics when there is no route scope.

### More Than One Fast Timeout

Stack two of them, and the shortest one wins:

```go
http.Middleware(
    fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewExclude(pb.OperationDemoExportReport), 10*time.Second), logger),
    fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewInclude(pb.OperationDemoLogin), 3*time.Second), logger),
)
```

## Effects of the Timeout

**The request code has to stop on its own.** The timeout cancels the context, so pass `ctx` to database and network requests. Code that ignores it runs to the end, and the client waits.

**One warning is logged**, even when the request code returns success, since a swallowed timeout can look like a success with no data:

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

The numbers are in nanoseconds with the JSON format, and read as `3s` with the text format. An elapsed time much beyond the timeout means the request code ignores the context. This log does not show up when the service timeout comes first, and when the client disconnects.

**What the request code returns is forwarded unchanged.** When the request code returns `context.DeadlineExceeded` as is, HTTP clients get 500 and gRPC clients get `DeadlineExceeded`. To give HTTP clients 504, return `errors.GatewayTimeout(reason, message)` of Kratos in the request code.

## Scope Limits

- **Hand-attached routes are not shortened.** Those added with `srv.HandleFunc`, `srv.HandlePrefix` do not go through Kratos middleware. The service timeout does count there, so a long one makes these routes long too.
- **gRPC streams are not shortened.** Kratos does not hand the new context to the stream, so passing it to `grpc.StreamMiddleware` has no effect.
- **HTTP streams are shortened as a whole.** A stream that keeps sending gets cut off at the fast timeout, so list it among the slow routes.
- **Reading the HTTP request is not counted.** The generated code reads the whole request first, so the service timeout is what limits a slow upload.

---

<!-- TEMPLATE (EN) BEGIN: STANDARD PROJECT FOOTER -->
<!-- VERSION 2025-11-25 03:52:28.131064 +0000 UTC -->

## 📄 License

MIT License - see [LICENSE](LICENSE).

---

## 💬 Contact & Feedback

Contributions are welcome! Report bugs, suggest features, and contribute code:

- 🐛 **Mistake reports?** Open an issue on GitHub with reproduction steps
- 💡 **Fresh ideas?** Create an issue to discuss
- 📖 **Documentation confusing?** Report it so we can improve
- 🚀 **Need new features?** Share the use cases to help us understand requirements
- ⚡ **Performance issue?** Help us optimize through reporting slow operations
- 🔧 **Configuration problem?** Ask questions about complex setups
- 📢 **Follow project progress?** Watch the repo to get new releases and features
- 🌟 **Success stories?** Share how this package improved the workflow
- 💬 **Feedback?** We welcome suggestions and comments

---

## 🔧 Development

New code contributions, follow this process:

1. **Fork**: Fork the repo on GitHub (using the webpage UI).
2. **Clone**: Clone the forked project (`git clone https://github.com/yourname/repo-name.git`).
3. **Navigate**: Navigate to the cloned project (`cd repo-name`)
4. **Branch**: Create a feature branch (`git checkout -b feature/xxx`).
5. **Code**: Implement the changes, with tests on the main use cases
6. **Testing**: (Golang project) Ensure tests pass (`go test ./...`) and follow Go code style conventions
7. **Documentation**: Update documentation to support client-facing changes
8. **Stage**: Stage changes (`git add .`)
9. **Commit**: Commit changes (`git commit -m "Add feature xxx"`)
10. **Push**: Push to the branch (`git push origin feature/xxx`).
11. **PR**: Open a merge request on GitHub (on the GitHub webpage) with detailed description.

Please ensure tests pass and include relevant documentation updates.

---

## 🌟 Support

Welcome to contribute to this project via submitting merge requests and reporting issues.

**Project Support:**

- ⭐ **Give GitHub stars** if this project helps you
- 🤝 **Share with teammates** and (golang) programming friends
- 📝 **Write tech blogs** about development tools and workflows - we provide content writing support
- 🌟 **Join the ecosystem** - committed to supporting open source and the (golang) development scene

**Have Fun Coding with this package!** 🎉🎉🎉

<!-- TEMPLATE (EN) CLOSE: STANDARD PROJECT FOOTER -->
