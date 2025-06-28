package routes

import (
	"github.com/labstack/echo/v4"
)

type Router struct {
	echo *echo.Echo // 小写私有，外部无法直接访问
}

func New() *Router {
	return &Router{echo: echo.New()}
}

// 唯一允许的注册方法
func (r *Router) RegisterModule(module RouteModule) {
	module.register(r.echo)
}

// 限制为包内可访问
type RouteModule interface {
	register(e *echo.Echo)
}

// 不导出Start方法，改为Run
func (r *Router) Run(addr string) error {
	return r.echo.Start(addr)
}
