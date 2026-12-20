// Package routes 负责基于 Labstack Echo 构建 HTTP 路由引擎，并配置 CORS 跨域与 POST 防刷限流中间件。
package routes

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

const maxHTTPBodyBytes int64 = 1 << 20 // 限制单个 HTTP 请求体最大为 1 MB

// Router 封装 Echo HTTP 服务实例，支持模块化注册路由与优雅停机。
type Router struct {
	echo *echo.Echo // 底层 Echo HTTP 引擎
}

// extractClientIP 解析请求真实客户端 IP：仅当直连来源为本机回环地址（如 Cloudflare Tunnel / 本地反代）时
// 才信任 CF-Connecting-IP / X-Real-IP / X-Forwarded-For 头，防止公网直连客户端伪造 IP 绕过限流。
func extractClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	parsed := net.ParseIP(strings.TrimSpace(host))
	if parsed != nil && parsed.IsLoopback() {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			if ip := net.ParseIP(cfIP); ip != nil {
				return ip.String()
			}
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			if ip := net.ParseIP(realIP); ip != nil {
				return ip.String()
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

// New 创建并初始化 Router，全局挂载真实 IP 提取器、CORS 跨域响应头以及单 IP 每 10 秒最多 40 次 POST 的滑动窗口限流中间件。
func New() *Router {
	e := echo.New()
	e.IPExtractor = extractClientIP
	e.Server.ReadHeaderTimeout = 5 * time.Second
	e.Server.ReadTimeout = 15 * time.Second
	e.Server.WriteTimeout = 30 * time.Second
	e.Server.IdleTimeout = 60 * time.Second

	var (
		rlMu        sync.Mutex
		postLog     = make(map[string][]time.Time)
		lastCleanup = time.Now()
	)

	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			res := c.Response().Header()
			res.Set("Access-Control-Allow-Origin", "*")
			res.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			res.Set("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Authorization")
			if c.Request().Method == http.MethodOptions {
				return c.NoContent(http.StatusNoContent)
			}

			// 限制请求体最大 1 MB，防止超大 POST 请求耗尽内存
			if c.Request().ContentLength > maxHTTPBodyBytes {
				return c.JSON(http.StatusRequestEntityTooLarge, map[string]string{
					"error": "request body too large (max 1 MB)",
				})
			}
			if c.Request().Body != nil {
				c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, maxHTTPBodyBytes)
			}

			// 对 POST 请求（JSON-RPC / 水龙头 / 提交交易）实施滑动窗口防刷限流：每 IP 每 10 秒最多 40 次
			if c.Request().Method == http.MethodPost {
				ip := c.RealIP()
				now := time.Now()
				rlMu.Lock()
				// 定期惰性清理过期 IP 记录，防止公网扫描导致 map 无限增长
				if now.Sub(lastCleanup) >= time.Minute || len(postLog) > 512 {
					for k, list := range postLog {
						kept := list[:0]
						for _, ts := range list {
							if now.Sub(ts) < 10*time.Second {
								kept = append(kept, ts)
							}
						}
						if len(kept) == 0 {
							delete(postLog, k)
						} else {
							postLog[k] = kept
						}
					}
					lastCleanup = now
				}

				recent := make([]time.Time, 0, len(postLog[ip]))
				for _, ts := range postLog[ip] {
					if now.Sub(ts) < 10*time.Second {
						recent = append(recent, ts)
					}
				}
				if len(recent) >= 40 {
					postLog[ip] = recent
					rlMu.Unlock()
					return c.JSON(http.StatusTooManyRequests, map[string]string{
						"error": "rate limit exceeded: max 40 POST requests per 10s",
					})
				}
				postLog[ip] = append(recent, now)
				rlMu.Unlock()
			}

			return next(c)
		}
	})
	return &Router{echo: e}
}

// RegisterModule 将实现了 RouteModule 接口的业务路由模块挂载到 Echo 实例上。
func (r *Router) RegisterModule(module RouteModule) {
	module.register(r.echo)
}

// RouteModule 定义路由模块抽象接口，各模块通过 register 向 Echo 注册自身路由。
type RouteModule interface {
	register(e *echo.Echo)
}

// Run 隐藏启动横幅并在指定地址 addr 上启动 HTTP 监听服务。
func (r *Router) Run(addr string) error {
	r.echo.HideBanner = true
	return r.echo.Start(addr)
}

// Shutdown 在给定上下文超时时间内优雅关闭底层 Echo HTTP 服务。
func (r *Router) Shutdown(ctx context.Context) error {
	return r.echo.Shutdown(ctx)
}
