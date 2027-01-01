// Package fastkratostimeout: Kratos middleware that shortens the timeout on the chosen routes
// Most routes get cut off soon, while a few slow ones keep the long timeout of the service
//
// fastkratostimeout: 给选定的路由缩短超时的 Kratos 中间件
// 多数接口早点超时返回，少数慢接口保留服务整体的长超时
package fastkratostimeout

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/yylego/kratos-auth/authkratos"
)

// Config holds the routes that get the fast timeout and the timeout value
// Config 保存要用快速超时的路由范围和超时时间
type Config struct {
	routeScope  *authkratos.RouteScope // Routes that get the fast timeout // 使用快速超时的路由范围
	fastTimeout time.Duration          // The fast timeout // 快速超时的时间
}

// NewConfig creates a Config with the route scope and the fast timeout, which must be at least 1ms
// NewConfig 用路由范围和快速超时时间创建配置，超时时间至少 1 毫秒
func NewConfig(routeScope *authkratos.RouteScope, fastTimeout time.Duration) *Config {
	return &Config{
		routeScope:  routeScope,
		fastTimeout: fastTimeout,
	}
}

// NewMiddleware creates the timeout middleware: routes inside the scope get the fast timeout, routes outside the scope keep the service timeout
// A context timeout can be shortened but not extended, so "give a few slow routes more time" is set up in reverse:
// set the service timeout to the long time the slow routes need, then leave the slow routes out with authkratos.NewExclude, and each remaining route gets the fast timeout
// The service timeout is 1 second when not set (http.Timeout, grpc.Timeout), and then a fast timeout above it does nothing
//
// Request code must observe context cancellation: the middleware waits on it, and forwards what it returns unchanged
// When the fast timeout is reached, one warning is logged, with the operation, the timeout and the elapsed time, even if the request code returns success
// A deadline set elsewhere that comes first stays as it is, and is not logged as a fast timeout. context.Cause(ctx) in the request code tells the two apart
//
// Two kinds of routes do not go through it: HTTP routes attached with HandleFunc / HandlePrefix, and gRPC streams
// Panics on a wrong config: no route scope, a timeout below 1ms
//
// NewMiddleware 创建超时中间件：范围内的路由用快速超时，范围外的路由保持服务整体的超时
// context 的超时只能缩短、不能延长，所以「给几个慢接口放宽超时」要反过来配：
// 服务整体的超时配成慢接口需要的长时间，再用 authkratos.NewExclude 把慢接口排除掉，其余接口都缩短成快速超时
// 服务整体的超时（http.Timeout、grpc.Timeout）不设置时是 1 秒，这时比它长的快速超时不起作用
//
// 业务代码需响应上下文取消：中间件等待业务代码返回，并原样返回响应和错误
// 到了快速超时，记一条 Warn 日志，写明接口、时限和实际耗时，业务代码返回成功时也记
// 别处设置的截止时间更早时，照原样保留，也不会记成快速超时；业务代码用 context.Cause(ctx) 能分清是哪一种
//
// 有两种路由不经过它：HTTP 服务上用 HandleFunc、HandlePrefix 直接挂的，以及 gRPC 的流式接口
// 配置写错时 panic：没有路由范围、超时时间不到 1 毫秒
func NewMiddleware(cfg *Config, applog *slog.Logger) middleware.Middleware {
	if cfg.routeScope == nil {
		panic(fmt.Errorf("fast-kratos-timeout: no route scope, pass one from authkratos.NewExclude / authkratos.NewInclude to NewConfig"))
	}
	// A timeout below 1ms comes from a missing unit: 3 means 3ns, and each matched request would time out at once
	// 不到 1 毫秒，多半是漏写单位：3 的意思是 3 纳秒，匹配到的请求会全部立刻超时
	if cfg.fastTimeout < time.Millisecond {
		panic(fmt.Errorf("fast-kratos-timeout: timeout %v is below 1ms, give it a unit such as time.Second", cfg.fastTimeout))
	}
	applog.Info(
		"fast-kratos-timeout: new middleware",
		"side",
		cfg.routeScope.Side,
		"operations",
		slices.Sorted(maps.Keys(cfg.routeScope.OperationSet)),
		"fast-timeout",
		cfg.fastTimeout,
	)
	return selector.Server(middlewareFunc(cfg, applog)).Match(matchFunc(cfg)).Build()
}

func matchFunc(cfg *Config) selector.MatchFunc {
	return func(ctx context.Context, operation string) bool {
		return cfg.routeScope.Match(operation)
	}
}

func middlewareFunc(cfg *Config, applog *slog.Logger) middleware.Middleware {
	// Each middleware has its own cause, so with two of them stacked, just the one that is reached writes the log
	// 每个中间件各有一个缘由，叠着用两个时，只有真正到时限的那个记日志
	timeoutCause := fmt.Errorf("fast-kratos-timeout: fast timeout %v reached: %w", cfg.fastTimeout, context.DeadlineExceeded)
	return func(handleFunc middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			startTime := time.Now()
			// The context keeps the soonest deadline, so this can shorten the deadline but not extend it
			// context 取所有截止时间里最早的那个，所以这里只能缩短、不能延长
			ctx, cancel := context.WithTimeoutCause(ctx, cfg.fastTimeout, timeoutCause)
			defer cancel()

			res, err := handleFunc(ctx, req)
			// The cause is this one just when this timeout came first: a client that left and a deadline set elsewhere bring different causes
			// 只有这个时限最先到，缘由才是它；客户端断开、别处的截止时间先到，各有各的缘由
			if errors.Is(context.Cause(ctx), timeoutCause) {
				operation := ""
				if tsp, ok := transport.FromServerContext(ctx); ok {
					operation = tsp.Operation()
				}
				applog.Warn(
					"fast-kratos-timeout: fast timeout reached",
					"operation",
					operation,
					"fast-timeout",
					cfg.fastTimeout,
					"elapsed",
					time.Since(startTime),
					"failed",
					err != nil,
				)
			}
			return res, err
		}
	}
}
