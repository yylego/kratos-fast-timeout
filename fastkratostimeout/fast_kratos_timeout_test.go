package fastkratostimeout_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/transport/http"
	"github.com/stretchr/testify/require"
	"github.com/yylego/kratos-auth/authkratos"
	"github.com/yylego/kratos-fast-timeout/fastkratostimeout"
)

// In projects these constants come from the code generated from proto
// 项目里这两个常量来自 proto 生成的代码
const (
	operationShowPage     = "/api.v1.Demo/ShowPage"
	operationExportReport = "/api.v1.Demo/ExportReport"
)

func TestNewMiddleware(t *testing.T) {
	// Each route except the slow report export gets 2 seconds, the service timeout is one minute
	// 除了导出报表这个慢接口，其余接口都是 2 秒，服务整体超时一分钟
	routeScope := authkratos.NewExclude(operationExportReport)
	cfg := fastkratostimeout.NewConfig(routeScope, 2*time.Second)
	srv := http.NewServer(
		http.Timeout(time.Minute),
		http.Middleware(fastkratostimeout.NewMiddleware(cfg, slog.New(slog.DiscardHandler))),
	)

	t.Run("case-1", func(t *testing.T) {
		var remain time.Duration
		srv.Route("/").GET("/page", func(ctx http.Context) error {
			http.SetOperation(ctx, operationShowPage)
			_, err := ctx.Middleware(func(ctx context.Context, req any) (any, error) {
				deadline, _ := ctx.Deadline()
				remain = time.Until(deadline)
				return nil, nil
			})(ctx, nil)
			return err
		})
		srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/page", nil))
		require.Greater(t, remain, time.Second)
		require.LessOrEqual(t, remain, 2*time.Second)
	})

	t.Run("case-2", func(t *testing.T) {
		// The excluded route keeps the service timeout
		// 排除出去的接口保持服务整体的超时
		var remain time.Duration
		srv.Route("/").GET("/report", func(ctx http.Context) error {
			http.SetOperation(ctx, operationExportReport)
			_, err := ctx.Middleware(func(ctx context.Context, req any) (any, error) {
				deadline, _ := ctx.Deadline()
				remain = time.Until(deadline)
				return nil, nil
			})(ctx, nil)
			return err
		})
		srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/report", nil))
		require.Greater(t, remain, 50*time.Second)
		require.LessOrEqual(t, remain, time.Minute)
	})
}

func TestNewMiddleware_TimeoutLog(t *testing.T) {
	t.Run("case-1", func(t *testing.T) {
		// The fast timeout comes first: one warning tells which operation was cut off
		// 快速超时先到：一条 Warn 写明是哪个接口被掐断
		logs := &bytes.Buffer{}
		applog := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{
			Level: slog.LevelWarn,
		}))
		cfg := fastkratostimeout.NewConfig(authkratos.NewExclude(), 50*time.Millisecond)
		srv := http.NewServer(
			http.Timeout(time.Minute),
			http.Middleware(fastkratostimeout.NewMiddleware(cfg, applog)),
		)
		var cause error
		srv.Route("/").GET("/page", func(ctx http.Context) error {
			http.SetOperation(ctx, operationShowPage)
			_, err := ctx.Middleware(func(ctx context.Context, req any) (any, error) {
				<-ctx.Done()
				cause = context.Cause(ctx)
				return nil, ctx.Err()
			})(ctx, nil)
			return err
		})
		response := httptest.NewRecorder()
		srv.ServeHTTP(response, httptest.NewRequest("GET", "/page", nil))

		// The error of the request code goes to the client unchanged, and Kratos turns this one into 500
		// 业务代码的错误原样返回，Kratos 把这种错误转成 500
		require.Equal(t, 500, response.Code)
		require.EqualError(t, cause, "fast-kratos-timeout: fast timeout 50ms reached: context deadline exceeded")
		require.ErrorIs(t, cause, context.DeadlineExceeded)

		var record map[string]any
		require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
		require.GreaterOrEqual(t, record["elapsed"], float64(50*time.Millisecond))
		delete(record, "elapsed")
		delete(record, "time")
		require.Equal(t, map[string]any{
			"level":        "WARN",
			"msg":          "fast-kratos-timeout: fast timeout reached",
			"operation":    operationShowPage,
			"fast-timeout": float64(50 * time.Millisecond),
			"failed":       true,
		}, record)
	})

	t.Run("case-2", func(t *testing.T) {
		// The service timeout comes first: it is not logged as a fast timeout
		// 服务整体的超时先到：不会记成快速超时
		logs := &bytes.Buffer{}
		applog := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{
			Level: slog.LevelWarn,
		}))
		cfg := fastkratostimeout.NewConfig(authkratos.NewExclude(), time.Minute)
		srv := http.NewServer(
			http.Timeout(50*time.Millisecond),
			http.Middleware(fastkratostimeout.NewMiddleware(cfg, applog)),
		)
		var cause error
		srv.Route("/").GET("/page", func(ctx http.Context) error {
			http.SetOperation(ctx, operationShowPage)
			_, err := ctx.Middleware(func(ctx context.Context, req any) (any, error) {
				<-ctx.Done()
				cause = context.Cause(ctx)
				return nil, ctx.Err()
			})(ctx, nil)
			return err
		})
		srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/page", nil))
		require.Equal(t, context.DeadlineExceeded, cause)
		require.Equal(t, "", logs.String())
	})

	t.Run("case-3", func(t *testing.T) {
		// Two middlewares give two fast timeouts: the login gets 50ms, each remaining route gets one second
		// 叠两个中间件，得到两档快速超时：登录 50 毫秒，其余接口 1 秒
		const operationLogin = "/api.v1.Demo/Login"
		logs := &bytes.Buffer{}
		applog := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{
			Level: slog.LevelWarn,
		}))
		srv := http.NewServer(
			http.Timeout(time.Minute),
			http.Middleware(
				fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewExclude(), time.Second), applog),
				fastkratostimeout.NewMiddleware(fastkratostimeout.NewConfig(authkratos.NewInclude(operationLogin), 50*time.Millisecond), applog),
			),
		)
		srv.Route("/").GET("/login", func(ctx http.Context) error {
			http.SetOperation(ctx, operationLogin)
			_, err := ctx.Middleware(func(ctx context.Context, req any) (any, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			})(ctx, nil)
			return err
		})
		srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/login", nil))

		// One log line, from the 50ms one
		// 只有一行日志，来自 50 毫秒的那个
		var record map[string]any
		require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
		require.Equal(t, float64(50*time.Millisecond), record["fast-timeout"])
	})
}
