package routes

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

type Router struct {
	echo *echo.Echo
}

func New() *Router {
	e := echo.New()

	var (
		rlMu    sync.Mutex
		postLog = make(map[string][]time.Time)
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

			// Anti-spam sliding window on POST RPC/faucet endpoints: max 40 POSTs per 10s per IP.
			if c.Request().Method == http.MethodPost {
				ip := c.RealIP()
				now := time.Now()
				rlMu.Lock()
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

func (r *Router) RegisterModule(module RouteModule) {
	module.register(r.echo)
}

type RouteModule interface {
	register(e *echo.Echo)
}

func (r *Router) Run(addr string) error {
	r.echo.HideBanner = true
	return r.echo.Start(addr)
}

func (r *Router) Shutdown(ctx context.Context) error {
	return r.echo.Shutdown(ctx)
}
